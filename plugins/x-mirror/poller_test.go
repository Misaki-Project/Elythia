package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
)

func TestParseFeedReadsRSSAndAtom(t *testing.T) {
	rss := `<rss><channel>
		<item><link>https://x.com/alice/status/300</link></item>
		<item><guid>https://x.com/alice/statuses/200</guid><link>https://example.test/no-status</link></item>
		<item><link>https://x.com/alice/status/300</link></item>
		<item><link>https://x.com/alice</link></item>
	</channel></rss>`
	ids, err := parseFeed([]byte(rss))
	if err != nil || len(ids) != 2 || ids[0] != "300" || ids[1] != "200" {
		t.Fatalf("rss = %v, %v", ids, err)
	}
	atom := `<feed xmlns="http://www.w3.org/2005/Atom">
		<entry><id>tag:x,1</id><link href="https://x.com/bob/status/55"/></entry>
		<entry><id>https://x.com/bob/status/44</id></entry>
	</feed>`
	ids, err = parseFeed([]byte(atom))
	if err != nil || len(ids) != 2 || ids[0] != "55" || ids[1] != "44" {
		t.Fatalf("atom = %v, %v", ids, err)
	}
	if _, err := parseFeed([]byte("<rss><channel><item>")); err == nil {
		t.Fatal("broken feed was accepted")
	}
}

func TestToPostNarrowsAndValidates(t *testing.T) {
	var st fxStatus
	raw, _ := json.Marshal(statusMap("Alice", "1234", "hello", replyTo("bob", "1200"), withPhoto, quoting(statusMap("carol", "1100", "q"))))
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	st.Media.Videos = append(st.Media.Videos, fxvideo.Video{ThumbnailURL: "https://evil.example/t.jpg", URL: "https://evil.example/v.mp4", Duration: 12.3})
	p, err := st.toPost("1234", testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if p.URL != "https://x.com/Alice/status/1234" || p.ReplyToID != "1200" || p.ReplyToHandle != "bob" || p.QuoteID != "1100" ||
		len(p.Photos) != 1 || !p.HasVideo || p.VideoThumb != "" || p.VideoSource != "" || p.VideoDurationMS != 12300 || p.Counts.Quotes != 4 {
		t.Fatalf("post = %+v", p)
	}
	if _, err := st.toPost("9999", testHosts); err == nil {
		t.Fatal("mismatched id was accepted")
	}

	obj := fxStatus{ReplyingTo: json.RawMessage(`{"screen_name":"dan","status":"777"}`)}
	if id, h := obj.replyTarget(); id != "777" || h != "dan" {
		t.Fatalf("object reply target = %s %s", id, h)
	}
	bad := fxStatus{ReplyingTo: json.RawMessage(`"not a handle!"`), ReplyingToStatus: json.RawMessage(`"abc"`)}
	if id, h := bad.replyTarget(); id != "" || h != "" {
		t.Fatalf("invalid reply target = %q %q", id, h)
	}

	for name, mutate := range map[string]func(*fxStatus){
		"no timestamp":   func(s *fxStatus) { s.CreatedTimestamp = 0 },
		"invalid author": func(s *fxStatus) { s.Author.ScreenName = "bad name" },
		"invalid text":   func(s *fxStatus) { s.Text = string([]byte{0xff}) },
	} {
		t.Run(name, func(t *testing.T) {
			copy := st
			mutate(&copy)
			if _, err := copy.toPost("1234", testHosts); err == nil {
				t.Fatal("invalid status was accepted")
			}
		})
	}
	if got := truncate("あいう", 4); got != "あ" {
		t.Fatalf("truncate = %q", got)
	}
}

func TestClientClassifiesFailures(t *testing.T) {
	x := newFakeX()
	cfg := testCfg()
	c := newFxClient(x.client(), cfg)
	ctx := context.Background()
	x.status[statusEndpoint+"429"] = http.StatusTooManyRequests
	x.status[statusEndpoint+"500"] = http.StatusInternalServerError
	x.status[statusEndpoint+"302"] = http.StatusFound
	cases := map[string]string{"429": "upstream_429", "500": "upstream_5xx", "302": "upstream_status", "404": "not_found", "x": "invalid_id"}
	for id, class := range cases {
		_, _, err := c.Status(ctx, id)
		if errorClass(err) != class {
			t.Fatalf("status %s class = %s, want %s", id, errorClass(err), class)
		}
	}
	var fe *fetchError
	_, _, err := c.Status(ctx, "429")
	if !errors.As(err, &fe) || fe.retryAfter != 2*time.Minute {
		t.Fatalf("retry-after = %+v", err)
	}
	x.statuses["55"] = `{"code":200}`
	if _, _, err := c.Status(ctx, "55"); errorClass(err) != "schema" {
		t.Fatalf("missing status = %v", err)
	}
	if errorClass(errors.New("plain")) != "internal" {
		t.Fatal("plain error class")
	}

	small := cfg
	small.MaxResponseBytes = 10
	x.statuses["66"] = statusJSON(t, statusMap("alice", "66", "long enough body"))
	if _, _, err := newFxClient(x.client(), small).Status(ctx, "66"); errorClass(err) != "response_too_large" {
		t.Fatalf("large body = %v", err)
	}
	wrongType := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(200, "text/html", "<html>"), nil
	})}
	if _, _, err := newFxClient(wrongType, cfg).Status(ctx, "77"); errorClass(err) != "content_type" {
		t.Fatalf("content type = %v", err)
	}
	broken := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("offline")
	})}
	if _, err := newFxClient(broken, cfg).Feed(ctx, "alice"); errorClass(err) != "network" {
		t.Fatalf("network = %v", err)
	}
}

