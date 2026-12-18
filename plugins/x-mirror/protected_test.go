package xmirror

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

func postState(t *testing.T, e routeEnv, id string) (string, string) {
	t.Helper()
	got, err := e.store.Post(context.Background(), id)
	if err != nil || got == nil {
		t.Fatalf("post %s = %+v, %v", id, got, err)
	}
	return got.State, got.HiddenReason
}

func protectedProfile(t *testing.T, handle string, protected bool) string {
	t.Helper()
	return profileJSON(t, handle, func(user map[string]any) { user["protected"] = protected })
}

// 鍵アカウントになったと分かったら、その人のポストをモデレーター以外にまとめて隠し、
// 公開に戻ったと分かったら、その理由で隠した分だけを戻す (#158)。
func TestProtectedAccountHidesAndRestoresPosts(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	now := time.Now()
	user := func(body string) plugintest.Request { return plugintest.Request{UserID: "u1", Body: body} }
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	// モデレーターが個別に隠したポストは、鍵の有無で変わらない。
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "1003", now), true, now); err != nil {
		t.Fatal(err)
	}
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1003","hidden":true}`))

	// プロフィールを開いて、鍵アカウントだと分かる。
	e.x.bodies[profileEndpoint+"alice?about_account=1"] = protectedProfile(t, "alice", true)
	if p := e.call(t, "POST /profile", user(`{"handle":"alice"}`)); p["state"] != "ok" || p["profile"].(map[string]any)["protected"] != true {
		t.Fatalf("profile = %v", p)
	}
	if state, reason := postState(t, e, "1001"); state != "hidden" || reason != "protected" {
		t.Fatalf("1001 = %s/%s", state, reason)
	}
	if state, reason := postState(t, e, "1003"); state != "hidden" || reason != "moderator" {
		t.Fatalf("moderator-hidden 1003 = %s/%s", state, reason)
	}
	// ほかの人のポストは変わらない。
	if state, _ := postState(t, e, "900"); state != "visible" {
		t.Fatalf("bob's 900 = %s", state)
	}

	// 利用者には、タイムライン・詳細・プロフィールの一覧で出さない。
	for _, p := range e.call(t, "POST /timeline", user(`{"scope":"all"}`))["posts"].([]any) {
		if p.(map[string]any)["id"] == "1001" {
			t.Fatalf("the timeline shows a protected post: %v", p)
		}
	}
	shown := e.call(t, "POST /show", user(`{"postId":"1001"}`))["post"].(map[string]any)
	if shown["state"] != "hidden" || shown["hiddenReason"] != "protected" || shown["text"] != "" {
		t.Fatalf("detail = %v", shown)
	}
	if l := e.call(t, "POST /profile/posts", user(`{"handle":"alice","feed":"replies"}`)); len(l["posts"].([]any)) != 0 || l["protected"] != true {
		t.Fatalf("user list = %v", l)
	}
	// モデレーターには、隠した理由と一緒に出す。
	shown = e.call(t, "POST /show", mod(`{"postId":"1001"}`))["post"].(map[string]any)
	if shown["state"] != "hidden" || shown["hiddenReason"] != "protected" || shown["text"] == "" {
		t.Fatalf("moderator detail = %v", shown)
	}
	if l := e.call(t, "POST /profile/posts", mod(`{"handle":"alice","feed":"replies"}`)); len(l["posts"].([]any)) == 0 || l["protected"] != nil {
		t.Fatalf("moderator list = %v", l)
	}
	// 鍵アカウントの理由で隠したものは、モデレーターの「表示に戻す」では戻らない。
	_, err := e.do(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":false}`))
	wantStatus(t, err, http.StatusNotFound)

	// 鍵アカウントのあいだに入ったポストも隠す。保存した経路 (取得) からも、
	// 詳細を開いて取ってきたものからも。
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "1004", now), true, now); err != nil {
		t.Fatal(err)
	}
	if state, reason := postState(t, e, "1004"); state != "hidden" || reason != "protected" {
		t.Fatalf("new 1004 = %s/%s", state, reason)
	}
	e.x.statuses["1005"] = statusJSON(t, statusMap("alice", "1005", "fetched while protected"))
	shown = e.call(t, "POST /show", user(`{"postId":"1005"}`))["post"].(map[string]any)
	if shown["state"] != "hidden" || shown["hiddenReason"] != "protected" || shown["text"] != "" {
		t.Fatalf("detail fetched while protected = %v", shown)
	}

	// 公開に戻ったと分かったら、鍵アカウントの理由で隠した分だけを戻す。
	p := &poller{store: e.store, client: newFxClient(e.x.client(), testCfg()), lender: lender{api: e.api, name: lenderPlugin}, cfg: testCfg(), log: slog.Default(), fallback: &feedFallback{}}
	p.cfg.ExternalFetchEnabled = true
	e.x.bodies[profileEndpoint+"alice?about_account=1"] = protectedProfile(t, "alice", false)
	if err := p.FetchProfile(ctx, xid("alice"), "alice", now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1001", "1004", "1005"} {
		if state, reason := postState(t, e, id); state != "visible" || reason != "" {
			t.Fatalf("%s after unlock = %s/%s", id, state, reason)
		}
	}
	if state, reason := postState(t, e, "1003"); state != "hidden" || reason != "moderator" {
		t.Fatalf("moderator-hidden 1003 after unlock = %s/%s", state, reason)
	}
	if l := e.call(t, "POST /profile/posts", user(`{"handle":"alice","feed":"replies"}`)); l["protected"] != nil {
		t.Fatalf("user list after unlock = %v", l)
	}
}

