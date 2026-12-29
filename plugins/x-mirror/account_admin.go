package xmirror

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

// localUserIDPattern is the shape of a local user ID (aidx などの英数字)。
var localUserIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)

// subscriberPageSize is how many subscribers the account page reads at once.
const subscriberPageSize = 50

// maxSubscriberOffset bounds the offset of the subscriber list.
const maxSubscriberOffset = 100000

// SubscriberCount counts who subscribes to an approved account. 承認待ち・却下の
// アカウントは、まだ誰のタイムラインにも入らないので 0 にする。
func (s *store) SubscriberCount(ctx context.Context, xUserID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM xm_subscription s JOIN xm_account a ON a.x_user_id = s.x_user_id
		WHERE s.x_user_id = $1 AND a.status = 'approved'
	`, xUserID).Scan(&n)
	return n, err
}

type accountDetail struct {
	accountRow
	ReviewedAt *time.Time `json:"reviewedAt,omitempty"`
	ReviewedBy string     `json:"reviewedBy,omitempty"`
	// AllTimeline is default / always / never (#169)。
	AllTimeline string `json:"allTimeline"`
}

// Account returns one account of the review list, or nil when nobody asked for it.
func (s *store) Account(ctx context.Context, xUserID string) (*accountDetail, error) {
	var a accountDetail
	var reviewedBy sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT a.x_user_id, a.handle, a.status, COALESCE(a.display_name, ''), a.requested_by,
		       (SELECT count(*) FROM xm_subscription s WHERE s.x_user_id = a.x_user_id),
		       a.created_at, a.last_polled_at, a.gap_detected_at, COALESCE(a.last_error, ''),
		       a.reviewed_at, a.reviewed_by, a.all_timeline
		FROM xm_account a WHERE a.x_user_id = $1
	`, xUserID).Scan(&a.XUserID, &a.Handle, &a.Status, &a.DisplayName, &a.RequestedBy, &a.Subscribers,
		&a.CreatedAt, &a.LastPolledAt, &a.GapDetected, &a.LastError, &a.ReviewedAt, &reviewedBy, &a.AllTimeline)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.ReviewedBy = reviewedBy.String
	return &a, nil
}

type postCounts struct {
	Total   int `json:"total"`
	Hidden  int `json:"hidden"`
	Deleted int `json:"deleted"`
}

