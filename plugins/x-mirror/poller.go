package xmirror

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/elythia-network/elythia/plugin"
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
	// x is the X API (xapi.go)。設定が無ければ nil で、使わない。
	x      *xapiClient
	lender lender
	cfg    config
	log    *slog.Logger
	// fallback is nil in production (sharedFeedFallback を使う)。テストは自分の分を持つ。
	fallback *feedFallback
	// notify tells the open timelines that there is something new (#168)。
	// nil なら知らせない (画面からの取得で作る poller と、知らせを見ないテスト)。
	notify func(context.Context) error
}

// timelineEvent is the client event of notify. ログインしている利用者なら誰にでも
// 届くので、中身は付けない。誰の何が増えたかは、画面がタイムラインの API で
// 読み直して知る (見られるものだけが返る)。
const timelineEvent = "timeline"

// tellScreens tells the open screens that a timeline has something new.
// 知らせられなくても、画面が開き直すか間隔で読み直すので失敗にしない。
func (p *poller) tellScreens(ctx context.Context) {
	if p.notify == nil {
		return
	}
	if err := p.notify(ctx); err != nil && !errors.Is(err, plugin.ErrClientEventsUnavailable) {
		p.log.Warn("x-mirror could not tell the screens about new posts", "error", err)
	}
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

// pollFailed records a failed update of an account. 止める合図 (429・枠が無い) は
// そのまま返し、それ以外は記録してログにも出す(DBの記録だけだと気付けない)。
func (p *poller) pollFailed(ctx context.Context, account dueAccount, err error, now time.Time) error {
	if stop := p.handle429(ctx, err); stop != nil {
		return stop
	}
	if errors.Is(err, errBudgetExceeded) || errors.Is(err, errPaused) {
		return err
	}
	p.log.Info("x-mirror could not poll an account", "xUserId", account.XUserID, "handle", account.Handle, "class", errorClass(err))
	return p.store.MarkPolled(ctx, account.XUserID, "", false, nil, errorClass(err), now)
}

// fetchedStatus is a post fetched one by one from a feed, kept until the whole
// feed is known to be the account's.
type fetchedStatus struct {
	post     post
	quote    *post
	index    int    // 一覧の中の位置
	repostID string // 「RT @…」の形なら、リポスト自体のID
}

func (p *poller) pollAccount(ctx context.Context, account dueAccount, now time.Time) error {
	open, err := p.fetchOpen(ctx)
	if err != nil {
		return err
	}
	if !open {
		return errPaused
	}
	ok, err := p.takeBudget(ctx, "feed", now)
	if err != nil {
		return err
	}
	if !ok {
		return errBudgetExceeded
	}
	// フィードはハンドルで引くので、そのハンドルがまだこの人のものかを時々IDで確かめる。
	checked := false
	if account.IdentityChecked == nil || now.Sub(*account.IdentityChecked) >= identityRefresh {
		if err := p.refreshIdentity(ctx, &account, now); err != nil {
			return p.pollFailed(ctx, account, err, now)
		}
		checked = true
	}
	ids, prefetched, quotedByID, err := p.timelineIDs(ctx, account, now)
	if err != nil && errorClass(err) == "not_found" && !checked {
		// ハンドルが無くなった: 改名したかもしれないので、IDで引き直してもう一度。
		before := account.Handle
		if err := p.refreshIdentity(ctx, &account, now); err != nil {
			return p.pollFailed(ctx, account, err, now)
		}
		checked = true
		if account.Handle != before {
			if ok, err := p.takeBudget(ctx, "feed", now); err != nil {
				return err
			} else if !ok {
				return errBudgetExceeded
			}
			ids, prefetched, quotedByID, err = p.timelineIDs(ctx, account, now)
		}
	}
	if err != nil {
		return p.pollFailed(ctx, account, err, now)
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
	own := func(got post) {
		if profile == nil && got.Author.ID == account.XUserID {
			a := got.Author
			profile = &a
		}
	}
	heads, err := p.store.PostHeads(ctx, ids)
	if err != nil {
		return err
	}
	// 今回の一覧のうち、もうタイムラインに出ている数。終わりにもう1度数えて、
	// 増えていれば画面へ知らせる (#168)。途中で失敗しても、そこまでに保存した
	// 分は知らせる (次の回には、もう出ている分になる)。
	shownBefore, err := p.store.ShownEntries(ctx, account.XUserID, ids)
	if err != nil {
		return err
	}
	defer func() {
		shown, err := p.store.ShownEntries(ctx, account.XUserID, ids)
		if err != nil {
			p.log.Warn("x-mirror could not count new posts", "error", err)
		} else if shown > shownBefore {
			p.tellScreens(ctx)
		}
	}()
	// items は一覧の順 (新しい順) に、リポストの時刻を見積もるための手掛かりを持つ。
	items := make([]listItem, len(ids))
	var ownStored, seen []string
	fetched := 0
	stopReason := error(nil)
	var fromFeed []fetchedStatus
	for i, id := range ids {
		// 保存済みのものは取りに行かない。作者が本人でなければ、本人のリポスト
		// (フィードの、元のポストへのリンクの形) として記録する。
		if h, ok := heads[id]; ok {
			// リポスト自体のIDとして記録したもの (自分のポストのリポストも) はリポストで、
			// その時刻を使う。
			item := listItem{postID: h.PostID, created: h.PostedAt, repost: h.RepostID != "" || h.AuthorID != account.XUserID, known: true}
			if at, ok := snowflakeTime(h.RepostID); ok {
				item.repostID, item.exact = h.RepostID, &at
			}
			items[i] = item
			seen = append(seen, h.PostID)
			// 本人のポストが、ほかの購読先のリポストなどで先に (タイムラインの外として)
			// 保存されていたら、本人の一覧に出てきたのでタイムラインに入れる。
			if !item.repost {
				ownStored = append(ownStored, h.PostID)
			}
			continue
		}
		if fetched == p.cfg.NewPostsPerPoll {
			break
		}
		// 返信を含むタイムラインから取った分は、IDで引いた一覧なのでこの人のもの
		// (と、この人のリポスト) で、ポストの中身まで手元にある。status を取りに
		// 行かない (fxtwitter-preview の枠も使わない)。
		if got, ok := prefetched[id]; ok {
			fetched++
			if q, ok := quotedByID[got.QuoteID]; ok {
				if err := p.store.SavePost(ctx, q.Author.ID, q, false, now); err != nil {
					return err
				}
			}
			repost := got.Author.ID != account.XUserID
			if err := p.store.SavePost(ctx, got.Author.ID, got, !repost, now); err != nil {
				return err
			}
			own(got)
			items[i] = listItem{postID: id, created: got.CreatedAt, repost: repost, known: true}
			continue
		}
		got, quote, repostID, err := p.sourceFeedStatus(ctx, id)
		if errors.Is(err, errPaused) || errors.Is(err, errBudgetExceeded) {
			stopReason = err
			break
		}
		if err != nil && errorClass(err) == "internal" {
			return err
		}
		fetched++
		if err != nil {
			if stop := p.handle429(ctx, err); stop != nil {
				stopReason = stop
				break
			}
			p.log.Info("x-mirror skipped a post", "postId", id, "class", errorClass(err))
			continue
		}
		fromFeed = append(fromFeed, fetchedStatus{post: got, quote: quote, index: i, repostID: repostID})
	}
	// ハンドルで引いたフィードに、そのハンドルを名乗る別の人(別のID)のポストが
	// あれば、ハンドルは別の人に渡っている。何も取り込まずにIDで引き直す。
	for _, f := range fromFeed {
		if normalizedScreenName(f.post.Author.ScreenName) == account.Handle && f.post.Author.ID != account.XUserID {
			p.log.Info("x-mirror found another account under the handle", "xUserId", account.XUserID, "handle", account.Handle)
			before := account.Handle
			if !checked {
				if err := p.refreshIdentity(ctx, &account, now); err != nil {
					return p.pollFailed(ctx, account, err, now)
				}
			}
			failure := ""
			if account.Handle == before {
				// IDで引いても同じハンドルだと言われた(取得元の食い違い)。次の回に任せる。
				failure = "handle_mismatch"
			}
			return p.store.MarkPolled(ctx, account.XUserID, "", false, nil, failure, now)
		}
	}
	for _, f := range fromFeed {
		if f.quote != nil {
			if err := p.store.SavePost(ctx, f.quote.Author.ID, *f.quote, false, now); err != nil {
				return err
			}
		}
		// 作者が本人でないもの (元のポストへのリンクの形) と、リポスト自体のIDを
		// 指していたもの (「RT @…」の形) は、本人のリポスト。ポストは作者のものとして保存する。
		repost := f.repostID != "" || f.post.Author.ID != account.XUserID
		if err := p.store.SavePost(ctx, f.post.Author.ID, f.post, !repost, now); err != nil {
			return err
		}
		own(f.post)
		item := listItem{postID: f.post.ID, created: f.post.CreatedAt, repost: repost, known: true}
		if at, ok := snowflakeTime(f.repostID); ok {
			item.repostID, item.exact = f.repostID, &at
		}
		items[f.index] = item
	}
	if err := p.store.MarkInTimeline(ctx, account.XUserID, ownStored); err != nil {
		return err
	}
	// 一覧に載っているポストは、Xにある。1件ずつ確かめに行かずに済ませる (#74)。
	if err := p.store.MarkAlive(ctx, seen, now); err != nil {
		return err
	}
	if err := p.recordReposts(ctx, account.XUserID, items, now); err != nil {
		return err
	}
	// 全部を取り切れなかったときは最新の印を進めない(次の回に同じフィードから続きを取る)。
	if stopReason != nil {
		newest = ""
	}
	if err := p.store.MarkPolled(ctx, account.XUserID, newest, gap, profile, "", now); err != nil {
		return err
	}
	return stopReason
}

// timelineIDs returns the post IDs of an account's timeline, newest first.
//
// まず既定のフィードを使う (ハンドルでしか引けない)。既定が落ちたら (fallbackWorthy)、
// 返信を含むタイムラインをIDで JSON で取り、他人への返信を落として使う。こちらは
// ポストの中身まで返すので、prefetched に入れて status の取得を省く。切り替えた後は
// feedFallbackWindow の間、既定を試さずに返信を含む方だけを使う。
func (p *poller) timelineIDs(ctx context.Context, account dueAccount, now time.Time) (ids []string, prefetched map[string]post, quotedByID map[string]post, err error) {
	fallback := p.feedFallback()
	var primaryErr error
	if !fallback.active(now) {
		ids, err := p.sourceFeed(ctx, account.Handle)
		if err == nil || !fallbackWorthy(errorClass(err)) {
			return ids, nil, nil, err
		}
		primaryErr = err
		p.log.Warn("x-mirror switched to the timeline with replies", "handle", account.Handle, "class", errorClass(err), "for", feedFallbackWindow)
		fallback.start(now)
		// 2回目の取得も、このプラグインのフィードの枠から使う。
		ok, err := p.takeBudget(ctx, "feed", now)
		if err != nil {
			return nil, nil, nil, err
		}
		if !ok {
			return nil, nil, nil, errBudgetExceeded
		}
	}
	posts, quoted, err := p.sourceProfileFeed(ctx, account.XUserID, feedReplies)
	if err != nil {
		// 両方とも落ちたら、記録には既定の方の失敗 (元の原因) を残す。返信を含む方の
		// 404 などを残すと、アカウントが無いように見える。429 は止める合図なので返す。
		if primaryErr != nil && errorClass(err) != "upstream_429" {
			return nil, nil, nil, primaryErr
		}
		return nil, nil, nil, err
	}
	prefetched = map[string]post{}
	for _, got := range ownTimeline(account.XUserID, posts) {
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
	got, quote, err := p.sourceStatus(ctx, id)
	if errors.Is(err, errFetchUnavailable) || errors.Is(err, errPaused) {
		return nil, errFetchUnavailable
	}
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
	if b, err := p.store.BlockedFor(ctx, got.Author.ID, normalizedScreenName(got.Author.ScreenName)); err != nil || b != nil {
		return nil, err
	}
	if quote != nil {
		if err := p.store.SavePost(ctx, quote.Author.ID, *quote, false, now); err != nil {
			return nil, err
		}
	}
	if err := p.store.SavePost(ctx, got.Author.ID, got, false, now); err != nil {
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
	if ok, err := p.spend(ctx, "tree", now); err != nil || !ok {
		return err
	}
	replies, quoted, err := p.sourceConversation(ctx, id)
	if errors.Is(err, errPaused) {
		return nil
	}
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return nil
		}
		p.log.Info("x-mirror could not fetch replies", "postId", id, "class", errorClass(err))
		return p.store.MarkConversation(ctx, id, errorClass(err), now)
	}
	for _, q := range quoted {
		if err := p.store.SavePost(ctx, q.Author.ID, q, false, now); err != nil {
			return err
		}
	}
	for _, r := range replies {
		if err := p.store.SavePost(ctx, r.Author.ID, r, false, now); err != nil {
			return err
		}
	}
	return p.store.MarkConversation(ctx, id, "", now)
}
