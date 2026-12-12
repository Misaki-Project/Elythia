package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/elythia-network/elythia/plugin"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestRolePoliciesGateEachFeature(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	routes := []struct {
		route, body string
		policy      string // これを false にすると断られる
	}{
		{"POST /timeline", `{"scope":"all"}`, policyTimeline},
		{"POST /show", `{"postId":"1001"}`, policyPost},
		{"POST /related", `{"postId":"1001","kind":"quotes"}`, policyPost},
		{"POST /reactions", `{"postId":"1001"}`, policyPost},
		{"POST /profile", `{"handle":"alice"}`, policyProfile},
		{"POST /profile/posts", `{"handle":"alice","feed":"posts"}`, policyProfile},
		{"POST /subscribe", `{"handle":"zed"}`, policySubscribe},
	}
	for _, r := range routes {
		policies := allowAll()
		policies[r.policy] = false
		_, err := e.do(t, r.route, plugintest.Request{UserID: "u1", Body: r.body, CheckedRolePolicies: policies})
		wantStatus(t, err, http.StatusForbidden)
		if _, err := e.do(t, r.route, plugintest.Request{UserID: "u1", Body: r.body}); err != nil {
			t.Fatalf("%s with every policy: %v", r.route, err)
		}
	}
	// リアクション・リノート・画像は、タイムライン・詳細・プロフィールのどれかが使えれば通る。
	none := allowAll()
	none[policyTimeline], none[policyPost], none[policyProfile] = false, false, false
	onlyProfile := allowAll()
	onlyProfile[policyTimeline], onlyProfile[policyPost] = false, false
	for _, route := range []string{"POST /react", "POST /unreact", "POST /activity"} {
		body := `{"postId":"1001","reaction":"👍"}`
		if route == "POST /unreact" {
			body = `{"postId":"1001"}`
		} else if route == "POST /activity" {
			body = `{}`
		}
		_, err := e.do(t, route, plugintest.Request{UserID: "u1", Body: body, CheckedRolePolicies: none})
		wantStatus(t, err, http.StatusForbidden)
		if _, err := e.do(t, route, plugintest.Request{UserID: "u1", Body: body, CheckedRolePolicies: onlyProfile}); err != nil {
			t.Fatalf("%s with only the profile policy: %v", route, err)
		}
	}
	// 購読をやめるのはいつでもできる。
	if _, err := e.do(t, "POST /unsubscribe", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`, CheckedRolePolicies: none}); err != nil {
		t.Fatal(err)
	}

	// 解決できない・形が違うポリシーは、許可ではなく失敗として断る。
	broken := []plugintest.Request{
		{UserID: "u1", Body: `{"scope":"all"}`, CheckedRolePolicyError: errors.New("resolver down")},
		{UserID: "u1", Body: `{"scope":"all"}`, CheckedRolePolicies: map[string]any{policyTimeline: true}},
		{UserID: "u1", Body: `{"scope":"all"}`, CheckedRolePolicies: func() map[string]any { p := allowAll(); p[policySubscriptionLimit] = -1; return p }()},
		{UserID: "u1", Body: `{"scope":"all"}`, CheckedRolePolicies: func() map[string]any {
			p := allowAll()
			p[policySubscriptionLimit] = maxSubscriptionLimit + 1
			return p
		}()},
		{UserID: "u1", Body: `{"scope":"all"}`, CheckedRolePolicies: func() map[string]any { p := allowAll(); p[policyTimeline] = "yes"; return p }()},
	}
	for i, req := range broken {
		_, err := e.do(t, "POST /timeline", req)
		wantStatus(t, err, http.StatusInternalServerError)
		_ = i
	}
	me := e.call(t, "POST /me", plugintest.Request{UserID: "u1", Moderator: true})
	if me["moderator"] != true || me["policy"].(map[string]any)["profile"] != true {
		t.Fatalf("me = %v", me)
	}
}

func TestModeratorHidesAndRestoresPosts(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	_, err := e.do(t, "POST /admin/posts/visibility", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","hidden":true}`})
	wantStatus(t, err, http.StatusForbidden)

	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":true}`))
	got, _ := e.store.Post(ctx, "1001")
	if got.State != "hidden" {
		t.Fatalf("state = %s", got.State)
	}
	// 利用者からは消え、モデレーターには見える。取り直しても戻らない。
	if posts := e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["posts"].([]any); len(posts) != 1 {
		t.Fatalf("timeline = %v", posts)
	}
	if d := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})["post"].(map[string]any); d["state"] != "hidden" || d["text"] != "" {
		t.Fatalf("user view = %v", d)
	}
	if d := e.call(t, "POST /show", mod(`{"postId":"1001"}`))["post"].(map[string]any); d["text"] != "post 1001" {
		t.Fatalf("moderator view = %v", d)
	}
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "1001", time.Now()), true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.store.Post(ctx, "1001"); got.State != "hidden" {
		t.Fatal("a refetch restored a hidden post")
	}
	_, err = e.do(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":true}`))
	wantStatus(t, err, http.StatusNotFound)

	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":false}`))
	if got, _ := e.store.Post(ctx, "1001"); got.State != "visible" {
		t.Fatal("not restored")
	}
	_, err = e.do(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":false}`))
	wantStatus(t, err, http.StatusNotFound)
	for _, bad := range []string{`{"postId":"x","hidden":true}`, `{"postId":"1001","hidden":true,"x":1}`} {
		_, err := e.do(t, "POST /admin/posts/visibility", mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	// 削除済みのポストは、非表示の操作の対象にしない。
	if _, err := e.store.db.Exec(`UPDATE xm_post SET state = 'deleted' WHERE post_id = '900'`); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /admin/posts/visibility", mod(`{"postId":"900","hidden":true}`))
	wantStatus(t, err, http.StatusNotFound)
}

func TestBlockStopsFetchingAndHidesAccount(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	now := time.Now()
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	e.x.bodies[profileEndpoint+"alice?about_account=1"] = profileJSON(t, "alice", nil)
	e.call(t, "POST /profile", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`})
	e.call(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","reaction":"👍"}`})

	_, err := e.do(t, "POST /admin/blocks/add", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`})
	wantStatus(t, err, http.StatusForbidden)
	got := e.call(t, "POST /admin/blocks/add", mod(`{"handle":"@Alice","reason":"権利者からの申し立て"}`))
	if got["handle"] != "alice" || got["reason"] != "権利者からの申し立て" || got["blockedBy"] != "mod" {
		t.Fatalf("block = %v", got)
	}

	// 利用者には、プロフィールも一覧も見せない。モデレーターは見られる。
	if p := e.call(t, "POST /profile", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`}); p["state"] != "blocked" || p["profile"] != nil {
		t.Fatalf("user profile = %v", p)
	}
	if l := e.call(t, "POST /profile/posts", plugintest.Request{UserID: "u1", Body: `{"handle":"alice","feed":"replies"}`}); len(l["posts"].([]any)) != 0 || l["blocked"] != true {
		t.Fatalf("user list = %v", l)
	}
	mp := e.call(t, "POST /profile", mod(`{"handle":"alice"}`))
	if mp["state"] != "ok" || mp["blocked"].(map[string]any)["reason"] != "権利者からの申し立て" {
		t.Fatalf("moderator profile = %v", mp)
	}
	if l := e.call(t, "POST /profile/posts", mod(`{"handle":"alice","feed":"replies"}`)); len(l["posts"].([]any)) != 1 {
		t.Fatalf("moderator list = %v", l)
	}
	if posts := e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["posts"].([]any); len(posts) != 1 {
		t.Fatalf("timeline still shows the blocked account: %v", posts)
	}

	// 取得を止める: 定期の取得、プロフィール、一覧、詳細からの取得、保存のどれもしない。
	before := len(e.x.requests)
	p := &poller{store: e.store, client: newFxClient(e.x.client(), testCfg()), lender: lender{api: e.api, name: lenderPlugin}, cfg: testCfg(), log: slog.Default(), fallback: &feedFallback{}}
	p.cfg.ExternalFetchEnabled = true
	if err := p.FetchProfile(ctx, xid("alice"), "alice", now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := p.FetchProfileFeed(ctx, xid("alice"), "alice", feedMedia, now); err != nil {
		t.Fatal(err)
	}
	if len(e.x.requests) != before {
		t.Fatalf("fetched a blocked account: %v", e.x.requests[before:])
	}
	// 購読者が2人とも来ていても、止めた alice は選ばれない。
	if _, err := e.store.db.Exec(`INSERT INTO xm_activity (user_id, last_active_at) VALUES ('u1', $1), ('u2', $1)`, now); err != nil {
		t.Fatal(err)
	}
	if due, err := e.store.DueAccounts(ctx, defaultSettings(), now, 10); err != nil || len(due) != 1 || due[0].Handle != "bob" {
		t.Fatalf("due = %+v, %v", due, err)
	}
	e.x.statuses["2222"] = statusJSON(t, statusMap("alice", "2222", "new"))
	if got, err := p.FetchForDetail(ctx, "2222", now); err != nil || got != nil {
		t.Fatalf("detail fetch of a blocked author = %+v, %v", got, err)
	}
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "2223", now), true, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"2222", "2223"} {
		if got, _ := e.store.Post(ctx, id); got != nil {
			t.Fatalf("%s of a blocked account was stored", id)
		}
	}
	_, err = e.do(t, "POST /subscribe", plugintest.Request{UserID: "u3", Body: `{"handle":"alice"}`})
	wantStatus(t, err, http.StatusForbidden)

	list := e.call(t, "POST /admin/blocks", mod(`{}`))["blocks"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["handle"] != "alice" {
		t.Fatalf("blocks = %v", list)
	}

	// 再開すると、止めたときに隠した分だけが戻る(モデレーターが個別に隠したものは戻らない)。
	alicePost := testPost("alice", "1002", now)
	if _, err := e.store.db.Exec(`DELETE FROM xm_block WHERE handle = 'alice'`); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SavePost(ctx, xid("alice"), alicePost, true, now); err != nil {
		t.Fatal(err)
	}
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1002","hidden":true}`))
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"alice"}`))
	e.call(t, "POST /admin/blocks/remove", mod(`{"handle":"alice"}`))
	if got, _ := e.store.Post(ctx, "1001"); got.State != "visible" {
		t.Fatalf("1001 = %s", got.State)
	}
	if got, _ := e.store.Post(ctx, "1002"); got.State != "hidden" {
		t.Fatalf("a moderator-hidden post came back: %s", got.State)
	}
	if b, _ := e.store.BlockedFor(ctx, xid("alice"), "alice"); b != nil {
		t.Fatal("still blocked")
	}
	_, err = e.do(t, "POST /admin/blocks/remove", mod(`{"handle":"alice"}`))
	wantStatus(t, err, http.StatusNotFound)
	for _, bad := range []string{`{"handle":"bad handle"}`, `{"handle":"alice","x":1}`} {
		_, err := e.do(t, "POST /admin/blocks/add", mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
		_, err = e.do(t, "POST /admin/blocks/remove", mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	long := make([]byte, maxBlockReason+1)
	for i := range long {
		long[i] = 'a'
	}
	_, err = e.do(t, "POST /admin/blocks/add", mod(`{"handle":"alice","reason":"`+string(long)+`"}`))
	wantStatus(t, err, http.StatusBadRequest)
}

func TestBlockWithPurgeDeletesStoredData(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	e.x.bodies[profileEndpoint+"alice?about_account=1"] = profileJSON(t, "alice", nil)
	e.call(t, "POST /profile", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`})
	e.call(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","reaction":"👍"}`})
	if err := e.store.MarkProfileFeed(ctx, xid("alice"), feedPosts, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	e.call(t, "POST /admin/blocks/add", plugintest.Request{UserID: "mod", Moderator: true, Body: `{"handle":"alice","purge":true}`})
	if got, _ := e.store.Post(ctx, "1001"); got != nil {
		t.Fatal("post was not purged")
	}
	if got, _ := e.store.Profile(ctx, xid("alice")); got != nil {
		t.Fatal("profile was not purged")
	}
	if st, _ := e.store.ProfileFeedState(ctx, xid("alice"), feedPosts); st != nil {
		t.Fatal("feed state was not purged")
	}
	var reactions int
	if err := e.store.db.QueryRow(`SELECT count(*) FROM xm_reaction`).Scan(&reactions); err != nil || reactions != 0 {
		t.Fatalf("reactions = %d, %v", reactions, err)
	}
	// ほかのアカウントのポストは残る。
	if got, _ := e.store.Post(ctx, "900"); got == nil || got.State != "visible" {
		t.Fatalf("other account = %+v", got)
	}
}

func TestModeratorActionsAreRecordedInTheModerationLog(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":true}`))
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":false}`))
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"Bob","reason":"申し立て","purge":true}`))
	e.call(t, "POST /admin/blocks/remove", mod(`{"handle":"bob"}`))
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u9", Body: `{"handle":"zed"}`})
	e.call(t, "POST /admin/review", mod(`{"xUserId":"`+xid("zed")+`","approve":true}`))
	admin := plugintest.Request{UserID: "admin", Administrator: true}
	cfg := defaultSettings()
	cfg.MaxAccounts = 7
	raw, _ := json.Marshal(cfg)
	admin.Body = string(raw)
	e.call(t, "POST /admin/settings/update", admin)
	// 失敗した操作は残さない。
	_, err := e.do(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":false}`))
	wantStatus(t, err, http.StatusNotFound)
	_, err = e.do(t, "POST /admin/blocks/remove", mod(`{"handle":"bob"}`))
	wantStatus(t, err, http.StatusNotFound)

	logs := e.h.ModerationLogs()
	type row struct{ who, action, target, reason string }
	want := []row{
		{"mod", "hidePost", "1001", ""},
		{"mod", "unhidePost", "1001", ""},
		{"mod", "blockAccount", "@bob", "申し立て"},
		{"mod", "unblockAccount", "@bob", ""},
		{"mod", "approveAccount", "@zed", ""},
		{"admin", "updateSettings", "", ""},
	}
	if len(logs) != len(want) {
		t.Fatalf("logs = %+v", logs)
	}
	for i, w := range want {
		g := logs[i]
		if (row{g.ModeratorID, g.Action, g.Target, g.Reason}) != w {
			t.Errorf("log %d = %+v, want %+v", i, g, w)
		}
	}
	if logs[0].Info["author"] != "@alice" || logs[0].Info["url"] != "https://x.com/alice/status/1001" {
		t.Errorf("hidePost info = %v", logs[0].Info)
	}
	// 本文の冒頭とメディアの件数も渡す (縮めるのは本体)。表示に戻すときも同じ。
	for _, i := range []int{0, 1} {
		if p := logs[i].Preview; p == nil || *p != (plugin.ModerationLogPreview{Text: "post 1001", MediaCount: 1}) {
			t.Errorf("%s preview = %+v", logs[i].Action, p)
		}
	}
	for _, i := range []int{2, 3, 4, 5} {
		if logs[i].Preview != nil {
			t.Errorf("%s has a preview, but its target is not a post", logs[i].Action)
		}
	}
	if logs[2].Info["purge"] != true {
		t.Errorf("blockAccount info = %v", logs[2].Info)
	}
	after, _ := logs[5].Info["after"].(settings)
	before, _ := logs[5].Info["before"].(settings)
	if after.MaxAccounts != 7 || before.MaxAccounts != defaultSettings().MaxAccounts || !after.UpdatedAt.IsZero() {
		t.Errorf("updateSettings info = %+v", logs[5].Info)
	}
}

