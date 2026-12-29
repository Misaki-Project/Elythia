package xmirror

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"sort"
	"strconv"
	"time"
)

var (
	errSubscriptionLimit = errors.New("subscription limit reached")
	errAccountLimit      = errors.New("account limit reached")
	errAccountRejected   = errors.New("account was rejected")
	errNotFound          = errors.New("not found")
)

type store struct{ db *sql.DB }

func newStore(db *sql.DB) *store { return &store{db: db} }

// --- 購読 ---

type subscription struct {
	XUserID     string `json:"xUserId"`
	Handle      string `json:"handle"`
	Status      string `json:"status"`
	DisplayName string `json:"displayName,omitempty"`
	// AvatarURL is the same-origin path of the stored profile's icon (無ければ空)。
	AvatarURL  string     `json:"avatarUrl,omitempty"`
	LastPolled *time.Time `json:"lastPolledAt,omitempty"`
	// FetchFailing is true while the last poll of an approved account failed.
	// 原因の分類は管理画面にだけ出し、利用者には取れていないことだけを伝える。
	FetchFailing bool `json:"fetchFailing,omitempty"`
}

// Subscribe adds the account xUserID (今のハンドルは handle) to userID's
// subscriptions. 承認制では新しいアカウントは pending で入り、管理者が承認するまで
// 取得しない。limit は利用者ごとの上限で、ロールのポリシー(xMirrorSubscriptionLimit)
// から渡す。
func (s *store) Subscribe(ctx context.Context, userID, xUserID, handle string, cfg settings, limit int, now time.Time) (subscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription{}, err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	// 同じ利用者の購読を直列にして、上限の数え漏れを防ぐ。
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('xm-sub:' || $1))`, userID); err != nil {
		return subscription{}, err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM xm_subscription WHERE user_id = $1 AND x_user_id = $2)`, userID, xUserID).Scan(&exists); err != nil {
		return subscription{}, err
	}
	if !exists {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM xm_subscription WHERE user_id = $1`, userID).Scan(&count); err != nil {
			return subscription{}, err
		}
		if count >= limit {
			return subscription{}, errSubscriptionLimit
		}
	}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM xm_account WHERE x_user_id = $1 FOR UPDATE`, xUserID).Scan(&status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('xm-accounts'))`); err != nil {
			return subscription{}, err
		}
		var accounts int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM xm_account WHERE status <> 'rejected'`).Scan(&accounts); err != nil {
			return subscription{}, err
		}
		if accounts >= cfg.MaxAccounts {
			return subscription{}, errAccountLimit
		}
		status = "pending"
		var reviewedAt *time.Time
		reviewedBy := sql.NullString{}
		if cfg.Mode == "open" {
			status = "approved"
			at := now.UTC()
			reviewedAt = &at
			reviewedBy = sql.NullString{String: "auto", Valid: true}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO xm_account (x_user_id, handle, status, requested_by, created_at, reviewed_at, reviewed_by, catchup_at, identity_checked_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $5, $5)
		`, xUserID, handle, status, userID, now.UTC(), reviewedAt, reviewedBy); err != nil {
			return subscription{}, err
		}
	case err != nil:
		return subscription{}, err
	case status == "rejected":
		return subscription{}, errAccountRejected
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO xm_subscription (user_id, x_user_id, created_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, userID, xUserID, now.UTC()); err != nil {
		return subscription{}, err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO xm_subscription_log (user_id, x_user_id, handle, action, status, actor, at)
			VALUES ($1, $2, $3, 'subscribe', $4, $1, $5)
		`, userID, xUserID, handle, status, now.UTC()); err != nil {
			return subscription{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return subscription{}, err
	}
	return subscription{XUserID: xUserID, Handle: handle, Status: status}, nil
}

func (s *store) Unsubscribe(ctx context.Context, userID, xUserID string, now time.Time) error {
	_, err := s.removeSubscription(ctx, userID, xUserID, "unsubscribe", userID, now)
	return err
}

