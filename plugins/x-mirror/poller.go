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
)

type poller struct {
	store  *store
	client *fxClient
	lender lender
	cfg    config
	log    *slog.Logger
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
	ids, err := p.client.Feed(ctx, account.Handle)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return stop
		}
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

// FetchForDetail fetches one missing post for the detail view.
func (p *poller) FetchForDetail(ctx context.Context, id string, now time.Time) (*post, error) {
	if !p.cfg.ExternalFetchEnabled {
		return nil, nil
	}
	decision, err := p.lender.Borrow(ctx, "interactive")
	if err != nil || !decision.Granted {
		return nil, err
	}
	got, quote, err := p.client.Status(ctx, id)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return nil, nil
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
