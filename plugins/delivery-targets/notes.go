package deliverytargets

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

const (
	// MaxNoteIDs caps the notes one POST /notes asks about. タイムラインの
	// 1回の読み込みは、これより少ない。
	MaxNoteIDs = 100
	// maxNameLookups caps the federation/show-instance calls one request makes
	// for names it does not have yet. 残りは名前なしで返し、次の問い合わせで
	// 埋まる。
	maxNameLookups = 50
	// instanceNameTTL is how long a server's name is reused.
	instanceNameTTL = time.Hour
	// maxCachedNames bounds the name cache.
	maxCachedNames = 5000
)

// TargetHost is one server of a note's delivery targets.
type TargetHost struct {
	Host string `json:"host"`
	// Name is the server's name, when the server is known and has one.
	Name *string `json:"name"`
}

// NoteTargets answers whether a note narrows its delivery targets.
//
// **Mode と Hosts は、ノートの作者本人とモデレーター以上にだけ入れる。** 他の
// 利用者と未ログインには、絞っていることだけを返す (ローカル限定と同じく、
// 絞っていること自体は隠さない)。どのサーバーへ届けた・届けなかったかは、
// 作者が外したサーバーを知らせることになるので出さない。
type NoteTargets struct {
	Restricted bool         `json:"restricted"`
	Mode       string       `json:"mode,omitempty"`
	Hosts      []TargetHost `json:"hosts,omitempty"`
}

type nameEntry struct {
	name    *string
	expires time.Time
}

// instanceNames keeps the names of servers for instanceNameTTL.
type instanceNames struct {
	mu      sync.Mutex
	entries map[string]nameEntry
	now     func() time.Time
}

func newInstanceNames() *instanceNames {
	return &instanceNames{entries: map[string]nameEntry{}, now: time.Now}
}

func (c *instanceNames) get(host string) (*string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[host]
	if !ok || !c.now().Before(e.expires) {
		return nil, false
	}
	return e.name, true
}

func (c *instanceNames) put(host string, name *string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= maxCachedNames {
		for h, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, h)
			}
		}
		if len(c.entries) >= maxCachedNames {
			c.entries = map[string]nameEntry{}
		}
	}
	c.entries[host] = nameEntry{name: name, expires: now.Add(instanceNameTTL)}
}

// instanceName returns a server's name from federation/show-instance. 知らない
// サーバーと名前の無いサーバーは nil。
func instanceName(ctx context.Context, caller plugin.Caller, host string) (*string, error) {
	raw, err := caller.Call(ctx, "federation/show-instance", map[string]any{"host": host})
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var st *instanceState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st == nil {
		return nil, nil
	}
	return st.name(), nil
}

type notesRequest struct {
	// AuthToken is the session token the frontend's API client puts in the
	// body. 認証は本体が済ませているので読まないが、厳しく読むので受け付けておく。
	AuthToken string   `json:"i,omitempty"`
	NoteIDs   []string `json:"noteIds"`
}

type notesHandler struct {
	db     *sql.DB
	api    plugin.API
	logger *slog.Logger
	names  *instanceNames
}

// handle answers which of the given notes narrow their delivery targets.
func (h *notesHandler) handle(req plugin.Request) (any, error) {
	var body notesRequest
	if err := req.BindStrict(&body); err != nil {
		return nil, plugin.Errorf(http.StatusBadRequest, "invalid body: %v", err)
	}
	if len(body.NoteIDs) > MaxNoteIDs {
		return nil, plugin.Errorf(http.StatusBadRequest, "noteIds: more than %d", MaxNoteIDs)
	}
	out := map[string]NoteTargets{}
	if len(body.NoteIDs) == 0 {
		return out, nil
	}
	ctx := req.Context()
	rows, err := h.read(ctx, body.NoteIDs)
	if err != nil {
		return nil, err
	}
	userID := req.UserID()
	moderator := req.IsModerator()
	lookups := 0
	for _, r := range rows {
		author := userID != "" && r.userID == userID
		// 見えないノートについては何も答えない。答えると、IDを知っていれば、見えない
		// ノートがあることと絞っていることが分かってしまう。作者は自分のノートを
		// 必ず見られるので確かめない。
		if !author && !h.visible(ctx, userID, r.noteID) {
			continue
		}
		if userID == "" || (!moderator && !author) {
			out[r.noteID] = NoteTargets{Restricted: true}
			continue
		}
		hosts := make([]TargetHost, 0, len(r.hosts))
		for _, host := range r.hosts {
			name, ok := h.names.get(host)
			if !ok && lookups < maxNameLookups {
				lookups++
				n, err := instanceName(ctx, h.api.AsUser(userID), host)
				if err != nil {
					h.logger.Warn("delivery-targets: federation/show-instance failed", "host", host, "error", err)
				} else {
					h.names.put(host, n)
					name = n
				}
			}
			hosts = append(hosts, TargetHost{Host: host, Name: name})
		}
		out[r.noteID] = NoteTargets{Restricted: true, Mode: r.mode, Hosts: hosts}
	}
	return out, nil
}

// visible reports whether userID ("" for a signed-out caller) can see the
// note, asking notes/show as that caller (可視性の判定は本体にしか無いため)。
// 確かめられなかったときも見えないとする (答えない側に倒す)。
func (h *notesHandler) visible(ctx context.Context, userID, noteID string) bool {
	caller := h.api.Anonymous()
	if userID != "" {
		caller = h.api.AsUser(userID)
	}
	_, err := caller.Call(ctx, "notes/show", map[string]any{"noteId": noteID})
	return err == nil
}

type noteRow struct {
	noteID, userID, mode string
	hosts                []string
}

func (h *notesHandler) read(ctx context.Context, ids []string) ([]noteRow, error) {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "$" + strconv.Itoa(i+1)
		args[i] = id
	}
	rows, err := h.db.QueryContext(ctx, `SELECT note_id, user_id, mode, hosts FROM note_targets WHERE note_id IN (`+strings.Join(placeholders, ", ")+`) ORDER BY note_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み取りだけなので Close の失敗で結果は変わらない
	var out []noteRow
	for rows.Next() {
		var r noteRow
		var raw []byte
		if err := rows.Scan(&r.noteID, &r.userID, &r.mode, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &r.hosts); err != nil {
			return nil, fmt.Errorf("note %s: hosts: %w", r.noteID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