// PostCounts counts the stored posts of an account by state.
func (s *store) PostCounts(ctx context.Context, xUserID string) (postCounts, error) {
	var c postCounts
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*), count(*) FILTER (WHERE state = 'hidden'), count(*) FILTER (WHERE state = 'deleted')
		FROM xm_post WHERE owner_id = $1
	`, xUserID).Scan(&c.Total, &c.Hidden, &c.Deleted)
	return c, err
}

type subscriber struct {
	UserID       string    `json:"userId"`
	SubscribedAt time.Time `json:"subscribedAt"`
}

// Subscribers lists who subscribes to an account, newest first.
func (s *store) Subscribers(ctx context.Context, xUserID string, offset, limit int) ([]subscriber, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, created_at FROM xm_subscription WHERE x_user_id = $1
		ORDER BY created_at DESC, user_id DESC OFFSET $2 LIMIT $3
	`, xUserID, offset, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []subscriber{}
	for rows.Next() {
		var sub subscriber
		if err := rows.Scan(&sub.UserID, &sub.SubscribedAt); err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// RemoveSubscriber deletes one subscription and reports whether it existed.
// actor はモデレーターで、購読の履歴に「外された」として残す。
func (s *store) RemoveSubscriber(ctx context.Context, xUserID, userID, actor string, now time.Time) (bool, error) {
	return s.removeSubscription(ctx, userID, xUserID, "removed", actor, now)
}

// --- 管理用のルート ---

func bindAccountID(req plugin.Request, into any, xUserID *string) error {
	if err := plugin.BindStrict(req, into); err != nil || !userIDPattern.MatchString(*xUserID) {
		return badRequest("invalid account")
	}
	return nil
}

// adminAccount is the moderation page of one X account. 審査の一覧に無い
// (誰も購読していない・プロフィールを見られただけの) アカウントでも、保存済みの
// ポストと停止の状態は出す。
func (srv *server) adminAccount(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		XUserID string `json:"xUserId"`
	}
	if err := bindAccountID(req, &body, &body.XUserID); err != nil {
		return nil, err
	}
	ctx := req.Context()
	account, err := srv.store.Account(ctx, body.XUserID)
	if err != nil {
		return nil, err
	}
	stored, err := srv.store.Profile(ctx, body.XUserID)
	if err != nil {
		return nil, err
	}
	handle := ""
	out := map[string]any{"xUserId": body.XUserID}
	if account != nil {
		handle = account.Handle
		out["account"] = account
	}
	badge := badgeNone
	if stored != nil {
		badge = badgeOf(stored.Profile)
		if handle == "" {
			handle = stored.Handle
		}
		if stored.Profile != nil {
			out["profile"] = profileDTO(*stored.Profile)
		}
		out["protected"] = stored.Protected
	}
	if account != nil {
		// 「すべて」に出るかを、条件と一緒に見せる (#169)。
		cfg, err := srv.store.Settings(ctx)
		if err != nil {
			return nil, err
		}
		out["badge"] = badge
		out["badgeInAllTimeline"] = slices.Contains(cfg.AllTimelineBadges, badge)
	}
	posts, err := srv.store.PostCounts(ctx, body.XUserID)
	if err != nil {
		return nil, err
	}
	if account == nil && stored == nil && posts.Total == 0 {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "account not found", "NO_SUCH_ACCOUNT")
	}
	blocked, err := srv.store.BlockedFor(ctx, body.XUserID, handle)
	if err != nil {
		return nil, err
	}
	if blocked != nil {
		out["blocked"] = blocked
	}
	out["handle"] = handle
	out["posts"] = posts
	return out, nil
}

func (srv *server) adminAccountSubscribers(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		XUserID string `json:"xUserId"`
		Offset  int    `json:"offset"`
	}
	if err := bindAccountID(req, &body, &body.XUserID); err != nil {
		return nil, err
	}
	if body.Offset < 0 || body.Offset > maxSubscriberOffset {
		return nil, badRequest("invalid offset")
	}
	subs, err := srv.store.Subscribers(req.Context(), body.XUserID, body.Offset, subscriberPageSize)
	if err != nil {
		return nil, err
	}
	return map[string]any{"subscribers": subs}, nil
}

// adminRemoveSubscriber takes one user's subscription away (荒らしの購読で巡回を
// 増やされたときなど)。本人の購読の上限の枠も空く。
func (srv *server) adminRemoveSubscriber(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		XUserID string `json:"xUserId"`
		UserID  string `json:"userId"`
	}
	if err := bindAccountID(req, &body, &body.XUserID); err != nil {
		return nil, err
	}
	if !localUserIDPattern.MatchString(body.UserID) {
		return nil, badRequest("invalid user")
	}
	ctx := req.Context()
	removed, err := srv.store.RemoveSubscriber(ctx, body.XUserID, body.UserID, req.UserID(), time.Now())
	if err != nil {
		return nil, err
	}
	if !removed {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "subscription not found", "NO_SUCH_SUBSCRIPTION")
	}
	srv.modlog(req, "removeSubscriber", srv.accountTarget(ctx, body.XUserID), "", map[string]any{"xUserId": body.XUserID, "userId": body.UserID})
	return map[string]any{"removed": true}, nil
}

// accountTarget names an account in the moderation log: @ハンドル (分からなければID)。
func (srv *server) accountTarget(ctx context.Context, xUserID string) string {
	if a, err := srv.store.Account(ctx, xUserID); err == nil && a != nil {
		return "@" + a.Handle
	}
	return xUserID
}
