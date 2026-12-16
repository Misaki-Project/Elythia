package xmirror

import (
	"context"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

// 利用者ごとの購読と、その履歴 (モデレーションの画面の admin:user の欄)。

// userSubscription is one account a user subscribes to, as moderators see it.
type userSubscription struct {
	XUserID       string     `json:"xUserId"`
	Handle        string     `json:"handle"`
	DisplayName   string     `json:"displayName,omitempty"`
	Status        string     `json:"status"`
	SubscribedAt  time.Time  `json:"subscribedAt"`
	LastPolledAt  *time.Time `json:"lastPolledAt,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
	GapDetectedAt *time.Time `json:"gapDetectedAt,omitempty"`
	Blocked       bool       `json:"blocked,omitempty"`
}

// UserSubscriptions lists what userID subscribes to now, newest first.
func (s *store) UserSubscriptions(ctx context.Context, userID string) ([]userSubscription, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.x_user_id, a.handle, COALESCE(a.display_name, ''), a.status, s.created_at,
		       a.last_polled_at, COALESCE(a.last_error, ''), a.gap_detected_at,
		       EXISTS (SELECT 1 FROM xm_block b WHERE b.x_user_id = a.x_user_id OR (b.x_user_id IS NULL AND b.handle = a.handle))
		FROM xm_subscription s JOIN xm_account a ON a.x_user_id = s.x_user_id
		WHERE s.user_id = $1
		ORDER BY s.created_at DESC, a.x_user_id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []userSubscription{}
	for rows.Next() {
		var u userSubscription
		if err := rows.Scan(&u.XUserID, &u.Handle, &u.DisplayName, &u.Status, &u.SubscribedAt,
			&u.LastPolledAt, &u.LastError, &u.GapDetectedAt, &u.Blocked); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// subscriptionLogEntry is one line of a user's subscription history.
type subscriptionLogEntry struct {
	ID      int64     `json:"id,string"`
	XUserID string    `json:"xUserId"`
	Handle  string    `json:"handle"`
	Action  string    `json:"action"`
	Status  string    `json:"status,omitempty"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
}

// subscriptionLogPageMax is the most lines one page of the history returns.
const subscriptionLogPageMax = 100

// subscriptionLogActions are the kinds of lines in the history.
var subscriptionLogActions = map[string]bool{"subscribe": true, "unsubscribe": true, "approved": true, "rejected": true, "removed": true}

// SubscriptionLog returns userID's history, newest first. untilID が 0 より大きければ、
// それより古い行から読む。action が空でなければ、その種類の行だけを読む。
func (s *store) SubscriptionLog(ctx context.Context, userID, action string, untilID int64, limit int) ([]subscriptionLogEntry, error) {
	limit = min(max(limit, 1), subscriptionLogPageMax)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, x_user_id, handle, action, COALESCE(status, ''), actor, at FROM xm_subscription_log
		WHERE user_id = $1 AND ($2 <= 0 OR id < $2) AND ($4 = '' OR action = $4)
		ORDER BY id DESC LIMIT $3
	`, userID, untilID, limit, action)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []subscriptionLogEntry{}
	for rows.Next() {
		var e subscriptionLogEntry
		if err := rows.Scan(&e.ID, &e.XUserID, &e.Handle, &e.Action, &e.Status, &e.Actor, &e.At); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// adminUserSubscriptions returns what a user subscribes to now.
func (srv *server) adminUserSubscriptions(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		UserID string `json:"userId"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !localUserIDPattern.MatchString(body.UserID) {
		return nil, badRequest("invalid user")
	}
	subs, err := srv.store.UserSubscriptions(req.Context(), body.UserID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"subscriptions": subs}, nil
}

// adminUserSubscriptionLog returns one page of a user's subscription history.
func (srv *server) adminUserSubscriptionLog(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	body := struct {
		UserID  string `json:"userId"`
		Action  string `json:"action"`
		UntilID int64  `json:"untilId,string"`
		Limit   int    `json:"limit"`
	}{Limit: 20}
	if err := plugin.BindStrict(req, &body); err != nil || !localUserIDPattern.MatchString(body.UserID) || body.UntilID < 0 || body.Limit < 1 || body.Limit > subscriptionLogPageMax ||
		(body.Action != "" && !subscriptionLogActions[body.Action]) {
		return nil, badRequest("invalid request")
	}
	entries, err := srv.store.SubscriptionLog(req.Context(), body.UserID, body.Action, body.UntilID, body.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"entries": entries}, nil
}
