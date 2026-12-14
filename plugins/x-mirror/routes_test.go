package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxtext"
	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

type routeEnv struct {
	h      *plugintest.Harness
	routes plugintest.Handlers
	store  *store
	x      *fakeX
	api    *fakeAPI
}

func newRouteEnv(t *testing.T, config map[string]any, opts ...func(*plugintest.Harness) *plugintest.Harness) routeEnv {
	t.Helper()
	db := migratedDB(t)
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	// ルートの poller はプロセスで共有する切り替えの状態を使う。テストの間で漏れないよう
	// 始めと終わりに戻す (-shuffle で順序が変わっても、ほかのテストに効かない)。
	resetSharedFeedFallback()
	t.Cleanup(resetSharedFeedFallback)
	h := plugintest.New(t).WithName("x-mirror").WithDB(db).WithAPI(api).WithHTTPClient(x.client()).WithConfig(withTestHosts(config))
	for _, opt := range opts {
		h = opt(h)
	}
	e := routeEnv{routes: h.Routes(Plugin), store: newStore(db), x: x, api: api, h: h}
	// テストでよく使うアカウントは、ハンドルとIDの対応を知っている状態から始める
	// (外への取得を止めた設定でも購読できるように)。対応を引くこと自体は、これら以外の
	// ハンドルで確かめる。
	for _, handle := range knownHandles {
		if err := e.store.LearnHandle(context.Background(), xid(handle), handle, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

var knownHandles = []string{"alice", "bob", "carol", "dave", "erin", "zed"}

// allowAll is the policy set of a role that may use everything in x-mirror.
func allowAll() map[string]any {
	return map[string]any{policyTimeline: true, policyPost: true, policyProfile: true, policySubscribe: true, policySubscriptionLimit: 2}
}

// do calls a route. ログインしたリクエストにポリシーが無ければ、全部を許すロールとして呼ぶ。
func (e routeEnv) do(t *testing.T, route string, req plugintest.Request) (any, error) {
	t.Helper()
	if req.UserID != "" && req.CheckedRolePolicies == nil && req.CheckedRolePolicyError == nil {
		req.CheckedRolePolicies = allowAll()
	}
	return e.routes.Call(t, route, req)
}

func (e routeEnv) call(t *testing.T, route string, req plugintest.Request) map[string]any {
	t.Helper()
	got, err := e.do(t, route, req)
	if err != nil {
		t.Fatalf("%s: %v", route, err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s: %s", route, raw)
		}
	}
	return out
}

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	var se *plugin.StatusError
	if !errors.As(err, &se) || se.Status != status {
		t.Fatalf("error = %v, want status %d", err, status)
	}
}

func TestRoutesRequireLogin(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	for _, route := range []string{"POST /activity", "POST /me", "POST /subscribe", "POST /unsubscribe", "POST /timeline", "POST /show", "POST /react", "POST /unreact", "POST /reactions", "POST /related", "POST /renote", "POST /translate", "GET /media/:postId/:kind/:index"} {
		_, err := e.do(t, route, plugintest.Request{Body: `{}`})
		wantStatus(t, err, http.StatusUnauthorized)
	}
	for _, route := range []string{"POST /admin/settings", "POST /admin/accounts", "POST /admin/review", "POST /admin/posts/visibility", "POST /admin/blocks", "POST /admin/blocks/add", "POST /admin/blocks/remove", "POST /admin/account", "POST /admin/account/subscribers", "POST /admin/account/subscribers/remove"} {
		_, err := e.do(t, route, plugintest.Request{UserID: "u1", Body: `{}`})
		wantStatus(t, err, http.StatusForbidden)
	}
	_, err := e.do(t, "POST /admin/settings/update", plugintest.Request{UserID: "m", Moderator: true, Body: `{}`})
	wantStatus(t, err, http.StatusForbidden)
}

func TestSubscriptionRoutes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	user := plugintest.Request{UserID: "u1"}
	req := func(body string) plugintest.Request { r := user; r.Body = body; return r }

	got := e.call(t, "POST /subscribe", req(`{"handle":"@Alice"}`))
	if got["handle"] != "alice" || got["status"] != "pending" {
		t.Fatalf("subscribe = %v", got)
	}
	for _, bad := range []string{`{"handle":"has space"}`, `{"handle":"a234567890123456"}`, `{}x`} {
		_, err := e.do(t, "POST /subscribe", req(bad))
		wantStatus(t, err, http.StatusBadRequest)
		_, err = e.do(t, "POST /unsubscribe", req(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	me := e.call(t, "POST /me", user)
	if subs := me["subscriptions"].([]any); len(subs) != 1 || me["mode"] != "approval" || me["externalFetchEnabled"] != false {
		t.Fatalf("me = %v", me)
	}

	admin := plugintest.Request{UserID: "admin", Administrator: true}
	cfg := defaultSettings()
	cfg.MaxAccounts = 2
	raw, _ := json.Marshal(cfg)
	admin.Body = string(raw)
	if got := e.call(t, "POST /admin/settings/update", admin); got["maxAccounts"] != float64(2) {
		t.Fatalf("update = %v", got)
	}
	// 利用者ごとの上限はロールのポリシーで決まる(u1 は1つ購読済み)。
	limited := req(`{"handle":"bob"}`)
	limited.CheckedRolePolicies = allowAll()
	limited.CheckedRolePolicies[policySubscriptionLimit] = 1
	_, err := e.do(t, "POST /subscribe", limited)
	wantStatus(t, err, http.StatusConflict)
	if me := e.call(t, "POST /me", limited); me["maxSubscriptions"] != float64(1) {
		t.Fatalf("me limit = %v", me["maxSubscriptions"])
	}
	if _, err := e.do(t, "POST /subscribe", plugintest.Request{UserID: "u2", Body: `{"handle":"bob"}`}); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /subscribe", plugintest.Request{UserID: "u3", Body: `{"handle":"carol"}`})
	wantStatus(t, err, http.StatusConflict)

	mod := plugintest.Request{UserID: "mod", Moderator: true}
	mod.Body = `{"status":"pending"}`
	if accounts := e.call(t, "POST /admin/accounts", mod)["accounts"].([]any); len(accounts) != 2 {
		t.Fatalf("pending = %v", accounts)
	}
	mod.Body = `{"status":"weird"}`
	_, err = e.do(t, "POST /admin/accounts", mod)
	wantStatus(t, err, http.StatusBadRequest)
	mod.Body = `{"xUserId":"` + xid("bob") + `","approve":false}`
	e.call(t, "POST /admin/review", mod)
	_, err = e.do(t, "POST /subscribe", plugintest.Request{UserID: "u4", Body: `{"handle":"bob"}`})
	wantStatus(t, err, http.StatusForbidden)
	mod.Body = `{"xUserId":"` + xid("nobody") + `","approve":true}`
	_, err = e.do(t, "POST /admin/review", mod)
	wantStatus(t, err, http.StatusNotFound)
	for _, bad := range []string{`{"xUserId":"bad id","approve":true}`, `{"handle":"bob","approve":true}`} {
		mod.Body = bad
		_, err = e.do(t, "POST /admin/review", mod)
		wantStatus(t, err, http.StatusBadRequest)
	}

	e.call(t, "POST /unsubscribe", req(`{"handle":"alice"}`))
	if subs := e.call(t, "POST /me", user)["subscriptions"].([]any); len(subs) != 0 {
		t.Fatalf("after unsubscribe = %v", subs)
	}

	admin.Body = `{"mode":"nope"}`
	_, err = e.do(t, "POST /admin/settings/update", admin)
	wantStatus(t, err, http.StatusBadRequest)
	if got := e.call(t, "POST /admin/settings", mod); got["mode"] != "approval" {
		t.Fatalf("settings = %v", got)
	}
}

func seedTimeline(t *testing.T, e routeEnv) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, e.store, "alice", nil, "u1")
	approvedAccount(t, e.store, "bob", nil, "u2")
	root := testPost("bob", "900", now.Add(-time.Hour))
	quoted := testPost("carol", "800", now.Add(-2*time.Hour))
	quoted.Photos = []photo{{URL: "https://media.example/media/q.jpg"}}
	reply := testPost("alice", "1001", now)
	reply.ReplyToID, reply.ReplyToHandle, reply.QuoteID = "900", "bob", "800"
	reply.Photos = []photo{{URL: "https://media.example/media/a.jpg"}}
	reply.HasVideo = true
	reply.Videos = []video{{Thumb: "https://media.example/media/v.jpg", Source: "https://video.example/ext_tw_video/1/pu/vid/720x1280/v.mp4", DurationMS: 12300}}
	for _, p := range []struct {
		handle string
		post   post
		tl     bool
	}{{"bob", root, true}, {"carol", quoted, false}, {"alice", reply, true}} {
		if err := e.store.SavePost(ctx, xid(p.handle), p.post, p.tl, now); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTimelineAndDetailRoutes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	u1 := plugintest.Request{UserID: "u1", Body: `{"scope":"subscribed"}`}
	posts := e.call(t, "POST /timeline", u1)["posts"].([]any)
	if len(posts) != 1 {
		t.Fatalf("subscribed = %v", posts)
	}
	first := posts[0].(map[string]any)
	if first["id"] != "1001" || !strings.HasPrefix(first["author"].(map[string]any)["avatarUrl"].(string), "/api/plugin/x-mirror/media/1001/avatar/0") ||
		first["photos"].([]any)[0].(map[string]any)["url"] != "/api/plugin/x-mirror/media/1001/photo/0" ||
		first["videoThumb"] != "/api/plugin/x-mirror/media/1001/video/0" || first["quote"].(map[string]any)["id"] != "800" {
		t.Fatalf("timeline post = %v", first)
	}
	u1.Body = `{"scope":"all","limit":500}`
	if all := e.call(t, "POST /timeline", u1)["posts"].([]any); len(all) != 2 {
		t.Fatalf("all = %v", all)
	}
	for _, bad := range []string{`{"scope":"home"}`, `{"scope":"all","untilId":"x"}`, `{"scope":"all","extra":1}`} {
		u1.Body = bad
		_, err := e.do(t, "POST /timeline", u1)
		wantStatus(t, err, http.StatusBadRequest)
	}

	u1.Body = `{"postId":"1001"}`
	detail := e.call(t, "POST /show", u1)
	ancestors := detail["ancestors"].([]any)
	if len(ancestors) != 1 || ancestors[0].(map[string]any)["id"] != "900" || detail["xThread"] != nil {
		t.Fatalf("detail = %v", detail)
	}
	u1.Body = `{"postId":"900"}`
	root := e.call(t, "POST /show", u1)
	if ancestors, ok := root["ancestors"].([]any); !ok || len(ancestors) != 0 {
		t.Fatalf("ancestors of a root post = %#v, want an empty array", root["ancestors"])
	}
	u1.Body = `{"postId":"555"}`
	_, err := e.do(t, "POST /show", u1)
	wantStatus(t, err, http.StatusNotFound)
	u1.Body = `{"postId":"abc"}`
	_, err = e.do(t, "POST /show", u1)
	wantStatus(t, err, http.StatusBadRequest)
}

func TestDetailFetchesMissingParentsOnlyWhenEnabled(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	ctx := context.Background()
	now := time.Now()
	approvedAccount(t, e.store, "alice", nil, "u1")
	reply := testPost("alice", "1001", now)
	reply.ReplyToID = "700"
	if err := e.store.SavePost(ctx, xid("alice"), reply, true, now); err != nil {
		t.Fatal(err)
	}
	e.x.statuses["700"] = statusJSON(t, statusMap("dave", "700", "parent", replyTo("erin", "600"), quoting(statusMap("frank", "650", "q"))))
	// 600 は404なので、そこでさかのぼるのをやめる。
	detail := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})
	ancestors := detail["ancestors"].([]any)
	if len(ancestors) != 1 || ancestors[0].(map[string]any)["id"] != "700" {
		t.Fatalf("ancestors = %v", ancestors)
	}
	if len(e.api.borrowed) != 2 || e.api.borrowed[0] != "interactive" {
		t.Fatalf("borrowed = %v", e.api.borrowed)
	}
	if q, _ := e.store.Post(ctx, "650"); q == nil {
		t.Fatal("quote of the parent was not kept")
	}
	// 2回目は手元から出すので取りに行かない。
	before := e.x.count(statusEndpoint)
	e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})
	if e.x.count(statusEndpoint) != before+1 { // 600 だけ再挑戦する
		t.Fatalf("status requests = %d -> %d", before, e.x.count(statusEndpoint))
	}
	// 手元に無いポストそのものも、詳細を開いたときは取りに行く。
	e.x.statuses["4321"] = statusJSON(t, statusMap("gina", "4321", "direct"))
	if got := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"4321"}`}); got["post"].(map[string]any)["id"] != "4321" {
		t.Fatalf("direct = %v", got)
	}
	e.x.status[statusEndpoint+"4444"] = http.StatusTooManyRequests
	_, err := e.do(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"4444"}`})
	wantStatus(t, err, http.StatusServiceUnavailable) // 429 は一時的なこととして返す
	if len(e.api.reports) != 1 {
		t.Fatalf("429 was not reported: %v", e.api.reports)
	}
	e.x.status[statusEndpoint+"4445"] = http.StatusInternalServerError
	if _, err := e.do(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"4445"}`}); err == nil {
		t.Fatal("upstream failure was hidden")
	}
}

func TestDeletedPostsAreVisibleOnlyToModerators(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	if _, err := e.store.db.Exec(`UPDATE xm_post SET state = 'deleted', deleted_at = now() WHERE post_id IN ('900', '800')`); err != nil {
		t.Fatal(err)
	}
	user := plugintest.Request{UserID: "u1", Body: `{"postId":"900"}`}
	got := e.call(t, "POST /show", user)["post"].(map[string]any)
	if got["state"] != "deleted" || got["text"] != "" {
		t.Fatalf("user view = %v", got)
	}
	user.Body = `{"postId":"1001"}`
	detail := e.call(t, "POST /show", user)
	parent := detail["ancestors"].([]any)[0].(map[string]any)
	quote := detail["post"].(map[string]any)["quote"].(map[string]any)
	if parent["state"] != "deleted" || parent["text"] != "" || quote["state"] != "deleted" || quote["text"] != "" {
		t.Fatalf("placeholders = %v / %v", parent, quote)
	}
	mod := plugintest.Request{UserID: "mod", Moderator: true, Body: `{"postId":"900"}`}
	if got := e.call(t, "POST /show", mod)["post"].(map[string]any); got["text"] != "post 900" {
		t.Fatalf("moderator view = %v", got)
	}
	mod.Body = `{"postId":"1001"}`
	if q := e.call(t, "POST /show", mod)["post"].(map[string]any)["quote"].(map[string]any); q["text"] != "post 800" {
		t.Fatalf("moderator quote = %v", q)
	}
	_, err := e.do(t, "GET /media/:postId/:kind/:index", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "800", "kind": "photo", "index": "0"}})
	wantStatus(t, err, http.StatusNotFound)
	if _, err := e.do(t, "GET /media/:postId/:kind/:index", plugintest.Request{UserID: "mod", Moderator: true, Params: map[string]string{"postId": "800", "kind": "photo", "index": "0"}}); err != nil {
		t.Fatalf("moderator media = %v", err)
	}
}

func TestReactionAndRenoteRoutes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	u1 := plugintest.Request{UserID: "u1"}
	with := func(body string) plugintest.Request { r := u1; r.Body = body; return r }

	e.call(t, "POST /react", with(`{"postId":"1001","reaction":"👍"}`))
	for _, bad := range []string{`{"postId":"1001","reaction":"like"}`, `{"postId":"1001","reaction":""}`, `{"postId":"1001","reaction":"👍 "}`, `{"postId":"x","reaction":"👍"}`} {
		_, err := e.do(t, "POST /react", with(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err := e.do(t, "POST /react", with(`{"postId":"555","reaction":"👍"}`))
	wantStatus(t, err, http.StatusNotFound)
	post := e.call(t, "POST /timeline", with(`{"scope":"subscribed"}`))["posts"].([]any)[0].(map[string]any)
	if r := post["reactions"].(map[string]any); r["mine"] != "👍" {
		t.Fatalf("reactions = %v", r)
	}
	// 本体のピッカーが返す `:name:` は `:name@.:` で持ち、絞り込みもどちらの形で引ける (#92)。
	e.call(t, "POST /react", with(`{"postId":"1001","reaction":":blob:"}`))
	post = e.call(t, "POST /timeline", with(`{"scope":"subscribed"}`))["posts"].([]any)[0].(map[string]any)
	if r := post["reactions"].(map[string]any); r["mine"] != ":blob@.:" {
		t.Fatalf("custom reaction = %v", r)
	}
	if got, err := e.do(t, "POST /reactions", with(`{"postId":"1001","reaction":":blob:"}`)); err != nil || len(got.([]reactionUser)) != 1 {
		t.Fatalf("reaction users by :blob: = %v, %v", got, err)
	}
	e.call(t, "POST /unreact", with(`{"postId":"1001"}`))
	_, err = e.do(t, "POST /unreact", with(`{"postId":"x"}`))
	wantStatus(t, err, http.StatusBadRequest)

	got := e.call(t, "POST /renote", with(`{"postId":"1001"}`))
	if got["kind"] != "renote" || e.api.notes[0]["text"] != "https://x.com/alice/status/1001" || e.api.notes[0]["visibility"] != "public" || e.api.noteUsers[0] != "u1" {
		t.Fatalf("renote = %v / %v", got, e.api.notes)
	}
	got = e.call(t, "POST /renote", with(`{"postId":"1001","text":"これ","visibility":"home"}`))
	if got["kind"] != "quote" || e.api.notes[1]["text"] != "これ\n\nhttps://x.com/alice/status/1001" || e.api.notes[1]["visibility"] != "home" {
		t.Fatalf("quote = %v / %v", got, e.api.notes)
	}
	// フォロワー限定のリノートも記録して数える (#102)。詳細は種類ごとの数を返す。
	got = e.call(t, "POST /renote", with(`{"postId":"1001","visibility":"followers"}`))
	if got["kind"] != "renote" || e.api.notes[2]["visibility"] != "followers" {
		t.Fatalf("followers renote = %v / %v", got, e.api.notes)
	}
	detail := e.call(t, "POST /show", with(`{"postId":"1001"}`))
	if counts := detail["localCounts"].(map[string]any); counts["renote"] != float64(2) || counts["quote"] != float64(1) {
		t.Fatalf("local counts = %v", counts)
	}
	for _, bad := range []string{`{"postId":"1001","visibility":"specified"}`, `{"postId":"x"}`} {
		_, err := e.do(t, "POST /renote", with(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err = e.do(t, "POST /renote", with(`{"postId":"555"}`))
	wantStatus(t, err, http.StatusNotFound)
	_, err = e.do(t, "POST /renote", with(`{"postId":"1001","text":"fail"}`))
	if err == nil {
		t.Fatal("note failure was hidden")
	}
}

func TestMediaProxyServesOnlyStoredImages(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	get := func(id, kind, index string) (any, error) {
		return e.do(t, "GET /media/:postId/:kind/:index", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": id, "kind": kind, "index": index}})
	}
	got, err := get("1001", "photo", "0")
	if err != nil {
		t.Fatal(err)
	}
	if blob, ok := got.(plugin.Blob); !ok || blob.ContentType != "image/png" || string(blob.Body) != "png-bytes" {
		t.Fatalf("blob = %#v", got)
	}
	for _, c := range [][3]string{{"1001", "photo", "1"}, {"1001", "banner", "0"}, {"555", "photo", "0"}, {"900", "photo", "0"}} {
		_, err := get(c[0], c[1], c[2])
		wantStatus(t, err, http.StatusNotFound)
	}
	for _, c := range [][3]string{{"x", "photo", "0"}, {"1001", "photo", "-1"}, {"1001", "photo", "a"}} {
		_, err := get(c[0], c[1], c[2])
		wantStatus(t, err, http.StatusBadRequest)
	}
	if _, err := get("1001", "avatar", "0"); err != nil {
		t.Fatal(err)
	}
	// 一覧の縮小版は、同じ画像の name=small を取りに行く。範囲の外は 404。
	stored, _ := e.store.Post(context.Background(), "1001")
	if _, err := get("1001", "thumb", "0"); err != nil {
		t.Fatal(err)
	}
	if want := smallImage(stored.Post.Photos[0].URL, testHosts); e.x.count(want) != 1 || !strings.Contains(want, "name=small") {
		t.Fatalf("thumb requested %v, want %s", e.x.requests, want)
	}
	_, err = get("1001", "thumb", "1")
	wantStatus(t, err, http.StatusNotFound)
	e.x.status["https://media.example/media/v.jpg"] = http.StatusNotFound
	_, err = get("1001", "video", "0")
	wantStatus(t, err, http.StatusBadGateway)

	disabled := newRouteEnv(t, map[string]any{})
	seedTimeline(t, disabled)
	_, err = disabled.do(t, "GET /media/:postId/:kind/:index", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "1001", "kind": "photo", "index": "0"}})
	wantStatus(t, err, http.StatusNotFound)
	if len(disabled.x.requests) != 0 {
		t.Fatalf("disabled proxy made requests: %v", disabled.x.requests)
	}
}

// 動画は、fxtwitter-preview が nativeProxy のときだけ中継する (#95)。中継先は保存した
// ときに選んだ video.example の MP4 で、画面には URL を出さず、中継できるかだけを返す。
func TestVideoRelayFollowsTheLendersPlaybackMode(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	get := func(id string, user string) (any, error) {
		return e.do(t, "GET /video/:postId", plugintest.Request{UserID: user, Params: map[string]string{"postId": id}})
	}
	posts := e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["posts"].([]any)
	var first map[string]any
	for _, p := range posts {
		if m := p.(map[string]any); m["id"] == "1001" {
			first = m
		}
	}
	if first["videoAvailable"] != true || first["videoDurationMs"] != float64(12300) || first["videoSource"] != nil {
		t.Fatalf("video fields = %v / %v / %v", first["videoAvailable"], first["videoDurationMs"], first["videoSource"])
	}
	if mode := e.call(t, "POST /me", plugintest.Request{UserID: "u1"})["videoPlaybackMode"]; mode != "linkOnly" {
		t.Fatalf("mode = %v", mode)
	}
	// linkOnly のあいだは中継しない。
	_, err := get("1001", "u1")
	wantStatus(t, err, http.StatusNotFound)

	e2 := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	e2.api.videoMode = "nativeProxy"
	seedTimeline(t, e2)
	// 枠は、リクエストが終わる (書き終える) まで持つ。書き込みにも上限を置く。
	reqCtx, endRequest := context.WithCancel(context.Background())
	got, err := e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u1", Ctx: reqCtx, Params: map[string]string{"postId": "1001"}})
	if blob, ok := got.(plugin.Blob); err != nil || !ok || blob.ContentType != "video/mp4" || string(blob.Body) != testMP4 || blob.CacheControl != "private, no-store" || blob.WriteTimeout <= 0 {
		t.Fatalf("video = %#v, %v", got, err)
	}
	if n := relaysRunning(); n != 1 {
		t.Fatalf("relays running while writing = %d", n)
	}
	endRequest()
	deadline := time.Now().Add(2 * time.Second)
	for relaysRunning() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := relaysRunning(); n != 0 {
		t.Fatalf("relays running after the request = %d", n)
	}
	if e2.x.count("https://video.example/ext_tw_video/1/pu/vid/720x1280/v.mp4") != 1 {
		t.Fatalf("requests = %v", e2.x.requests)
	}
	// 再生方式はしばらく覚えておく (呼ぶたびに fxtwitter-preview へ聞かない)。
	e2.api.videoMode = "officialEmbed"
	if mode := e2.call(t, "POST /me", plugintest.Request{UserID: "u1"})["videoPlaybackMode"]; mode != "nativeProxy" {
		t.Fatalf("cached mode = %v", mode)
	}
	// 聞けないときや、知らない答えのときは再生しない。
	e3 := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	e3.api.videoMode = "somethingElse"
	if mode := e3.call(t, "POST /me", plugintest.Request{UserID: "u1"})["videoPlaybackMode"]; mode != "linkOnly" {
		t.Fatalf("unknown mode = %v", mode)
	}
	// 動画の無いポスト、無いポスト、形の違うID。
	_, err = e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "900"}})
	wantStatus(t, err, http.StatusNotFound)
	_, err = e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "555"}})
	wantStatus(t, err, http.StatusNotFound)
	_, err = e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "x"}})
	wantStatus(t, err, http.StatusBadRequest)
	// 動画でない応答は返さない。
	if _, err := e2.store.db.ExecContext(context.Background(), `UPDATE xm_post SET payload = jsonb_set(payload, '{videos,0,source}', '"https://video.example/html/v.mp4"') WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u2", Params: map[string]string{"postId": "1001"}})
	wantStatus(t, err, http.StatusBadGateway)
	// MP4 でない中身も返さない。断ったときは枠を放す。
	if _, err := e2.store.db.ExecContext(context.Background(), `UPDATE xm_post SET payload = jsonb_set(payload, '{videos,0,source}', '"https://video.example/junk/v.mp4"') WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u4", Params: map[string]string{"postId": "1001"}})
	wantStatus(t, err, http.StatusBadGateway)
	if n := relaysRunning(); n != 0 {
		t.Fatalf("relays running after a refused video = %d", n)
	}
	// 非表示のポストはモデレーターにだけ。
	if _, err := e2.store.db.ExecContext(context.Background(), `UPDATE xm_post SET state = 'hidden', payload = jsonb_set(payload, '{videos,0,source}', '"https://video.example/ext_tw_video/1/pu/vid/720x1280/v.mp4"') WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "u3", Params: map[string]string{"postId": "1001"}})
	wantStatus(t, err, http.StatusNotFound)
	if _, err := e2.do(t, "GET /video/:postId", plugintest.Request{UserID: "mod", Moderator: true, Params: map[string]string{"postId": "1001"}}); err != nil {
		t.Fatal(err)
	}
}

