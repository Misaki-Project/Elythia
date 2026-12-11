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

type block struct {
	Handle    string    `json:"handle"`
	Reason    string    `json:"reason"`
	BlockedBy string    `json:"blockedBy"`
	BlockedAt time.Time `json:"blockedAt"`
}

const maxBlockReason = 500

// Block stops fetching an account. purge が true なら保存済みのポストと
// プロフィールを消し(戻せない)、false なら非表示にして、再開で戻せるようにする。
func (s *store) Block(ctx context.Context, handle, reason, actor string, purge bool, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO xm_block (handle, reason, blocked_by, blocked_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (handle) DO UPDATE SET reason = EXCLUDED.reason, blocked_by = EXCLUDED.blocked_by, blocked_at = EXCLUDED.blocked_at
	`, handle, reason, actor, now.UTC()); err != nil {
		return err
	}
	if purge {
		// リアクションと、Elythia での引用の記録は外部キーで一緒に消える
		// (引用したノート自体は Elythia のノートなので残る)。
		//
		// モデレーターがポストごとに隠した行だけは、行を残して中身(本文・画像・
		// アイコン・作者名)を消す。行ごと消すと、再開した後に取り直したとき
		// visible で入り直し、隠したことが失われる(SavePost は state を変えない)。
		for _, q := range []string{
			`DELETE FROM xm_post WHERE handle = $1 AND NOT (state = 'hidden' AND hidden_reason = 'moderator')`,
			`UPDATE xm_post SET payload = jsonb_build_object(
				'id', post_id,
				'url', payload->'url',
				'createdAt', payload->'createdAt',
				'author', jsonb_build_object('id', COALESCE(payload->'author'->'id', '""'::jsonb), 'name', '', 'screenName', payload->'author'->'screenName'),
				'text', '', 'photos', '[]'::jsonb, 'hasVideo', false, 'sensitive', false,
				'counts', jsonb_build_object('likes', 0, 'reposts', 0, 'replies', 0, 'quotes', 0)
			) WHERE handle = $1 AND state = 'hidden' AND hidden_reason = 'moderator'`,
			`DELETE FROM xm_profile WHERE handle = $1`,
			`DELETE FROM xm_profile_feed WHERE handle = $1`,
		} {
			if _, err := tx.ExecContext(ctx, q, handle); err != nil {
				return err
			}
		}
	} else if _, err := tx.ExecContext(ctx, `
		UPDATE xm_post SET state = 'hidden', hidden_at = $2, hidden_by = $3, hidden_reason = 'block'
		WHERE handle = $1 AND state = 'visible'
	`, handle, now.UTC(), actor); err != nil {
		return err
	}
	return tx.Commit()
}

// Unblock resumes fetching and restores the posts hidden by the block.
func (s *store) Unblock(ctx context.Context, handle string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	res, err := tx.ExecContext(ctx, `DELETE FROM xm_block WHERE handle = $1`, handle)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errNotFound
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE xm_post SET state = 'visible', hidden_at = NULL, hidden_by = NULL, hidden_reason = NULL
		WHERE handle = $1 AND state = 'hidden' AND hidden_reason = 'block'
	`, handle); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) Blocked(ctx context.Context, handle string) (*block, error) {
	var b block
	err := s.db.QueryRowContext(ctx, `SELECT handle, reason, blocked_by, blocked_at FROM xm_block WHERE handle = $1`, handle).
		Scan(&b.Handle, &b.Reason, &b.BlockedBy, &b.BlockedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *store) Blocks(ctx context.Context) ([]block, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT handle, reason, blocked_by, blocked_at FROM xm_block ORDER BY blocked_at DESC, handle`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []block{}
	for rows.Next() {
		var b block
		if err := rows.Scan(&b.Handle, &b.Reason, &b.BlockedBy, &b.BlockedAt); err != nil {
			return nil, err
		}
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

// mediaCount is how many photos and videos the post has (動画は 1 件まで持つ)。
func mediaCount(p post) int {
	n := len(p.Photos)
	if p.HasVideo {
		n++
	}
	return n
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
	if err := srv.store.Block(req.Context(), handle, body.Reason, req.UserID(), body.Purge, time.Now()); err != nil {
		return nil, err
	}
	srv.modlog(req, "blockAccount", "@"+handle, body.Reason, map[string]any{"purge": body.Purge})
	return srv.store.Blocked(req.Context(), handle)
}

func (srv *server) adminUnblock(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body handleBody
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid handle")
	}
	handle, ok := normalizeHandle(body.Handle)
	if !ok {
		return nil, badRequest("invalid handle")
	}
	err := srv.store.Unblock(req.Context(), handle)
	if errors.Is(err, errNotFound) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "account is not blocked", "NOT_BLOCKED")
	}
	if err != nil {
		return nil, err
	}
	srv.modlog(req, "unblockAccount", "@"+handle, "", nil)
	return nil, nil
}
