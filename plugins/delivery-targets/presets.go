package deliverytargets

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elythia-network/elythia/plugin"
)

const (
	// PresetLimitPolicy is the native role policy that caps a user's presets (#68).
	PresetLimitPolicy = "deliveryTargetsPresetLimit"
	// MaxPresetNameLength caps a preset name, in characters.
	MaxPresetNameLength = 64
	// maxPresetLimit is the largest value the policy accepts. ポリシーの検査を
	// すり抜けた値が来ても、これより多くは読まない。
	maxPresetLimit = 100
)

// presetsMigrationSQL creates the table of presets. 並び (古い順) は id で決める。
// 作成時刻は同じ値になりうるので、順序には使わない。
const presetsMigrationSQL = `CREATE TABLE presets (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id    varchar(32) NOT NULL,
	name       text NOT NULL,
	mode       text NOT NULL CHECK (mode IN ('include', 'exclude')),
	hosts      jsonb NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	UNIQUE (user_id, name)
);
CREATE INDEX presets_user_id_id ON presets (user_id, id)`

// Preset is one saved choice of delivery targets.
type Preset struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Mode      string    `json:"mode"`
	Hosts     []string  `json:"hosts"`
	CreatedAt time.Time `json:"createdAt"`
	// Selectable is false for presets beyond the current limit. 上限が後から
	// 下がっても作成済みのプリセットは消さず、古い順に上限の件数までを選べる
	// ものとする。それより新しいものは一覧に出すが、選べない (消すことはできる)。
	Selectable bool `json:"selectable"`
}

// PresetList is the response of POST /presets/list.
type PresetList struct {
	Presets []Preset `json:"presets"`
	// Limit is the caller's preset limit (the deliveryTargetsPresetLimit policy).
	Limit int `json:"limit"`
}

type presetStore struct {
	db *sql.DB
}

// presetLimit reads the caller's deliveryTargetsPresetLimit policy.
//
// ポリシーを読めないときは、保存も選択も許さない (上限を超えて保存させない)。
func presetLimit(req plugin.Request) (int, error) {
	policyReq, ok := req.(plugin.CheckedRolePolicyRequest)
	if !ok {
		return 0, plugin.Errorf(http.StatusServiceUnavailable, "role policy check unavailable")
	}
	policies, err := policyReq.CheckedRolePolicies(PresetLimitPolicy)
	if err != nil {
		return 0, plugin.Errorf(http.StatusServiceUnavailable, "role policy check unavailable")
	}
	n, ok := policyInt(policies[PresetLimitPolicy])
	if !ok || n < 0 {
		return 0, plugin.Errorf(http.StatusServiceUnavailable, "role policy check unavailable")
	}
	return min(n, maxPresetLimit), nil
}

func policyInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		if n > math.MaxInt32 || n < math.MinInt32 {
			return 0, false
		}
		return int(n), true
	case float64:
		if math.Trunc(n) != n || n > math.MaxInt32 || n < math.MinInt32 {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

func signedIn(req plugin.Request) (string, error) {
	userID := req.UserID()
	if userID == "" {
		return "", plugin.Errorf(http.StatusUnauthorized, "sign in to use presets")
	}
	return userID, nil
}

// list returns userID's presets, oldest first, marking those beyond limit.
func (s *presetStore) list(ctx context.Context, userID string, limit int) ([]Preset, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, mode, hosts, created_at FROM presets WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み取りだけなので Close の失敗で結果は変わらない
	out := []Preset{}
	for rows.Next() {
		var p Preset
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &p.Name, &p.Mode, &raw, &p.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &p.Hosts); err != nil {
			return nil, fmt.Errorf("preset %d: hosts: %w", id, err)
		}
		p.ID = strconv.FormatInt(id, 10)
		p.Selectable = len(out) < limit
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *presetStore) listHandler(req plugin.Request) (any, error) {
	userID, err := signedIn(req)
	if err != nil {
		return nil, err
	}
	limit, err := presetLimit(req)
	if err != nil {
		return nil, err
	}
	presets, err := s.list(req.Context(), userID, limit)
	if err != nil {
		return nil, err
	}
	return PresetList{Presets: presets, Limit: limit}, nil
}

type createPresetRequest struct {
	// AuthToken is the session token the frontend's API client puts in the
	// body. 認証は本体が済ませているので読まないが、厳しく読むので受け付けておく。
	AuthToken string   `json:"i,omitempty"`
	Name      string   `json:"name"`
	Mode      string   `json:"mode"`
	Hosts     []string `json:"hosts"`
}

// ErrPresetLimit is the code of the error returned when the caller already has
// as many presets as the policy allows.
const ErrPresetLimit = "PRESET_LIMIT_REACHED"

// createHandler saves a preset. 同じ名前のプリセットがあれば中身を置き換える
// (件数は増えないので、上限には数えない)。
func (s *presetStore) createHandler(req plugin.Request) (any, error) {
	userID, err := signedIn(req)
	if err != nil {
		return nil, err
	}
	var body createPresetRequest
	if err := req.BindStrict(&body); err != nil {
		return nil, plugin.Errorf(http.StatusBadRequest, "invalid body: %v", err)
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > MaxPresetNameLength {
		return nil, plugin.Errorf(http.StatusBadRequest, "name must be 1 to %d characters", MaxPresetNameLength)
	}
	raw, err := json.Marshal(Option{Mode: body.Mode, Hosts: body.Hosts})
	if err != nil {
		return nil, err
	}
	opt, err := ParseOption(raw)
	if err != nil {
		return nil, plugin.Errorf(http.StatusBadRequest, "invalid targets: %v", err)
	}
	if len(opt.Hosts) == 0 {
		return nil, plugin.Errorf(http.StatusBadRequest, "a preset needs at least one server")
	}
	limit, err := presetLimit(req)
	if err != nil {
		return nil, err
	}
	hosts, err := json.Marshal(opt.Hosts)
	if err != nil {
		return nil, err
	}

	ctx := req.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // Commit の後の Rollback は何もしない
	// 同じ利用者の保存を並べる。並行に保存されると、数えてから入れるまでの間に
	// 上限を超えうる。
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('delivery-targets-presets'), hashtext($1))`, userID); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE presets SET mode = $3, hosts = $4 WHERE user_id = $1 AND name = $2`, userID, name, opt.Mode, string(hosts))
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM presets WHERE user_id = $1`, userID).Scan(&count); err != nil {
			return nil, err
		}
		if count >= limit {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, fmt.Sprintf("you can save up to %d presets", limit), ErrPresetLimit)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO presets (user_id, name, mode, hosts) VALUES ($1, $2, $3, $4)`, userID, name, opt.Mode, string(hosts)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	presets, err := s.list(ctx, userID, limit)
	if err != nil {
		return nil, err
	}
	return PresetList{Presets: presets, Limit: limit}, nil
}

type deletePresetRequest struct {
	// AuthToken is the session token the frontend's API client puts in the
	// body. 認証は本体が済ませているので読まないが、厳しく読むので受け付けておく。
	AuthToken string `json:"i,omitempty"`
	PresetID  string `json:"presetId"`
}

// deleteHandler deletes one of the caller's presets. 上限を超えて選べなく
// なったものも消せる。他の利用者のプリセットは、無いものとして404を返す。
func (s *presetStore) deleteHandler(req plugin.Request) (any, error) {
	userID, err := signedIn(req)
	if err != nil {
		return nil, err
	}
	var body deletePresetRequest
	if err := req.BindStrict(&body); err != nil {
		return nil, plugin.Errorf(http.StatusBadRequest, "invalid body: %v", err)
	}
	id, err := strconv.ParseInt(body.PresetID, 10, 64)
	if err != nil {
		return nil, plugin.ErrNotFound("no such preset")
	}
	res, err := s.db.ExecContext(req.Context(), `DELETE FROM presets WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, plugin.ErrNotFound("no such preset")
	}
	return map[string]bool{"ok": true}, nil
}