func relaysRunning() int {
	videoRelay.mu.Lock()
	defer videoRelay.mu.Unlock()
	return videoRelay.running
}

// 同時に運ぶ数と、1人が1分に始める数を絞る。
func TestRelayGateBoundsActiveAndPerMinute(t *testing.T) {
	g := newRelayGate(2, 3)
	now := time.Now()
	r1, ok1 := g.acquire("a", now)
	r2, ok2 := g.acquire("b", now)
	if _, ok := g.acquire("c", now); !ok1 || !ok2 || ok {
		t.Fatal("more relays than the limit ran at once")
	}
	r1()
	r1()
	r2()
	for i := range 2 {
		r, ok := g.acquire("a", now)
		if !ok {
			t.Fatalf("relay %d of a was refused", i+2)
		}
		r()
	}
	if _, ok := g.acquire("a", now); ok {
		t.Fatal("a started more than 3 in a minute")
	}
	if r, ok := g.acquire("a", now.Add(time.Minute)); !ok {
		t.Fatal("a was refused after a minute")
	} else {
		r()
	}
}

func TestActivityRouteMarksReturningUsers(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	got := e.call(t, "POST /activity", plugintest.Request{UserID: "u1"})
	if got["returning"] != true {
		t.Fatalf("first activity = %v", got)
	}
	if got := e.call(t, "POST /activity", plugintest.Request{UserID: "u1"}); got["returning"] != false {
		t.Fatalf("second activity = %v", got)
	}
}