// removeSubscription deletes one subscription and records it in the history in
// the same statement. 消した行が無ければ、履歴にも書かない。
func (s *store) removeSubscription(ctx context.Context, userID, xUserID, action, actor string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		WITH d AS (
			DELETE FROM xm_subscription WHERE user_id = $1 AND x_user_id = $2 RETURNING user_id, x_user_id
		)
		INSERT INTO xm_subscription_log (user_id, x_user_id, handle, action, actor, at)
		SELECT d.user_id, d.x_user_id, a.handle, $3, $4, $5 FROM d JOIN xm_account a ON a.x_user_id = d.x_user_id
	`, userID, xUserID, action, actor, now.UTC())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *store) Subscriptions(ctx context.Context, userID string) ([]subscription, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.x_user_id, a.handle, a.status, COALESCE(a.display_name, ''), a.last_polled_at,
		       a.status = 'approved' AND COALESCE(a.last_error, '') <> '',
		       COALESCE(p.payload->>'avatarUrl', '') <> '' AND NOT EXISTS (
		           SELECT 1 FROM xm_block b
		           WHERE b.x_user_id = a.x_user_id OR (b.x_user_id IS NULL AND b.handle = a.handle))
		FROM xm_subscription s JOIN xm_account a ON a.x_user_id = s.x_user_id
		LEFT JOIN xm_profile p ON p.x_user_id = a.x_user_id
		WHERE s.user_id = $1 ORDER BY s.created_at
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []subscription{}
	for rows.Next() {
		var sub subscription
		var hasAvatar bool
		if err := rows.Scan(&sub.XUserID, &sub.Handle, &sub.Status, &sub.DisplayName, &sub.LastPolled, &sub.FetchFailing, &hasAvatar); err != nil {
			return nil, err
		}
		// アイコンは、プロフィールの画面と同じく同一オリジンのプロキシから出す (#96)。
		// 取得を止めたアカウントは、プロフィールの画面と同じく出さない。
		if hasAvatar {
			sub.AvatarURL = profileMediaPath(sub.XUserID, "avatar")
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// PollFailing reports whether the last poll of an approved account failed, and
// when it last succeeded. 購読されていない・承認されていないアカウントでは false。
func (s *store) PollFailing(ctx context.Context, xUserID string) (bool, *time.Time, error) {
	var failing bool
	var lastPolled *time.Time
	err := s.db.QueryRowContext(ctx, `
		SELECT status = 'approved' AND COALESCE(last_error, '') <> '', last_polled_at FROM xm_account WHERE x_user_id = $1
	`, xUserID).Scan(&failing, &lastPolled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !failing {
		return false, nil, nil
	}
	return true, lastPolled, nil
}

// --- アカウントの審査 ---

type accountRow struct {
	XUserID      string     `json:"xUserId"`
	Handle       string     `json:"handle"`
	Status       string     `json:"status"`
	DisplayName  string     `json:"displayName,omitempty"`
	RequestedBy  string     `json:"requestedBy"`
	Subscribers  int        `json:"subscribers"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastPolledAt *time.Time `json:"lastPolledAt,omitempty"`
	GapDetected  *time.Time `json:"gapDetectedAt,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
	// 購読中のアカウントの一覧 (ApprovedAccounts) だけが埋める。
	ReviewedAt   *time.Time `json:"reviewedAt,omitempty"`
	Posts        int        `json:"posts,omitempty"`
	LatestPostAt *time.Time `json:"latestPostAt,omitempty"`
}

// accountSorts are the orders of the approved accounts. 値は ORDER BY の式で、
// 利用者の入力をそのまま SQL に入れないよう、ここに無いものは受けない。
var accountSorts = map[string]string{
	"requested":   "a.created_at",
	"subscribers": "subscribers",
	"lastPolled":  "a.last_polled_at",
	"error":       "(a.last_error IS NOT NULL AND a.last_error <> '') OR a.gap_detected_at IS NOT NULL",
	"handle":      "a.handle",
	"reviewed":    "a.reviewed_at",
	"posts":       "posts",
	"latestPost":  "latest_post_at",
}

// pendingSorts are the orders of the accounts waiting for review.
var pendingSorts = map[string]bool{"requested": true, "subscribers": true, "handle": true}

// accountsPageMax is the most rows one page of the accounts returns.
const accountsPageMax = 100

// ApprovedAccounts returns one page of the approved accounts and how many there
// are. 並びが同じ行は x_user_id で決め、ページの境目で行が入れ替わらないようにする。
// 値の無いもの (未取得、ポストが無い) は、昇順なら先に、降順なら後に出す。
func (s *store) ApprovedAccounts(ctx context.Context, sort string, desc bool, offset, limit int) ([]accountRow, int, error) {
	return s.accountsPage(ctx, "approved", sort, desc, offset, limit)
}

// PendingAccounts returns one page of the accounts waiting for review.
func (s *store) PendingAccounts(ctx context.Context, sort string, desc bool, offset, limit int) ([]accountRow, int, error) {
	if !pendingSorts[sort] {
		return nil, 0, fmt.Errorf("unknown sort %q", sort)
	}
	return s.accountsPage(ctx, "pending", sort, desc, offset, limit)
}

func (s *store) accountsPage(ctx context.Context, status, sort string, desc bool, offset, limit int) ([]accountRow, int, error) {
	expr, ok := accountSorts[sort]
	if !ok {
		return nil, 0, fmt.Errorf("unknown sort %q", sort)
	}
	dir, tie := "ASC NULLS FIRST", "ASC"
	if desc {
		dir, tie = "DESC NULLS LAST", "DESC"
	}
	limit = min(max(limit, 1), accountsPageMax)
	offset = max(offset, 0)
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.x_user_id, a.handle, a.status, COALESCE(a.display_name, ''), a.requested_by, sub.subscribers,
		       a.created_at, a.last_polled_at, a.gap_detected_at, COALESCE(a.last_error, ''), a.reviewed_at,
		       p.posts, p.latest_post_at, count(*) OVER ()
		FROM xm_account a
		CROSS JOIN LATERAL (SELECT count(*) AS subscribers FROM xm_subscription s WHERE s.x_user_id = a.x_user_id) sub
		CROSS JOIN LATERAL (SELECT count(*) AS posts, max(posted_at) AS latest_post_at FROM xm_post WHERE owner_id = a.x_user_id) p
		WHERE a.status = $3
		ORDER BY `+expr+` `+dir+`, a.x_user_id `+tie+`
		LIMIT $1 OFFSET $2
	`, limit, offset, status)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []accountRow{}
	total := 0
	for rows.Next() {
		var a accountRow
		if err := rows.Scan(&a.XUserID, &a.Handle, &a.Status, &a.DisplayName, &a.RequestedBy, &a.Subscribers,
			&a.CreatedAt, &a.LastPolledAt, &a.GapDetected, &a.LastError, &a.ReviewedAt, &a.Posts, &a.LatestPostAt, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) == 0 && offset > 0 {
		// 最後のページより先を頼まれると、窓関数の行が無いので数え直す。
		err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM xm_account WHERE status = $1`, status).Scan(&total)
	}
	return out, total, err
}

func (s *store) Accounts(ctx context.Context, status string) ([]accountRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.x_user_id, a.handle, a.status, COALESCE(a.display_name, ''), a.requested_by,
		       (SELECT count(*) FROM xm_subscription s WHERE s.x_user_id = a.x_user_id),
		       a.created_at, a.last_polled_at, a.gap_detected_at, COALESCE(a.last_error, '')
		FROM xm_account a
		WHERE $1 = '' OR a.status = $1
		ORDER BY a.created_at DESC LIMIT 500
	`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []accountRow{}
	for rows.Next() {
		var a accountRow
		if err := rows.Scan(&a.XUserID, &a.Handle, &a.Status, &a.DisplayName, &a.RequestedBy, &a.Subscribers,
			&a.CreatedAt, &a.LastPolledAt, &a.GapDetected, &a.LastError); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Review approves or rejects an account and returns its current handle.
func (s *store) Review(ctx context.Context, actor, xUserID string, approve bool, now time.Time) (string, error) {
	status := "rejected"
	if approve {
		status = "approved"
	}
	var handle string
	// 審査は、そのときの購読者全員の履歴に残す。
	err := s.db.QueryRowContext(ctx, `
		WITH u AS (
			UPDATE xm_account SET status = $2::text, reviewed_at = $3::timestamptz, reviewed_by = $4,
				catchup_at = CASE WHEN $2::text = 'approved' THEN $3::timestamptz ELSE NULL END
			WHERE x_user_id = $1
			RETURNING handle
		), l AS (
			INSERT INTO xm_subscription_log (user_id, x_user_id, handle, action, actor, at)
			SELECT s.user_id, $1, u.handle, $2::text, $4, $3::timestamptz FROM xm_subscription s, u WHERE s.x_user_id = $1
		)
		SELECT handle FROM u
	`, xUserID, status, now.UTC(), actor).Scan(&handle)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	return handle, err
}

// --- 活動 ---

// catchupMinGap keeps repeated logins from refetching the same account.
const catchupMinGap = 10 * time.Minute

// TouchActivity records userID as active. 活動していなかった利用者が戻って
// きたら、その人の購読先をすぐ取りに行くよう印を付ける。
func (s *store) TouchActivity(ctx context.Context, userID string, cfg settings, now time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	var previous sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT last_active_at FROM xm_activity WHERE user_id = $1 FOR UPDATE`, userID).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO xm_activity (user_id, last_active_at) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET last_active_at = GREATEST(xm_activity.last_active_at, EXCLUDED.last_active_at)
	`, userID, now.UTC()); err != nil {
		return false, err
	}
	online := time.Duration(cfg.OnlineWindowMinutes) * time.Minute
	returning := !previous.Valid || now.Sub(previous.Time) > online
	if returning {
		if _, err := tx.ExecContext(ctx, `
			UPDATE xm_account a SET catchup_at = $2
			FROM xm_subscription s
			WHERE s.x_user_id = a.x_user_id AND s.user_id = $1 AND a.status = 'approved'
			  AND (a.last_polled_at IS NULL OR a.last_polled_at <= $3)
		`, userID, now.UTC(), now.Add(-catchupMinGap).UTC()); err != nil {
			return false, err
		}
	}
	return returning, tx.Commit()
}

// --- 取得の予定 ---

type dueAccount struct {
	XUserID        string
	Handle         string // 最後に確かめたハンドル(フィードはハンドルでしか引けない)
	LastSeenPostID string
	Reason         string
	// IdentityChecked is when the handle was last checked by ID.
	IdentityChecked *time.Time
}

// jitter spreads accounts with the same interval over a few minutes.
func jitter(xUserID string, interval time.Duration) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(xUserID))
	spread := interval / 10
	if spread <= 0 {
		return 0
	}
	return time.Duration(h.Sum32()) % spread
}

