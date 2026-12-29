package xmirror

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// fakeXAPI answers like the X API v2. 応答は path ("/2/tweets/1001" など) で引く。
type fakeXAPI struct {
	mu       sync.Mutex
	bodies   map[string]string
	status   map[string]int
	headers  map[string]string
	requests []*http.Request
}

func newFakeXAPI() *fakeXAPI {
	return &fakeXAPI{bodies: map[string]string{}, status: map[string]int{}, headers: map[string]string{}}
}

func (f *fakeXAPI) client() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, r)
		if !strings.HasPrefix(r.URL.String(), "https://api.x.example/") {
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
		if code, ok := f.status[r.URL.Path]; ok {
			res := response(code, "application/json", `{}`)
			for k, v := range f.headers {
				res.Header.Set(k, v)
			}
			return res, nil
		}
		if body, ok := f.bodies[r.URL.Path]; ok {
			return response(200, "application/json", body), nil
		}
		return response(404, "application/json", `{}`), nil
	})}
}

func (f *fakeXAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func xapiCfg() config {
	cfg := testCfg()
	cfg.XAPI = xapiConfig{BearerToken: "token", Mode: "fallback", MonthlyReads: 100, Endpoint: "https://api.x.example"}
	return cfg
}

func xapiUserJSON(handle string) map[string]any {
	return map[string]any{"id": xid(handle), "name": "Name " + handle, "username": handle, "profile_image_url": "https://media.example/profile/" + handle + "_normal.jpg"}
}

func xapiTweetJSON(handle, id, text string) map[string]any {
	return map[string]any{
		"id": id, "text": text, "created_at": "2026-12-10T12:00:00.000Z", "author_id": xid(handle), "lang": "en",
		"public_metrics": map[string]any{"retweet_count": 2, "reply_count": 3, "like_count": 1, "quote_count": 4},
	}
}

func xapiBody(t *testing.T, data any, users []map[string]any, tweets []map[string]any, media []map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"data": data, "includes": map[string]any{"users": users, "tweets": tweets, "media": media}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newXAPITestPoller(t *testing.T, x *fakeX, xa *fakeXAPI, api *fakeAPI, mode string) (*poller, *store) {
	t.Helper()
	p, s := newTestPoller(t, x, api)
	p.cfg = xapiCfg()
	p.cfg.XAPI.Mode = mode
	p.x = newXAPIClient(xa.client(), p.cfg, s)
	return p, s
}

func TestXAPIStatusBecomesTheSamePost(t *testing.T) {
	xa := newFakeXAPI()
	s := newStore(migratedDB(t))
	c := newXAPIClient(xa.client(), xapiCfg(), s)
	ctx := context.Background()

	main := xapiTweetJSON("alice", "1001", "hello &amp; https://t.co/a https://t.co/m")
	main["entities"] = map[string]any{"urls": []map[string]any{
		{"url": "https://t.co/a", "expanded_url": "https://example.test/page"},
		{"url": "https://t.co/m", "expanded_url": "https://x.com/alice/status/1001/photo/1", "media_key": "3_1"},
	}}
	main["attachments"] = map[string]any{"media_keys": []string{"3_1", "7_2"}}
	main["referenced_tweets"] = []map[string]any{{"type": "quoted", "id": "900"}, {"type": "replied_to", "id": "800"}}
	main["in_reply_to_user_id"] = xid("bob")
	main["possibly_sensitive"] = true
	main["note_tweet"] = map[string]any{"text": "long text https://t.co/a", "entities": map[string]any{"urls": []map[string]any{{"url": "https://t.co/a", "expanded_url": "https://example.test/long"}}}}
	quoted := xapiTweetJSON("carol", "900", "quoted")
	media := []map[string]any{
		{"media_key": "3_1", "type": "photo", "url": "https://media.example/media/p.jpg", "width": 640, "height": 480, "alt_text": "alt"},
		{"media_key": "7_2", "type": "video", "preview_image_url": "https://media.example/thumb.jpg", "duration_ms": 12300,
			"variants": []map[string]any{{"content_type": "application/x-mpegURL", "url": "https://video.example/v.m3u8"}, {"content_type": "video/mp4", "bit_rate": 832000, "url": "https://video.example/v.mp4"}}},
	}
	xa.bodies["/2/tweets/1001"] = xapiBody(t, main, []map[string]any{xapiUserJSON("alice"), xapiUserJSON("bob"), xapiUserJSON("carol")}, []map[string]any{quoted}, media)

	got, quote, err := c.Status(ctx, "1001")
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "long text https://example.test/long" || got.Author.ScreenName != "alice" || got.ReplyToID != "800" || got.ReplyToHandle != "bob" ||
		got.QuoteID != "900" || !got.Sensitive || got.Lang != "en" || got.Counts.Quotes != 4 || got.Counts.Reposts != 2 ||
		len(got.Photos) != 1 || got.Photos[0].Alt != "alt" || !got.HasVideo || got.VideoDurationMS != 12300 {
		t.Fatalf("post = %+v", got)
	}
	if len(got.Videos) != 1 || got.Videos[0].Source != "https://video.example/v.mp4" || got.Videos[0].Thumb != "https://media.example/thumb.jpg" {
		t.Fatalf("videos = %+v", got.Videos)
	}
	// X API ではコミュニティノートが分からないので、保存するときに前のノートを残させる。
	if !got.NoteUnknown || quote == nil || !quote.NoteUnknown {
		t.Fatal("a post from the X API did not mark the community note as unknown")
	}
	if quote == nil || quote.ID != "900" || quote.Author.ScreenName != "carol" {
		t.Fatalf("quote = %+v", quote)
	}
	req := xa.requests[0]
	if req.Header.Get("Authorization") != "Bearer token" || !strings.Contains(req.URL.Query().Get("expansions"), "referenced_tweets.id") {
		t.Fatalf("request = %v %v", req.Header, req.URL)
	}
	// 本文の短縮URLは元に戻し、画像のURLは消す (note_tweet が無いとき)。
	delete(main, "note_tweet")
	xa.bodies["/2/tweets/1001"] = xapiBody(t, main, []map[string]any{xapiUserJSON("alice")}, nil, media)
	got, _, err = c.Status(ctx, "1001")
	if err != nil || got.Text != "hello & https://example.test/page" {
		t.Fatalf("text = %q, %v", got.Text, err)
	}
	// 読んだ数: 1回目はポスト1 + アカウント3 + 引用1、2回目はポスト1 + アカウント1。
	if n, err := s.XAPIReads(ctx, time.Now()); err != nil || n != 7 {
		t.Fatalf("reads = %d, %v", n, err)
	}
}

func TestXAPIRepostAndProfile(t *testing.T) {
	xa := newFakeXAPI()
	s := newStore(migratedDB(t))
	c := newXAPIClient(xa.client(), xapiCfg(), s)
	ctx := context.Background()

	rt := xapiTweetJSON("alice", "2002", "RT @bob: orig")
	rt["referenced_tweets"] = []map[string]any{{"type": "retweeted", "id": "2001"}}
	orig := xapiTweetJSON("bob", "2001", "orig")
	user := xapiUserJSON("alice")
	user["profile_banner_url"] = "https://media.example/banner.jpg"
	user["description"] = "bio"
	user["public_metrics"] = map[string]any{"followers_count": 12, "following_count": 3, "tweet_count": 40}
	xa.bodies["/2/users/by/username/alice"] = xapiBody(t, user, nil, nil, nil)
	xa.bodies["/2/users/"+xid("alice")+"/tweets"] = xapiBody(t, []any{rt}, []map[string]any{xapiUserJSON("alice"), xapiUserJSON("bob")}, []map[string]any{orig}, nil)

	ids, err := c.Feed(ctx, "alice")
	if err != nil || len(ids) != 1 || ids[0] != "2002" {
		t.Fatalf("feed = %v, %v", ids, err)
	}
	before := xa.count()
	got, _, repostID, err := c.FeedStatus(ctx, "2002")
	if err != nil || got.ID != "2001" || got.Author.ScreenName != "bob" || repostID != "2002" {
		t.Fatalf("repost = %+v %q %v", got, repostID, err)
	}
	if xa.count() != before {
		t.Fatal("a post read with the feed was read again")
	}
	p, err := c.ProfileByID(ctx, xid("alice"))
	if err == nil || errorClass(err) != "not_found" {
		t.Fatalf("missing profile = %+v, %v", p, err)
	}
	xa.bodies["/2/users/"+xid("alice")] = xapiBody(t, user, nil, nil, nil)
	p, err = c.ProfileByID(ctx, xid("alice"))
	if err != nil || p.ScreenName != "alice" || p.Followers != 12 || p.Description != "bio" || p.AvatarURL != "https://media.example/profile/alice_400x400.jpg" || p.BannerURL == "" {
		t.Fatalf("profile = %+v, %v", p, err)
	}
	// 他の人のIDが返ったら受けない。
	xa.bodies["/2/users/"+xid("carol")] = xapiBody(t, user, nil, nil, nil)
	if _, err := c.ProfileByID(ctx, xid("carol")); errorClass(err) != "schema" {
		t.Fatalf("mismatched profile = %v", err)
	}
	posts, _, err := c.ProfileFeed(ctx, xid("alice"), feedMedia)
	if err != nil || len(posts) != 0 {
		t.Fatalf("media feed kept a post without media: %+v %v", posts, err)
	}
}

func TestXAPIStopsAtTheMonthlyCapAndRests(t *testing.T) {
	xa := newFakeXAPI()
	s := newStore(migratedDB(t))
	cfg := xapiCfg()
	cfg.XAPI.MonthlyReads = 2
	c := newXAPIClient(xa.client(), cfg, s)
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	ctx := context.Background()
	xa.bodies["/2/tweets/1001"] = xapiBody(t, xapiTweetJSON("alice", "1001", "a"), []map[string]any{xapiUserJSON("alice")}, nil, nil)

	if _, _, err := c.Status(ctx, "1001"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Status(ctx, "1001"); errorClass(err) != "x_api_unavailable" || xa.count() != 1 {
		t.Fatalf("over the cap = %v, requests %d", err, xa.count())
	}
	// 月が変われば数え直す。
	now = now.Add(2 * time.Hour)
	if !c.ready(ctx) {
		t.Fatal("the cap was not reset in the new month")
	}

	xa.status["/2/tweets/1001"] = http.StatusTooManyRequests
	xa.headers["X-Rate-Limit-Reset"] = fmt.Sprint(now.Add(30 * time.Minute).Unix())
	if _, _, err := c.Status(ctx, "1001"); errorClass(err) != "x_api_429" {
		t.Fatalf("429 = %v", err)
	}
	if c.ready(ctx) {
		t.Fatal("the X API was used right after a 429")
	}
	now = now.Add(31 * time.Minute)
	if !c.ready(ctx) {
		t.Fatal("the X API did not come back after the reset")
	}
	xa.status["/2/tweets/1001"] = http.StatusUnauthorized
	if _, _, err := c.Status(ctx, "1001"); errorClass(err) != "x_api_auth" || c.ready(ctx) {
		t.Fatalf("401 = %v", err)
	}
	now = now.Add(2 * time.Hour)
	delete(xa.status, "/2/tweets/1001")
	xa.bodies["/2/tweets/1002"] = `{"errors":[{"type":"https://api.twitter.com/2/problems/resource-not-found","title":"Not Found Error"}]}`
	if _, _, err := c.Status(ctx, "1002"); errorClass(err) != "not_found" {
		t.Fatalf("deleted post = %v", err)
	}
	if _, _, err := c.Status(ctx, "x"); errorClass(err) != "invalid_id" {
		t.Fatalf("invalid id = %v", err)
	}
	if newXAPIClient(xa.client(), testCfg(), s) != nil {
		t.Fatal("an X API client was made without a token")
	}
	var none *xapiClient
	if none.ready(ctx) {
		t.Fatal("a missing client was ready")
	}
}

func TestDetailFallsBackToXAPI(t *testing.T) {
	x := newFakeX()
	xa := newFakeXAPI()
	api := &fakeAPI{grants: -1}
	p, s := newXAPITestPoller(t, x, xa, api, "fallback")
	ctx := context.Background()
	xa.bodies["/2/tweets/1001"] = xapiBody(t, xapiTweetJSON("alice", "1001", "from x"), []map[string]any{xapiUserJSON("alice")}, nil, nil)

	// FxTwitter が落ちていれば X API で取る。
	x.status[statusEndpoint+"1001"] = http.StatusInternalServerError
	got, err := p.FetchForDetail(ctx, "1001", time.Now())
	if err != nil || got == nil || got.Text != "from x" {
		t.Fatalf("fallback = %+v, %v", got, err)
	}
	if saved, _ := s.Post(ctx, "1001"); saved == nil {
		t.Fatal("the post was not saved")
	}
	// FxTwitter の 429 は、X API で取れても貸し手に知らせる。
	x.status[statusEndpoint+"1001"] = http.StatusTooManyRequests
	if got, err := p.FetchForDetail(ctx, "1001", time.Now()); err != nil || got == nil {
		t.Fatalf("after 429 = %+v, %v", got, err)
	}
	if len(api.reports) != 1 {
		t.Fatalf("reports = %v", api.reports)
	}
	// 止まっていても (借りられなくても) X API で取る。FxTwitter には行かない。
	api.paused = true
	before := x.count(statusEndpoint)
	if got, err := p.FetchForDetail(ctx, "1001", time.Now()); err != nil || got == nil {
		t.Fatalf("paused = %+v, %v", got, err)
	}
	if x.count(statusEndpoint) != before {
		t.Fatal("FxTwitter was used while paused")
	}
	// 止まっている間に X API も失敗したら、取りに行けないのと同じに扱う。
	xa.status["/2/tweets/1005"] = http.StatusServiceUnavailable
	if got, err := p.FetchForDetail(ctx, "1005", time.Now()); err != errFetchUnavailable || got != nil {
		t.Fatalf("paused and the X API failed = %+v, %v", got, err)
	}
	p.x.downUntil = time.Time{}
	// 無いポストは X API に聞き直さない。
	api.paused = false
	delete(x.status, statusEndpoint+"1001")
	n := xa.count()
	if got, err := p.FetchForDetail(ctx, "4040", time.Now()); err != nil || got != nil || xa.count() != n {
		t.Fatalf("missing post = %+v, %v, requests %d", got, err, xa.count()-n)
	}
	// 両方とも失敗したら、FxTwitter の失敗を返す。
	x.status[statusEndpoint+"1003"] = http.StatusInternalServerError
	xa.status["/2/tweets/1003"] = http.StatusBadGateway
	if _, err := p.FetchForDetail(ctx, "1003", time.Now()); errorClass(err) != "upstream_5xx" {
		t.Fatalf("both failed = %v", err)
	}
	// 聞いた回数とエラーは、取得先ごとに分けて記録する (#138)。
	if got := recorded(t, s); got != "fxtwitter 4/4, xapi 5/2" {
		t.Fatalf("records = %q", got)
	}
}

func TestPrimaryXAPIPollsWithoutBorrowing(t *testing.T) {
	x := newFakeX()
	xa := newFakeXAPI()
	api := &fakeAPI{grants: -1}
	p, s := newXAPITestPoller(t, x, xa, api, "primary")
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	p.x.remember("alice", xid("alice"))
	tweets := []any{xapiTweetJSON("alice", "1002", "two"), xapiTweetJSON("alice", "1001", "one")}
	xa.bodies["/2/users/"+xid("alice")+"/tweets"] = xapiBody(t, tweets, []map[string]any{xapiUserJSON("alice")}, nil, nil)
	xa.bodies["/2/users/"+xid("alice")] = xapiBody(t, xapiUserJSON("alice"), nil, nil, nil)

	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	if len(x.requests) != 0 || len(api.borrowed) != 0 {
		t.Fatalf("FxTwitter was used: %v, borrowed %v", x.requests, api.borrowed)
	}
	posts, err := s.Timeline(ctx, timelineQuery{UserID: "u1", Subscribed: true, Limit: 10})
	if err != nil || len(posts) != 2 {
		t.Fatalf("timeline = %+v, %v", posts, err)
	}

	// X API が落ちたら FxTwitter で取る。
	xa.status["/2/tweets/1003"] = http.StatusServiceUnavailable
	x.statuses["1003"] = statusJSON(t, statusMap("alice", "1003", "from fx"))
	got, err := p.FetchForDetail(ctx, "1003", now)
	if err != nil || got == nil || got.Text != "from fx" || len(api.borrowed) != 1 {
		t.Fatalf("fallback to FxTwitter = %+v, %v, borrowed %v", got, err, api.borrowed)
	}
	// 休んでいる間は X API に行かない。
	n := xa.count()
	x.statuses["1004"] = statusJSON(t, statusMap("alice", "1004", "fx again"))
	if got, err := p.FetchForDetail(ctx, "1004", now); err != nil || got == nil || xa.count() != n {
		t.Fatalf("resting = %+v, %v", got, err)
	}
}

func TestPollUsesXAPIWhilePaused(t *testing.T) {
	x := newFakeX()
	xa := newFakeXAPI()
	api := &fakeAPI{grants: -1, paused: true}
	p, s := newXAPITestPoller(t, x, xa, api, "fallback")
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	xa.bodies["/2/users/by/username/alice"] = xapiBody(t, xapiUserJSON("alice"), nil, nil, nil)
	xa.bodies["/2/users/"+xid("alice")] = xapiBody(t, xapiUserJSON("alice"), nil, nil, nil)
	xa.bodies["/2/users/"+xid("alice")+"/tweets"] = xapiBody(t, []any{xapiTweetJSON("alice", "1001", "one")}, []map[string]any{xapiUserJSON("alice")}, nil, nil)

	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	if len(x.requests) != 0 {
		t.Fatalf("FxTwitter was used while paused: %v", x.requests)
	}
	if posts, _ := s.Timeline(ctx, timelineQuery{UserID: "u1", Subscribed: true, Limit: 10}); len(posts) != 1 {
		t.Fatalf("timeline = %+v", posts)
	}
	// FxTwitter のフィードが落ちていれば X API のフィードを使い、一緒に読んだ
	// ポストは借りずにそのまま使う。
	api.paused = false
	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusInternalServerError
	xa.bodies["/2/users/"+xid("alice")+"/tweets"] = xapiBody(t, []any{xapiTweetJSON("alice", "1002", "two"), xapiTweetJSON("alice", "1001", "one")}, []map[string]any{xapiUserJSON("alice")}, nil, nil)
	lastActive(t, s, "u1", now.Add(2*time.Hour))
	if err := p.RunDue(ctx, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(api.borrowed) != 0 || x.count(statusEndpoint) != 0 {
		t.Fatalf("posts read with the X API feed were fetched again: borrowed %v", api.borrowed)
	}
	if posts, _ := s.Timeline(ctx, timelineQuery{UserID: "u1", Subscribed: true, Limit: 10}); len(posts) != 2 {
		t.Fatalf("timeline after the feed fallback = %+v", posts)
	}
	api.paused = true
	// X API も使えなければ、これまでどおり止まる。
	p.x = nil
	n := len(x.requests)
	lastActive(t, s, "u1", now.Add(5*time.Hour))
	if err := p.RunDue(ctx, now.Add(5*time.Hour)); err != nil || len(x.requests) != n {
		t.Fatalf("paused without the X API = %v, %v", err, x.requests)
	}
}

func TestLoadConfigReadsXAPI(t *testing.T) {
	base := func(extra map[string]any) map[string]any {
		m := withTestHosts(map[string]any{})
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cfg, err := loadConfig(plugintest.New(t).WithConfig(base(nil)).Context())
	if err != nil || cfg.XAPI.enabled() || cfg.XAPI.Mode != "fallback" || cfg.XAPI.MonthlyReads != 10000 || cfg.XAPI.Endpoint != "https://api.x.com" {
		t.Fatalf("default = %+v, %v", cfg.XAPI, err)
	}
	cfg, err = loadConfig(plugintest.New(t).WithConfig(base(map[string]any{"xApiBearerToken": " tok ", "xApiMode": "primary", "xApiMonthlyReads": 5})).Context())
	if err != nil || cfg.XAPI.BearerToken != "tok" || cfg.XAPI.Mode != "primary" || cfg.XAPI.MonthlyReads != 5 {
		t.Fatalf("set = %+v, %v", cfg.XAPI, err)
	}
	for name, extra := range map[string]map[string]any{
		"mode":  {"xApiMode": "always"},
		"token": {"xApiBearerToken": "a b"},
		"reads": {"xApiMonthlyReads": 0},
	} {
		if _, err := loadConfig(plugintest.New(t).WithConfig(base(extra)).Context()); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}
