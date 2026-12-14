package xmirror

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestProfileNarrowsAndValidates(t *testing.T) {
	x := newFakeX()
	c := newFxClient(x.client(), testCfg())
	ctx := context.Background()
	x.bodies[profileEndpoint+"alice?about_account=1"] = profileJSON(t, "Alice", nil)
	p, err := c.Profile(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Alice Alice" || p.ScreenName != "Alice" || p.Description != "公式アカウントです https://example.test" || p.Location != "東京" ||
		p.Followers != 1200 || p.Following != 30 || p.Statuses != 4500 || p.MediaCount != 800 || p.Likes != 10 ||
		p.AvatarURL != "https://media.example/profile_images/a_normal.jpg" || p.BannerURL != "https://media.example/profile_banners/b.jpg" {
		t.Fatalf("profile = %+v", p)
	}
	if p.JoinedAt == nil || p.JoinedAt.Format("2006-01-02") != "2006-03-21" {
		t.Fatalf("joined = %v", p.JoinedAt)
	}
	if p.Website == nil || p.Website.URL != "https://example.test/" || p.Website.Display != "example.test" {
		t.Fatalf("website = %+v", p.Website)
	}
	if p.Birthday == nil || p.Birthday.Month != 4 || p.Birthday.Day != 3 || p.Birthday.Year != 0 {
		t.Fatalf("birthday = %+v", p.Birthday)
	}
	if p.Verified == nil || p.Verified.Type != "organization" || p.Verified.VerifiedAt == nil {
		t.Fatalf("verification = %+v", p.Verified)
	}
	a := p.About
	if a == nil || a.BasedIn != "Japan" || a.LocationAccurate == nil || !*a.LocationAccurate || a.Source != "Japan App Store" ||
		a.UsernameChanges == nil || *a.UsernameChanges != 2 || a.LastRenamedAt == nil || a.LastRenamedAt.Year() != 2024 {
		t.Fatalf("about = %+v", a)
	}

	// 危ない値と、無い項目は落とす。ユーザー名の変更は about_account の外に置かれても読む。
	x.bodies[profileEndpoint+"bob?about_account=1"] = profileJSON(t, "bob", func(u map[string]any) {
		u["avatar_url"] = "https://evil.example/a.jpg"
		u["banner_url"] = "http://media.example/profile_banners/b.jpg"
		u["website"] = map[string]any{"url": "ftp://files.example/x", "display_url": "x"}
		u["birthday"] = map[string]any{"day": 40, "month": 1}
		u["verification"] = map[string]any{"verified": false}
		u["joined"] = "someday"
		u["followers"] = -5
		delete(u, "about_account")
		u["username_changes"] = map[string]any{"count": 1, "last_changed_at": nil}
	})
	p, err = c.Profile(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if safeWebsite("javascript:alert(1)", "") != nil || safeWebsite("https://example.test/a", "") == nil {
		t.Fatal("website check")
	}
	if p.AvatarURL != "" || p.BannerURL != "" || p.Website != nil || p.Birthday != nil || p.Verified != nil || p.JoinedAt != nil || p.Followers != 0 {
		t.Fatalf("unsafe values kept: %+v", p)
	}
	if p.About == nil || p.About.UsernameChanges == nil || *p.About.UsernameChanges != 1 || p.About.LastRenamedAt != nil || p.About.BasedIn != "" {
		t.Fatalf("about = %+v", p.About)
	}
	x.bodies[profileEndpoint+"carol?about_account=1"] = profileJSON(t, "carol", func(u map[string]any) { delete(u, "about_account") })
	if p, err := c.Profile(ctx, "carol"); err != nil || p.About != nil {
		t.Fatalf("no about = %+v, %v", p.About, err)
	}

	// 別のアカウントの応答や、user の無い応答は受けない。
	x.bodies[profileEndpoint+"dave?about_account=1"] = profileJSON(t, "mallory", nil)
	if _, err := c.Profile(ctx, "dave"); errorClass(err) != "schema" {
		t.Fatalf("mismatch = %v", err)
	}
	x.bodies[profileEndpoint+"erin?about_account=1"] = `{"code":200}`
	if _, err := c.Profile(ctx, "erin"); errorClass(err) != "schema" {
		t.Fatalf("no user = %v", err)
	}
	x.missing["nobody"] = true
	if _, err := c.Profile(ctx, "nobody"); errorClass(err) != "not_found" {
		t.Fatalf("404 = %v", err)
	}
	if _, err := c.Profile(ctx, "bad handle"); errorClass(err) != "invalid_handle" {
		t.Fatalf("invalid = %v", err)
	}
}

func TestProfileByIDFollowsTheAccountAcrossRenames(t *testing.T) {
	x := newFakeX()
	c := newFxClient(x.client(), testCfg())
	ctx := context.Background()
	// IDで引くので、改名した後も同じ人が返る。
	x.renamed[xid("alice")] = "alice_new"
	p, err := c.ProfileByID(ctx, xid("alice"))
	if err != nil || p.ID != xid("alice") || p.ScreenName != "alice_new" {
		t.Fatalf("profile = %+v, %v", p, err)
	}
	if got := x.raw[len(x.raw)-1]; got != profileEndpoint+"id:"+xid("alice")+"?about_account=1" {
		t.Fatalf("url = %s", got)
	}
	// 別の人の応答は受けない。
	x.bodies[profileEndpoint+"id:"+xid("bob")+"?about_account=1"] = profileJSON(t, "carol", nil)
	if _, err := c.ProfileByID(ctx, xid("bob")); errorClass(err) != "schema" {
		t.Fatalf("mismatch = %v", err)
	}
	// IDの無いプロフィールも受けない (どの人か決められない)。
	x.bodies[profileEndpoint+"dave?about_account=1"] = profileJSON(t, "dave", func(u map[string]any) { u["id"] = "" })
	if _, err := c.Profile(ctx, "dave"); errorClass(err) != "schema" {
		t.Fatalf("no id = %v", err)
	}
	if _, err := c.ProfileByID(ctx, "abc"); errorClass(err) != "invalid_handle" {
		t.Fatalf("invalid = %v", err)
	}
	if _, err := c.ProfileByID(ctx, "9"); errorClass(err) != "not_found" {
		t.Fatalf("unknown id = %v", err)
	}
}

func TestProfileFeedURLsAndParsing(t *testing.T) {
	x := newFakeX()
	c := newFxClient(x.client(), testCfg())
	ctx := context.Background()
	x.bodies[profileEndpoint+"alice/statuses?count=20"] = resultsJSON(t,
		statusMap("alice", "3001", "own", quoting(statusMap("dave", "700", "q"))),
		func() map[string]any {
			// 中身がそろっていても、status 以外(thread)は読まない。
			m := statusMap("alice", "3002", "grouped")
			m["type"] = "thread"
			return m
		}(),
		statusMap("bob", "3003", "a repost of bob"),
	)
	x.bodies[profileEndpoint+"alice/statuses?count=20&with_replies=1"] = resultsJSON(t, statusMap("alice", "3004", "reply", replyTo("bob", "3003")))
	x.bodies[profileEndpoint+"alice/media?count=20"] = resultsJSON(t, statusMap("alice", "3005", "photo", withPhoto))

	posts, quoted, err := c.ProfileFeed(ctx, xid("alice"), feedPosts)
	// 一覧はIDで引く (改名をまたいでも同じ人の一覧になる)。
	if got := x.raw[0]; got != profileEndpoint+"id:"+xid("alice")+"/statuses?count=20" {
		t.Fatalf("url = %s", got)
	}
	if err != nil || len(posts) != 2 || posts[0].ID != "3001" || posts[1].ID != "3003" || len(quoted) != 1 || quoted[0].ID != "700" {
		t.Fatalf("posts = %+v / %+v / %v", posts, quoted, err)
	}
	if posts, _, err := c.ProfileFeed(ctx, xid("alice"), feedReplies); err != nil || len(posts) != 1 || posts[0].ID != "3004" {
		t.Fatalf("replies = %+v / %v", posts, err)
	}
	if posts, _, err := c.ProfileFeed(ctx, xid("alice"), feedMedia); err != nil || len(posts) != 1 || posts[0].ID != "3005" {
		t.Fatalf("media = %+v / %v", posts, err)
	}
	many := []map[string]any{}
	for i := range profileFeedCount + 3 {
		many = append(many, statusMap("zed", "4"+string(rune('0'+i/10))+string(rune('0'+i%10)), "p"))
	}
	x.bodies[profileEndpoint+"zed/statuses?count=20"] = resultsJSON(t, many...)
	if posts, _, err := c.ProfileFeed(ctx, xid("zed"), feedPosts); err != nil || len(posts) != profileFeedCount {
		t.Fatalf("capped = %d / %v", len(posts), err)
	}
	x.bodies[profileEndpoint+"erin/statuses?count=20"] = `{"code":200}`
	if _, _, err := c.ProfileFeed(ctx, xid("erin"), feedPosts); errorClass(err) != "schema" {
		t.Fatalf("no results = %v", err)
	}
	if _, _, err := c.ProfileFeed(ctx, xid("alice"), "likes"); errorClass(err) != "invalid_handle" {
		t.Fatalf("bad feed = %v", err)
	}
	if _, _, err := c.ProfileFeed(ctx, "alice", feedPosts); errorClass(err) != "invalid_handle" {
		t.Fatalf("handle instead of id = %v", err)
	}
}

func TestFetchProfileKeepsOldDataAndRespectsLimits(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	url := profileEndpoint + "alice?about_account=1"
	x.bodies[url] = profileJSON(t, "alice", nil)

	if err := p.FetchProfile(ctx, xid("alice"), "alice", now); err != nil {
		t.Fatal(err)
	}
	got, err := s.Profile(ctx, xid("alice"))
	if err != nil || got == nil || got.State != "ok" || got.Profile == nil || got.Profile.Followers != 1200 {
		t.Fatalf("stored = %+v, %v", got, err)
	}
	// 取り直しの間隔の内は取りに行かない。
	if err := p.FetchProfile(ctx, xid("alice"), "alice", now.Add(profileRefresh-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(url); n != 1 {
		t.Fatalf("requests = %d", n)
	}
	// 取れなくなっても、前の中身は消さない。
	delete(x.bodies, url)
	x.status[url] = http.StatusBadGateway
	if err := p.FetchProfile(ctx, xid("alice"), "alice", now.Add(profileRefresh)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Profile(ctx, xid("alice"))
	if got.Profile == nil || got.State != "ok" || got.LastError != "upstream_5xx" {
		t.Fatalf("after failure = %+v", got)
	}
	// アカウントが無くなったら中身を消す。
	x.status[url] = http.StatusNotFound
	if err := p.FetchProfile(ctx, xid("alice"), "alice", now.Add(2*profileRefresh)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Profile(ctx, xid("alice"))
	if got.Profile != nil || got.State != "not_found" {
		t.Fatalf("after 404 = %+v", got)
	}

	// 止まっている・枠が無い・429・外への取得が無効のときは、取りに行かず記録もしない。
	api.paused = true
	_ = p.FetchProfile(ctx, xid("bob"), "bob", now)
	api.paused = false
	p.cfg.TreePerHour = 0
	_ = p.FetchProfile(ctx, xid("bob"), "bob", now)
	p.cfg.TreePerHour = 10
	if n := x.count(profileEndpoint + "bob"); n != 0 {
		t.Fatalf("fetched while paused or out of budget: %d", n)
	}
	x.status[profileEndpoint+"bob?about_account=1"] = http.StatusTooManyRequests
	if err := p.FetchProfile(ctx, xid("bob"), "bob", now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Profile(ctx, xid("bob")); got != nil || len(api.reports) != 1 {
		t.Fatalf("429 = %+v / %v", got, api.reports)
	}
	p.cfg.ExternalFetchEnabled = false
	if err := p.FetchProfile(ctx, xid("carol"), "carol", now); err != nil {
		t.Fatal(err)
	}
	if n := x.count(profileEndpoint + "carol"); n != 0 {
		t.Fatal("fetched while disabled")
	}
}

func TestFetchProfileFeedStoresPostsAndFilters(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	x.bodies[profileEndpoint+"alice/statuses?count=20"] = resultsJSON(t,
		statusMap("alice", "3001", "own", quoting(statusMap("dave", "700", "q"))),
		statusMap("bob", "3003", "repost of bob"),
	)
	x.bodies[profileEndpoint+"alice/statuses?count=20&with_replies=1"] = resultsJSON(t, statusMap("alice", "3004", "reply", replyTo("bob", "3003")))
	x.bodies[profileEndpoint+"alice/media?count=20"] = resultsJSON(t, statusMap("alice", "3005", "photo", withPhoto))
	for _, f := range []profileFeed{feedPosts, feedReplies, feedMedia} {
		if err := p.FetchProfileFeed(ctx, xid("alice"), "alice", f, now); err != nil {
			t.Fatal(err)
		}
		if st, _ := s.ProfileFeedState(ctx, xid("alice"), f); st == nil || st.LastError != "" {
			t.Fatalf("%s state = %+v", f, st)
		}
	}
	for _, id := range []string{"700", "3003"} {
		if got, _ := s.Post(ctx, id); got == nil {
			t.Fatalf("%s was not stored", id)
		}
	}
	ids := func(f profileFeed, until string) []string {
		t.Helper()
		got, err := s.ProfilePosts(ctx, xid("alice"), f, until, false, 10)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, sp := range got {
			out = append(out, sp.Post.ID)
		}
		return out
	}
	// ポストのタブは返信を除き、返信を含むタブは全部、メディアのタブは画像のあるものだけ。
	if got := ids(feedPosts, ""); len(got) != 2 || got[0] != "3005" || got[1] != "3001" {
		t.Fatalf("posts = %v", got)
	}
	if got := ids(feedReplies, ""); len(got) != 3 || got[0] != "3005" || got[1] != "3004" {
		t.Fatalf("replies = %v", got)
	}
	if got := ids(feedMedia, ""); len(got) != 1 || got[0] != "3005" {
		t.Fatalf("media = %v", got)
	}
	if got := ids(feedReplies, "3004"); len(got) != 1 || got[0] != "3001" {
		t.Fatalf("paged = %v", got)
	}
	if _, err := s.db.Exec(`UPDATE xm_post SET state = 'deleted' WHERE post_id = '3001'`); err != nil {
		t.Fatal(err)
	}
	if got := ids(feedPosts, ""); len(got) != 1 {
		t.Fatalf("deleted post listed: %v", got)
	}
	if got, _ := s.ProfilePosts(ctx, xid("alice"), feedPosts, "", true, 10); len(got) != 2 {
		t.Fatalf("moderator list = %d", len(got))
	}

	// 間隔の内は取りに行かない。失敗は記録し、429は報告して記録しない。
	if err := p.FetchProfileFeed(ctx, xid("alice"), "alice", feedPosts, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(profileEndpoint + "alice/statuses?count=20"); n != 2 {
		// 「count=20」は返信を含む方の前方一致にもなるので、2回(ポスト1回 + 返信1回)。
		t.Fatalf("requests = %d", n)
	}
	if err := p.FetchProfileFeed(ctx, xid("nobody"), "nobody", feedPosts, now); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ProfileFeedState(ctx, xid("nobody"), feedPosts); st == nil || st.LastError != "not_found" {
		t.Fatalf("404 state = %+v", st)
	}
	x.status[profileEndpoint+"bob/media?count=20"] = http.StatusTooManyRequests
	if err := p.FetchProfileFeed(ctx, xid("bob"), "bob", feedMedia, now); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ProfileFeedState(ctx, xid("bob"), feedMedia); st != nil || len(api.reports) != 1 {
		t.Fatalf("429 = %+v / %v", st, api.reports)
	}
	p.cfg.TreePerHour = 0
	if err := p.FetchProfileFeed(ctx, xid("carol"), "carol", feedPosts, now); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ProfileFeedState(ctx, xid("carol"), feedPosts); st != nil {
		t.Fatalf("recorded without budget: %+v", st)
	}
}

func TestProfileRoutes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	u1 := plugintest.Request{UserID: "u1"}
	with := func(body string) plugintest.Request { r := u1; r.Body = body; return r }
	e.x.bodies[profileEndpoint+"alice?about_account=1"] = profileJSON(t, "alice", nil)
	e.x.bodies[profileEndpoint+"alice/statuses?count=20"] = resultsJSON(t, statusMap("alice", "3001", "fetched"))

	e.call(t, "POST /subscribe", with(`{"handle":"alice"}`))
	got := e.call(t, "POST /profile", with(`{"handle":"@Alice"}`))
	prof, _ := got["profile"].(map[string]any)
	if got["state"] != "ok" || got["handle"] != "alice" || got["stale"] != false || prof["followers"] != float64(1200) ||
		got["xUserId"] != xid("alice") ||
		prof["avatarUrl"] != "/api/plugin/x-mirror/profile-media/"+xid("alice")+"/avatar" || prof["bannerUrl"] != "/api/plugin/x-mirror/profile-media/"+xid("alice")+"/banner" {
		t.Fatalf("profile = %v", got)
	}
	if sub, _ := got["subscription"].(map[string]any); sub["handle"] != "alice" {
		t.Fatalf("subscription = %v", got["subscription"])
	}
	if got["poll"] != nil {
		t.Fatalf("a working account shows a poll failure: %v", got["poll"])
	}
	// 巡回が失敗していれば、購読していない人にも出す。成功すれば消える。
	ctx := context.Background()
	polledAt := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if err := e.store.MarkPolled(ctx, xid("alice"), "", false, nil, "upstream_5xx", polledAt); err != nil {
		t.Fatal(err)
	}
	other := plugintest.Request{UserID: "u9", Body: `{"handle":"alice"}`}
	poll, _ := e.call(t, "POST /profile", other)["poll"].(map[string]any)
	if poll["failing"] != true || poll["lastPolledAt"] == nil {
		t.Fatalf("poll failure = %v", poll)
	}
	if err := e.store.MarkPolled(ctx, xid("alice"), "", false, nil, "", polledAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := e.call(t, "POST /profile", other); got["poll"] != nil {
		t.Fatalf("the poll failure stayed after a success: %v", got["poll"])
	}
	// FxTwitter は実在するアカウントにも一時的に404を返すので、名前で引けなくても
	// 「無い」とは返さない (#96)。手元に何も無ければ「いまは表示できない」。
	e.x.missing["nobody"] = true
	if got := e.call(t, "POST /profile", with(`{"handle":"nobody"}`)); got["state"] != "unavailable" || got["stale"] != true || got["profile"] != nil || got["subscription"] != nil {
		t.Fatalf("missing = %v", got)
	}
	off := newRouteEnv(t, map[string]any{})
	if got := off.call(t, "POST /profile", with(`{"handle":"carol"}`)); got["state"] != "unavailable" || got["url"] != "https://x.com/carol" {
		t.Fatalf("unavailable = %v", got)
	}

	ids := func(got map[string]any) []string {
		out := []string{}
		for _, p := range got["posts"].([]any) {
			out = append(out, p.(map[string]any)["id"].(string))
		}
		return out
	}
	// ポストのタブは、取得した 3001 だけ(手元の 1001 は 900 への返信なので外れる)。
	got = e.call(t, "POST /profile/posts", with(`{"handle":"alice","feed":"posts"}`))
	if r := ids(got); len(r) != 1 || r[0] != "3001" || got["complete"] != true {
		t.Fatalf("posts = %v / %v", r, got)
	}
	// 返信を含むタブは、取得に失敗しても手元の分(購読で入った 1001 と、取得済みの 3001)を出す。
	got = e.call(t, "POST /profile/posts", with(`{"handle":"alice","feed":"replies"}`))
	if r := ids(got); len(r) != 2 || r[0] != "1001" || r[1] != "3001" || got["complete"] != false {
		t.Fatalf("replies = %v / %v", r, got)
	}
	// 一覧でも、保存済みの返信元を返す (#94)。
	if parent, _ := got["posts"].([]any)[0].(map[string]any)["replyTo"].(map[string]any); parent == nil || parent["id"] != "900" {
		t.Fatalf("replyTo of 1001 in the profile = %v", got["posts"].([]any)[0])
	}
	// 続きのページでは取りに行かない。
	before := e.x.count(profileEndpoint)
	if r := ids(e.call(t, "POST /profile/posts", with(`{"handle":"alice","feed":"replies","untilId":"1001"}`))); len(r) != 1 || r[0] != "3001" {
		t.Fatalf("paged = %v", r)
	}
	// まだ一度も取っていない一覧でも、続きのページなら取りに行かない。
	e.call(t, "POST /profile/posts", with(`{"handle":"zed","feed":"posts","untilId":"1001"}`))
	if e.x.count(profileEndpoint) != before {
		t.Fatal("fetched for a later page")
	}
	if got := e.call(t, "POST /profile/posts", with(`{"handle":"alice","feed":"media"}`)); got["complete"] != false {
		t.Fatalf("failed media fetch = %v", got)
	}

	for _, bad := range []string{`{"handle":"bad handle","feed":"posts"}`, `{"handle":"alice","feed":"likes"}`, `{"handle":"alice","feed":"posts","untilId":"x"}`, `{"handle":"alice","feed":"posts","extra":1}`} {
		_, err := e.do(t, "POST /profile/posts", with(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	for _, bad := range []string{`{"handle":""}`, `{"handle":"alice","x":1}`} {
		_, err := e.do(t, "POST /profile", with(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}

	media := func(xUserID, kind string) (any, error) {
		return e.do(t, "GET /profile-media/:xUserId/:kind", plugintest.Request{UserID: "u1", Params: map[string]string{"xUserId": xUserID, "kind": kind}})
	}
	// アイコンだけを取れなくして、ヘッダー画像とアイコンが別のURLを見ていることを確かめる。
	// アイコンは、保存した小さい版 (_normal) ではなく大きい版 (_400x400) を取りに行く (#94)。
	e.x.status["https://media.example/profile_images/a_400x400.jpg"] = http.StatusNotFound
	if blob, err := media(xid("alice"), "banner"); err != nil || blob.(plugin.Blob).ContentType != "image/png" {
		t.Fatalf("banner = %v, %v", blob, err)
	}
	_, err := media(xid("alice"), "avatar")
	wantStatus(t, err, http.StatusBadGateway)
	delete(e.x.status, "https://media.example/profile_images/a_400x400.jpg")
	if _, err := media(xid("alice"), "avatar"); err != nil {
		t.Fatal(err)
	}
	_, err = media(xid("nobody"), "avatar")
	wantStatus(t, err, http.StatusNotFound)
	// 取得を止めたアカウントの画像は、モデレーター以外には画像が無いときと同じ404にする。
	if err := e.store.Block(context.Background(), xid("alice"), "alice", "", "mod", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err = media(xid("alice"), "banner")
	wantStatus(t, err, http.StatusNotFound)
	if _, err := e.do(t, "GET /profile-media/:xUserId/:kind", plugintest.Request{UserID: "mod", Moderator: true, Params: map[string]string{"xUserId": xid("alice"), "kind": "banner"}}); err != nil {
		t.Fatalf("moderator banner: %v", err)
	}
	if err := e.store.Unblock(context.Background(), xid("alice"), "alice"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{xid("alice"), "photo"}, {"alice", "avatar"}} {
		_, err = media(bad[0], bad[1])
		wantStatus(t, err, http.StatusBadRequest)
	}

	for _, route := range []string{"POST /profile", "POST /profile/posts", "GET /profile-media/:xUserId/:kind"} {
		_, err := e.do(t, route, plugintest.Request{Body: `{}`, Params: map[string]string{"xUserId": xid("alice"), "kind": "avatar"}})
		wantStatus(t, err, http.StatusUnauthorized)
	}
}

// プロフィールの画面のアイコンは大きい版を取る (#94)。
func TestLargeAvatar(t *testing.T) {
	for in, want := range map[string]string{
		"https://media.example/profile_images/1/abc_normal.jpg":      "https://media.example/profile_images/1/abc_400x400.jpg",
		"https://media.example/profile_images/1/abc_bigger.png":      "https://media.example/profile_images/1/abc_400x400.png",
		"https://media.example/profile_images/1/abc_200x200.jpeg":    "https://media.example/profile_images/1/abc_400x400.jpeg",
		"https://media.example/profile_images/1/abc_400x400.jpg":     "https://media.example/profile_images/1/abc_400x400.jpg",
		"https://media.example/profile_images/1/abc.jpg":             "https://media.example/profile_images/1/abc.jpg",
		"https://media.example/profile_banners/1/abc_normal.jpg":     "https://media.example/profile_banners/1/abc_normal.jpg",
		"https://media.example/profile_images/1/my_normal_pic_x.jpg": "https://media.example/profile_images/1/my_normal_pic_x.jpg",
	} {
		if got := largeAvatar(in, testHosts); got != want {
			t.Errorf("largeAvatar(%q, testHosts) = %q, want %q", in, got, want)
		}
	}
}

// FxTwitter は実在するアカウントにも一時的に404を返す (#96)。名前で引けず、IDでも
// 確かめられない (Xが答えない) あいだは、前に取れた持ち主のプロフィールを古い中身
// として出し、「無い」とは記録しない。IDで見て、前の持ち主が別のハンドルに改名して
// いたら、その人のプロフィールをこのハンドルの人として出さない。
func TestProfileStaleFallbackOnlyForTheKnownOwner(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	ctx := context.Background()
	with := func(body string) plugintest.Request { return plugintest.Request{UserID: "u1", Body: body} }
	if got := e.call(t, "POST /profile", with(`{"handle":"alice"}`)); got["state"] != "ok" {
		t.Fatalf("first profile = %v", got)
	}
	// 名前で引けず、IDでも確かめられない (Xが答えない) あいだは、前に取れた持ち主の
	// プロフィールを古い中身として出す。「無い」とは記録しない。
	expire := func() {
		t.Helper()
		if _, err := e.store.db.ExecContext(ctx, `UPDATE xm_handle_lookup SET checked_at = now() - interval '13 hours' WHERE handle = 'alice'`); err != nil {
			t.Fatal(err)
		}
	}
	expire()
	e.x.nameDown = true
	e.x.status[profileEndpoint+"id:"+xid("alice")+"?about_account=1"] = http.StatusServiceUnavailable
	if got := e.call(t, "POST /profile", with(`{"handle":"alice"}`)); got["state"] != "ok" || got["stale"] != true || got["profile"] == nil || got["xUserId"] != xid("alice") {
		t.Fatalf("404 with an unverifiable owner = %v", got)
	}
	if l, _ := e.store.HandleLookup(ctx, "alice"); l == nil || l.XUserID != xid("alice") {
		t.Fatalf("an unverified 404 was recorded as missing: %+v", l)
	}
	// IDで見て、前の持ち主が別のハンドルに改名していたら、その人のプロフィールを
	// このハンドルの人として出さない (「いまは表示できない」)。
	expire()
	delete(e.x.status, profileEndpoint+"id:"+xid("alice")+"?about_account=1")
	e.x.renamed[xid("alice")] = "alice_moved"
	if got := e.call(t, "POST /profile", with(`{"handle":"alice"}`)); got["state"] != "unavailable" || got["stale"] != true || got["profile"] != nil || got["xUserId"] != nil {
		t.Fatalf("404 after the owner renamed = %v", got)
	}
	e.x.nameDown = false
	delete(e.x.renamed, xid("alice"))
	if err := e.store.LearnHandle(ctx, xid("alice"), "alice", time.Now()); err != nil {
		t.Fatal(err)
	}
}