// DueAccounts lists approved accounts whose next update has come.
func (s *store) DueAccounts(ctx context.Context, cfg settings, now time.Time, limit int) ([]dueAccount, error) {
	online := now.Add(-time.Duration(cfg.OnlineWindowMinutes) * time.Minute).UTC()
	active := now.Add(-time.Duration(cfg.ActiveWindowHours) * time.Hour).UTC()
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.x_user_id, a.handle, COALESCE(a.last_seen_post_id, ''), a.last_polled_at, a.catchup_at, a.identity_checked_at,
		       count(*) FILTER (WHERE act.last_active_at > $1),
		       count(*) FILTER (WHERE act.last_active_at > $2)
		FROM xm_account a
		JOIN xm_subscription s ON s.x_user_id = a.x_user_id
		LEFT JOIN xm_activity act ON act.user_id = s.user_id
		WHERE a.status = 'approved'
		  AND NOT EXISTS (SELECT 1 FROM xm_block b WHERE b.x_user_id = a.x_user_id OR (b.x_user_id IS NULL AND b.handle = a.handle))
		GROUP BY a.x_user_id
		ORDER BY a.handle, a.x_user_id
	`, online, active)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	type candidate struct {
		dueAccount
		since time.Time
	}
	var due []candidate
	for rows.Next() {
		var c candidate
		var lastPolled, catchup sql.NullTime
		var a activity
		if err := rows.Scan(&c.XUserID, &c.Handle, &c.LastSeenPostID, &lastPolled, &catchup, &c.IdentityChecked, &a.Online, &a.Active); err != nil {
			return nil, err
		}
		c.since = lastPolled.Time
		if catchup.Valid && (!lastPolled.Valid || now.Sub(lastPolled.Time) >= catchupMinGap) {
			c.Reason = "catchup"
			due = append(due, c)
			continue
		}
		interval, ok := pollInterval(cfg.Tiers, a)
		if !ok {
			continue
		}
		if !lastPolled.Valid || !now.Before(lastPolled.Time.Add(interval+jitter(c.XUserID, interval))) {
			c.Reason = "schedule"
			due = append(due, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 長く取りに行っていないものから。同じならハンドルの順 (SQL の並び) のまま。
	sort.SliceStable(due, func(i, j int) bool { return due[i].since.Before(due[j].since) })
	if len(due) > limit {
		due = due[:limit]
	}
	out := make([]dueAccount, len(due))
	for i := range due {
		out[i] = due[i].dueAccount
	}
	return out, nil
}

// MarkPolled records the result of one update.
func (s *store) MarkPolled(ctx context.Context, xUserID, lastSeen string, gap bool, profile *author, failure string, now time.Time) error {
	var name, avatar sql.NullString
	if profile != nil {
		name = sql.NullString{String: profile.Name, Valid: profile.Name != ""}
		avatar = sql.NullString{String: profile.AvatarURL, Valid: profile.AvatarURL != ""}
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE xm_account SET
			last_polled_at = $2,
			catchup_at = NULL,
			last_seen_post_id = CASE WHEN $3::text = '' THEN last_seen_post_id ELSE $3::text END,
			gap_detected_at = CASE WHEN $4::boolean THEN $2::timestamptz ELSE gap_detected_at END,
			display_name = COALESCE($5, display_name),
			avatar_url = COALESCE($6, avatar_url),
			last_error = NULLIF($7::text, '')
		WHERE x_user_id = $1
	`, xUserID, now.UTC(), lastSeen, gap, name, avatar, failure)
	return err
}

