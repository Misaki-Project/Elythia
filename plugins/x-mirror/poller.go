package xmirror

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

var (
	errPaused         = errors.New("fetching is paused")
	errBudgetExceeded = errors.New("fetch budget exceeded")
	// errFetchUnavailable means the post could not be fetched now but may be
	// later (止まっている・枠が無い)。削除されたポストと区別して、画面で一時的な
	// ことを伝える。
	errFetchUnavailable = errors.New("fetching is unavailable right now")
)

type poller struct {
	store  *store
	client *fxClient
	lender lender
	cfg    config
	log    *slog.Logger
	// fallback is nil in production (sharedFeedFallback を使う)。テストは自分の分を持つ。
	fallback *feedFallback
}

// newerID compares two status IDs as numbers without parsing them.
func newerID(a, b string) bool {
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return a > b
}

// RunDue updates the accounts whose turn has come.
func (p *poller) RunDue(ctx context.Context, now time.Time) error {
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	cfg, err := p.store.Settings(ctx)
	if err != nil {
		return err
	}
	due, err := p.store.DueAccounts(ctx, cfg, now, p.cfg.PollAccountsPerRun)
	if err != nil {
		return err
	}
	for _, account := range due {
		err := p.pollAccount(ctx, account, now)
		if errors.Is(err, errPaused) || errors.Is(err, errBudgetExceeded) || errors.Is(err, errLenderUnavailable) {
			// 残りは次の回に回す。止まっている間に叩き続けない。
			p.log.Info("x-mirror update stopped", "reason", err.Error())
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *poller) handle429(ctx context.Context, err error) error {
	var fe *fetchError
	if errors.As(err, &fe) && fe.class == "upstream_429" {
		if reportErr := p.lender.Report429(ctx, fe.retryAfter); reportErr != nil {
			p.log.Warn("could not report 429 to the lender", "error", reportErr)
		}
		return errPaused
	}
	return nil
}

func (p *poller) pollAccount(ctx context.Context, account dueAccount, now time.Time) error {
	paused, err := p.lender.Paused(ctx)
	if err != nil {
		return err
	}
	if paused {
		return errPaused
	}
	ok, err := p.store.TakeBudget(ctx, "feed", p.cfg.FeedPerHour, now)
	if err != nil {
		return err
	}
	if !ok {
		return errBudgetExceeded
	}
	ids, prefetched, quotedByID, err := p.timelineIDs(ctx, account.Handle, now)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return stop
		}
		if errors.Is(err, errBudgetExceeded) {
			return err
		}
		// 失敗はDBの記録だけだと気付けないので、ログにも出す。
		p.log.Info("x-mirror could not poll an account", "handle", account.Handle, "class", errorClass(err))
		return p.store.MarkPolled(ctx, account.Handle, "", false, nil, errorClass(err), now)
	}
	newest := ""
	for _, id := range ids {
		if newest == "" || newerID(id, newest) {
			newest = id
		}
	}
	// 前回の最新が今回のフィードに無く、全部がそれより新しければ、間を取りこぼしている。
	gap := account.LastSeenPostID != "" && len(ids) > 0 && !contains(ids, account.LastSeenPostID)
	for _, id := range ids {
		if !newerID(id, account.LastSeenPostID) {
			gap = false
			break
		}
	}

	var profile *author
	fetched := 0
	stopReason := error(nil)
	for _, id := range ids {
		if fetched == p.cfg.NewPostsPerPoll {
			break
		}
		exists, err := p.store.HasPost(ctx, id)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		// 返信を含むタイムラインから取った分は、ポストの中身まで手元にあるので、
		// status を取りに行かない (fxtwitter-preview の枠も使わない)。
		if got, ok := prefetched[id]; ok {
			fetched++
			if q, ok := quotedByID[got.QuoteID]; ok {
				if err := p.store.SavePost(ctx, normalizedScreenName(q.Author.ScreenName), q, false, now); err != nil {
					return err
				}
			}
			if err := p.store.SavePost(ctx, account.Handle, got, true, now); err != nil {
				return err
			}
			if profile == nil && normalizedScreenName(got.Author.ScreenName) == account.Handle {
				a := got.Author
				profile = &a
			}
			continue
		}
		decision, err := p.lender.Borrow(ctx, "poll")
		if err != nil {
			return err
		}
		if !decision.Granted {
			if decision.Reason == "paused" {
				stopReason = errPaused
			} else {
				stopReason = errBudgetExceeded
			}
			break
		}
		fetched++
		got, quote, err := p.client.Status(ctx, id)
		if err != nil {
			if stop := p.handle429(ctx, err); stop != nil {
				stopReason = stop
				break
			}
			p.log.Info("x-mirror skipped a post", "postId", id, "class", errorClass(err))
			continue
		}
		if quote != nil {
			if err := p.store.SavePost(ctx, normalizedScreenName(quote.Author.ScreenName), *quote, false, now); err != nil {
				return err
			}
		}
		if err := p.store.SavePost(ctx, account.Handle, got, true, now); err != nil {
			return err
		}
		if profile == nil && normalizedScreenName(got.Author.ScreenName) == account.Handle {
			a := got.Author
			profile = &a
		}
	}
	// 全部を取り切れなかったときは最新の印を進めない(次の回に同じフィードから続きを取る)。
	if stopReason != nil {
		newest = ""
	}
	if err := p.store.MarkPolled(ctx, account.Handle, newest, gap, profile, "", now); err != nil {
		return err
	}
	return stopReason
}

