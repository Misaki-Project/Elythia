package xmirror

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/elythia-network/elythia/plugin"
)

// --- ポストの非表示 ---

// SetPostHidden hides or restores one post. 戻すのはモデレーターが隠したものだけで、
// アカウントの取得停止でまとめて隠したものは、取得を再開したときに戻る。
func (s *store) SetPostHidden(ctx context.Context, postID, actor string, hidden bool, now time.Time) error {
	var res sql.Result
	var err error
	if hidden {
		res, err = s.db.ExecContext(ctx, `
			UPDATE xm_post SET state = 'hidden', hidden_at = $2, hidden_by = $3, hidden_reason = 'moderator'
			WHERE post_id = $1 AND state = 'visible'
		`, postID, now.UTC(), actor)
	} else {
		res, err = s.db.ExecContext(ctx, `
			UPDATE xm_post SET state = 'visible', hidden_at = NULL, hidden_by = NULL, hidden_reason = NULL
			WHERE post_id = $1 AND state = 'hidden' AND hidden_reason = 'moderator'
		`, postID)
	}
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

// --- アカウントの取得停止 ---

// block stops fetching one X account. 止めるのはIDで、ハンドルは表示に使う。
// IDの分からないとき(Xに無いハンドルなど)だけは、ハンドルで止め、そのハンドルの
// IDが分かったときにIDを付ける (LearnHandle)。
type block struct {
	XUserID   string    `json:"xUserId,omitempty"`
	Handle    string    `json:"handle"`
	Reason    string    `json:"reason"`
	BlockedBy string    `json:"blockedBy"`
	BlockedAt time.Time `json:"blockedAt"`
}

const maxBlockReason = 500

// Block stops fetching an account. purge が true なら保存済みのポストと
// プロフィールを消し(戻せない)、false なら非表示にして、再開で戻せるようにする。
// xUserID が空なら handle で止める(手元にポストは無いので、消すものも無い)。
func (s *store) Block(ctx context.Context, xUserID, handle, reason, actor string, purge bool, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	if xUserID == "" {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO xm_block (handle, reason, blocked_by, blocked_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (handle) WHERE x_user_id IS NULL
			DO UPDATE SET reason = EXCLUDED.reason, blocked_by = EXCLUDED.blocked_by, blocked_at = EXCLUDED.blocked_at
		`, handle, reason, actor, now.UTC())
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO xm_block (x_user_id, handle, reason, blocked_by, blocked_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (x_user_id) WHERE x_user_id IS NOT NULL
		DO UPDATE SET handle = EXCLUDED.handle, reason = EXCLUDED.reason, blocked_by = EXCLUDED.blocked_by, blocked_at = EXCLUDED.blocked_at
	`, xUserID, handle, reason, actor, now.UTC()); err != nil {
		return err
	}
	if purge {
		// リアクションと、このサーバーでの引用の記録は外部キーで一緒に消える
		// (引用したノート自体はこのサーバーのノートなので残る)。
		//
		// モデレーターがポストごとに隠した行だけは、行を残して中身(本文・画像・
		// アイコン・作者名)を消す。行ごと消すと、再開した後に取り直したとき
		// visible で入り直し、隠したことが失われる(SavePost は state を変えない)。
		for _, q := range []string{
			`DELETE FROM xm_post WHERE owner_id = $1 AND NOT (state = 'hidden' AND hidden_reason = 'moderator')`,
			`UPDATE xm_post SET ` + purgeContentSQL + ` WHERE owner_id = $1 AND state = 'hidden' AND hidden_reason = 'moderator'`,
			// この人のリポストの記録も消す (この人のポストへの他人のリポストは、
			// ポストを消したときに一緒に消える)。
			`DELETE FROM xm_repost WHERE reposter_id = $1`,
			`DELETE FROM xm_profile WHERE x_user_id = $1`,
			`DELETE FROM xm_profile_feed WHERE x_user_id = $1`,
		} {
			if _, err := tx.ExecContext(ctx, q, xUserID); err != nil {
				return err
			}
		}
	} else if _, err := tx.ExecContext(ctx, `
		UPDATE xm_post SET state = 'hidden', hidden_at = $2, hidden_by = $3, hidden_reason = 'block'
		WHERE owner_id = $1 AND state = 'visible'
	`, xUserID, now.UTC(), actor); err != nil {
		return err
	}
	return tx.Commit()
}

// Unblock resumes fetching and restores the posts hidden by the block.
// xUserID が空なら、ハンドルで止めたものを外す。
func (s *store) Unblock(ctx context.Context, xUserID, handle string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	var res sql.Result
	if xUserID != "" {
		res, err = tx.ExecContext(ctx, `DELETE FROM xm_block WHERE x_user_id = $1`, xUserID)
	} else {
		res, err = tx.ExecContext(ctx, `DELETE FROM xm_block WHERE x_user_id IS NULL AND handle = $1`, handle)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errNotFound
	}
	if xUserID != "" {
		// 止めているあいだに鍵アカウントになっていたら、表示には戻さず、鍵アカウントの
		// 理由で隠したままにする (#158。公開に戻ったと分かったときに戻る)。
		if _, err := tx.ExecContext(ctx, `
			UPDATE xm_post SET
				state = CASE WHEN pr.protected THEN 'hidden' ELSE 'visible' END,
				hidden_at = CASE WHEN pr.protected THEN xm_post.hidden_at END,
				hidden_by = NULL,
				hidden_reason = CASE WHEN pr.protected THEN 'protected' END
			FROM (SELECT EXISTS (
				SELECT 1 FROM xm_profile WHERE x_user_id = $1 AND protected
			) AS protected) pr
			WHERE owner_id = $1 AND state = 'hidden' AND hidden_reason = 'block'
		`, xUserID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BlockedFor returns the block that covers an account: IDで止めたものか、IDの
// 分からないままハンドルで止めたもの。xUserID が空ならハンドルの分だけを見る。
func (s *store) BlockedFor(ctx context.Context, xUserID, handle string) (*block, error) {
	var b block
	var id sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT x_user_id, handle, reason, blocked_by, blocked_at FROM xm_block
		WHERE ($1 <> '' AND x_user_id = $1) OR (x_user_id IS NULL AND handle = $2)
		ORDER BY x_user_id NULLS LAST LIMIT 1
	`, xUserID, handle).Scan(&id, &b.Handle, &b.Reason, &b.BlockedBy, &b.BlockedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.XUserID = id.String
	return &b, nil
}

func (s *store) Blocks(ctx context.Context) ([]block, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT x_user_id, handle, reason, blocked_by, blocked_at FROM xm_block ORDER BY blocked_at DESC, handle`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []block{}
	for rows.Next() {
		var b block
		var id sql.NullString
		if err := rows.Scan(&id, &b.Handle, &b.Reason, &b.BlockedBy, &b.BlockedAt); err != nil {
			return nil, err
		}
		b.XUserID = id.String
		out = append(out, b)
	}
	return out, rows.Err()
}

// --- 管理用のルート ---

func (srv *server) adminPostVisibility(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		PostID string `json:"postId"`
		Hidden bool   `json:"hidden"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) {
		return nil, badRequest("invalid postId")
	}
	if !body.Hidden {
		if err := srv.refetchPurged(req.Context(), body.PostID); err != nil {
			return nil, err
		}
	}
	err := srv.store.SetPostHidden(req.Context(), body.PostID, req.UserID(), body.Hidden, time.Now())
	if errors.Is(err, errNotFound) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "no post to change", "NO_SUCH_POST")
	}
	if err != nil {
		return nil, err
	}
	action, info := "unhidePost", map[string]any{}
	if body.Hidden {
		action = "hidePost"
	}
	// 後でポストが消えても何のポストだったか分かるよう、作者と URL、本文の冒頭と
	// メディアの件数も残す (本文は本体が縮める)。
	entry := plugin.ModerationLogEntry{Action: action, Target: body.PostID, Info: info}
	if stored, err := srv.store.Post(req.Context(), body.PostID); err == nil && stored != nil {
		info["author"] = "@" + stored.Post.Author.ScreenName
		info["url"] = stored.Post.URL
		entry.Preview = &plugin.ModerationLogPreview{Text: stored.Post.Text, MediaCount: mediaCount(stored.Post)}
	}
	srv.modlogEntry(req, entry)
	return nil, nil
}

// refetchPurged fetches the content of a post again when a purging block
// emptied it. 中身が空のまま表示に戻さないよう、取り直せなければ戻さない。
func (srv *server) refetchPurged(ctx context.Context, postID string) error {
	stored, err := srv.store.Post(ctx, postID)
	if err != nil || stored == nil || !stored.Purged {
		return err
	}
	// 作者の取得をまだ止めていれば、取り直せない (止めたアカウントのポストは保存しない)。
	author := stored.Post.Author
	if b, err := srv.store.BlockedFor(ctx, author.ID, normalizedScreenName(author.ScreenName)); err != nil {
		return err
	} else if b != nil {
		return plugin.NewCodedStatusError(http.StatusConflict, "fetching the author's posts is blocked", "ACCOUNT_BLOCKED")
	}
	fetched, err := srv.poller.FetchForDetail(ctx, postID, time.Now())
	if err != nil && !errors.Is(err, errFetchUnavailable) {
		return err
	}
	if fetched == nil {
		if err == nil && srv.poller.cfg.ExternalFetchEnabled {
			return plugin.NewCodedStatusError(http.StatusNotFound, "the post is gone from X", "NO_SUCH_POST")
		}
		return plugin.NewCodedStatusError(http.StatusServiceUnavailable, "could not fetch the post again now", "FETCH_UNAVAILABLE")
	}
	return nil
}

// mediaCount is how many photos and videos the post has (動画は 1 件まで持つ)。
func mediaCount(p post) int {
	return len(p.Photos) + len(p.videos())
}

// modlog records a moderator action in the host's moderation log.
// 書けなくても操作は取り消さない(操作は済んでいる)。警告をログに残す。
func (srv *server) modlog(req plugin.Request, action, target, reason string, info map[string]any) {
	srv.modlogEntry(req, plugin.ModerationLogEntry{Action: action, Target: target, Reason: reason, Info: info})
}

// modlogEntry is modlog with every field of the entry (Preview など)。
func (srv *server) modlogEntry(req plugin.Request, entry plugin.ModerationLogEntry) {
	if srv.pctx == nil {
		return
	}
	entry.ModeratorID = req.UserID()
	action := entry.Action
	if err := plugin.LogModeration(srv.pctx, req.Context(), entry); err != nil {
		srv.log.Warn("x-mirror could not record the moderation log", "action", action, "error", err)
	}
}

func (srv *server) adminBlocks(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	blocks, err := srv.store.Blocks(req.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"blocks": blocks}, nil
}

func (srv *server) adminBlock(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		Handle string `json:"handle"`
		Reason string `json:"reason"`
		Purge  bool   `json:"purge"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !utf8.ValidString(body.Reason) || len(body.Reason) > maxBlockReason {
		return nil, badRequest("invalid block request")
	}
	handle, ok := normalizeHandle(body.Handle)
	if !ok {
		return nil, badRequest("invalid handle")
	}
	ctx := req.Context()
	now := time.Now()
	// 止めるのはIDで。今そのハンドルを使っている人を確かめ(聞けなければ手元の
	// 古い答え)、それも無ければ(Xに無い・一度も聞けていない)ハンドルで止める。
	xUserID, err := srv.poller.resolveHandle(ctx, handle, "tree", now)
	if errors.Is(err, errNoSuchAccount) || errors.Is(err, errFetchUnavailable) {
		xUserID, err = "", nil
	}
	if err != nil {
		return nil, err
	}
	if err := srv.store.Block(ctx, xUserID, handle, body.Reason, req.UserID(), body.Purge, now); err != nil {
		return nil, err
	}
	srv.modlog(req, "blockAccount", "@"+handle, body.Reason, map[string]any{"purge": body.Purge, "xUserId": xUserID})
	return srv.store.BlockedFor(ctx, xUserID, handle)
}

func (srv *server) adminUnblock(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body accountBody
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid account")
	}
	ctx := req.Context()
	xUserID, handle, err := srv.accountFromBody(ctx, body)
	if err != nil {
		return nil, err
	}
	// 一覧からはIDで外す。プロフィールからはハンドルで来るので、IDで止めたものか、
	// ハンドルで止めたものかを探す。
	err = errNotFound
	if xUserID != "" {
		err = srv.store.Unblock(ctx, xUserID, "")
	}
	if errors.Is(err, errNotFound) && handle != "" {
		err = srv.store.Unblock(ctx, "", handle)
	}
	if errors.Is(err, errNotFound) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "account is not blocked", "NOT_BLOCKED")
	}
	if err != nil {
		return nil, err
	}
	target := "@" + handle
	if handle == "" {
		target = "id:" + xUserID
	}
	srv.modlog(req, "unblockAccount", target, "", map[string]any{"xUserId": xUserID})
	return nil, nil
}

// purgeContentSQL empties a post (本文・画像・アイコン・作者名) and keeps its row.
const purgeContentSQL = `payload = jsonb_build_object(
	'id', post_id,
	'url', payload->'url',
	'createdAt', payload->'createdAt',
	'author', jsonb_build_object('id', COALESCE(payload->'author'->'id', '""'::jsonb), 'name', '', 'screenName', payload->'author'->'screenName'),
	'text', '', 'photos', '[]'::jsonb, 'hasVideo', false, 'sensitive', false,
	'counts', jsonb_build_object('likes', 0, 'reposts', 0, 'replies', 0, 'quotes', 0)
), content_purged = true`