// --- ポスト ---

func (s *store) HasPost(ctx context.Context, id string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM xm_post WHERE post_id = $1)`, id).Scan(&exists)
	return exists, err
}

// SavePost stores p under ownerID, the ID of the account whose timeline it
// belongs to (リポストでは投稿者と違う). inTimeline is false for posts fetched only
// to show a reply chain or a quote; 一度タイムラインに入ったものは外さない。
//
// 作者のIDと今のハンドルの組も覚える(改名に気付く手掛かり)。
func (s *store) SavePost(ctx context.Context, ownerID string, p post, inTimeline bool, now time.Time) error {
	payload, err := json.Marshal(p)
	if err != nil {
		return err
	}
	authorHandle := normalizedScreenName(p.Author.ScreenName)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO xm_post (post_id, owner_id, payload, posted_at, fetched_at, reply_to_post_id, quote_post_id, in_timeline, next_check_at, state, hidden_at, hidden_reason)
		SELECT $1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8, $12,
			-- 鍵アカウントと分かっている人の新しいポストは、隠して入れる (#158)。
			CASE WHEN pr.protected THEN 'hidden' ELSE 'visible' END,
			CASE WHEN pr.protected THEN $5::timestamptz END,
			CASE WHEN pr.protected THEN 'protected' END
		FROM (SELECT EXISTS (
			SELECT 1 FROM xm_profile WHERE x_user_id = $2 AND protected
		) AS protected) pr
		-- 取得を止めたアカウントのポストは、一覧の持ち主でも作者でも保存しない
		-- (取りに行った後で作者が分かる経路のため)。
		WHERE NOT EXISTS (
			SELECT 1 FROM xm_block b
			WHERE b.x_user_id IN ($2, $9) OR (b.x_user_id IS NULL AND b.handle = $10)
		)
		ON CONFLICT (post_id) DO UPDATE SET
			-- コミュニティノートの分からない取得先 (X API) で取り直したときは、前に
			-- 取ったノートを残す。
			payload = CASE WHEN $11 AND xm_post.payload ? 'communityNote'
				THEN EXCLUDED.payload || jsonb_build_object('communityNote', xm_post.payload->'communityNote')
				ELSE EXCLUDED.payload END,
			fetched_at = EXCLUDED.fetched_at,
			in_timeline = xm_post.in_timeline OR EXCLUDED.in_timeline,
			content_purged = false,
			-- 取れたので、Xにある (#74)。削除されたとみなしていたものは、新しく入れるときと
			-- 同じ状態に戻す。モデレーターなどが隠したものは、隠したままにする。
			next_check_at = EXCLUDED.next_check_at,
			check_misses = 0,
			deleted_at = NULL,
			state = CASE WHEN xm_post.state = 'deleted' THEN EXCLUDED.state ELSE xm_post.state END,
			hidden_at = CASE WHEN xm_post.state = 'deleted' THEN EXCLUDED.hidden_at ELSE xm_post.hidden_at END,
			hidden_reason = CASE WHEN xm_post.state = 'deleted' THEN EXCLUDED.hidden_reason ELSE xm_post.hidden_reason END
	`, p.ID, ownerID, payload, p.CreatedAt.UTC(), now.UTC(), p.ReplyToID, p.QuoteID, inTimeline, p.Author.ID, authorHandle, p.NoteUnknown, now.Add(checkInterval(p.CreatedAt, now)).UTC())
	if err != nil {
		return err
	}
	return s.LearnHandle(ctx, p.Author.ID, authorHandle, now)
}