// dueFor is an account due for an update whose handle was just checked by ID
// (approvedAccount と同じく、確かめた時刻は実際の今)。
func dueFor(handle string) dueAccount {
	checked := time.Now()
	return dueAccount{XUserID: xid(handle), Handle: handle, IdentityChecked: &checked}
}

func newTestPoller(t *testing.T, x *fakeX, api *fakeAPI) (*poller, *store) {
	t.Helper()
	s := newStore(migratedDB(t))
	cfg := testCfg()
	return &poller{store: s, client: newFxClient(x.client(), cfg), lender: lender{api: api, name: lenderPlugin}, cfg: cfg, log: slog.Default(), fallback: &feedFallback{}}, s
}

func TestPollFetchesOnlyNewPostsAndSharesQuotes(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)

	x.feeds["alice"] = []string{"1003", "1002", "1001"}
	x.statuses["1003"] = statusJSON(t, statusMap("bob", "1003", "repost by alice"))
	x.statuses["1002"] = statusJSON(t, statusMap("alice", "1002", "with quote", quoting(statusMap("carol", "900", "quoted"))))
	x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "first"))
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n := x.count(statusEndpoint); n != 3 {
		t.Fatalf("status requests = %d", n)
	}
	posts, err := s.Timeline(ctx, timelineQuery{UserID: "u1", Subscribed: true, Limit: 10})
	if err != nil || len(posts) != 3 {
		t.Fatalf("timeline = %+v, %v", posts, err)
	}
	if q, err := s.Post(ctx, "900"); err != nil || q == nil {
		t.Fatalf("quoted post was not kept: %+v, %v", q, err)
	}
	if all, _ := s.Timeline(ctx, timelineQuery{UserID: "u1", Limit: 10}); len(all) != 3 {
		t.Fatalf("quote leaked into the timeline: %d", len(all))
	}
	accounts, _ := s.Accounts(ctx, "approved")
	if accounts[0].DisplayName != "ALICE" || accounts[0].GapDetected != nil {
		t.Fatalf("account = %+v", accounts[0])
	}
	for _, b := range api.borrowed {
		if b != "poll" {
			t.Fatalf("borrowed %v", api.borrowed)
		}
	}

	// 次の回は新しいものだけを取る。間が空けば取りこぼしとして記録する。
	x.feeds["alice"] = []string{"1005", "1004"}
	x.statuses["1005"] = statusJSON(t, statusMap("alice", "1005", "new"))
	x.statuses["1004"] = statusJSON(t, statusMap("alice", "1004", "new"))
	later := now.Add(2 * time.Hour)
	lastActive(t, s, "u1", later)
	if err := p.RunDue(ctx, later); err != nil {
		t.Fatal(err)
	}
	if n := x.count(statusEndpoint); n != 5 {
		t.Fatalf("status requests after the second poll = %d", n)
	}
	accounts, _ = s.Accounts(ctx, "approved")
	if accounts[0].GapDetected == nil {
		t.Fatalf("gap was not detected: %+v", accounts[0])
	}
}

