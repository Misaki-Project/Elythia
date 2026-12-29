package xmirror

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/elythia-network/elythia/plugin"
)

// 「すべて」のタイムラインに出すアカウントの絞り込み (#169)。管理者が認証バッジの
// 種類で決め、モデレーターがアカウントごとに外したり足したりする。効くのは
// 「すべて」だけで、「購読中」・プロフィール・詳細は変えない。

// badge is the verification badge of an X account. 取得先によって呼び名が違う
// (FxTwitter の organization と X API の business など) ので、この4つに揃える。
type badge string

const (
	badgeGovernment   badge = "government"   // 灰
	badgeOrganization badge = "organization" // 金
	badgeIndividual   badge = "individual"   // 青
	badgeNone         badge = "none"
)

var allBadges = []badge{badgeGovernment, badgeOrganization, badgeIndividual, badgeNone}

// badgeOf returns the badge of a stored profile. まだ取っていなければ (nil) 「なし」。
func badgeOf(p *profile) badge {
	if p == nil || p.Verified == nil || !p.Verified.Verified {
		return badgeNone
	}
	switch strings.ToLower(p.Verified.Type) {
	case "government", "multilateral":
		return badgeGovernment
	case "organization", "business":
		return badgeOrganization
	}
	// 種類の書いていない認証と、知らない呼び名は、個人の認証として扱う。
	return badgeIndividual
}

// badgeSQL is badgeOf in SQL, for the profile row pr (無ければ「なし」)。
// 2つが同じ答えになることは TestBadgeSQLMatchesBadgeOf が確かめる。
const badgeSQL = `CASE
	WHEN pr.payload->'verification'->'verified' IS DISTINCT FROM 'true'::jsonb THEN 'none'
	WHEN lower(pr.payload->'verification'->>'type') IN ('government', 'multilateral') THEN 'government'
	WHEN lower(pr.payload->'verification'->>'type') IN ('organization', 'business') THEN 'organization'
	ELSE 'individual' END`

// allTimelineSQL is the condition that the account a (xm_account) with the
// profile pr is in the timeline of everyone, given the parameter that holds
// the badges.
func allTimelineSQL(badges string) string {
	return `(a.all_timeline = 'always' OR (a.all_timeline = 'default' AND ` + badgeSQL + ` = ANY(` + badges + `)))`
}

// normalizeBadges validates the badges of the settings and puts them in order.
// nil (前の版の画面から保存したとき) は4つ全部。空は「アカウントごとに足したもの
// だけを出す」という指定なので、そのまま通す。
func normalizeBadges(in []badge) ([]badge, error) {
	if in == nil {
		return slices.Clone(allBadges), nil
	}
	for _, b := range in {
		if !slices.Contains(allBadges, b) {
			return nil, errors.New("allTimelineBadges must be government, organization, individual or none")
		}
	}
	out := []badge{}
	for _, b := range allBadges {
		if slices.Contains(in, b) {
			out = append(out, b)
		}
	}
	return out, nil
}

// How one account appears in the timeline of everyone.
const (
	allTimelineDefault = "default" // バッジの条件どおり
	allTimelineAlways  = "always"
	allTimelineNever   = "never"
)

func validAllTimeline(v string) bool {
	return v == allTimelineDefault || v == allTimelineAlways || v == allTimelineNever
}

// SetAllTimeline changes how an account appears in the timeline of everyone, and
// returns its handle and the value before. 無ければ errNotFound。
func (s *store) SetAllTimeline(ctx context.Context, xUserID, value string) (handle, before string, err error) {
	rows, err := s.db.QueryContext(ctx, `
		UPDATE xm_account a SET all_timeline = $2
		FROM (SELECT x_user_id, all_timeline FROM xm_account WHERE x_user_id = $1 FOR UPDATE) old
		WHERE a.x_user_id = old.x_user_id
		RETURNING a.handle, old.all_timeline
	`, xUserID, value)
	if err != nil {
		return "", "", err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", "", err
		}
		return "", "", errNotFound
	}
	if err := rows.Scan(&handle, &before); err != nil {
		return "", "", err
	}
	return handle, before, rows.Err()
}

// adminSetAllTimeline is the moderators' choice for one account.
func (srv *server) adminSetAllTimeline(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		XUserID     string `json:"xUserId"`
		AllTimeline string `json:"allTimeline"`
	}
	if err := bindAccountID(req, &body, &body.XUserID); err != nil {
		return nil, err
	}
	if !validAllTimeline(body.AllTimeline) {
		return nil, badRequest("allTimeline must be default, always or never")
	}
	handle, before, err := srv.store.SetAllTimeline(req.Context(), body.XUserID, body.AllTimeline)
	if errors.Is(err, errNotFound) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "account not found", "NO_SUCH_ACCOUNT")
	}
	if err != nil {
		return nil, err
	}
	if before != body.AllTimeline {
		srv.modlog(req, "setAllTimeline", "@"+handle, "", map[string]any{"xUserId": body.XUserID, "before": before, "after": body.AllTimeline})
	}
	return map[string]any{"allTimeline": body.AllTimeline}, nil
}
