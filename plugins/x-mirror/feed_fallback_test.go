package xmirror

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func resetSharedFeedFallback() {
	sharedFeedFallback.mu.Lock()
	defer sharedFeedFallback.mu.Unlock()
	sharedFeedFallback.until = time.Time{}
}

func TestPollFallsBackToTheTimelineWithReplies(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)

	feedURL := "https://fxtwitter.com/alice/feed.xml"
	repliesURL := profileEndpoint + "alice/statuses?count=20&with_replies=1"
	x.status[feedURL] = http.StatusInternalServerError
	x.bodies[repliesURL] = resultsJSON(t,
		statusMap("alice", "2004", "own"),
		statusMap("alice", "2003", "reply to bob", replyTo("bob", "1900")),
		statusMap("alice", "2002", "thread", replyTo("alice", "2000")),
		statusMap("carol", "2001", "reposted by alice", repostedBy("alice")),
		// 返信の返信先として一緒に返る他人のポストは、タイムラインに入れない。
		statusMap("erin", "1950", "replied to by alice"),
		statusMap("alice", "2000", "quote", quoting(statusMap("dave", "950", "quoted"))),
	)
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	posts, err := s.Timeline(ctx, timelineQuery{UserID: "u1", Subscribed: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, sp := range posts {
		ids = append(ids, sp.Post.ID)
	}
	slices.Sort(ids)
	if want := []string{"2000", "2001", "2002", "2004"}; !slices.Equal(ids, want) {
		t.Fatalf("timeline = %v, want %v (replies to others are dropped)", ids, want)
	}
	if q, err := s.Post(ctx, "950"); err != nil || q == nil {
		t.Fatalf("quoted post was not kept: %+v, %v", q, err)
	}
	// 中身まで返る取り方なので、status は取りに行かず、プレビューの枠も借りない。
	if n := x.count(statusEndpoint); n != 0 || len(api.borrowed) != 0 {
		t.Fatalf("status requests = %d, borrowed = %v", n, api.borrowed)
	}
	accounts, _ := s.Accounts(ctx, "approved")
	if accounts[0].LastError != "" {
		t.Fatalf("the fallback poll was recorded as a failure: %+v", accounts[0])
	}
	if subs, _ := s.Subscriptions(ctx, "u1"); len(subs) != 1 || subs[0].FetchFailing {
		t.Fatalf("a working subscription is shown as failing: %+v", subs)
	}

	// 切り替えた後の間は、落ちている既定を試さない。
	soon := now.Add(30 * time.Minute)
	x.bodies[repliesURL] = resultsJSON(t, statusMap("alice", "2005", "newer"))
	if err := p.pollAccount(ctx, dueFor("alice"), soon); err != nil {
		t.Fatal(err)
	}
	if n := x.count(feedURL); n != 1 {
		t.Fatalf("default feed requests while falling back = %d", n)
	}
	if got, _ := s.Post(ctx, "2005"); got == nil {
		t.Fatal("the second fallback poll did not import")
	}

	// 間が過ぎたら、既定に戻してみる。
	later := now.Add(feedFallbackWindow + time.Minute)
	delete(x.status, feedURL)
	x.feeds["alice"] = []string{"2006"}
	x.statuses["2006"] = statusJSON(t, statusMap("alice", "2006", "back to normal"))
	if err := p.pollAccount(ctx, dueFor("alice"), later); err != nil {
		t.Fatal(err)
	}
	if n := x.count(feedURL); n != 2 {
		t.Fatalf("default feed was not tried again: %d", n)
	}
	if got, _ := s.Post(ctx, "2006"); got == nil {
		t.Fatal("the default feed did not import after recovering")
	}
}

func TestPollRecordsFailureWhenBothTimelinesFail(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusInternalServerError
	var logs bytes.Buffer
	p.log = slog.New(slog.NewTextHandler(&logs, nil))
	// with_replies も落ちている (fakeX は登録の無い profile を 404 で返す)。
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	// DBの記録だけだと気付けないので、ログにも出る。
	if !strings.Contains(logs.String(), "x-mirror could not poll an account") || !strings.Contains(logs.String(), "class=upstream_5xx") {
		t.Fatalf("the failure was not logged: %s", logs.String())
	}
	accounts, _ := s.Accounts(ctx, "approved")
	if accounts[0].LastError != "upstream_5xx" {
		t.Fatalf("last error = %q", accounts[0].LastError)
	}
	// 利用者の購読の一覧にも、取れていないことが出る (原因の分類は出さない)。
	subs, err := s.Subscriptions(ctx, "u1")
	if err != nil || len(subs) != 1 || !subs[0].FetchFailing {
		t.Fatalf("subscriptions = %+v, %v", subs, err)
	}
}

func TestPollDoesNotFallBackOnFailuresTheOtherTimelineCannotFix(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusTooManyRequests} {
		x := newFakeX()
		p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		approvedAccount(t, s, "alice", nil, "u1")
		lastActive(t, s, "u1", now)
		x.status["https://fxtwitter.com/alice/feed.xml"] = code
		_ = p.RunDue(context.Background(), now)
		// 404 ではハンドルが変わったかをIDで確かめに行くが、返信を含む方には切り替えない。
		if n := x.count(profileEndpoint + "alice/statuses"); n != 0 || p.feedFallback().active(now) {
			t.Fatalf("status %d switched to the timeline with replies (%d requests)", code, n)
		}
	}
}