func TestPollStopsWhenPausedOrOutOfBudget(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: 1}
	p, s := newTestPoller(t, x, api)
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	approvedAccount(t, s, "bob", nil, "u1")
	lastActive(t, s, "u1", now)
	x.feeds["alice"] = []string{"1002", "1001"}
	x.feeds["bob"] = []string{"2001"}
	for _, id := range []string{"1002", "1001"} {
		x.statuses[id] = statusJSON(t, statusMap("alice", id, "a"))
	}
	x.statuses["2001"] = statusJSON(t, statusMap("bob", "2001", "b"))

	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	// 1件しか借りられないので、1件取って残りは次の回に回す。最新の印も進めない。
	if n := x.count(statusEndpoint); n != 1 {
		t.Fatalf("status requests = %d", n)
	}
	accounts, _ := s.Accounts(ctx, "approved")
	for _, a := range accounts {
		if a.Handle == "alice" && a.LastPolledAt == nil {
			t.Fatalf("alice was not marked: %+v", a)
		}
	}
	var lastSeen *string
	if err := s.db.QueryRow(`SELECT last_seen_post_id FROM xm_account WHERE handle = 'alice'`).Scan(&lastSeen); err != nil || lastSeen != nil {
		t.Fatalf("last seen advanced = %v, %v", lastSeen, err)
	}
	if x.count("https://fxtwitter.com/bob") != 0 {
		t.Fatal("bob was polled after the budget ran out")
	}

	api.paused = true
	feeds := x.count("https://fxtwitter.com/")
	lastActive(t, s, "u1", now.Add(3*time.Hour))
	if err := p.RunDue(ctx, now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if x.count("https://fxtwitter.com/") != feeds {
		t.Fatal("feed was fetched while paused")
	}

	api.paused = false
	api.lendErr = errors.New("preview disabled")
	if err := p.RunDue(ctx, now.Add(4*time.Hour)); err != nil {
		t.Fatalf("missing lender should only stop the run: %v", err)
	}
}

