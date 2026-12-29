package xmirror

import (
	"context"
	"errors"
	"time"
)

// Xで消えたポストを、こちらでも見せないようにする (#74)。
//
// 保存したポストを、古くなるほど間を空けて確かめる。続けて deletionMisses 回
// 見つからなければ、削除されたとみなしてモデレーター以外に隠し、deletedRetentionDays
// の後に中身を消す。FxTwitter は実在するポストにも一時的に404を返すことがあるので、
// 1回では決めない。
const (
	deletionMisses    = 3
	deletionMissRetry = time.Hour
	// checksPerRun bounds one job (5分ごと)。
	checksPerRun = 10
	// suspiciousAuthors: これだけ違う人のポストがどれも見つからず、1件も取れな
	// かった回は、取得先がおかしいとみなして数えない。
	suspiciousAuthors = 3
	// purgeGrace is how long the last look before the content is emptied may be
	// put off (取得が止まっている・枠が無いとき)。過ぎたら確かめずに消す。
	purgeGrace = 7 * 24 * time.Hour
)

// checkInterval is how long after now a post is checked next, by its age.
func checkInterval(postedAt, now time.Time) time.Duration {
	const day = 24 * time.Hour
	switch age := now.Sub(postedAt); {
	case age < 6*time.Hour:
		return 2 * time.Hour
	case age < day:
		return 6 * time.Hour
	case age < 7*day:
		return day
	case age < 30*day:
		return 7 * day
	}
	return 30 * day
}

type checkedPost struct {
	ID       string
	AuthorID string
	PostedAt time.Time
}

func postIDs(posts []checkedPost) []string {
	ids := make([]string, len(posts))
	for i, p := range posts {
		ids[i] = p.ID
	}
	return ids
}

// MarkAlive records that posts were seen on X without fetching each of them.
//
// 削除されたとみなしていたものは、一覧が古いだけかもしれないので、すぐには戻さず、
// 次の回に1件ずつ確かめる番にする (check_misses = 0 がその印)。
func (s *store) MarkAlive(ctx context.Context, ids []string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	posts, err := s.checkedPosts(ctx, `post_id = ANY($1) AND state = 'visible'`, ids)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE xm_post SET check_misses = 0 WHERE post_id = ANY($1) AND check_misses > 0 AND state = 'visible'`, postIDs(posts)); err != nil {
		return err
	}
	if err := s.ScheduleChecks(ctx, posts, now); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE xm_post SET check_misses = 0, next_check_at = $2 WHERE post_id = ANY($1) AND state = 'deleted'`, ids, now.UTC())
	return err
}

