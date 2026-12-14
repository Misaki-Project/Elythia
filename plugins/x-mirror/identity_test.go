package xmirror

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func wantErrorCode(t *testing.T, err error, status int, code string) {
	t.Helper()
	se, got := plugin.ExtractStatusError(err)
	if se == nil || se.Status != status || got != code {
		t.Fatalf("error = %v (code %q), want %d %s", err, got, status, code)
	}
}

// statusBy is a status whose author is the account id under handle (改名した後や、
// ハンドルを取った別の人のポスト)。
func statusBy(id, handle, postID, text string, opts ...statusOpt) map[string]any {
	m := statusMap(handle, postID, text, opts...)
	m["author"].(map[string]any)["id"] = id
	return m
}

func timelineIDs(t *testing.T, s *store, userID string) []string {
	t.Helper()
	posts, err := s.Timeline(context.Background(), timelineQuery{UserID: userID, Subscribed: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, p := range posts {
		ids = append(ids, p.Post.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestSubscribeLooksUpTheAccountID(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	as := func(user, body string) plugintest.Request { return plugintest.Request{UserID: user, Body: body} }
	frankURL := profileEndpoint + "frank?about_account=1"

	// 今そのハンドルを使っている人のIDを聞いて、そのIDを購読する。
	got := e.call(t, "POST /subscribe", as("u1", `{"handle":"@Frank"}`))
	if got["xUserId"] != xid("frank") || got["handle"] != "frank" {
		t.Fatalf("subscribe = %v", got)
	}
	if n := e.x.count(frankURL); n != 1 {
		t.Fatalf("profile requests = %d", n)
	}
	// 確かめてからしばらくは、手元の答えを使う。
	e.call(t, "POST /subscribe", as("u2", `{"handle":"frank"}`))
	if n := e.x.count(frankURL); n != 1 {
		t.Fatalf("looked up again: %d", n)
	}

	// 改名した後の名前で購読しても、同じアカウントになる。
	e.x.renamed[xid("frank")] = "frank_new"
	got = e.call(t, "POST /subscribe", as("u3", `{"handle":"frank_new"}`))
	if got["xUserId"] != xid("frank") {
		t.Fatalf("renamed subscribe = %v", got)
	}
	mod := plugintest.Request{UserID: "mod", Moderator: true, Body: `{"status":""}`}
	accounts := e.call(t, "POST /admin/accounts", mod)["accounts"].([]any)
	if len(accounts) != 1 {
		t.Fatalf("accounts = %v", accounts)
	}
	if a := accounts[0].(map[string]any); a["xUserId"] != xid("frank") || a["handle"] != "frank_new" || a["subscribers"] != float64(3) {
		t.Fatalf("account = %v", a)
	}

	// Xに無いハンドルは、その場で断る。答えは覚えて、続けて聞かない。
	e.x.missing["ghost"] = true
	for range 2 {
		_, err := e.do(t, "POST /subscribe", as("u1", `{"handle":"ghost"}`))
		wantErrorCode(t, err, http.StatusNotFound, "NO_SUCH_ACCOUNT")
	}
	if n := e.x.count(profileEndpoint + "ghost"); n != 1 {
		t.Fatalf("ghost requests = %d", n)
	}

	// 聞けないとき(止まっている)で、手元に答えも無ければ、一時的なこととして断る。
	e.api.paused = true
	_, err := e.do(t, "POST /subscribe", as("u1", `{"handle":"gina"}`))
	wantErrorCode(t, err, http.StatusServiceUnavailable, "FETCH_UNAVAILABLE")
	// 古い答えなら、聞けないときに使う。
	if _, err := e.store.db.Exec(`UPDATE xm_handle_lookup SET checked_at = 'epoch' WHERE handle = 'frank_new'`); err != nil {
		t.Fatal(err)
	}
	if got := e.call(t, "POST /subscribe", as("u4", `{"handle":"frank_new"}`)); got["xUserId"] != xid("frank") {
		t.Fatalf("stale answer = %v", got)
	}
	e.api.paused = false

	// 購読をやめるのはIDで。
	e.call(t, "POST /unsubscribe", as("u3", `{"xUserId":"`+xid("frank")+`"}`))
	if subs := e.call(t, "POST /me", as("u3", "")); len(subs["subscriptions"].([]any)) != 0 {
		t.Fatalf("after unsubscribe = %v", subs)
	}
	// ハンドルでも、手元の対応から引いてやめられる。
	e.call(t, "POST /unsubscribe", as("u2", `{"handle":"frank_new"}`))
	if subs := e.call(t, "POST /me", as("u2", "")); len(subs["subscriptions"].([]any)) != 0 {
		t.Fatalf("after unsubscribe by handle = %v", subs)
	}
	for _, bad := range []string{`{"xUserId":"abc"}`, `{}`} {
		_, err := e.do(t, "POST /unsubscribe", as("u1", bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
}

func TestPollFollowsARenamedAccount(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	if err := s.LearnHandle(ctx, xid("alice"), "alice", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	// alice が alice_new に改名した。古いハンドルのフィードは無い。
	x.renamed[xid("alice")] = "alice_new"
	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusNotFound
	x.feeds["alice_new"] = []string{"5001"}
	x.statuses["5001"] = statusJSON(t, statusBy(xid("alice"), "alice_new", "5001", "after the rename"))
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	if ids := timelineIDs(t, s, "u1"); !slices.Equal(ids, []string{"5001"}) {
		t.Fatalf("timeline = %v", ids)
	}
	subs, _ := s.Subscriptions(ctx, "u1")
	if len(subs) != 1 || subs[0].XUserID != xid("alice") || subs[0].Handle != "alice_new" || subs[0].FetchFailing {
		t.Fatalf("subscriptions = %+v", subs)
	}
	// 新しいハンドルを覚え、古いハンドルの答えは使う前に確かめ直す。
	if l, _ := s.HandleLookup(ctx, "alice_new"); l == nil || l.XUserID != xid("alice") {
		t.Fatalf("new handle = %+v", l)
	}
	if l, _ := s.HandleLookup(ctx, "alice"); l == nil || now.Sub(l.CheckedAt) < handleLookupRefresh {
		t.Fatalf("old handle is still trusted: %+v", l)
	}

	// アカウントが無くなっていれば(IDでも見つからない)、失敗として残す。
	x.status[profileEndpoint+"alice_new?about_account=1"] = http.StatusNotFound
	x.status["https://fxtwitter.com/alice_new/feed.xml"] = http.StatusNotFound
	account := dueFor("alice")
	account.Handle = "alice_new"
	if err := p.pollAccount(ctx, account, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if accounts, _ := s.Accounts(ctx, "approved"); accounts[0].LastError != "not_found" {
		t.Fatalf("gone account = %+v", accounts[0])
	}
}

func TestPollNoticesTheHandleWentToSomeoneElse(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)

	// alice は alice_new に改名し、空いた alice は別の人 (ID 999) が取った。
	x.renamed[xid("alice")] = "alice_new"
	x.owner["alice"] = "999"
	x.feeds["alice"] = []string{"6002", "6001"}
	x.statuses["6002"] = statusJSON(t, statusMap("carol", "6002", "reposted by the new alice"))
	x.statuses["6001"] = statusJSON(t, statusBy("999", "alice", "6001", "the new alice"))
	x.feeds["alice_new"] = []string{"6003"}
	x.statuses["6003"] = statusJSON(t, statusBy(xid("alice"), "alice_new", "6003", "the real alice"))
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	// 別の人のフィードからは、リポストも含めて何も取り込まない。
	if ids := timelineIDs(t, s, "u1"); len(ids) != 0 {
		t.Fatalf("imported from someone else: %v", ids)
	}
	if got, _ := s.Post(ctx, "6002"); got != nil {
		t.Fatal("a repost of the new owner was stored")
	}
	accounts, _ := s.Accounts(ctx, "approved")
	if accounts[0].Handle != "alice_new" || accounts[0].LastError != "" {
		t.Fatalf("account = %+v", accounts[0])
	}
	var lastSeen *string
	if err := s.db.QueryRow(`SELECT last_seen_post_id FROM xm_account WHERE x_user_id = $1`, xid("alice")).Scan(&lastSeen); err != nil || lastSeen != nil {
		t.Fatalf("last seen advanced = %v, %v", lastSeen, err)
	}

	// 次の回は、新しいハンドルから取り込む。
	lastActive(t, s, "u1", now.Add(3*time.Hour))
	due, err := s.DueAccounts(ctx, defaultSettings(), now.Add(3*time.Hour), 10)
	if err != nil || len(due) != 1 || due[0].Handle != "alice_new" {
		t.Fatalf("due = %+v, %v", due, err)
	}
	if err := p.pollAccount(ctx, due[0], now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ids := timelineIDs(t, s, "u1"); !slices.Equal(ids, []string{"6003"}) {
		t.Fatalf("timeline = %v", ids)
	}
}

func TestPollChecksTheHandleByIDFromTimeToTime(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	old := now.Add(-identityRefresh - time.Minute)
	if _, err := s.db.Exec(`UPDATE xm_account SET identity_checked_at = $2 WHERE x_user_id = $1`, xid("alice"), old); err != nil {
		t.Fatal(err)
	}
	// 改名した人が何も投稿していなくても(古いハンドルのフィードが空でも)、IDで確かめて気付く。
	x.renamed[xid("alice")] = "alice_new"
	x.feeds["alice_new"] = []string{"7001"}
	x.statuses["7001"] = statusJSON(t, statusBy(xid("alice"), "alice_new", "7001", "hello"))
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n := x.count("https://fxtwitter.com/alice/feed.xml"); n != 0 {
		t.Fatalf("polled the old handle: %d", n)
	}
	if ids := timelineIDs(t, s, "u1"); !slices.Equal(ids, []string{"7001"}) {
		t.Fatalf("timeline = %v", ids)
	}
	var checked time.Time
	if err := s.db.QueryRow(`SELECT identity_checked_at FROM xm_account WHERE x_user_id = $1`, xid("alice")).Scan(&checked); err != nil || !checked.Equal(now) {
		t.Fatalf("checked at = %v, %v", checked, err)
	}
	// 確かめたばかりなら、次の回はIDで聞かない。
	profiles := x.count(profileEndpoint)
	lastActive(t, s, "u1", now.Add(3*time.Hour))
	if err := p.RunDue(ctx, now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if x.count(profileEndpoint) != profiles || x.count("https://fxtwitter.com/alice_new/feed.xml") != 2 {
		t.Fatalf("profile requests = %d -> %d", profiles, x.count(profileEndpoint))
	}
}

func TestSavedPostsTeachHandlesAndAttachHandleBlocks(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	if err := s.SaveProfile(ctx, xid("alice"), "alice", &profile{ID: xid("alice"), ScreenName: "alice"}, "ok", "", now); err != nil {
		t.Fatal(err)
	}

	// 作者のIDが同じで名前が変わっていれば、アカウントとプロフィールの表示名を改める。
	renamed := testPost("alice", "8001", now)
	renamed.Author.ScreenName = "Alice_New"
	if err := s.SavePost(ctx, xid("alice"), renamed, true, now); err != nil {
		t.Fatal(err)
	}
	if subs, _ := s.Subscriptions(ctx, "u1"); subs[0].Handle != "alice_new" {
		t.Fatalf("handle = %+v", subs)
	}
	if p, _ := s.Profile(ctx, xid("alice")); p == nil || p.Handle != "alice_new" {
		t.Fatalf("profile = %+v", p)
	}
	if l, _ := s.HandleLookup(ctx, "alice_new"); l == nil || l.XUserID != xid("alice") || !l.CheckedAt.Equal(now) {
		t.Fatalf("lookup = %+v", l)
	}
	// それより前に分かったことでは、新しい答えを上書きしない。
	if err := s.LearnHandle(ctx, "999", "alice_new", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.HandleLookup(ctx, "alice_new"); l.XUserID != xid("alice") {
		t.Fatalf("an older answer won: %+v", l)
	}

	// IDの分からないままハンドルで止めたものは、そのハンドルの人のポストを保存せず、
	// IDが分かったらIDを付けて、改名した後も止め続ける。
	if err := s.Block(ctx, "", "ghost", "spam", "mod", false, now); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePost(ctx, "777", statusPost(t, statusBy("777", "ghost", "8002", "spam")), false, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Post(ctx, "8002"); got != nil {
		t.Fatal("a post of a blocked handle was stored")
	}
	if b, _ := s.BlockedFor(ctx, "777", "ghost_renamed"); b == nil || b.XUserID != "777" {
		t.Fatalf("block = %+v", b)
	}
	if err := s.SavePost(ctx, "777", statusPost(t, statusBy("777", "ghost_renamed", "8003", "spam again")), false, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Post(ctx, "8003"); got != nil {
		t.Fatal("a post of a blocked account was stored after the rename")
	}
	if blocks, _ := s.Blocks(ctx); len(blocks) != 1 || blocks[0].Handle != "ghost_renamed" {
		t.Fatalf("blocks = %+v", blocks)
	}
	// 他人のリポストでも、作者が止めたアカウントなら保存しない。
	if err := s.SavePost(ctx, xid("alice"), statusPost(t, statusBy("777", "ghost_renamed", "8004", "reposted")), true, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Post(ctx, "8004"); got != nil {
		t.Fatal("a repost of a blocked account was stored")
	}
}

// statusPost narrows a status fixture the way the client does.
func statusPost(t *testing.T, m map[string]any) post {
	t.Helper()
	p, err := fxStatusFrom(t, m).toPost(m["id"].(string), testHosts)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBlockFollowsTheAccountAcrossRenames(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	got := e.call(t, "POST /admin/blocks/add", mod(`{"handle":"alice","reason":"spam"}`))
	if got["xUserId"] != xid("alice") {
		t.Fatalf("block = %v", got)
	}
	// 改名しても止まったまま。新しい名前で購読もできない。
	e.x.renamed[xid("alice")] = "alice_new"
	_, err := e.do(t, "POST /subscribe", plugintest.Request{UserID: "u5", Body: `{"handle":"alice_new"}`})
	wantErrorCode(t, err, http.StatusForbidden, "ACCOUNT_BLOCKED")
	if got := e.call(t, "POST /profile", plugintest.Request{UserID: "u5", Body: `{"handle":"alice_new"}`}); got["state"] != "blocked" {
		t.Fatalf("profile = %v", got)
	}
	// 新しい名前を確かめに行っても、止めた人のプロフィールは保存しない。
	if stored, _ := e.store.Profile(context.Background(), xid("alice")); stored != nil {
		t.Fatalf("stored the profile of a blocked account: %+v", stored)
	}
	// 空いた alice を別の人が取ったら、その人は止めていない。
	e.x.owner["alice"] = "999"
	if _, err := e.store.db.Exec(`UPDATE xm_handle_lookup SET checked_at = 'epoch' WHERE handle = 'alice'`); err != nil {
		t.Fatal(err)
	}
	if got := e.call(t, "POST /subscribe", plugintest.Request{UserID: "u5", Body: `{"handle":"alice"}`}); got["xUserId"] != "999" {
		t.Fatalf("subscribe to the new alice = %v", got)
	}
	// 一覧には今の名前で出て、IDで外せる。
	blocks := e.call(t, "POST /admin/blocks", mod(``))["blocks"].([]any)
	if b := blocks[0].(map[string]any); b["handle"] != "alice_new" || b["xUserId"] != xid("alice") {
		t.Fatalf("blocks = %v", blocks)
	}
	e.call(t, "POST /admin/blocks/remove", mod(`{"xUserId":"`+xid("alice")+`"}`))
	if got, _ := e.store.Post(context.Background(), "1001"); got == nil || got.State != "visible" {
		t.Fatalf("post after unblock = %+v", got)
	}

	// Xに無いハンドルは、ハンドルで止める。
	e.x.missing["nobody"] = true
	got = e.call(t, "POST /admin/blocks/add", mod(`{"handle":"nobody"}`))
	if got["xUserId"] != nil || got["handle"] != "nobody" {
		t.Fatalf("handle block = %v", got)
	}
	// ハンドルで止めたものは、答えが古くなっても聞きに行かない。
	if _, err := e.store.db.Exec(`UPDATE xm_handle_lookup SET checked_at = 'epoch' WHERE handle = 'nobody'`); err != nil {
		t.Fatal(err)
	}
	asked := e.x.count(profileEndpoint + "nobody")
	if got := e.call(t, "POST /profile", plugintest.Request{UserID: "u5", Body: `{"handle":"nobody"}`}); got["state"] != "blocked" {
		t.Fatalf("handle-blocked profile = %v", got)
	}
	if n := e.x.count(profileEndpoint + "nobody"); n != asked {
		t.Fatalf("looked up a handle-blocked handle: %d -> %d", asked, n)
	}
	e.call(t, "POST /admin/blocks/remove", mod(`{"handle":"nobody"}`))
	_, err = e.do(t, "POST /admin/blocks/remove", mod(`{"handle":"nobody"}`))
	wantStatus(t, err, http.StatusNotFound)
}

func TestProfileLooksUpAgainWhenTheHandleMoved(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	ctx := context.Background()
	u1 := plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`}
	// 手元では alice は alice の人だが、プロフィールが古い。
	old := time.Now().Add(-profileRefresh - time.Minute)
	if err := e.store.SaveProfile(ctx, xid("alice"), "alice", &profile{ID: xid("alice"), ScreenName: "alice", Name: "old"}, "ok", "", old); err != nil {
		t.Fatal(err)
	}
	// その人は alice_new に改名し、alice は別の人 (ID 999) が取った。
	e.x.renamed[xid("alice")] = "alice_new"
	e.x.owner["alice"] = "999"
	got := e.call(t, "POST /profile", u1)
	prof, _ := got["profile"].(map[string]any)
	if got["xUserId"] != "999" || prof["screenName"] != "alice" || prof["id"] != "999" {
		t.Fatalf("profile = %v", got)
	}
	// 改名した人のプロフィールは、新しい名前で覚えている。
	if stored, _ := e.store.Profile(ctx, xid("alice")); stored == nil || stored.Handle != "alice_new" {
		t.Fatalf("renamed profile = %+v", stored)
	}

	// Xに無いハンドルの一覧は、空で取り切ったことにする。聞けないときは取り切れていない。
	e.x.missing["ghost"] = true
	posts := func(handle string) map[string]any {
		return e.call(t, "POST /profile/posts", plugintest.Request{UserID: "u1", Body: `{"handle":"` + handle + `","feed":"posts"}`})
	}
	if got := posts("ghost"); len(got["posts"].([]any)) != 0 || got["complete"] != true {
		t.Fatalf("missing = %v", got)
	}
	e.api.paused = true
	if got := posts("gina"); len(got["posts"].([]any)) != 0 || got["complete"] != false {
		t.Fatalf("unavailable = %v", got)
	}
}

func fxStatusFrom(t *testing.T, m map[string]any) fxStatus {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var st fxStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMigrationMovesAccountsToIDs(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	storage := plugintest.New(t).WithName("x-mirror").WithDB(db).Context().Storage()
	if err := storage.Migrate(ctx, migrations[:4]); err != nil {
		t.Fatal(err)
	}
	const alice, bob, carol = "101", "202", "303"
	postJSON := func(id, screenName, authorID string) string {
		raw, _ := json.Marshal(map[string]any{"id": id, "author": map[string]any{"id": authorID, "screenName": screenName}, "photos": []any{}})
		return string(raw)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO xm_profile (handle, payload, state, fetched_at) VALUES ('alice', $1, 'ok', $2), ('ghost', NULL, 'not_found', $2)`,
			[]any{`{"id":"101","screenName":"Alice"}`, t0}},
		// alice は改名の前 (alice_old) と後 (alice) で別々に購読されていた。zoe は一度も取れていない。
		{`INSERT INTO xm_account (handle, status, requested_by, created_at, last_polled_at) VALUES
			('alice', 'approved', 'u1', $1, $2), ('alice_old', 'approved', 'u1', $1, $1),
			('bob', 'approved', 'u2', $1, NULL), ('zoe', 'pending', 'u3', $1, NULL)`, []any{t0, t0.Add(time.Hour)}},
		{`INSERT INTO xm_subscription (user_id, handle, created_at) VALUES
			('u1', 'alice', $1), ('u1', 'alice_old', $1), ('u2', 'alice_old', $1), ('u2', 'bob', $1), ('u3', 'zoe', $1)`, []any{t0}},
		{`INSERT INTO xm_post (post_id, handle, payload, posted_at, fetched_at, in_timeline) VALUES
			('11', 'alice', $1, $7, $7, true),
			('12', 'alice', $2, $7, $7, true),
			('13', 'bob', $3, $7, $7, true),
			('14', 'carol', $4, $7, $7, false),
			('15', 'alice_old', $5, $7, $8, true),
			('16', 'zoe', $6, $7, $7, true),
			-- alice が bob (購読先) のポストをリポストしたもの。
			('21', 'alice', $11, $7, $7, true),
			-- dan は前の人 (404) が手放し、今は別の人 (405) が使っている。
			('17', 'dan', $9, $7, $8, false),
			('18', 'dan', $10, $7, $7, false)`,
			[]any{postJSON("11", "Alice", alice), postJSON("12", "carol", carol), postJSON("13", "bob", bob), postJSON("14", "carol", carol),
				postJSON("15", "alice_old", alice), postJSON("16", "zoe", ""), t0, t0.Add(-time.Hour),
				postJSON("17", "dan", "404"), postJSON("18", "dan", "405"), postJSON("21", "bob", bob)}},
		{`INSERT INTO xm_reaction (post_id, user_id, reaction, created_at) VALUES ('11', 'u1', '👍', $1)`, []any{t0}},
		// データを消して止めたときに、中身を空にして残した行 (migration 6 で印が付く) と、
		// 作者名と本文が空でも画像のあるポスト (印は付かない)。
		{`INSERT INTO xm_post (post_id, handle, payload, posted_at, fetched_at, in_timeline, state, hidden_reason) VALUES
			('19', 'alice', $1, $3, $3, true, 'hidden', 'moderator'),
			('20', 'alice', $2, $3, $3, true, 'visible', NULL)`,
			[]any{`{"id":"19","author":{"id":"101","name":"","screenName":"alice"},"text":"","photos":[],"hasVideo":false,"sensitive":false,"counts":{"likes":0,"reposts":0,"replies":0,"quotes":0}}`,
				`{"id":"20","author":{"id":"101","name":"","screenName":"alice"},"text":"","photos":[{"url":"https://media.example/media/x.jpg"}],"hasVideo":false,"sensitive":false,"counts":{"likes":0,"reposts":0,"replies":0,"quotes":0}}`, t0}},
		{`INSERT INTO xm_block (handle, reason, blocked_by, blocked_at) VALUES ('bob', 'spam', 'mod', $1), ('nobody', '', 'mod', $1)`, []any{t0}},
		{`INSERT INTO xm_profile_feed (handle, feed, fetched_at) VALUES ('alice', 'posts', $1)`, []any{t0}},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	if err := storage.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	s := newStore(db)

	rows := func(query string) []string {
		t.Helper()
		r, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close() //nolint:errcheck // 読み終えたら閉じるだけ
		out := []string{}
		for r.Next() {
			var a, b string
			if err := r.Scan(&a, &b); err != nil {
				t.Fatal(err)
			}
			out = append(out, a+"="+b)
		}
		return out
	}
	// 改名の前後の2行は1つにまとまり、IDの分からない zoe は落ちる。
	if got := rows(`SELECT x_user_id, handle FROM xm_account ORDER BY x_user_id`); !slices.Equal(got, []string{"101=alice", "202=bob"}) {
		t.Fatalf("accounts = %v", got)
	}
	if got := rows(`SELECT user_id, x_user_id FROM xm_subscription ORDER BY user_id, x_user_id`); !slices.Equal(got, []string{"u1=101", "u2=101", "u2=202"}) {
		t.Fatalf("subscriptions = %v", got)
	}
	// ポストは作者のIDで持ち、リポスト (alice が carol のポストを) は migration 6 で
	// リポストの表へ移る。作者のIDも持ち主も分からないものは落ちる。
	if got := rows(`SELECT post_id, owner_id FROM xm_post ORDER BY post_id`); !slices.Equal(got, []string{"11=101", "12=303", "13=202", "14=303", "15=101", "17=404", "18=405", "19=101", "20=101", "21=202"}) {
		t.Fatalf("posts = %v", got)
	}
	if got := rows(`SELECT post_id, content_purged::text FROM xm_post WHERE post_id IN ('11', '19', '20') ORDER BY post_id`); !slices.Equal(got, []string{"11=false", "19=true", "20=false"}) {
		t.Fatalf("purged = %v", got)
	}
	if got := rows(`SELECT reposter_id, post_id FROM xm_repost ORDER BY post_id`); !slices.Equal(got, []string{"101=12", "101=21"}) {
		t.Fatalf("reposts = %v", got)
	}
	// リポストした元のポストは、作者も購読先なら、作者のタイムラインに残る。
	if got := rows(`SELECT post_id, in_timeline::text FROM xm_post WHERE post_id IN ('12', '21') ORDER BY post_id`); !slices.Equal(got, []string{"12=false", "21=true"}) {
		t.Fatalf("in timeline = %v", got)
	}
	if got := rows(`SELECT post_id, reaction FROM xm_reaction`); !slices.Equal(got, []string{"11=👍"}) {
		t.Fatalf("reactions = %v", got)
	}
	if got := rows(`SELECT handle, COALESCE(x_user_id, '-') FROM xm_handle_lookup ORDER BY handle`); !slices.Equal(got,
		[]string{"alice=101", "alice_old=101", "bob=202", "carol=303", "dan=405", "ghost=-"}) {
		t.Fatalf("lookups = %v", got)
	}
	if got := rows(`SELECT x_user_id, handle FROM xm_profile`); !slices.Equal(got, []string{"101=alice"}) {
		t.Fatalf("profiles = %v", got)
	}
	if got := rows(`SELECT handle, COALESCE(x_user_id, '-') FROM xm_block ORDER BY handle`); !slices.Equal(got, []string{"bob=202", "nobody=-"}) {
		t.Fatalf("blocks = %v", got)
	}
	var feeds int
	if err := db.QueryRow(`SELECT count(*) FROM xm_profile_feed`).Scan(&feeds); err != nil || feeds != 0 {
		t.Fatalf("profile feeds = %d, %v", feeds, err)
	}
	// 引き継いだ行を、今のコードが読める。
	subs, err := s.Subscriptions(ctx, "u2")
	if err != nil || len(subs) != 2 || subs[0].XUserID != alice {
		t.Fatalf("subscriptions = %+v, %v", subs, err)
	}
	if b, err := s.BlockedFor(ctx, bob, "bob_renamed"); err != nil || b == nil {
		t.Fatalf("block = %+v, %v", b, err)
	}
	// alice のポスト 11・15・20 (隠した 19 は出ない) と、リポストした 12・21。
	if posts, err := s.ProfilePosts(ctx, alice, feedReplies, "", false, 10); err != nil || len(posts) != 5 {
		t.Fatalf("profile posts = %d, %v", len(posts), err)
	}
}

func TestPollKeepsAMismatchAsAFailure(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	// フィードには別の人が alice を名乗って出るのに、IDで聞くとまだ alice だと言われる
	// (取得元の食い違い)。取り込まずに、失敗として残す。
	x.feeds["alice"] = []string{"9001"}
	x.statuses["9001"] = statusJSON(t, statusBy("999", "alice", "9001", "someone else"))
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	accounts, _ := s.Accounts(ctx, "approved")
	if accounts[0].Handle != "alice" || accounts[0].LastError != "handle_mismatch" {
		t.Fatalf("account = %+v", accounts[0])
	}
	if got, _ := s.Post(ctx, "9001"); got != nil {
		t.Fatal("imported a post of someone else")
	}
}

func TestHandleBlockStopsPollingTheAccount(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	approvedAccount(t, s, "bob", nil, "u1")
	lastActive(t, s, "u1", now)
	// ハンドルだけで止めたもの (IDの分からないうちに止めた) でも、そのハンドルの
	// アカウントは取りに行かない。
	if err := s.Block(ctx, "", "bob", "", "mod", false, now); err != nil {
		t.Fatal(err)
	}
	due, err := s.DueAccounts(ctx, defaultSettings(), now, 10)
	if err != nil || len(due) != 1 || due[0].Handle != "alice" {
		t.Fatalf("due = %+v, %v", due, err)
	}
}

func TestStatusesNeedTheAuthorID(t *testing.T) {
	// 作者のIDが無いと、どのアカウントのポストか決められないので受けない。
	for _, id := range []string{"", "abc"} {
		st := fxStatusFrom(t, statusBy(id, "alice", "1001", "x"))
		if _, err := st.toPost("1001", testHosts); err == nil {
			t.Fatalf("accepted author id %q", id)
		}
	}
}