func TestPollReports429AndStops(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	x.feeds["alice"] = []string{"1001"}
	x.status[statusEndpoint+"1001"] = http.StatusTooManyRequests
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	if len(api.reports) != 1 || api.reports[0] != 120 {
		t.Fatalf("reports = %v", api.reports)
	}

	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusTooManyRequests
	lastActive(t, s, "u1", now.Add(3*time.Hour))
	if err := p.RunDue(ctx, now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(api.reports) != 2 {
		t.Fatalf("feed 429 was not reported: %v", api.reports)
	}

	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusInternalServerError
	lastActive(t, s, "u1", now.Add(6*time.Hour))
	if err := p.RunDue(ctx, now.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	accounts, _ := s.Accounts(ctx, "approved")
	if accounts[0].LastError != "upstream_5xx" {
		t.Fatalf("feed failure was not recorded: %+v", accounts[0])
	}
}

func TestPollDoesNothingWhenExternalFetchIsDisabled(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	p.cfg.ExternalFetchEnabled = false
	approvedAccount(t, s, "alice", nil, "u1")
	if err := p.RunDue(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(x.requests) != 0 {
		t.Fatalf("requests = %v", x.requests)
	}
	if got, err := p.FetchForDetail(context.Background(), "1001", time.Now()); err != nil || got != nil {
		t.Fatalf("detail fetch = %+v, %v", got, err)
	}
}

func TestNewerIDComparesNumerically(t *testing.T) {
	if !newerID("1000", "999") || newerID("999", "1000") || !newerID("1001", "1000") || newerID("1000", "1000") {
		t.Fatal("newerID")
	}
}

func TestConversationParsesDirectReplies(t *testing.T) {
	x := newFakeX()
	cfg := testCfg()
	c := newFxClient(x.client(), cfg)
	ctx := context.Background()
	q := statusMap("dave", "700", "quoted")
	x.convs["1001"] = conversationJSON(t,
		statusMap("bob", "2001", "reply a", replyTo("alice", "1001"), quoting(q)),
		statusMap("carol", "2002", "reply without target"),
		statusMap("erin", "2003", "deeper reply", replyTo("bob", "2001")),
		func() map[string]any {
			// 中身がそろっていても、tombstone の印が付いたものは読まない。
			m := statusMap("frank", "2005", "tombstoned", replyTo("alice", "1001"))
			m["type"] = "tombstone"
			return m
		}(),
		map[string]any{"type": "status", "id": "2004", "text": "bad", "created_timestamp": 1, "author": map[string]any{"screen_name": "no spaces allowed"}},
	)
	replies, quoted, err := c.Conversation(ctx, "1001")
	if err != nil {
		t.Fatal(err)
	}
	if len(replies) != 2 || replies[0].ID != "2001" || replies[1].ID != "2002" || replies[1].ReplyToID != "1001" {
		t.Fatalf("replies = %+v", replies)
	}
	if len(quoted) != 1 || quoted[0].ID != "700" {
		t.Fatalf("quoted = %+v", quoted)
	}

	many := make([]map[string]any, 0, maxConversationReplies+5)
	for i := range maxConversationReplies + 5 {
		many = append(many, statusMap("bob", fmt.Sprintf("3%03d", i), "r", replyTo("alice", "1002")))
	}
	x.convs["1002"] = conversationJSON(t, many...)
	if replies, _, err := c.Conversation(ctx, "1002"); err != nil || len(replies) != maxConversationReplies {
		t.Fatalf("capped = %d, %v", len(replies), err)
	}

	x.convs["1003"] = `{"code":200,"thread":[]}`
	if _, _, err := c.Conversation(ctx, "1003"); errorClass(err) != "schema" {
		t.Fatalf("missing replies = %v", err)
	}
	if _, _, err := c.Conversation(ctx, "1004"); errorClass(err) != "not_found" {
		t.Fatalf("not found = %v", err)
	}
	if _, _, err := c.Conversation(ctx, "x"); errorClass(err) != "invalid_id" {
		t.Fatalf("invalid id = %v", err)
	}
}

func TestFetchConversationRespectsRefreshPauseAndBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	x.convs["1001"] = conversationJSON(t, statusMap("bob", "2001", "reply", replyTo("alice", "1001"), quoting(statusMap("dave", "700", "q"))))

	if err := p.FetchConversation(ctx, "1001", now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Post(ctx, "2001"); got == nil || got.Post.ReplyToID != "1001" {
		t.Fatalf("reply not saved: %+v", got)
	}
	if got, _ := s.Post(ctx, "700"); got == nil {
		t.Fatal("quote inside a reply was not saved")
	}
	if st, _ := s.Conversation(ctx, "1001"); st == nil || st.LastError != "" {
		t.Fatalf("state = %+v", st)
	}
	// 取り直しの間隔の内は取りに行かない。
	if err := p.FetchConversation(ctx, "1001", now.Add(conversationRefresh-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(conversationEndpoint); n != 1 {
		t.Fatalf("requests within refresh = %d", n)
	}
	if err := p.FetchConversation(ctx, "1001", now.Add(conversationRefresh)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(conversationEndpoint); n != 2 {
		t.Fatalf("requests after refresh = %d", n)
	}

	// 止まっている間と、枠が尽きたときは取りに行かず、記録もしない。
	api.paused = true
	if err := p.FetchConversation(ctx, "1002", now); err != nil {
		t.Fatal(err)
	}
	api.paused = false
	p.cfg.TreePerHour = 0
	if err := p.FetchConversation(ctx, "1002", now); err != nil {
		t.Fatal(err)
	}
	if n := x.count(conversationEndpoint + "1002"); n != 0 {
		t.Fatalf("fetched while paused or out of budget: %d", n)
	}
	if st, _ := s.Conversation(ctx, "1002"); st != nil {
		t.Fatalf("state recorded without a fetch: %+v", st)
	}
	p.cfg.TreePerHour = 10

	// 取れなかったことは記録し、429は報告して記録しない。
	if err := p.FetchConversation(ctx, "1003", now); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Conversation(ctx, "1003"); st == nil || st.LastError != "not_found" {
		t.Fatalf("404 state = %+v", st)
	}
	x.status[conversationEndpoint+"1005"] = http.StatusTooManyRequests
	if err := p.FetchConversation(ctx, "1005", now); err != nil {
		t.Fatal(err)
	}
	if len(api.reports) != 1 || api.reports[0] != 120 {
		t.Fatalf("429 reports = %v", api.reports)
	}
	if st, _ := s.Conversation(ctx, "1005"); st != nil {
		t.Fatalf("429 was recorded as fetched: %+v", st)
	}

	p.cfg.ExternalFetchEnabled = false
	if err := p.FetchConversation(ctx, "1006", now); err != nil {
		t.Fatal(err)
	}
	if n := x.count(conversationEndpoint + "1006"); n != 0 {
		t.Fatal("fetched while external fetching is disabled")
	}
}

func TestToPostKeepsUpToTwentyPhotosAndTheSensitiveFlag(t *testing.T) {
	m := statusMap("alice", "1234", "many photos")
	photos := []map[string]any{}
	for i := range maxPhotos + 3 {
		photos = append(photos, map[string]any{"url": fmt.Sprintf("https://media.example/media/%d.jpg", i), "width": 10, "height": 10})
	}
	photos = append(photos[:1], append([]map[string]any{{"url": "https://evil.example/x.jpg"}}, photos[1:]...)...)
	m["media"] = map[string]any{"photos": photos}
	m["possibly_sensitive"] = true
	var st fxStatus
	raw, _ := json.Marshal(m)
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	p, err := st.toPost("1234", testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Photos) != 20 || p.Photos[1].URL != "https://media.example/media/1.jpg" || !p.Sensitive {
		t.Fatalf("photos = %d (%v), sensitive = %v", len(p.Photos), p.Photos[:2], p.Sensitive)
	}
	delete(m, "possibly_sensitive")
	raw, _ = json.Marshal(m)
	st = fxStatus{}
	_ = json.Unmarshal(raw, &st)
	if p, _ := st.toPost("1234", testHosts); p.Sensitive {
		t.Fatal("a post without the flag became sensitive")
	}
}

// 本文は fxtwitter-preview と同じ作りにする (#91)。raw_text の facet をリンクにし、
// 末尾の引用先のURLを消し、ハッシュタグを拾う。
func TestToPostBuildsTextLikeFxtwitterPreview(t *testing.T) {
	m := statusMap("Alice", "1234", "見て #タグ https://x.com/carol/status/1100", quoting(statusMap("carol", "1100", "q")))
	m["raw_text"] = map[string]any{
		"text": "見て #タグ https://t.co/q",
		"facets": []map[string]any{
			{"type": "url", "indices": []int{7, 21}, "original": "https://t.co/q", "replacement": "https://x.com/carol/status/1100"},
		},
	}
	p, err := fxStatusFrom(t, m).toPost("1234", testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if p.Text != "見て #タグ" || len(p.TextEntities) != 1 || p.TextEntities[0].Kind != "hashtag" || p.TextEntities[0].Tag != "タグ" {
		t.Fatalf("text=%q entities=%+v", p.Text, p.TextEntities)
	}
	if p.TextVersion != textVersionFxtext {
		t.Fatalf("textVersion = %d", p.TextVersion)
	}

	// 大きすぎる facet の並びは受け取らない(fxtwitter-preview と同じ上限)。
	m["raw_text"] = map[string]any{"text": "x", "facets": make([]map[string]any, maxFacets+1)}
	if _, err := fxStatusFrom(t, m).toPost("1234", testHosts); err == nil {
		t.Fatal("too many facets were accepted")
	}
}