// 取れなかったとき・アカウントが無くなったときは、鍵の状態を変えない (#158)。
func TestProtectionKeepsStateWithoutProfile(t *testing.T) {
	e := newRouteEnv(t, nil)
	seedTimeline(t, e)
	ctx := context.Background()
	now := time.Now()
	var locked profile
	locked.ID, locked.ScreenName, locked.Protected = xid("alice"), "alice", true
	if err := e.store.SaveProfile(ctx, xid("alice"), "alice", &locked, "ok", "", now); err != nil {
		t.Fatal(err)
	}
	for _, st := range []struct{ state, errClass string }{{"ok", "upstream"}, {"not_found", "not_found"}} {
		if err := e.store.SaveProfile(ctx, xid("alice"), "alice", nil, st.state, st.errClass, now); err != nil {
			t.Fatal(err)
		}
		if state, reason := postState(t, e, "1001"); state != "hidden" || reason != "protected" {
			t.Fatalf("1001 after %s = %s/%s", st.state, state, reason)
		}
		// 中身を消しても、最後に分かった鍵の状態は残る。
		if stored, err := e.store.Profile(ctx, xid("alice")); err != nil || stored == nil || !stored.Protected {
			t.Fatalf("profile after %s = %+v, %v", st.state, stored, err)
		}
	}
	// 見つからなくなったあとも、一覧は出さず、画面には鍵の状態を出す。
	user := plugintest.Request{UserID: "u1", Body: `{"handle":"alice","feed":"posts"}`}
	if l := e.call(t, "POST /profile/posts", user); l["protected"] != true {
		t.Fatalf("list after not_found = %v", l)
	}
	if p := e.call(t, "POST /profile", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`}); p["state"] != "not_found" || p["protected"] != true {
		t.Fatalf("profile after not_found = %v", p)
	}
	mod := plugintest.Request{UserID: "mod", Moderator: true, Body: `{"xUserId":"` + xid("alice") + `"}`}
	if a := e.call(t, "POST /admin/account", mod); a["protected"] != true {
		t.Fatalf("admin account after not_found = %v", a)
	}
	// 公開のプロフィールが取れたら戻る。
	var open profile
	open.ID, open.ScreenName = xid("alice"), "alice"
	if err := e.store.SaveProfile(ctx, xid("alice"), "alice", &open, "ok", "", now); err != nil {
		t.Fatal(err)
	}
	if state, reason := postState(t, e, "1001"); state != "visible" || reason != "" {
		t.Fatalf("1001 after a public profile = %s/%s", state, reason)
	}
	if l := e.call(t, "POST /profile/posts", user); l["protected"] != nil {
		t.Fatalf("list after a public profile = %v", l)
	}
}

// 取得の停止と鍵アカウントが重なっても、どちらかが続くあいだは表示に戻さない (#158)。
func TestProtectionAndBlockOverlap(t *testing.T) {
	e := newRouteEnv(t, nil)
	seedTimeline(t, e)
	ctx := context.Background()
	now := time.Now()
	setProtected := func(protected bool) {
		t.Helper()
		var p profile
		p.ID, p.ScreenName, p.Protected = xid("alice"), "alice", protected
		if err := e.store.SaveProfile(ctx, xid("alice"), "alice", &p, "ok", "", now); err != nil {
			t.Fatal(err)
		}
	}
	want := func(state, reason, why string) {
		t.Helper()
		if gs, gr := postState(t, e, "1001"); gs != state || gr != reason {
			t.Fatalf("%s: 1001 = %s/%s, want %s/%s", why, gs, gr, state, reason)
		}
	}

	// 鍵 → 停止 → 公開に戻る (停止中) → 再開。
	setProtected(true)
	want("hidden", "protected", "鍵")
	if err := e.store.Block(ctx, xid("alice"), "alice", "", "mod", false, now); err != nil {
		t.Fatal(err)
	}
	want("hidden", "protected", "鍵のまま止めた")
	setProtected(false)
	want("hidden", "block", "止めているあいだに公開に戻った")
	if err := e.store.Unblock(ctx, xid("alice"), "alice"); err != nil {
		t.Fatal(err)
	}
	want("visible", "", "再開した")

	// 停止 → 鍵になる (停止中) → 再開 → 公開に戻る。
	if err := e.store.Block(ctx, xid("alice"), "alice", "", "mod", false, now); err != nil {
		t.Fatal(err)
	}
	want("hidden", "block", "止めた")
	setProtected(true)
	want("hidden", "block", "止めているあいだに鍵になった")
	if err := e.store.Unblock(ctx, xid("alice"), "alice"); err != nil {
		t.Fatal(err)
	}
	want("hidden", "protected", "鍵のまま再開した")
	setProtected(false)
	want("visible", "", "公開に戻った")
}

// 鍵アカウントと分かっている人のポストは、版を上げたときに隠す (#158)。
func TestMigrationHidesProtectedAccounts(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	storage := plugintest.New(t).WithName("x-mirror").WithDB(db).Context().Storage()
	if err := storage.Migrate(ctx, migrations[:11]); err != nil {
		t.Fatal(err)
	}
	payload := func(id string, protected bool) string {
		if protected {
			return `{"id":"` + id + `","screenName":"x","protected":true}`
		}
		return `{"id":"` + id + `","screenName":"x","protected":false}`
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO xm_profile (x_user_id, handle, payload, state, fetched_at) VALUES ('11', 'locked', $1, 'ok', now()), ('12', 'open', $2, 'ok', now())`, []any{payload("11", true), payload("12", false)}},
		{`INSERT INTO xm_post (post_id, owner_id, payload, posted_at, fetched_at, in_timeline, state, hidden_at, hidden_by, hidden_reason) VALUES
			('101', '11', '{}', now(), now(), true, 'visible', NULL, NULL, NULL),
			('102', '11', '{}', now(), now(), true, 'hidden', now(), 'mod', 'moderator'),
			('103', '11', '{}', now(), now(), true, 'deleted', NULL, NULL, NULL),
			('201', '12', '{}', now(), now(), true, 'visible', NULL, NULL, NULL)`, nil},
	} {
		if _, err := db.ExecContext(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"11": true, "12": false} {
		var protected bool
		if err := db.QueryRowContext(ctx, `SELECT protected FROM xm_profile WHERE x_user_id = $1`, id).Scan(&protected); err != nil {
			t.Fatal(err)
		}
		if protected != want {
			t.Fatalf("profile %s protected = %v, want %v", id, protected, want)
		}
	}
	for id, want := range map[string]string{"101": "hidden/protected", "102": "hidden/moderator", "103": "deleted/", "201": "visible/"} {
		var state, reason string
		if err := db.QueryRowContext(ctx, `SELECT state, COALESCE(hidden_reason, '') FROM xm_post WHERE post_id = $1`, id).Scan(&state, &reason); err != nil {
			t.Fatal(err)
		}
		if state+"/"+reason != want {
			t.Fatalf("%s = %s/%s, want %s", id, state, reason, want)
		}
	}
}

