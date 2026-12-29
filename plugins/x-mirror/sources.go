package xmirror

import (
	"context"
	"errors"
)

// source is where posts and accounts are read from: FxTwitter (fxClient) か
// X API (xapiClient)。どちらも同じ検査を通した post / profile を返す。
type source interface {
	Feed(ctx context.Context, handle string) ([]string, error)
	FeedStatus(ctx context.Context, id string) (post, *post, string, error)
	Status(ctx context.Context, id string) (post, *post, error)
	Conversation(ctx context.Context, id string) ([]post, []post, error)
	Profile(ctx context.Context, handle string) (profile, error)
	ProfileByID(ctx context.Context, xUserID string) (profile, error)
	ProfileFeed(ctx context.Context, xUserID string, feed profileFeed) ([]post, []post, error)
}

var (
	_ source = (*fxClient)(nil)
	_ source = (*xapiClient)(nil)
)

// failoverWorthy reports whether another source may succeed where err failed.
// 無い・形が違う入力は、どこに聞いても同じなので聞き直さない。DBの失敗なども同じ。
func failoverWorthy(err error) bool {
	switch errorClass(err) {
	case "not_found", "invalid_id", "invalid_handle", "internal":
		return false
	}
	return true
}

// xReady reports whether the X API can be used now.
func (p *poller) xReady(ctx context.Context) bool { return p.x.ready(ctx) }

// pausedGate lets FxTwitter be used unless the lender paused it (429 の後)。
func (p *poller) pausedGate(ctx context.Context) error {
	paused, err := p.lender.Paused(ctx)
	if err != nil {
		return err
	}
	if paused {
		return errPaused
	}
	return nil
}

// borrowGate takes one from the lender's budget before FxTwitter is used.
// 借りられなければ denied を返す (止まっているなら errPaused)。
func (p *poller) borrowGate(reason string, denied error) func(context.Context) error {
	return func(ctx context.Context) error {
		decision, err := p.lender.Borrow(ctx, reason)
		if err != nil {
			return err
		}
		if !decision.Granted {
			if decision.Reason == "paused" && denied == errBudgetExceeded {
				return errPaused
			}
			return denied
		}
		return nil
	}
}

// viaSources reads through FxTwitter and the X API in the configured order.
//
// xApiMode が fallback なら FxTwitter を先に、primary なら X API を先に使う。
// FxTwitter は gate (fxtwitter-preview の枠と停止) を通ったときだけ使い、X API は
// 設定があり、休んでおらず、今月の上限に達していないときだけ使う。
// 両方とも失敗したら FxTwitter の失敗を返す (429 は呼び出し側が報告する)。
// FxTwitter の 429 の後に X API で取れたときは、ここで 429 を報告する。
//
// 取得先に聞くたびに、結果を op と一緒に記録する (#138)。
func viaSources[T any](ctx context.Context, p *poller, op fetchOp, gate func(context.Context) error, read func(source) (T, error)) (T, error) {
	var zero T
	call := func(s source) (T, error) {
		name := sourceFxTwitter
		if _, ok := s.(*xapiClient); ok {
			name = sourceXAPI
		}
		got, err := read(s)
		p.record(ctx, name, op, err)
		return got, err
	}
	xTried := false
	if p.cfg.XAPI.Mode == "primary" && p.xReady(ctx) {
		got, err := call(p.x)
		if err == nil || !failoverWorthy(err) {
			return got, err
		}
		xTried = true
		p.log.Info("x-mirror falls back to FxTwitter", "class", errorClass(err))
	}
	if gateErr := gate(ctx); gateErr != nil {
		if xTried || !p.xReady(ctx) {
			return zero, gateErr
		}
		// FxTwitter を使えない間に X API も一時的に失敗したら、取りに行けない
		// (止まっている・枠が無い) のと同じに扱う。無い (404) はそのまま返す。
		got, err := call(p.x)
		if err != nil && failoverWorthy(err) {
			p.log.Info("x-mirror could not read from the X API", "class", errorClass(err))
			return zero, gateErr
		}
		return got, err
	}
	got, err := call(p.client)
	if err == nil || !failoverWorthy(err) || xTried || !p.xReady(ctx) {
		return got, err
	}
	xGot, xErr := call(p.x)
	if xErr != nil {
		p.log.Info("x-mirror could not read from the X API either", "class", errorClass(xErr))
		return got, err
	}
	_ = p.handle429(ctx, err)
	return xGot, nil
}