// MarkMediaVersion marks a stored post as read by this version without new
// content (Xに無かったものを、もう取り直さないように)。
func (s *store) MarkMediaVersion(ctx context.Context, postID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE xm_post SET payload = payload || jsonb_build_object('mediaVersion', $2::int) WHERE post_id = $1`, postID, mediaVersionCurrent)
	return err
}

func normalizedScreenName(name string) string {
	if handle, ok := normalizeHandle(name); ok {
		return handle
	}
	return ""
}

type storedPost struct {
	Post  post
	State string
	// HiddenReason is why a hidden post is hidden: moderator / block /
	// protected (#158)。表示中・削除済みなら空。
	HiddenReason string
	DeletedAt    *time.Time
	// Purged is true while the content was emptied by a purging block (モデレーターが
	// 隠した行だけを残したもの)。表示する前に取り直す。
	Purged bool
	// FetchedAt is when the post was last fetched from X (Post だけが埋める)。
	FetchedAt time.Time
	// Key and RepostedBy are set for list entries. Key はポストならポストのID、
	// リポストなら repostKey。
	Key        string
	RepostedBy *reposter
}

// reposter is who reposted a list entry.
type reposter struct {
	XUserID string `json:"xUserId"`
	Handle  string `json:"handle"`
	Name    string `json:"name"`
	// At is when the repost was made (見積もりのこともある)。本体のノートの
	// リノートと同じく、見出しの右に出す (#94)。
	At time.Time `json:"at"`
	// AvatarURL is the profile image path of the reposter (同一オリジンの経路)。
	AvatarURL string `json:"avatarUrl,omitempty"`
}

func (s *store) Post(ctx context.Context, id string) (*storedPost, error) {
	var raw []byte
	var out storedPost
	err := s.db.QueryRowContext(ctx, `SELECT payload, state, COALESCE(hidden_reason, ''), deleted_at, content_purged, fetched_at FROM xm_post WHERE post_id = $1`, id).Scan(&raw, &out.State, &out.HiddenReason, &out.DeletedAt, &out.Purged, &out.FetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &out.Post); err != nil {
		return nil, err
	}
	return &out, nil
}

type timelineQuery struct {
	UserID     string
	Subscribed bool
	// HideReposts leaves the reposts out (タイムラインの設定で選ぶ。#94)。
	HideReposts bool
	// HideReplies leaves the replies out, reposted ones too (タイムラインの設定で選ぶ)。
	HideReplies bool
	// Account narrows the list to one X account (本人のポストとリポスト)。空なら絞らない。
	Account string
	UntilID string
	Limit   int
}

// Timeline lists timeline entries newest first: 購読先のポストと、購読先の
// リポスト。リポストはリポストした時刻で並べる。削除済み・非表示・中身を消した
// ポストのリポストと、取得を止めたアカウント・鍵アカウントのリポストは出さない
// (モデレーターは詳細画面で見られる)。
//
// 「すべて」では、設定のバッジの条件とアカウントごとの指定で、出すアカウントを絞る
// (#169)。リポストは、リポストした人のアカウントで決める。
func (s *store) Timeline(ctx context.Context, q timelineQuery) ([]storedPost, error) {
	badges := []string{}
	if !q.Subscribed {
		cfg, err := s.Settings(ctx)
		if err != nil {
			return nil, err
		}
		for _, b := range cfg.AllTimelineBadges {
			badges = append(badges, string(b))
		}
	}
	return s.listEntries(ctx, `
		SELECT p.post_id AS key, p.post_id, p.posted_at AS sort_at, NULL::text AS reposter_id
		FROM xm_post p
		JOIN xm_account a ON a.x_user_id = p.owner_id AND a.status = 'approved'
		LEFT JOIN xm_profile pr ON pr.x_user_id = a.x_user_id
		WHERE p.in_timeline AND p.state = 'visible' AND NOT p.content_purged
		  AND (NOT $2 OR EXISTS (SELECT 1 FROM xm_subscription s WHERE s.user_id = $1 AND s.x_user_id = p.owner_id))
		  AND ($2 OR `+allTimelineSQL("$6")+`)
		  AND (NOT $4 OR p.reply_to_post_id IS NULL)
		  AND ($5 = '' OR p.owner_id = $5)
		UNION ALL
		SELECT `+repostKeySQL+`, r.post_id, r.reposted_at, r.reposter_id
		FROM xm_repost r
		JOIN xm_account a ON a.x_user_id = r.reposter_id AND a.status = 'approved'
		LEFT JOIN xm_profile pr ON pr.x_user_id = a.x_user_id
		JOIN xm_post p ON p.post_id = r.post_id
		WHERE p.state = 'visible' AND NOT p.content_purged
		  -- 止めたアカウントのリポストは出さない (止めたアカウントのポストは、止めた
		  -- ときに隠すか消すので、元のポストの側は state で落ちる)。
		  AND NOT EXISTS (SELECT 1 FROM xm_block b WHERE b.x_user_id = r.reposter_id)
		  -- 鍵アカウントの人のリポストも出さない (#158)。誰のポストをリポストしたかも、
		  -- その人の活動なので。元のポストが別の人のもので表示中でも落とす。
		  AND NOT COALESCE(pr.protected, false)
		  AND (NOT $2 OR EXISTS (SELECT 1 FROM xm_subscription s WHERE s.user_id = $1 AND s.x_user_id = r.reposter_id))
		  AND ($2 OR `+allTimelineSQL("$6")+`)
		  AND NOT $3
		  AND (NOT $4 OR p.reply_to_post_id IS NULL)
		  AND ($5 = '' OR r.reposter_id = $5)
	`, q.UntilID, q.Limit, q.UserID, q.Subscribed, q.HideReposts, q.HideReplies, q.Account, badges)
}

// ShownEntries counts the entries behind the feed IDs ids that the timeline of
// an account shows, posts and reposts. 隠したもの・鍵アカウントのもの・取得を
// 止めたアカウントのものは数えないので、見られないポストを保存しても増えない (#168)。
// ids の分だけを索引で引くので、保存済みのポストが増えても重くならない。
func (s *store) ShownEntries(ctx context.Context, xUserID string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT (
			SELECT count(*) FROM xm_post p
			WHERE p.post_id = ANY($2) AND p.owner_id = $1 AND p.in_timeline AND p.state = 'visible' AND NOT p.content_purged
		) + (
			SELECT count(*) FROM xm_repost r JOIN xm_post p ON p.post_id = r.post_id
			WHERE (r.post_id = ANY($2) OR r.repost_id = ANY($2))
			  AND r.reposter_id = $1 AND p.state = 'visible' AND NOT p.content_purged
			  AND NOT EXISTS (SELECT 1 FROM xm_block b WHERE b.x_user_id = r.reposter_id)
			  AND NOT EXISTS (SELECT 1 FROM xm_profile pr WHERE pr.x_user_id = r.reposter_id AND pr.protected)
		)
	`, xUserID, ids).Scan(&n)
	return n, err
}