func reposted(p post, by string) post {
	p.RepostedByID = by
	return p
}

func TestOwnTimelineDropsOnlyRepliesToOthers(t *testing.T) {
	mk := func(authorID, screenName, id, replyID, replyHandle string) post {
		p := post{ID: id, ReplyToID: replyID, ReplyToHandle: replyHandle}
		p.Author.ID, p.Author.ScreenName = authorID, screenName
		return p
	}
	alice := xid("alice")
	got := ownTimeline(alice, []post{
		mk(alice, "Alice", "1", "", ""),
		mk(alice, "alice", "2", "9", "Bob"),
		mk(alice, "alice", "3", "1", "ALICE"),
		mk(alice, "alice", "4", "8", ""), // 誰宛てか分からない返信は落とす
		// 本人のリポスト (reposted_by が本人) は、他人のポストでも、返信でも残す。
		reposted(mk(xid("bob"), "bob", "5", "7", "carol"), alice),
		// 本人かどうかはIDで決める。改名した後のスレッドの続きは残し、改名した後の
		// 他人への返信は落とす。
		mk(alice, "alice_new", "6", "3", "alice_new"),
		mk(alice, "alice_new", "7", "5", "bob"),
		// 返信先として一緒に返る他人のポストと、別の人のリポストは落とす。本人の名前を
		// 名乗っていても、別の人(別のID)のポストは本人のものではない。
		mk(xid("bob"), "bob", "8", "", ""),
		reposted(mk(xid("carol"), "carol", "9", "", ""), xid("bob")),
		mk("999", "alice", "10", "5", "bob"),
	})
	var ids []string
	for _, p := range got {
		ids = append(ids, p.ID)
	}
	if want := []string{"1", "3", "5", "6"}; !slices.Equal(ids, want) {
		t.Fatalf("own timeline = %v, want %v", ids, want)
	}
}

func TestFallbackWorthyClasses(t *testing.T) {
	for class, want := range map[string]bool{
		"upstream_5xx": true, "upstream_status": true, "content_type": true, "schema": true,
		"upstream_429": false, "not_found": false, "network": false, "read": false,
	} {
		if fallbackWorthy(class) != want {
			t.Errorf("fallbackWorthy(%q) = %v", class, !want)
		}
	}
}

func TestPollersShareTheFallbackInProduction(t *testing.T) {
	a, b := &poller{}, &poller{}
	if a.feedFallback() != sharedFeedFallback || b.feedFallback() != sharedFeedFallback {
		t.Fatal("production pollers do not share the fallback state")
	}
	own := &feedFallback{}
	if (&poller{fallback: own}).feedFallback() != own {
		t.Fatal("a poller's own fallback state is ignored")
	}
	now := time.Now()
	own.start(now)
	if !own.active(now.Add(feedFallbackWindow-time.Second)) || own.active(now.Add(feedFallbackWindow)) {
		t.Fatal("the fallback window is wrong")
	}
}

func TestProfilePostsTabFallsBackToTheTimelineWithReplies(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	postsURL := profileEndpoint + "alice/statuses?count=20"
	x.status[postsURL] = http.StatusInternalServerError
	x.bodies[postsURL+"&with_replies=1"] = resultsJSON(t,
		statusMap("alice", "3010", "own"),
		statusMap("alice", "3009", "reply", replyTo("bob", "3000")),
	)
	if err := p.FetchProfileFeed(ctx, xid("alice"), "alice", feedPosts, now); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ProfileFeedState(ctx, xid("alice"), feedPosts); st == nil || st.LastError != "" {
		t.Fatalf("posts tab state = %+v", st)
	}
	got, err := s.ProfilePosts(ctx, xid("alice"), feedPosts, "", false, 10)
	if err != nil || len(got) != 1 || got[0].Post.ID != "3010" {
		t.Fatalf("posts tab = %+v, %v (the reply must not be listed)", got, err)
	}
	if !p.feedFallback().active(now) {
		t.Fatal("the failure did not switch the timeline")
	}

	// 切り替え中は、既定を試さずに返信を含む方を取る。
	x.status[profileEndpoint+"bob/statuses?count=20"] = http.StatusInternalServerError
	x.bodies[profileEndpoint+"bob/statuses?count=20&with_replies=1"] = resultsJSON(t, statusMap("bob", "4001", "bob"))
	if err := p.FetchProfileFeed(ctx, xid("bob"), "bob", feedPosts, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(profileEndpoint + "bob/statuses?count=20"); n != 1 {
		t.Fatalf("bob requests = %d", n)
	}
}

func TestPollReports429FromTheFallback(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusInternalServerError
	x.status[profileEndpoint+"alice/statuses?count=20&with_replies=1"] = http.StatusTooManyRequests
	_ = p.RunDue(context.Background(), now)
	if len(api.reports) != 1 {
		t.Fatalf("a 429 of the fallback was not reported: %v", api.reports)
	}
}