// timelineIDs returns the post IDs of an account's timeline, newest first.
//
// まず既定のフィードを使う。既定が落ちたら (fallbackWorthy)、返信を含むタイムラインを
// JSON で取り、他人への返信を落として使う。こちらはポストの中身まで返すので、
// prefetched に入れて status の取得を省く。切り替えた後は feedFallbackWindow の間、
// 既定を試さずに返信を含む方だけを使う。
func (p *poller) timelineIDs(ctx context.Context, handle string, now time.Time) (ids []string, prefetched map[string]post, quotedByID map[string]post, err error) {
	fallback := p.feedFallback()
	var primaryErr error
	if !fallback.active(now) {
		ids, err := p.client.Feed(ctx, handle)
		if err == nil || !fallbackWorthy(errorClass(err)) {
			return ids, nil, nil, err
		}
		primaryErr = err
		p.log.Warn("x-mirror switched to the timeline with replies", "handle", handle, "class", errorClass(err), "for", feedFallbackWindow)
		fallback.start(now)
		// 2回目の取得も、このプラグインのフィードの枠から使う。
		ok, err := p.store.TakeBudget(ctx, "feed", p.cfg.FeedPerHour, now)
		if err != nil {
			return nil, nil, nil, err
		}
		if !ok {
			return nil, nil, nil, errBudgetExceeded
		}
	}
	posts, quoted, err := p.client.ProfileFeed(ctx, handle, feedReplies)
	if err != nil {
		// 両方とも落ちたら、記録には既定の方の失敗 (元の原因) を残す。返信を含む方の
		// 404 などを残すと、アカウントが無いように見える。429 は止める合図なので返す。
		if primaryErr != nil && errorClass(err) != "upstream_429" {
			return nil, nil, nil, primaryErr
		}
		return nil, nil, nil, err
	}
	prefetched = map[string]post{}
	for _, got := range ownTimeline(handle, posts) {
		ids = append(ids, got.ID)
		prefetched[got.ID] = got
	}
	quotedByID = map[string]post{}
	for _, q := range quoted {
		quotedByID[q.ID] = q
	}
	return ids, prefetched, quotedByID, nil
}

// FetchForDetail fetches one missing post for the detail view.
func (p *poller) FetchForDetail(ctx context.Context, id string, now time.Time) (*post, error) {
	if !p.cfg.ExternalFetchEnabled {
		return nil, nil
	}
	decision, err := p.lender.Borrow(ctx, "interactive")
	if err != nil {
		return nil, err
	}
	if !decision.Granted {
		return nil, errFetchUnavailable
	}
	got, quote, err := p.client.Status(ctx, id)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return nil, errFetchUnavailable
		}
		if errorClass(err) == "not_found" {
			return nil, nil
		}
		return nil, err
	}
	// 作者は取ってみるまで分からない。取得を止めたアカウントなら、保存も表示もしない。
	if b, err := p.store.Blocked(ctx, normalizedScreenName(got.Author.ScreenName)); err != nil || b != nil {
		return nil, err
	}
	if quote != nil {
		if err := p.store.SavePost(ctx, normalizedScreenName(quote.Author.ScreenName), *quote, false, now); err != nil {
			return nil, err
		}
	}
	if err := p.store.SavePost(ctx, normalizedScreenName(got.Author.ScreenName), got, false, now); err != nil {
		return nil, err
	}
	return &got, nil
}

// conversationRefresh is how long fetched replies are reused before fetching again.
const conversationRefresh = 30 * time.Minute

// FetchConversation fetches the X-side replies of a post for the detail view.
// 取り直しの間隔の内なら取りに行かない。取りに行けなかったとき(止まっている・枠が無い)は
// 何もせずに戻り、手元にある分だけを出す。
func (p *poller) FetchConversation(ctx context.Context, id string, now time.Time) error {
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	last, err := p.store.Conversation(ctx, id)
	if err != nil {
		return err
	}
	if last != nil && now.Sub(last.FetchedAt) < conversationRefresh {
		return nil
	}
	paused, err := p.lender.Paused(ctx)
	if err != nil || paused {
		return err
	}
	ok, err := p.store.TakeBudget(ctx, "tree", p.cfg.TreePerHour, now)
	if err != nil || !ok {
		return err
	}
	replies, quoted, err := p.client.Conversation(ctx, id)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return nil
		}
		p.log.Info("x-mirror could not fetch replies", "postId", id, "class", errorClass(err))
		return p.store.MarkConversation(ctx, id, errorClass(err), now)
	}
	for _, q := range quoted {
		if err := p.store.SavePost(ctx, normalizedScreenName(q.Author.ScreenName), q, false, now); err != nil {
			return err
		}
	}
	for _, r := range replies {
		if err := p.store.SavePost(ctx, normalizedScreenName(r.Author.ScreenName), r, false, now); err != nil {
			return err
		}
	}
	return p.store.MarkConversation(ctx, id, "", now)
}
