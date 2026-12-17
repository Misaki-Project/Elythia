package xmirror

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

// fxtwitter-preview のカード (ノートの中のXの埋め込み) に、x-mirror のリアクションを
// 出すための API (#145)。カードは x-mirror が無いときも単体で動くので、ここが無い・
// 使えない (403 など) ときは、カードは何も出さない。

// maxSummaryPosts bounds the posts one summary reads (タイムラインに並ぶカードをまとめて聞く)。
const maxSummaryPosts = 50

// reactionSummary returns the local reactions of the posts the viewer may see.
// 保存していない・表示していないポストは返さない (カードはリアクションを出さない)。
func (srv *server) reactionSummary(req plugin.Request) (any, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	var body struct {
		PostIDs []string `json:"postIds"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || len(body.PostIDs) == 0 || len(body.PostIDs) > maxSummaryPosts {
		return nil, badRequest("invalid reaction summary query")
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, id := range body.PostIDs {
		if !statusIDPattern.MatchString(id) {
			return nil, badRequest("invalid reaction summary query")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	visible, err := srv.store.VisiblePostIDs(req.Context(), ids)
	if err != nil {
		return nil, err
	}
	reactions, err := srv.store.Reactions(req.Context(), req.UserID(), visible)
	if err != nil {
		return nil, err
	}
	return map[string]any{"posts": reactions}, nil
}

// VisiblePostIDs keeps the IDs of the stored posts that are shown.
func (s *store) VisiblePostIDs(ctx context.Context, ids []string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT post_id FROM xm_post WHERE post_id = ANY($1) AND state = 'visible' ORDER BY post_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// reactFetching reacts to a post, fetching it first when x-mirror does not have
// it yet (カードから、まだ保存していないポストにリアクションしたとき)。カードの中身は
// 使わず、x-mirror が自分で取って保存する。
func (srv *server) reactFetching(ctx context.Context, userID, postID, reaction string, mayFetch bool, now time.Time) error {
	err := srv.store.React(ctx, userID, postID, reaction, now)
	if !errors.Is(err, errNotFound) || !mayFetch {
		return err
	}
	stored, err := srv.store.Post(ctx, postID)
	if err != nil {
		return err
	}
	if stored != nil {
		// 保存していても表示していない (削除・非表示) ポストには付けない。
		return errNotFound
	}
	got, err := srv.poller.FetchForDetail(ctx, postID, now)
	if errors.Is(err, errFetchUnavailable) {
		return plugin.NewCodedStatusError(http.StatusServiceUnavailable, "fetching from X is paused for now", "FETCH_UNAVAILABLE")
	}
	if err != nil {
		return err
	}
	if got == nil {
		return errNotFound
	}
	return srv.store.React(ctx, userID, postID, reaction, now)
}