// 本体のピッカーは `:name:` を返し、本体のリアクションの部品は `:name@.:` を
// ローカルのカスタム絵文字として描く。保存は後者に揃える (#92)。
func TestNormalizeReaction(t *testing.T) {
	for in, want := range map[string]string{":blob:": ":blob@.:", ":blob@.:": ":blob@.:", "👍": "👍"} {
		if got := normalizeReaction(in); got != want {
			t.Errorf("normalizeReaction(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidReaction(t *testing.T) {
	for _, ok := range []string{"👍", "🎉", ":blob_cat:", ":blob_cat@.:", "❤️", "🇯🇵"} {
		if !validReaction(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "a", "👍a", ":bad name:", ":blob@remote.example:", "👍👍👍👍👍👍👍👍👍", "​\n"} {
		if validReaction(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLoadConfigValidation(t *testing.T) {
	for name, raw := range map[string]map[string]any{
		"http feed":         {"feedURLTemplate": "http://example.test/{handle}"},
		"no placeholder":    {"feedURLTemplate": "https://example.test/feed"},
		"zero feed budget":  {"feedPerHour": 0},
		"negative tree":     {"treePerHour": -1},
		"huge timeout":      {"requestTimeoutSeconds": 31},
		"tiny response":     {"maxResponseBytes": 10},
		"tiny media":        {"mediaMaxBytes": 1},
		"zero accounts":     {"pollAccountsPerRun": 0},
		"too many per poll": {"newPostsPerPoll": 51},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(raw)).Context()); err == nil {
				t.Fatalf("%v was accepted", raw)
			}
		})
	}
	cfg, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{})).Context())
	if err != nil || cfg.ExternalFetchEnabled || cfg.FeedURLTemplate != defaultFeedURLTemplate || cfg.Lender != "fxtwitter-preview" {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
}

func TestPollJobIsScheduled(t *testing.T) {
	db := migratedDB(t)
	h := plugintest.New(t).WithName("x-mirror").WithDB(db).WithAPI(&fakeAPI{grants: -1}).WithConfig(withTestHosts(map[string]any{}))
	if err := h.Jobs(Plugin).Run(t, "poll", "null"); err != nil {
		t.Fatal(err)
	}
}

func TestReactionUsersRoute(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	req := func(user, body string, moderator bool) plugintest.Request {
		return plugintest.Request{UserID: user, Body: body, Moderator: moderator}
	}
	e.call(t, "POST /react", req("u1", `{"postId":"1001","reaction":"👍"}`, false))
	e.call(t, "POST /react", req("u2", `{"postId":"1001","reaction":"🎉"}`, false))
	e.call(t, "POST /react", req("u3", `{"postId":"1001","reaction":"👍"}`, false))

	list := func(body string, moderator bool) []reactionUser {
		t.Helper()
		got, err := e.do(t, "POST /reactions", req("u1", body, moderator))
		if err != nil {
			t.Fatal(err)
		}
		return got.([]reactionUser)
	}
	users := func(rs []reactionUser) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.UserID+":"+r.Reaction)
		}
		return out
	}
	if got := users(list(`{"postId":"1001","reaction":"👍"}`, false)); len(got) != 2 || got[0] != "u3:👍" || got[1] != "u1:👍" {
		t.Fatalf("filtered = %v", got)
	}
	if got := users(list(`{"postId":"1001"}`, false)); len(got) != 3 {
		t.Fatalf("all = %v", got)
	}
	if got := users(list(`{"postId":"1001","limit":1}`, false)); len(got) != 1 || got[0] != "u3:👍" {
		t.Fatalf("limited = %v", got)
	}
	if got := list(`{"postId":"900"}`, false); got == nil || len(got) != 0 {
		t.Fatalf("no reactions must be an empty array, got %#v", got)
	}
	for _, bad := range []string{`{"postId":"x"}`, `{"postId":"1001","reaction":"like"}`, `{"postId":"1001","limit":-1}`, `{"postId":"1001","limit":101}`, `{"postId":"1001","extra":1}`} {
		_, err := e.do(t, "POST /reactions", req("u1", bad, false))
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err := e.do(t, "POST /reactions", req("u1", `{"postId":"555"}`, false))
	wantStatus(t, err, http.StatusNotFound)
	_, err = e.do(t, "POST /reactions", req("", `{"postId":"1001"}`, false))
	if err == nil {
		t.Fatal("anonymous access was allowed")
	}

	if _, err := e.store.db.Exec(`UPDATE xm_post SET state = 'deleted' WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /reactions", req("u1", `{"postId":"1001"}`, false))
	wantStatus(t, err, http.StatusNotFound)
	if got := list(`{"postId":"1001"}`, true); len(got) != 3 {
		t.Fatalf("moderator view = %v", got)
	}
}

func TestRelatedRoute(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	now := time.Now()
	e.x.convs["1001"] = conversationJSON(t,
		// 2002 の方が新しいが、いいねの多い 2001 を先に出す。
		statusMap("bob", "2001", "many likes", replyTo("alice", "1001"), likes(50)),
		statusMap("carol", "2002", "few likes", replyTo("alice", "1001"), likes(1)),
	)
	quoting1001 := testPost("dave", "2100", now)
	quoting1001.QuoteID = "1001"
	if err := e.store.SavePost(ctx, xid("dave"), quoting1001, false, now); err != nil {
		t.Fatal(err)
	}
	u1 := plugintest.Request{UserID: "u1"}
	with := func(body string) plugintest.Request { r := u1; r.Body = body; return r }
	ids := func(got map[string]any) []string {
		out := []string{}
		for _, p := range got["posts"].([]any) {
			out = append(out, p.(map[string]any)["id"].(string))
		}
		return out
	}

	e.call(t, "POST /react", with(`{"postId":"1001","reaction":"👍"}`))
	got := e.call(t, "POST /related", with(`{"postId":"1001","kind":"replies"}`))
	if r := ids(got); len(r) != 2 || r[0] != "2001" || r[1] != "2002" || got["complete"] != true || got["fetchedAt"] == nil || got["url"] != "https://x.com/alice/status/1001" {
		t.Fatalf("replies = %v / %v", r, got)
	}
	// 返信にもリアクションできる(本体のポストと同じ扱い)。
	e.call(t, "POST /react", with(`{"postId":"2001","reaction":"🎉"}`))
	got = e.call(t, "POST /related", with(`{"postId":"1001","kind":"replies"}`))
	first := got["posts"].([]any)[0].(map[string]any)
	if first["reactions"].(map[string]any)["mine"] != "🎉" {
		t.Fatalf("reply reactions = %v", first["reactions"])
	}
	if n := e.x.count(conversationEndpoint); n != 1 {
		t.Fatalf("conversation fetched %d times", n)
	}

	got = e.call(t, "POST /related", with(`{"postId":"1001","kind":"quotes"}`))
	if q := ids(got); len(q) != 1 || q[0] != "2100" || got["complete"] != false {
		t.Fatalf("quotes = %v / %v", q, got)
	}

	// 取れなかったときは、手元にある返信(1001 は 900 への返信)を「一部」として返す。
	got = e.call(t, "POST /related", with(`{"postId":"900","kind":"replies"}`))
	if r := ids(got); len(r) != 1 || r[0] != "1001" || got["complete"] != false || got["fetchedAt"] == nil {
		t.Fatalf("failed fetch = %v", got)
	}

	for _, bad := range []string{`{"postId":"x","kind":"replies"}`, `{"postId":"1001","kind":"likes"}`, `{"postId":"1001"}`, `{"postId":"1001","kind":"replies","extra":1}`} {
		_, err := e.do(t, "POST /related", with(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err := e.do(t, "POST /related", with(`{"postId":"555","kind":"replies"}`))
	wantStatus(t, err, http.StatusNotFound)

	if _, err := e.store.db.Exec(`UPDATE xm_post SET state = 'deleted' WHERE post_id = '2002'`); err != nil {
		t.Fatal(err)
	}
	if r := ids(e.call(t, "POST /related", with(`{"postId":"1001","kind":"replies"}`))); len(r) != 1 || r[0] != "2001" {
		t.Fatalf("deleted reply shown: %v", r)
	}
	mod := with(`{"postId":"1001","kind":"replies"}`)
	mod.Moderator = true
	if r := ids(e.call(t, "POST /related", mod)); len(r) != 2 {
		t.Fatalf("moderator view = %v", r)
	}
	if _, err := e.store.db.Exec(`UPDATE xm_post SET state = 'deleted' WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /related", with(`{"postId":"1001","kind":"quotes"}`))
	wantStatus(t, err, http.StatusNotFound)
	modQuotes := with(`{"postId":"1001","kind":"quotes"}`)
	modQuotes.Moderator = true
	if _, err := e.do(t, "POST /related", modQuotes); err != nil {
		t.Fatal(err)
	}
}

func TestShowTellsAPauseFromAMissingPost(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	u1 := func(body string) plugintest.Request { return plugintest.Request{UserID: "u1", Body: body} }
	wantCode := func(t *testing.T, err error, status int, code string) {
		t.Helper()
		se, got := plugin.ExtractStatusError(err)
		if se == nil || se.Status != status || got != code {
			t.Fatalf("error = %v (code %q), want %d %s", err, got, status, code)
		}
	}

	// 止まっている間・枠が尽きた間・429 を受けたときは、一時的なこととして 503 で返す。
	e.api.paused = true
	_, err := e.do(t, "POST /show", u1(`{"postId":"5555"}`))
	wantCode(t, err, http.StatusServiceUnavailable, "FETCH_UNAVAILABLE")
	e.api.paused = false
	e.api.grants = 0
	_, err = e.do(t, "POST /show", u1(`{"postId":"5555"}`))
	wantCode(t, err, http.StatusServiceUnavailable, "FETCH_UNAVAILABLE")
	e.api.grants = -1
	e.x.status[statusEndpoint+"5556"] = http.StatusTooManyRequests
	_, err = e.do(t, "POST /show", u1(`{"postId":"5556"}`))
	wantCode(t, err, http.StatusServiceUnavailable, "FETCH_UNAVAILABLE")

	// 取りに行けて見つからなければ、これまでどおり 404。
	e.api.paused = false
	_, err = e.do(t, "POST /show", u1(`{"postId":"5557"}`))
	wantCode(t, err, http.StatusNotFound, "NO_SUCH_POST")

	// 返信先だけが取れないときは、本体のポストを出す。
	now := time.Now()
	reply := testPost("alice", "5560", now)
	reply.ReplyToID = "5559"
	if err := e.store.SavePost(context.Background(), xid("alice"), reply, false, now); err != nil {
		t.Fatal(err)
	}
	e.api.grants = 0
	got := e.call(t, "POST /show", u1(`{"postId":"5560"}`))
	if p, _ := got["post"].(map[string]any); p["id"] != "5560" {
		t.Fatalf("show = %v", got)
	}
	if a, _ := got["ancestors"].([]any); len(a) != 0 {
		t.Fatalf("ancestors = %v", got["ancestors"])
	}
}

func TestSmallImageKeepsTheImageAndAsksForTheSmallSize(t *testing.T) {
	for raw, want := range map[string]string{
		"https://media.example/media/a.jpg":                  "https://media.example/media/a.jpg?name=small",
		"https://media.example/media/a.jpg?name=orig":        "https://media.example/media/a.jpg?name=small",
		"https://media.example/media/a?format=png&name=orig": "https://media.example/media/a?format=png&name=small",
		"https://evil.example/a.jpg?name=orig":               "",
		"https://media.example/media/a b.jpg":                "",
	} {
		if got := smallImage(raw, testHosts); got != want {
			t.Errorf("smallImage(%q, testHosts) = %q, want %q", raw, got, want)
		}
	}
	// 応答では一覧用の経路を足すが、保存する中身には持たない。
	p := testPost("alice", "78", time.Now())
	p.Photos = []photo{{URL: "https://media.example/media/a.jpg"}}
	got := publicPost(p, "visible")
	if got.Photos[0].Thumb != "/api/plugin/x-mirror/media/78/thumb/0" || got.Photos[0].URL != "/api/plugin/x-mirror/media/78/photo/0" || p.Photos[0].Thumb != "" {
		t.Fatalf("photos = %+v (stored %+v)", got.Photos, p.Photos)
	}
}

// #91 より前に保存した行には textEntities が無い。返すときに本文から作り、
// 引用先のURLを消してハッシュタグを拾う。作った後の行はそのまま返す。
func TestPublicPostBuildsTextForRowsSavedBeforeEntities(t *testing.T) {
	p := testPost("alice", "78", time.Now())
	p.Text = "見て #タグ https://x.com/carol/status/1100"
	p.QuoteID = "1100"
	got := publicPost(p, "visible")
	if got.Text != "見て #タグ" || len(got.TextEntities) != 1 || got.TextEntities[0].Tag != "タグ" {
		t.Fatalf("text=%q entities=%+v", got.Text, got.TextEntities)
	}

	// 保存時に作ったリンクは作り直さない(facet のリンクは本文だけからは作れない)。
	p.Text = "見て https://example.com/a"
	p.TextEntities = []fxtext.Entity{{Kind: "url", Start: 3, End: 24, Href: "https://example.com/a", Display: "https://example.com/a"}}
	if got := publicPost(p, "visible"); got.Text != p.Text || len(got.TextEntities) != 1 || got.TextEntities[0].Kind != "url" {
		t.Fatalf("saved entities were rebuilt: %+v", got)
	}

	// リンクの無い本文は entities が空で保存される。作り済みの印があれば作り直さない
	// (二度目に通すと &amp;lt; が < まで戻ってしまう)。
	p.Text = "a &lt;b&gt;"
	p.TextEntities = nil
	p.TextVersion = textVersionFxtext
	if got := publicPost(p, "visible"); got.Text != "a &lt;b&gt;" || got.TextVersion != 0 {
		t.Fatalf("text built by fxtext was normalized again: %q version=%d", got.Text, got.TextVersion)
	}
}

// 改名した人の古いポストは、作者の ID で今のハンドルに直して返す。引用と返信元も
// 同じ。ハンドルの分からない人はそのまま。
func TestPostsFollowTheAuthorsRenames(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	if err := e.store.LearnHandle(ctx, xid("alice"), "alice_new", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.store.LearnHandle(ctx, xid("bob"), "bob2", time.Now()); err != nil {
		t.Fatal(err)
	}
	var first map[string]any
	for _, p := range e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["posts"].([]any) {
		if m := p.(map[string]any); m["id"] == "1001" {
			first = m
		}
	}
	author := first["author"].(map[string]any)
	if author["screenName"] != "alice_new" || first["url"] != "https://x.com/alice_new/status/1001" {
		t.Fatalf("author = %v, url = %v", author, first["url"])
	}
	if parent := first["replyTo"].(map[string]any); parent["author"].(map[string]any)["screenName"] != "bob2" {
		t.Fatalf("reply parent = %v", parent["author"])
	}
	if quote := first["quote"].(map[string]any); quote["author"].(map[string]any)["screenName"] != "carol" {
		t.Fatalf("an unknown author was changed: %v", quote["author"])
	}
	detail := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})
	if detail["post"].(map[string]any)["author"].(map[string]any)["screenName"] != "alice_new" {
		t.Fatalf("detail author = %v", detail["post"])
	}
}