func TestMediaCountCountsPhotosAndTheVideo(t *testing.T) {
	p := post{Photos: []photo{{URL: "a"}, {URL: "b"}}}
	if got := mediaCount(p); got != 2 {
		t.Errorf("photos only = %d", got)
	}
	p.HasVideo = true
	if got := mediaCount(p); got != 3 {
		t.Errorf("photos and a video = %d", got)
	}
	if got := mediaCount(post{HasVideo: true}); got != 1 {
		t.Errorf("video only = %d", got)
	}
}

func TestModeratorHiddenPostStaysHiddenThroughPurgeAndUnblock(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	full, err := e.store.Post(ctx, "1001")
	if err != nil || full == nil {
		t.Fatalf("seed = %+v, %v", full, err)
	}
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":true}`))
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"alice","purge":true}`))

	// 行は残り、中身だけが消える。
	got, err := e.store.Post(ctx, "1001")
	if err != nil || got == nil || got.State != "hidden" {
		t.Fatalf("hidden post after purge = %+v, %v", got, err)
	}
	if got.Post.Text != "" || len(got.Post.Photos) != 0 || got.Post.Author.Name != "" || got.Post.Author.AvatarURL != "" ||
		got.Post.ID != "1001" || got.Post.Author.ScreenName != full.Post.Author.ScreenName || got.Post.URL != full.Post.URL {
		t.Fatalf("hidden post kept its content after purge: %+v", got.Post)
	}

	// 再開して取り直しても、隠したままになる。
	e.call(t, "POST /admin/blocks/remove", mod(`{"handle":"alice"}`))
	if err := e.store.SavePost(ctx, xid("alice"), full.Post, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ = e.store.Post(ctx, "1001")
	if got == nil || got.State != "hidden" || got.Post.Text != full.Post.Text {
		t.Fatalf("refetched post = %+v", got)
	}
	shown := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})
	if p, _ := shown["post"].(map[string]any); p["text"] != nil && p["text"] != "" {
		t.Fatalf("a user sees the hidden post: %v", shown)
	}
}

func TestAdminFetchStatusShowsBudgetsBorrowingAndPause(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true, "feedPerHour": 50, "treePerHour": 7})
	mod := plugintest.Request{UserID: "mod", Moderator: true}
	_, err := e.do(t, "POST /admin/fetch-status", plugintest.Request{UserID: "u1"})
	wantStatus(t, err, http.StatusForbidden)

	ctx := context.Background()
	now := time.Now()
	for range 3 {
		if ok, err := e.store.TakeBudget(ctx, "feed", 50, now); err != nil || !ok {
			t.Fatal(err)
		}
	}
	if ok, err := e.store.TakeBudget(ctx, "tree", 7, now); err != nil || !ok {
		t.Fatal(err)
	}
	// 前の1時間の分は数えない。
	if ok, err := e.store.TakeBudget(ctx, "feed", 50, now.Add(-time.Hour)); err != nil || !ok {
		t.Fatal(err)
	}
	e.api.borrowed = []string{"poll", "interactive"}
	got := e.call(t, "POST /admin/fetch-status", mod)
	feed, _ := got["feed"].(map[string]any)
	tree, _ := got["tree"].(map[string]any)
	if feed["used"] != float64(3) || feed["perHour"] != float64(50) || tree["used"] != float64(1) || tree["perHour"] != float64(7) ||
		got["borrowed"] != float64(2) || got["pause"] != nil || got["timelineFallbackUntil"] != nil || got["lenderUnavailable"] != nil {
		t.Fatalf("status = %v", got)
	}

	// 止まっているとき・既定のタイムラインから切り替えているときは、それも出す。
	e.api.paused = true
	sharedFeedFallback.start(now)
	got = e.call(t, "POST /admin/fetch-status", mod)
	if p, _ := got["pause"].(map[string]any); p["reportedBy"] != "fxtwitter-preview" || got["timelineFallbackUntil"] == nil {
		t.Fatalf("status while paused = %v", got)
	}

	// 貸し手に聞けなくても、手元の分は出す。
	e.api.lendErr = errors.New("lender down")
	got = e.call(t, "POST /admin/fetch-status", mod)
	if got["lenderUnavailable"] != true || got["feed"] == nil {
		t.Fatalf("status without the lender = %v", got)
	}
}