// pair and triple carry several results through viaSources.
type pair[A, B any] struct {
	a A
	b B
}

type triple[A, B, C any] struct {
	a A
	b B
	c C
}

func (p *poller) sourceFeed(ctx context.Context, handle string) ([]string, error) {
	return viaSources(ctx, p, fetchOp{"feed", handle}, p.pausedGate, func(s source) ([]string, error) { return s.Feed(ctx, handle) })
}

// sourceFeedStatus reads a post found in a feed. X API のフィードで読んだ
// ポストは、どちらにも聞かずにそのまま使う (課金を2回にしない)。
func (p *poller) sourceFeedStatus(ctx context.Context, id string) (post, *post, string, error) {
	if p.x != nil {
		if got, quote, repostID, ok := p.x.cachedStatus(id); ok {
			return got, quote, repostID, nil
		}
	}
	r, err := viaSources(ctx, p, fetchOp{"post", id}, p.borrowGate("poll", errBudgetExceeded), func(s source) (triple[post, *post, string], error) {
		a, b, c, err := s.FeedStatus(ctx, id)
		return triple[post, *post, string]{a, b, c}, err
	})
	return r.a, r.b, r.c, err
}

func (p *poller) sourceStatus(ctx context.Context, id string) (post, *post, error) {
	r, err := viaSources(ctx, p, fetchOp{"post", id}, p.borrowGate("interactive", errFetchUnavailable), func(s source) (pair[post, *post], error) {
		a, b, err := s.Status(ctx, id)
		return pair[post, *post]{a, b}, err
	})
	return r.a, r.b, err
}

func (p *poller) sourceConversation(ctx context.Context, id string) ([]post, []post, error) {
	r, err := viaSources(ctx, p, fetchOp{"replies", id}, p.pausedGate, func(s source) (pair[[]post, []post], error) {
		a, b, err := s.Conversation(ctx, id)
		return pair[[]post, []post]{a, b}, err
	})
	return r.a, r.b, err
}

func (p *poller) sourceProfile(ctx context.Context, handle string) (profile, error) {
	return viaSources(ctx, p, fetchOp{"profile", handle}, p.pausedGate, func(s source) (profile, error) { return s.Profile(ctx, handle) })
}

func (p *poller) sourceProfileByID(ctx context.Context, xUserID string) (profile, error) {
	return viaSources(ctx, p, fetchOp{"profile", xUserID}, p.pausedGate, func(s source) (profile, error) { return s.ProfileByID(ctx, xUserID) })
}

func (p *poller) sourceProfileFeed(ctx context.Context, xUserID string, feed profileFeed) ([]post, []post, error) {
	r, err := viaSources(ctx, p, fetchOp{"timeline", xUserID}, p.pausedGate, func(s source) (pair[[]post, []post], error) {
		a, b, err := s.ProfileFeed(ctx, xUserID, feed)
		return pair[[]post, []post]{a, b}, err
	})
	return r.a, r.b, err
}

// fetchOpen reports whether some source can be used now (止まっていても X API が
// 使えれば取りに行ける)。
func (p *poller) fetchOpen(ctx context.Context) (bool, error) {
	err := p.pausedGate(ctx)
	if errors.Is(err, errPaused) {
		return p.xReady(ctx), nil
	}
	return err == nil, err
}