// ScheduleChecks sets when posts are checked next, by their age.
func (s *store) ScheduleChecks(ctx context.Context, posts []checkedPost, now time.Time) error {
	if len(posts) == 0 {
		return nil
	}
	next := make([]time.Time, len(posts))
	for i, p := range posts {
		next[i] = now.Add(checkInterval(p.PostedAt, now)).UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE xm_post p SET next_check_at = v.next FROM unnest($1::text[], $2::timestamptz[]) AS v(id, next) WHERE p.post_id = v.id
	`, postIDs(posts), next)
	return err
}

func (s *store) checkedPosts(ctx context.Context, query string, args ...any) ([]checkedPost, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT post_id, owner_id, posted_at FROM xm_post WHERE `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	var out []checkedPost
	for rows.Next() {
		var p checkedPost
		if err := rows.Scan(&p.ID, &p.AuthorID, &p.PostedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PostsToCheck lists the posts whose turn has come. 見つからなかったことのある
// ものを先にする (削除されたものを早く隠す)。条件は索引 xm_post_check_idx と揃える。
func (s *store) PostsToCheck(ctx context.Context, now time.Time, limit int) ([]checkedPost, error) {
	return s.checkedPosts(ctx, `((state = 'visible' AND NOT content_purged) OR (state = 'deleted' AND check_misses = 0)) AND next_check_at <= $1
		ORDER BY (check_misses > 0) DESC, next_check_at LIMIT $2`, now.UTC(), limit)
}

// PostsToPurge lists the deleted posts whose content is past its time.
func (s *store) PostsToPurge(ctx context.Context, now time.Time, retention time.Duration, limit int) ([]checkedPost, error) {
	return s.checkedPosts(ctx, `state = 'deleted' AND NOT content_purged AND deleted_at <= $1 AND next_check_at <= $2
		ORDER BY deleted_at LIMIT $3`, now.Add(-retention).UTC(), now.UTC(), limit)
}

// PostponeChecks checks posts again after deletionMissRetry, whatever their age.
func (s *store) PostponeChecks(ctx context.Context, posts []checkedPost, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE xm_post SET next_check_at = $2 WHERE post_id = ANY($1)`, postIDs(posts), now.Add(deletionMissRetry).UTC())
	return err
}

// MarkMissing counts one more time that posts were not found on X, and hides
// the ones that reached deletionMisses. 隠した数を返す。
func (s *store) MarkMissing(ctx context.Context, posts []checkedPost, now time.Time) (int64, error) {
	ids := postIDs(posts)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE xm_post SET check_misses = check_misses + 1, next_check_at = $2 WHERE post_id = ANY($1) AND state IN ('visible', 'deleted')
	`, ids, now.Add(deletionMissRetry).UTC()); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE xm_post SET state = 'deleted', deleted_at = $2 WHERE post_id = ANY($1) AND state = 'visible' AND check_misses >= $3
	`, ids, now.UTC(), deletionMisses)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PurgeDeleted empties a deleted post. 行は残すので、このサーバーでの反応の記録と、
// 削除されたことは残る。
func (s *store) PurgeDeleted(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE xm_post SET `+purgeContentSQL+` WHERE post_id = $1 AND state = 'deleted'`, id)
	return err
}

// PurgeOverdue empties every post deleted before a time.
func (s *store) PurgeOverdue(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE xm_post SET `+purgeContentSQL+` WHERE state = 'deleted' AND NOT content_purged AND deleted_at <= $1`, before.UTC())
	return err
}

// recheckStatus asks FxTwitter whether a post is still there and saves it if it
// is. 読んだ件数で課金される X API は使わない。枠は fxtwitter-preview から、いちばん
// 低い優先度で借りる (足りなければ、カードと新しいポストの取得を先にする)。
func (p *poller) recheckStatus(ctx context.Context, id string, now time.Time) error {
	if err := p.borrowGate("recheck", errBudgetExceeded)(ctx); err != nil {
		return err
	}
	got, quote, err := p.client.Status(ctx, id)
	p.record(ctx, sourceFxTwitter, fetchOp{"post", id}, err)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return stop
		}
		return err
	}
	if quote != nil {
		if err := p.store.SavePost(ctx, quote.Author.ID, *quote, false, now); err != nil {
			return err
		}
	}
	return p.store.SavePost(ctx, got.Author.ID, got, false, now)
}

// fetchStopped reports whether nothing more can be fetched now.
func fetchStopped(err error) bool {
	return errors.Is(err, errPaused) || errors.Is(err, errBudgetExceeded) || errors.Is(err, errLenderUnavailable)
}

// CheckDeletions checks the posts whose turn has come, and empties the deleted
// ones whose time is over.
func (p *poller) CheckDeletions(ctx context.Context, now time.Time) error {
	// 期限をとうに過ぎた中身は、取得を止めている設定でも消す。
	if err := p.store.PurgeOverdue(ctx, now.Add(-p.cfg.DeletedRetention-purgeGrace)); err != nil {
		return err
	}
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	due, err := p.store.PostsToCheck(ctx, now, checksPerRun)
	if err != nil {
		return err
	}
	var alive, missing, unclear []checkedPost
	authors := map[string]bool{}
	for _, post := range due {
		err := p.recheckStatus(ctx, post.ID, now)
		if fetchStopped(err) {
			break // 残りは次の回に回す
		}
		switch {
		case err == nil:
			alive = append(alive, post)
		case errorClass(err) == "not_found":
			missing = append(missing, post)
			authors[post.AuthorID] = true
		case errorClass(err) == "internal":
			return err
		default:
			unclear = append(unclear, post)
		}
	}
	if len(alive) == 0 && len(authors) >= suspiciousAuthors {
		p.log.Warn("x-mirror found none of the posts it checked; not counting them as deleted", "posts", len(missing))
		if err := p.store.PostponeChecks(ctx, missing, now); err != nil {
			return err
		}
		missing = nil
	}
	// 取れたものは SavePost が次の時刻を決めるが、取得を止めたアカウントのものなど、
	// 保存しなかったものが同じ時刻のまま残らないよう、ここでも決める。
	if err := p.store.ScheduleChecks(ctx, append(alive, unclear...), now); err != nil {
		return err
	}
	hidden, err := p.store.MarkMissing(ctx, missing, now)
	if err != nil {
		return err
	}
	if hidden > 0 {
		p.log.Info("x-mirror hid posts deleted on X", "count", hidden)
	}
	return p.purgeDeleted(ctx, now)
}

// purgeDeleted empties the deleted posts whose time is over. 中身を消すと戻せない
// ので、その前にもう1度だけ確かめ、Xにあれば表示に戻す (SavePost が戻す)。
func (p *poller) purgeDeleted(ctx context.Context, now time.Time) error {
	due, err := p.store.PostsToPurge(ctx, now, p.cfg.DeletedRetention, checksPerRun)
	if err != nil {
		return err
	}
	for _, post := range due {
		err := p.recheckStatus(ctx, post.ID, now)
		switch {
		case fetchStopped(err):
			return nil
		case err == nil || errorClass(err) == "not_found":
			// 取れていれば SavePost が表示に戻しているので、何も消えない。取得を止めた
			// アカウントのポストは戻らないので、ここで消す。
			if err := p.store.PurgeDeleted(ctx, post.ID); err != nil {
				return err
			}
		case errorClass(err) == "internal":
			return err
		default:
			if err := p.store.PostponeChecks(ctx, []checkedPost{post}, now); err != nil {
				return err
			}
		}
	}
	return nil
}
