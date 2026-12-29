package deliverytargets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/elythia-network/elythia/plugin"
)

// 返信と引用は、返信先と引用元の絞りを引き継ぐ (#161)。引き継がないと、絞った
// ノートへの返信がすべてのサーバーへ配送され、会話の流れが絞りの外へ漏れる。
//
// 引き継いだ条件は、作者本人の指定 (note_targets) とは別に、ノートを作るときに
// 写し取って持つ。親が後で消えても効き、返信の返信でも外れない。

// inheritedMigrationSQL creates the table of the copied conditions.
//
// known は、写し取った条件の中身を、このノートの作者が元から知っているか。
// 返信先と引用元がどれも作者自身のノートで、そのノートも他人の絞りを引き継いで
// いないときだけ true。false なら、中身を作者に返さない。
const inheritedMigrationSQL = `CREATE TABLE note_inherited (
	note_id    varchar(32) PRIMARY KEY,
	user_id    varchar(32) NOT NULL,
	mode       text NOT NULL CHECK (mode IN ('include', 'exclude')),
	hosts      jsonb NOT NULL,
	known      boolean NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now()
)`

// maxInheritedHosts caps the hosts copied to one note. 配送しないサーバーの一覧は、
// 返信が続くたびに足されて長くなりうる。超えたら、途中で切る (外したはずの
// サーバーへ届く) のではなく、どのリモートのサーバーにも配送しない。
const maxInheritedHosts = 2000

// nowhere delivers to no remote server.
func nowhere() plugin.DeliveryTargets {
	return plugin.DeliveryTargets{Mode: plugin.DeliveryTargetsInclude, Hosts: []string{}}
}

// combine returns the condition that holds only where both a and b hold.
func combine(a, b plugin.DeliveryTargets) plugin.DeliveryTargets {
	switch {
	case a.Mode == plugin.DeliveryTargetsInclude:
		return keepAllowed(a, b)
	case b.Mode == plugin.DeliveryTargetsInclude:
		return keepAllowed(b, a)
	}
	// どちらも「配送しない」なら、両方の一覧を合わせる。
	out := plugin.DeliveryTargets{Mode: plugin.DeliveryTargetsExclude, Hosts: make([]string, 0, len(a.Hosts)+len(b.Hosts))}
	seen := make(map[string]bool, len(a.Hosts)+len(b.Hosts))
	for _, h := range append(append([]string{}, a.Hosts...), b.Hosts...) {
		if !seen[h] {
			seen[h] = true
			out.Hosts = append(out.Hosts, h)
		}
	}
	return out
}

// keepAllowed keeps the hosts of the include list that other also allows.
func keepAllowed(include, other plugin.DeliveryTargets) plugin.DeliveryTargets {
	listed := make(map[string]bool, len(other.Hosts))
	for _, h := range other.Hosts {
		listed[h] = true
	}
	out := nowhere()
	for _, h := range include.Hosts {
		if listed[h] == (other.Mode == plugin.DeliveryTargetsInclude) {
			out.Hosts = append(out.Hosts, h)
		}
	}
	return out
}

// noteConditions is everything stored about one note.
type noteConditions struct {
	noteID, userID string
	// own is what the author chose, or nil.
	own *plugin.DeliveryTargets
	// inherited is what was copied from the replied and quoted notes, or nil.
	inherited *plugin.DeliveryTargets
	// known tells that the author knows the inherited condition.
	known bool
}

// effective is the condition the note is delivered with.
func (c noteConditions) effective() plugin.DeliveryTargets {
	switch {
	case c.own == nil:
		return *c.inherited
	case c.inherited == nil:
		return *c.own
	}
	return combine(*c.own, *c.inherited)
}

// readConditions reads what is stored about ids, in the order of the IDs' first
// appearance. 何も持っていないノートは入れない。
func readConditions(ctx context.Context, db *sql.DB, ids []string) ([]noteConditions, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "$" + strconv.Itoa(i+1)
		args[i] = id
	}
	in := strings.Join(placeholders, ", ")
	// 1つの文で読む。別々に読むと、片方だけを読めた状態で配りうる。
	rows, err := db.QueryContext(ctx, `
		SELECT note_id, user_id, mode, hosts, false AS inherited, true AS known FROM note_targets WHERE note_id IN (`+in+`)
		UNION ALL
		SELECT note_id, user_id, mode, hosts, true, known FROM note_inherited WHERE note_id IN (`+in+`)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み取りだけなので Close の失敗で結果は変わらない
	found := map[string]*noteConditions{}
	for rows.Next() {
		var id, userID, mode string
		var raw []byte
		var inherited, known bool
		if err := rows.Scan(&id, &userID, &mode, &raw, &inherited, &known); err != nil {
			return nil, err
		}
		t := plugin.DeliveryTargets{Mode: plugin.DeliveryTargetsMode(mode)}
		if err := json.Unmarshal(raw, &t.Hosts); err != nil {
			return nil, fmt.Errorf("note %s: hosts: %w", id, err)
		}
		c := found[id]
		if c == nil {
			c = &noteConditions{noteID: id, userID: userID}
			found[id] = c
		}
		if inherited {
			c.inherited, c.known = &t, known
		} else {
			c.own = &t
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]noteConditions, 0, len(found))
	for _, id := range ids {
		if c := found[id]; c != nil {
			out = append(out, *c)
			delete(found, id)
		}
	}
	return out, nil
}

// inherit copies the conditions of the replied and quoted notes to the new
// note. どちらも絞っていなければ何も書かない。
func (s *store) inherit(ctx context.Context, req plugin.NoteDeliveryInheritRequest) error {
	if req.NoteID == "" {
		return errors.New("inherit: no note ID")
	}
	var parents []string
	for _, id := range []string{req.ReplyID, req.QuoteID} {
		if id != "" {
			parents = append(parents, id)
		}
	}
	conditions, err := readConditions(ctx, s.db, parents)
	if err != nil || len(conditions) == 0 {
		return err
	}
	merged, known := conditions[0].effective(), true
	for i, c := range conditions {
		if i > 0 {
			merged = combine(merged, c.effective())
		}
		if c.userID != req.UserID || (c.inherited != nil && !c.known) {
			known = false
		}
	}
	if len(merged.Hosts) > maxInheritedHosts {
		merged = nowhere()
	}
	hosts, err := json.Marshal(merged.Hosts)
	if err != nil {
		return err
	}
	// 同じIDは二度来ない。来たら後のもので置き換える (prepare と同じ)。
	_, err = s.db.ExecContext(ctx, `INSERT INTO note_inherited (note_id, user_id, mode, hosts, known) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (note_id) DO UPDATE SET user_id = EXCLUDED.user_id, mode = EXCLUDED.mode, hosts = EXCLUDED.hosts, known = EXCLUDED.known`,
		req.NoteID, req.UserID, string(merged.Mode), string(hosts), known)
	return err
}