// repostKeySQL is the list key of a repost (xm_repost r).
const repostKeySQL = `'r' || r.reposter_id || '_' || r.post_id`

// repostKeyPattern matches repostKeySQL. 一覧の続きを読む位置として受ける。
var repostKeyPattern = regexp.MustCompile(`^r[0-9]{1,20}_[0-9]{2,20}$`)

// listEntries runs a list query whose rows are (key, post_id, sort_at,
// reposter_id) and pages it by key. entries の中の $N は args の順で、untilKey と
// limit はその後ろの番号で渡す。
func (s *store) listEntries(ctx context.Context, entries, untilKey string, limit int, args ...any) ([]storedPost, error) {
	n := len(args)
	until, lim := fmt.Sprintf("$%d", n+1), fmt.Sprintf("$%d", n+2)
	rows, err := s.db.QueryContext(ctx, `
		WITH entries AS (`+entries+`),
		-- 続きを読む位置は、その項目が一覧から外れていても (非表示にされたなど) 決まる
		-- よう、表から引く。
		cursor AS (
			SELECT posted_at AS sort_at FROM xm_post WHERE post_id = `+until+`
			UNION ALL
			SELECT reposted_at FROM xm_repost r WHERE `+repostKeySQL+` = `+until+`
		)
		SELECT e.key, p.payload, p.state, COALESCE(p.hidden_reason, ''), p.deleted_at, e.reposter_id, e.sort_at,
		       COALESCE(a.handle, pr.handle, ''), COALESCE(a.display_name, pr.payload->>'name', '')
		FROM entries e
		JOIN xm_post p ON p.post_id = e.post_id
		LEFT JOIN xm_account a ON a.x_user_id = e.reposter_id
		LEFT JOIN xm_profile pr ON pr.x_user_id = e.reposter_id
		WHERE (`+until+` = '' OR (e.sort_at, e.key) < ((SELECT sort_at FROM cursor), `+until+`))
		ORDER BY e.sort_at DESC, e.key DESC
		LIMIT `+lim+`
	`, append(args, untilKey, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []storedPost{}
	for rows.Next() {
		var raw []byte
		var sp storedPost
		var reposterID sql.NullString
		var sortAt time.Time
		var handle, name string
		if err := rows.Scan(&sp.Key, &raw, &sp.State, &sp.HiddenReason, &sp.DeletedAt, &reposterID, &sortAt, &handle, &name); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &sp.Post); err != nil {
			return nil, err
		}
		if reposterID.Valid {
			sp.RepostedBy = &reposter{XUserID: reposterID.String, Handle: handle, Name: name, At: sortAt.UTC(), AvatarURL: profileMediaPath(reposterID.String, "avatar")}
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// RecordRepost records that reposterID reposted postID. ポストが保存されて
// いなければ (取得を止めた作者のものなど、保存しなかったもの) 何もしない。
// リポスト自体のIDが分かったら (repostID) それと正確な時刻で上書きし、分からない
// ときは最初に見積もった時刻を変えない (見るたびに並びが動かないように)。
func (s *store) RecordRepost(ctx context.Context, reposterID, postID, repostID string, repostedAt, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_repost (reposter_id, post_id, repost_id, reposted_at, fetched_at)
		SELECT $1, $2, NULLIF($3, ''), $4, $5
		WHERE EXISTS (SELECT 1 FROM xm_post WHERE post_id = $2)
		ON CONFLICT (reposter_id, post_id) DO UPDATE SET
			repost_id = COALESCE(EXCLUDED.repost_id, xm_repost.repost_id),
			reposted_at = CASE WHEN EXCLUDED.repost_id IS NOT NULL THEN EXCLUDED.reposted_at ELSE xm_repost.reposted_at END,
			fetched_at = EXCLUDED.fetched_at
	`, reposterID, postID, repostID, repostedAt.UTC(), now.UTC())
	return err
}

// MarkInTimeline puts already stored posts of ownerID into its timeline.
func (s *store) MarkInTimeline(ctx context.Context, ownerID string, postIDs []string) error {
	if len(postIDs) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE xm_post SET in_timeline = true WHERE owner_id = $1 AND post_id = ANY($2) AND NOT in_timeline`, ownerID, postIDs)
	return err
}

// storedHead is what the poller needs to know about a post it already has.
type storedHead struct {
	PostID   string // フィードのIDがリポスト自体のIDなら、元のポストのID
	AuthorID string
	PostedAt time.Time
	RepostID string // フィードのIDがリポスト自体のIDだったとき
}

// PostHeads returns what is stored for the feed IDs ids: 保存済みのポストと、
// 記録済みのリポスト自体のID (「RT @…」の形。元のポストの分を返す)。
func (s *store) PostHeads(ctx context.Context, ids []string) (map[string]storedHead, error) {
	out := map[string]storedHead{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT post_id, post_id, COALESCE(payload->'author'->>'id', ''), posted_at, '' FROM xm_post WHERE post_id = ANY($1)
		UNION ALL
		SELECT r.repost_id, p.post_id, COALESCE(p.payload->'author'->>'id', ''), p.posted_at, r.repost_id
		FROM xm_repost r JOIN xm_post p ON p.post_id = r.post_id WHERE r.repost_id = ANY($1)
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	for rows.Next() {
		var id string
		var h storedHead
		if err := rows.Scan(&id, &h.PostID, &h.AuthorID, &h.PostedAt, &h.RepostID); err != nil {
			return nil, err
		}
		out[id] = h
	}
	return out, rows.Err()
}

// --- このサーバーでの反応 ---

type localReactions struct {
	Counts map[string]int `json:"counts"`
	Mine   string         `json:"mine,omitempty"`
	Quotes int            `json:"quotes"`

	// order is the keys of Counts, 先に付いた順。
	order []string
}

// MarshalJSON writes counts in order. 画面は数の多い順に並べ、同じ数のものは届いた
// 順のままにするので、表示する種類を絞ったときに残るものがこれで決まる。map のまま
// では絵文字の文字コードの順になってしまう。
func (r localReactions) MarshalJSON() ([]byte, error) {
	var counts bytes.Buffer
	counts.WriteByte('{')
	for i, reaction := range r.order {
		if i > 0 {
			counts.WriteByte(',')
		}
		key, err := json.Marshal(reaction)
		if err != nil {
			return nil, err
		}
		counts.Write(key)
		counts.WriteByte(':')
		counts.WriteString(strconv.Itoa(r.Counts[reaction]))
	}
	counts.WriteByte('}')
	return json.Marshal(struct {
		Counts json.RawMessage `json:"counts"`
		Mine   string          `json:"mine,omitempty"`
		Quotes int             `json:"quotes"`
	}{counts.Bytes(), r.Mine, r.Quotes})
}

func (s *store) Reactions(ctx context.Context, userID string, ids []string) (map[string]*localReactions, error) {
	out := make(map[string]*localReactions, len(ids))
	for _, id := range ids {
		out[id] = &localReactions{Counts: map[string]int{}}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT post_id, reaction, count(*), bool_or(user_id = $2)
		FROM xm_reaction WHERE post_id = ANY($1) GROUP BY post_id, reaction
		ORDER BY min(created_at), reaction
	`, ids, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	for rows.Next() {
		var id, reaction string
		var count int
		var mine bool
		if err := rows.Scan(&id, &reaction, &count, &mine); err != nil {
			return nil, err
		}
		out[id].Counts[reaction] = count
		out[id].order = append(out[id].order, reaction)
		if mine {
			out[id].Mine = reaction
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	quoteRows, err := s.db.QueryContext(ctx, `
		-- ダイレクト (宛先を指定したノート) は数えない (#102)。
		SELECT post_id, count(*) FROM xm_local_quote
		WHERE post_id = ANY($1) AND visibility IN ('public', 'home', 'followers') GROUP BY post_id
	`, ids)
	if err != nil {
		return nil, err
	}
	defer quoteRows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	for quoteRows.Next() {
		var id string
		var count int
		if err := quoteRows.Scan(&id, &count); err != nil {
			return nil, err
		}
		out[id].Quotes = count
	}
	return out, quoteRows.Err()
}

func (s *store) React(ctx context.Context, userID, postID, reaction string, now time.Time) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_reaction (post_id, user_id, reaction, created_at)
		SELECT $1, $2, $3, $4 WHERE EXISTS (SELECT 1 FROM xm_post WHERE post_id = $1 AND state = 'visible')
		ON CONFLICT (post_id, user_id) DO UPDATE SET reaction = EXCLUDED.reaction, created_at = EXCLUDED.created_at
	`, postID, userID, reaction, now.UTC())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errNotFound
	}
	return nil
}

// reactionUser is one local reaction, for the detail page's reaction tab.
type reactionUser struct {
	UserID    string    `json:"userId"`
	Reaction  string    `json:"reaction"`
	CreatedAt time.Time `json:"createdAt"`
}

// ReactionUsers lists who reacted to a post, newest first. reaction が空なら全種類を返す。
func (s *store) ReactionUsers(ctx context.Context, postID, reaction string, limit int) ([]reactionUser, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, reaction, created_at FROM xm_reaction
		WHERE post_id = $1 AND ($2::text = '' OR reaction = $2::text)
		ORDER BY created_at DESC, user_id
		LIMIT $3
	`, postID, reaction, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []reactionUser{}
	for rows.Next() {
		var r reactionUser
		if err := rows.Scan(&r.UserID, &r.Reaction, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *store) Unreact(ctx context.Context, userID, postID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM xm_reaction WHERE post_id = $1 AND user_id = $2`, postID, userID)
	return err
}

// RecordLocalQuote records a local note linking to an X post (#93, #102)。
// まだ保存していないポストへのリンクも記録する (保存したときに反応が揃っているよう
// に)。同じノートとポストの組は1行にする。
func (s *store) RecordLocalQuote(ctx context.Context, noteID, postID, userID, kind, visibility string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_local_quote (note_id, post_id, user_id, kind, visibility, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (note_id, post_id) DO NOTHING
	`, noteID, postID, userID, kind, visibility, now.UTC())
	return err
}

// ForgetLocalQuotes drops the records of deleted notes, for every post they linked (#93, #102).
func (s *store) ForgetLocalQuotes(ctx context.Context, noteIDs []string) error {
	if len(noteIDs) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM xm_local_quote WHERE note_id = ANY($1)`, noteIDs)
	return err
}

type localQuote struct {
	NoteID     string    `json:"noteId"`
	UserID     string    `json:"userId"`
	Kind       string    `json:"kind"`
	Visibility string    `json:"visibility"`
	CreatedAt  time.Time `json:"createdAt"`
}

// LocalQuotePage returns the records of one kind for the post, newest first,
// older than untilID (空なら最新から)。ノートの ID は時刻順なので、ID で並べて続きを読む。
func (s *store) LocalQuotePage(ctx context.Context, postID, kind, untilID string, limit int) ([]localQuote, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT note_id, user_id, kind, visibility, created_at FROM xm_local_quote
		WHERE post_id = $1 AND kind = $2 AND ($3 = '' OR note_id < $3)
		ORDER BY note_id DESC LIMIT $4
	`, postID, kind, untilID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []localQuote{}
	for rows.Next() {
		var q localQuote
		if err := rows.Scan(&q.NoteID, &q.UserID, &q.Kind, &q.Visibility, &q.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// LocalQuoteCounts counts the records of each kind for the post (ダイレクトは数えない)。
func (s *store) LocalQuoteCounts(ctx context.Context, postID string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT kind, count(*) FROM xm_local_quote
		WHERE post_id = $1 AND visibility IN ('public', 'home', 'followers') GROUP BY kind
	`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := map[string]int{"quote": 0, "renote": 0}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out[kind] = n
	}
	return out, rows.Err()
}

// --- 自前の取得枠(フィードとツリー) ---

// conversationState is the last fetch of a post's replies.
type conversationState struct {
	FetchedAt time.Time
	LastError string
}

// Conversation reports the last fetch of the replies of a post (無ければ nil)。
func (s *store) Conversation(ctx context.Context, postID string) (*conversationState, error) {
	var st conversationState
	var lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT fetched_at, last_error FROM xm_conversation WHERE post_id = $1`, postID).Scan(&st.FetchedAt, &lastError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.LastError = lastError.String
	return &st, nil
}

// MarkConversation records a fetch of the replies (失敗も記録し、同じ間隔で取り直す)。
func (s *store) MarkConversation(ctx context.Context, postID, errClass string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_conversation (post_id, fetched_at, last_error) VALUES ($1, $2, NULLIF($3, ''))
		ON CONFLICT (post_id) DO UPDATE SET fetched_at = EXCLUDED.fetched_at, last_error = EXCLUDED.last_error
	`, postID, now.UTC(), errClass)
	return err
}

// relatedKind selects which X-side reactions to list.
type relatedKind string

const (
	relatedReplies relatedKind = "replies"
	relatedQuotes  relatedKind = "quotes"
)

// Related lists stored posts that reply to or quote a post. X上の「いいね」の
// 多い順に並べる(X の返信欄の既定に近づける)。削除済みは withDeleted のときだけ含める。
func (s *store) Related(ctx context.Context, postID string, kind relatedKind, withDeleted bool, limit int) ([]storedPost, error) {
	column := "reply_to_post_id"
	if kind == relatedQuotes {
		column = "quote_post_id"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT payload, state, COALESCE(hidden_reason, ''), deleted_at FROM xm_post
		WHERE `+column+` = $1 AND ($2 OR state = 'visible')
		ORDER BY COALESCE((payload->'counts'->>'likes')::bigint, 0) DESC, posted_at DESC, post_id
		LIMIT $3
	`, postID, withDeleted, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []storedPost{}
	for rows.Next() {
		var raw []byte
		var sp storedPost
		if err := rows.Scan(&raw, &sp.State, &sp.HiddenReason, &sp.DeletedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &sp.Post); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// BudgetUsed returns how much of each of x-mirror's own budgets was used in the
// current hour (feed / tree)。
func (s *store) BudgetUsed(ctx context.Context, now time.Time) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT scope, count FROM xm_budget WHERE bucket_start = $1`, now.UTC().Truncate(time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := map[string]int{}
	for rows.Next() {
		var scope string
		var count int
		if err := rows.Scan(&scope, &count); err != nil {
			return nil, err
		}
		out[scope] = count
	}
	return out, rows.Err()
}

func (s *store) TakeBudget(ctx context.Context, scope string, limit int, now time.Time) (bool, error) {
	if limit <= 0 {
		return false, nil
	}
	var count int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO xm_budget (scope, bucket_start, count) VALUES ($1, $2, 1)
		ON CONFLICT (scope, bucket_start) DO UPDATE SET count = xm_budget.count + 1
		WHERE xm_budget.count < $3
		RETURNING count
	`, scope, now.UTC().Truncate(time.Hour), limit).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// xapiScope is the budget row that counts what the X API read in a month.
// 行は xm_budget の月の初め (UTC) に1つ置く。
const xapiScope = "xapi"

func monthStart(now time.Time) time.Time {
	t := now.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// XAPIReads returns how many posts and accounts the X API read this month.
func (s *store) XAPIReads(ctx context.Context, now time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count FROM xm_budget WHERE scope = $1 AND bucket_start = $2`, xapiScope, monthStart(now)).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// AddXAPIReads counts what one X API response read.
func (s *store) AddXAPIReads(ctx context.Context, n int, now time.Time) error {
	if n <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_budget (scope, bucket_start, count) VALUES ($1, $2, $3)
		ON CONFLICT (scope, bucket_start) DO UPDATE SET count = xm_budget.count + EXCLUDED.count
	`, xapiScope, monthStart(now), n)
	return err
}