// videosOpt gives a status n videos (fxtwitter の media.videos の形)。
func videosOpt(n int) statusOpt {
	return func(m map[string]any) {
		var vs []any
		for i := 1; i <= n; i++ {
			src := fmt.Sprintf("https://video.example/ext_tw_video/%d/pu/vid/720x1280/v.mp4", i)
			vs = append(vs, map[string]any{
				"url": src, "thumbnail_url": fmt.Sprintf("https://media.example/thumb%d.jpg", i), "duration": float64(i) + 0.5,
				"formats": []any{map[string]any{"url": src, "container": "mp4", "codec": "h264", "bitrate": 832000}},
			})
		}
		m["media"] = map[string]any{"videos": vs}
	}
}

// 動画は fxtwitter-preview と同じく複数持ち (4本まで)、それぞれを中継する。
// 古い版で保存したポストは、詳細を開いたときと再生するときに取り直す。
func TestVideosAreAllKeptAndStalePostsAreRefetched(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	e.api.videoMode = "nativeProxy"
	ctx := context.Background()
	now := time.Now()
	// 3001: 1本だけを古い形で持つ行。Xでは2本ある。3002: 古い行で、Xから消えた。
	old := testPost("alice", "3001", now)
	old.MediaVersion = 0
	old.HasVideo, old.VideoThumb = true, "https://media.example/thumb1.jpg"
	gone := testPost("alice", "3002", now)
	gone.MediaVersion = 0
	for _, p := range []post{old, gone} {
		if err := e.store.SavePost(ctx, xid("alice"), p, true, now); err != nil {
			t.Fatal(err)
		}
	}
	e.x.statuses["3001"] = statusJSON(t, statusMap("alice", "3001", "two videos", videosOpt(5)))
	show := func(id string) map[string]any {
		return e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"` + id + `"}`})["post"].(map[string]any)
	}

	// 一覧では取り直さず、古い行の1本を再生できるものとして出す。
	tl := e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["posts"].([]any)
	for _, p := range tl {
		if m := p.(map[string]any); m["id"] == "3001" {
			if vs := m["videos"].([]any); len(vs) != 1 || vs[0].(map[string]any)["available"] != true || vs[0].(map[string]any)["thumb"] != "/api/plugin/x-mirror/media/3001/video/0" {
				t.Fatalf("stale videos = %v", vs)
			}
		}
	}
	if n := e.x.count(statusEndpoint + "3001"); n != 0 {
		t.Fatalf("the timeline fetched %d times", n)
	}

	// 詳細を開くと取り直し、4本までを持つ。2回目は取り直さない。
	got := show("3001")
	vs := got["videos"].([]any)
	if got["text"] != "two videos" || len(vs) != maxVideos {
		t.Fatalf("refreshed = %v", got)
	}
	for i, v := range vs {
		m := v.(map[string]any)
		if m["available"] != true || m["thumb"] != fmt.Sprintf("/api/plugin/x-mirror/media/3001/video/%d", i) || m["durationMs"] != float64(1000*(i+1)+500) || m["source"] != nil {
			t.Fatalf("video %d = %v", i, m)
		}
	}
	show("3001")
	if n := e.x.count(statusEndpoint + "3001"); n != 1 {
		t.Fatalf("status fetched %d times", n)
	}
	// 2本目のサムネイルと動画も出せる。範囲の外は無い、形の違う番号は断る。
	if _, err := e.do(t, "GET /media/:postId/:kind/:index", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "3001", "kind": "video", "index": "1"}}); err != nil {
		t.Fatalf("second thumbnail: %v", err)
	}
	video := func(user, id, index string) (any, error) {
		return e.do(t, "GET /video/:postId", plugintest.Request{UserID: user, Params: map[string]string{"postId": id}, Query: map[string]string{"index": index}})
	}
	if blob, err := video("u1", "3001", "1"); err != nil || string(blob.(plugin.Blob).Body) != testMP4 {
		t.Fatalf("second video = %v, %v", blob, err)
	}
	if e.x.count("https://video.example/ext_tw_video/2/") != 1 {
		t.Fatalf("requests = %v", e.x.requests)
	}
	_, err := video("u2", "3001", "x")
	wantStatus(t, err, http.StatusBadRequest)
	_, err = video("u2", "3001", "4")
	wantStatus(t, err, http.StatusBadRequest)

	// Xから消えた古い行は、印だけ付けてもう取り直さない。
	if got := show("3002"); got["text"] != "post 3002" {
		t.Fatalf("gone = %v", got)
	}
	show("3002")
	if n := e.x.count(statusEndpoint + "3002"); n != 1 {
		t.Fatalf("missing status fetched %d times", n)
	}

	// 取りに行けないあいだは手元の中身を出し、次に開いたときに取り直す。
	stale := testPost("alice", "3003", now)
	stale.MediaVersion = 0
	if err := e.store.SavePost(ctx, xid("alice"), stale, true, now); err != nil {
		t.Fatal(err)
	}
	e.x.statuses["3003"] = statusJSON(t, statusMap("alice", "3003", "fresh"))
	e.api.paused = true
	if got := show("3003"); got["text"] != "post 3003" {
		t.Fatalf("paused = %v", got)
	}
	e.api.paused = false
	if got := show("3003"); got["text"] != "fresh" {
		t.Fatalf("after the pause = %v", got)
	}
}

// 古い版で保存した動画は、再生するときに取り直して中継先を探す。
func TestVideoRelayRefetchesStalePosts(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	e.api.videoMode = "nativeProxy"
	ctx := context.Background()
	now := time.Now()
	old := testPost("alice", "3101", now)
	old.MediaVersion = 0
	old.HasVideo = true
	if err := e.store.SavePost(ctx, xid("alice"), old, true, now); err != nil {
		t.Fatal(err)
	}
	e.x.statuses["3101"] = statusJSON(t, statusMap("alice", "3101", "video", videosOpt(1)))
	got, err := e.do(t, "GET /video/:postId", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "3101"}})
	if blob, ok := got.(plugin.Blob); err != nil || !ok || string(blob.Body) != testMP4 {
		t.Fatalf("video = %#v, %v", got, err)
	}
	stored, err := e.store.Post(ctx, "3101")
	if err != nil || stored.Post.MediaVersion != mediaVersionCurrent || len(stored.Post.Videos) != 1 {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
}