// 鍵アカウントの人のリポストは、元のポストがほかの人の表示中のものでも、タイム
// ラインに出さない。公開に戻ったら出す (#158)。
func TestProtectedAccountRepostsLeaveTheTimeline(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusInternalServerError
	x.bodies[profileEndpoint+"alice/statuses?count=20&with_replies=1"] = resultsJSON(t,
		statusMap("bob", "5001", "reposted", repostedBy("alice"), at(time.Date(2026, 12, 11, 14, 30, 0, 0, time.UTC))),
		statusMap("alice", "5000", "own", at(time.Date(2026, 12, 11, 13, 30, 0, 0, time.UTC))),
	)
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	repost := "r" + xid("alice") + "_5001 by @alice"
	if got := timelineEntries(t, s, "u1", "", 10); !slices.Equal(got, []string{repost, "5000"}) {
		t.Fatalf("before = %v", got)
	}
	setProtected := func(protected bool) {
		t.Helper()
		var pr profile
		pr.ID, pr.ScreenName, pr.Protected = xid("alice"), "alice", protected
		if err := s.SaveProfile(ctx, xid("alice"), "alice", &pr, "ok", "", now); err != nil {
			t.Fatal(err)
		}
	}
	setProtected(true)
	if got := timelineEntries(t, s, "u1", "", 10); len(got) != 0 {
		t.Fatalf("while protected = %v", got)
	}
	// アカウントが見つからなくなっても、最後に分かった鍵の状態で出さないままにする。
	if err := s.SaveProfile(ctx, xid("alice"), "alice", nil, "not_found", "not_found", now); err != nil {
		t.Fatal(err)
	}
	if got := timelineEntries(t, s, "u1", "", 10); len(got) != 0 {
		t.Fatalf("after not_found = %v", got)
	}
	// 元のポスト (bob のもの) は隠していない。
	if got, err := s.Post(ctx, "5001"); err != nil || got == nil || got.State != "visible" {
		t.Fatalf("bob's 5001 = %+v, %v", got, err)
	}
	setProtected(false)
	if got := timelineEntries(t, s, "u1", "", 10); !slices.Equal(got, []string{repost, "5000"}) {
		t.Fatalf("after unlock = %v", got)
	}
}
