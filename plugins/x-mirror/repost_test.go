package xmirror

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// at sets when a status fixture was posted.
func at(when time.Time) statusOpt {
	return func(m map[string]any) { m["created_timestamp"] = when.Unix() }
}

func TestSnowflakeTime(t *testing.T) {
	// 実際のリポストのID (FxTwitter の cursor.top から読めたもの)。
	got, ok := snowflakeTime("2131396244924948609")
	if !ok || !got.Equal(time.Date(2026, 12, 11, 14, 30, 38, 874_000_000, time.UTC)) {
		t.Fatalf("time = %v, %v", got, ok)
	}
	for _, bad := range []string{"", "abc", "1"} {
		if _, ok := snowflakeTime(bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestRepostTimesFollowTheListOrder(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	exact := t0.Add(-90 * time.Minute)
	got := repostTimes([]listItem{
		{repost: true, created: t0.Add(-5 * time.Hour), known: true}, // 下のポストより古くはない
		{created: t0.Add(-time.Hour), known: true},
		{repost: true, created: t0.Add(-5 * time.Hour), exact: &exact, known: true},
		{repost: true, created: t0.Add(-5 * time.Hour), known: true}, // 読めなかった項目は飛ばして、その下を使う
		{known: false},
		{created: t0.Add(-4 * time.Hour), known: true},
		{repost: true, created: t0.Add(-2 * time.Hour), known: true}, // 元のポストより前にはしない
		{created: t0.Add(-6 * time.Hour), known: true},
		{repost: true, created: t0.Add(-10 * time.Hour), known: true}, // 下に何も無ければ元のポストの時刻
	})
	// 下の項目と同じ時刻にはせず、1ミリ秒後にする (同じ時刻だと一覧と逆に並びうる)。
	ms := time.Millisecond
	want := []time.Time{t0.Add(-time.Hour + ms), t0.Add(-time.Hour), exact, t0.Add(-4*time.Hour + ms), {}, t0.Add(-4 * time.Hour),
		t0.Add(-2 * time.Hour), t0.Add(-6 * time.Hour), t0.Add(-10 * time.Hour)}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("times[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func timelineEntries(t *testing.T, s *store, userID, untilID string, limit int) []string {
	t.Helper()
	entries, err := s.Timeline(context.Background(), timelineQuery{UserID: userID, Subscribed: true, UntilID: untilID, Limit: limit})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		by := ""
		if e.RepostedBy != nil {
			by = " by @" + e.RepostedBy.Handle
		}
		out = append(out, e.Key+by)
	}
	return out
}

func TestPollRecordsRepostsFromTheFeed(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	// dave のポストは、前に別の経路で保存してある。
	if err := s.SavePost(ctx, xid("dave"), testPost("dave", "1400", base.Add(-5*time.Hour)), false, now); err != nil {
		t.Fatal(err)
	}
	const rtID, original = "2131396244924948609", "2131396086426140843"
	// 本人が自分のポストをリポストしたもの (「RT @…」の形)。
	const selfRT = "2131396100000000000"
	x.feeds["alice"] = []string{rtID, selfRT, "3000", "1500", "1400"}
	x.statuses[selfRT] = statusJSON(t, statusMap("alice", "2950", "own, reposted by herself", at(base.Add(30*time.Minute))))
	// 「RT @…」の形: リポスト自体のIDを頼むと、元のポストが返る。
	x.statuses[rtID] = statusJSON(t, statusMap("carol", original, "original", at(time.Date(2026, 12, 11, 14, 30, 1, 0, time.UTC))))
	x.statuses["3000"] = statusJSON(t, statusMap("alice", "3000", "own", at(base.Add(time.Hour))))
	// 元のポストへのリンクの形: 作者が本人でない。
	x.statuses["1500"] = statusJSON(t, statusMap("bob", "1500", "reposted", at(base.Add(-2*time.Hour))))
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	alice := xid("alice")
	want := []string{"r" + alice + "_" + original + " by @alice", "r" + alice + "_2950 by @alice", "3000", "r" + alice + "_1500 by @alice", "r" + alice + "_1400 by @alice"}
	if got := timelineEntries(t, s, "u1", "", 10); !slices.Equal(got, want) {
		t.Fatalf("timeline = %v, want %v", got, want)
	}
	// ポストはどれも作者のものとして1行ずつ。リポストした元のポストは、作者の
	// タイムラインには入れない (作者は購読していない)。
	for id, owner := range map[string]string{original: xid("carol"), "1500": xid("bob"), "1400": xid("dave"), "3000": alice, "2950": alice} {
		var got string
		var inTimeline bool
		if err := s.db.QueryRow(`SELECT owner_id, in_timeline FROM xm_post WHERE post_id = $1`, id).Scan(&got, &inTimeline); err != nil || got != owner || inTimeline != (id == "3000") {
			t.Fatalf("post %s owner = %s (%v), %v", id, got, inTimeline, err)
		}
	}
	var repostID *string
	var repostedAt time.Time
	if err := s.db.QueryRow(`SELECT repost_id, reposted_at FROM xm_repost WHERE post_id = $1`, original).Scan(&repostID, &repostedAt); err != nil ||
		repostID == nil || *repostID != rtID || !repostedAt.Equal(time.Date(2026, 12, 11, 14, 30, 38, 874_000_000, time.UTC)) {
		t.Fatalf("RT = %v at %v, %v", repostID, repostedAt, err)
	}

	// 次の回は、どれも取りに行かず、リポストの時刻も動かない (一覧の並びが変わって
	// 見積もりが変わっても、最初の見積もりのまま)。
	// 上に新しく入ったリポストは、下の記録済みのリポスト (IDの分かるもの) の時刻より
	// 前にはしない。
	x.feeds["alice"] = []string{"1600", rtID, selfRT, "3000", "1500", "2900"}
	x.statuses["1600"] = statusJSON(t, statusMap("bob", "1600", "reposted later", at(base.Add(-3*time.Hour))))
	x.statuses["2900"] = statusJSON(t, statusMap("alice", "2900", "own", at(base.Add(-time.Hour))))
	// 1600 は一覧の先頭なので、すぐ下の「RT @…」(IDの分かるリポスト) の後に並ぶ。
	want = append([]string{"r" + alice + "_1600 by @alice"}, want[0], want[1], want[2], "2900", want[3], want[4])
	statuses := x.count(statusEndpoint) + 2
	lastActive(t, s, "u1", now.Add(3*time.Hour))
	if err := p.RunDue(ctx, now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(statusEndpoint); n != statuses {
		t.Fatalf("fetched again: %d -> %d", statuses, n)
	}
	if got := timelineEntries(t, s, "u1", "", 10); !slices.Equal(got, want) {
		t.Fatalf("timeline after the next poll = %v, want %v", got, want)
	}
	var later time.Time
	if err := s.db.QueryRow(`SELECT reposted_at FROM xm_repost WHERE post_id = '1600'`).Scan(&later); err != nil || !later.Equal(repostedAt.Add(time.Millisecond)) {
		t.Fatalf("estimated = %v, want just after %v (%v)", later, repostedAt, err)
	}
	// IDの分からない経路で同じリポストを見ても、分かったIDは消さない
	// (消すと、次の回にリポスト自体のIDをまた取りに行く)。
	if err := s.RecordRepost(ctx, alice, original, "", now, now); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT repost_id FROM xm_repost WHERE post_id = $1`, original).Scan(&repostID); err != nil || repostID == nil || *repostID != rtID {
		t.Fatalf("repost id after an estimate = %v, %v", repostID, err)
	}
}

func TestFeedStatusAcceptsOnlyRepostsOfOlderPosts(t *testing.T) {
	x := newFakeX()
	c := newFxClient(x.client(), testCfg())
	ctx := context.Background()
	x.statuses["5000"] = statusJSON(t, statusMap("bob", "4000", "original"))
	x.statuses["6000"] = statusJSON(t, statusMap("bob", "7000", "newer than asked"))
	p, _, repostID, err := c.FeedStatus(ctx, "5000")
	if err != nil || p.ID != "4000" || repostID != "5000" {
		t.Fatalf("repost = %+v, %q, %v", p, repostID, err)
	}
	// リポストは元のポストより後にできるので、頼んだIDより新しいポストは受けない。
	if _, _, _, err := c.FeedStatus(ctx, "6000"); errorClass(err) != "schema" {
		t.Fatalf("newer = %v", err)
	}
	// 詳細などの取得は、頼んだポストそのものだけを受ける。
	if _, _, err := c.Status(ctx, "5000"); errorClass(err) != "schema" {
		t.Fatalf("status = %v", err)
	}
	// reposted_by のIDがおかしければ、リポストとして扱わない。
	st := fxStatusFrom(t, statusMap("bob", "4000", "x", func(m map[string]any) { m["reposted_by"] = map[string]any{"id": "abc"} }))
	if got, err := st.toPost("4000", testHosts); err != nil || got.RepostedByID != "" {
		t.Fatalf("bad reposted_by = %+v, %v", got, err)
	}
}

func TestPollRecordsRepostsFromTheTimelineWithReplies(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	// bob も購読先。bob のポストを alice がリポストしても、bob のタイムラインには
	// bob の巡回で入ったものだけが出る (bob の他人への返信は、bob の一覧に入らない)。
	approvedAccount(t, s, "bob", nil, "u2")
	if _, err := s.db.Exec(`UPDATE xm_account SET last_polled_at = $1, catchup_at = NULL WHERE x_user_id = $2`, now, xid("bob")); err != nil {
		t.Fatal(err)
	}
	x.status["https://fxtwitter.com/alice/feed.xml"] = http.StatusInternalServerError
	// 実際の応答の形: リポストは元のポストそのもので、reposted_by だけが付く。
	// 一覧はリポストした時刻の順。
	x.bodies[profileEndpoint+"alice/statuses?count=20&with_replies=1"] = resultsJSON(t,
		statusMap("bob", "5001", "reposted first", repostedBy("alice"), at(time.Date(2026, 12, 11, 14, 30, 1, 0, time.UTC))),
		statusMap("alice", "5000", "own", at(time.Date(2026, 12, 11, 13, 35, 0, 0, time.UTC))),
		// 同じ時刻になった項目は、一覧のキーの順に並べる (続きを読む位置と揃える)。
		statusMap("bob", "4990", "reposted second", repostedBy("alice"), replyTo("carol", "4900"), at(time.Date(2026, 12, 11, 13, 30, 0, 0, time.UTC))),
		statusMap("alice", "4998", "own", at(time.Date(2026, 12, 11, 13, 30, 0, 0, time.UTC))),
		// 別の人のリポストは、この人の一覧に入れない。
		statusMap("carol", "4997", "reposted by bob", repostedBy("bob"), at(time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC))),
	)
	if err := p.RunDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	alice := xid("alice")
	want := []string{"r" + alice + "_5001 by @alice", "5000", "r" + alice + "_4990 by @alice", "4998"}
	if got := timelineEntries(t, s, "u1", "", 10); !slices.Equal(got, want) {
		t.Fatalf("timeline = %v, want %v", got, want)
	}
	// 続きは、リポストの項目からも読める。
	if got := timelineEntries(t, s, "u1", "r"+alice+"_5001", 2); !slices.Equal(got, want[1:3]) {
		t.Fatalf("after the repost = %v", got)
	}
	if got := timelineEntries(t, s, "u1", "5000", 10); !slices.Equal(got, want[2:]) {
		t.Fatalf("after the post = %v", got)
	}
	if got := timelineEntries(t, s, "u2", "", 10); len(got) != 0 {
		t.Fatalf("bob's timeline = %v", got)
	}
}

func TestProfileListRecordsTheAccountsReposts(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	alice := xid("alice")
	e.x.bodies[profileEndpoint+"alice/statuses?count=20"] = resultsJSON(t,
		statusMap("bob", "7001", "reposted by alice", repostedBy("alice"), at(time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC))),
		statusMap("alice", "7000", "own", at(time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC))),
		// プロフィールの一覧に別の人のリポストが混ざっても、この人のリポストにはしない。
		statusMap("carol", "6999", "reposted by bob", repostedBy("bob"), at(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))),
	)
	res := e.call(t, "POST /profile/posts", plugintest.Request{UserID: "u1", Body: `{"handle":"alice","feed":"posts"}`})
	ids := []string{}
	for _, p := range res["posts"].([]any) {
		ids = append(ids, p.(map[string]any)["entryId"].(string))
	}
	if !slices.Equal(ids, []string{"r" + alice + "_7001", "7000"}) {
		t.Fatalf("posts tab = %v", ids)
	}
}

func TestRepostsFollowModerationAndBlocks(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	approvedAccount(t, e.store, "alice", nil, "u1")
	alice := xid("alice")
	own := testPost("alice", "6000", now.Add(-time.Hour))
	own.Photos = []photo{{URL: "https://media.example/media/o.jpg"}}
	reposted := testPost("bob", "5900", now.Add(-3*time.Hour))
	reposted.Photos = []photo{{URL: "https://media.example/media/r.jpg"}}
	for _, sp := range []struct {
		owner string
		p     post
		tl    bool
	}{{alice, own, true}, {xid("bob"), reposted, false}} {
		if err := e.store.SavePost(ctx, sp.owner, sp.p, sp.tl, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.store.RecordRepost(ctx, alice, "5900", "", now.Add(-30*time.Minute), now); err != nil {
		t.Fatal(err)
	}
	// 保存していないポストのリポストは記録しない (取得を止めた作者のものなど)。
	if err := e.store.RecordRepost(ctx, alice, "5800", "", now, now); err != nil {
		t.Fatal(err)
	}
	u1 := plugintest.Request{UserID: "u1", Body: `{"scope":"subscribed"}`}
	posts := e.call(t, "POST /timeline", u1)["posts"].([]any)
	if len(posts) != 2 {
		t.Fatalf("timeline = %v", posts)
	}
	first := posts[0].(map[string]any)
	by, _ := first["repostedBy"].(map[string]any)
	if first["id"] != "5900" || first["entryId"] != "r"+alice+"_5900" || by["handle"] != "alice" || by["xUserId"] != alice {
		t.Fatalf("repost = %v", first)
	}
	// 見出しに出すリポストの時刻とアイコン (#94)。
	if by["at"] != now.Add(-30*time.Minute).UTC().Format(time.RFC3339Nano) || by["avatarUrl"] != "/api/plugin/x-mirror/profile-media/"+alice+"/avatar" {
		t.Fatalf("reposter = %v", by)
	}
	if second := posts[1].(map[string]any); second["entryId"] != "6000" || second["repostedBy"] != nil {
		t.Fatalf("post = %v", second)
	}
	// タイムラインの設定でリポストを出さないこともできる (#94)。
	hide := u1
	hide.Body = `{"scope":"subscribed","reposts":"hide"}`
	if got := e.call(t, "POST /timeline", hide)["posts"].([]any); len(got) != 1 || got[0].(map[string]any)["entryId"] != "6000" {
		t.Fatalf("timeline without reposts = %v", got)
	}
	bad := u1
	bad.Body = `{"scope":"subscribed","reposts":"maybe"}`
	_, err := e.do(t, "POST /timeline", bad)
	wantStatus(t, err, http.StatusBadRequest)
	// 続きを読む位置に、リポストの項目を渡せる。おかしな値は断る。
	u1.Body = `{"scope":"subscribed","untilId":"r` + alice + `_5900"}`
	if posts := e.call(t, "POST /timeline", u1)["posts"].([]any); len(posts) != 1 || posts[0].(map[string]any)["id"] != "6000" {
		t.Fatalf("next page = %v", posts)
	}
	u1.Body = `{"scope":"subscribed","untilId":"r_5900"}`
	_, err = e.do(t, "POST /timeline", u1)
	wantStatus(t, err, http.StatusBadRequest)
	u1.Body = `{"scope":"subscribed"}`

	// プロフィールの「ポスト」にはリポストも出て、「メディア」には出ない。
	profilePosts := func(feed string) []string {
		res := e.call(t, "POST /profile/posts", plugintest.Request{UserID: "u1", Body: `{"handle":"alice","feed":"` + feed + `"}`})
		ids := []string{}
		for _, p := range res["posts"].([]any) {
			ids = append(ids, p.(map[string]any)["entryId"].(string))
		}
		return ids
	}
	if got := profilePosts("posts"); !slices.Equal(got, []string{"r" + alice + "_5900", "6000"}) {
		t.Fatalf("posts tab = %v", got)
	}
	if got := profilePosts("media"); !slices.Equal(got, []string{"6000"}) {
		t.Fatalf("media tab = %v", got)
	}

	count := func() int {
		return len(e.call(t, "POST /timeline", u1)["posts"].([]any))
	}
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	// 元のポストを隠すと、リポストも出ない。
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"5900","hidden":true}`))
	if n := count(); n != 1 {
		t.Fatalf("after hiding the post: %d", n)
	}
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"5900","hidden":false}`))
	// 元のポストの作者の取得を止めると、そのポストは無いものとして扱い、リポストも出ない。
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"bob"}`))
	if n := count(); n != 1 {
		t.Fatalf("after blocking the author: %d", n)
	}
	e.call(t, "POST /admin/blocks/remove", mod(`{"xUserId":"`+xid("bob")+`"}`))
	if n := count(); n != 2 {
		t.Fatalf("after unblocking the author: %d", n)
	}
	// リポストした人の取得を止めると (隠すだけでも)、その人のリポストも出ない。
	all := plugintest.Request{UserID: "u9", Body: `{"scope":"all"}`}
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"alice"}`))
	if n := len(e.call(t, "POST /timeline", all)["posts"].([]any)); n != 0 {
		t.Fatalf("after blocking the reposter: %d", n)
	}
	e.call(t, "POST /admin/blocks/remove", mod(`{"xUserId":"`+alice+`"}`))
	// リポストした人の取得を、データを消して止めると、その人のリポストの記録も消える。
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"alice","purge":true}`))
	var reposts int
	if err := e.store.db.QueryRow(`SELECT count(*) FROM xm_repost`).Scan(&reposts); err != nil || reposts != 0 {
		t.Fatalf("reposts after purge = %d, %v", reposts, err)
	}
	if got, _ := e.store.Post(ctx, "5900"); got == nil {
		t.Fatal("the reposted post of someone else was deleted")
	}
}

func TestRevealFetchesAPurgedPostAgain(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	reveal := mod(`{"postId":"1001","hidden":false}`)
	e.call(t, "POST /admin/posts/visibility", mod(`{"postId":"1001","hidden":true}`))
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"alice","purge":true}`))
	// 作者の取得を止めているあいだは、取り直せないので戻さない。
	_, err := e.do(t, "POST /admin/posts/visibility", reveal)
	wantErrorCode(t, err, http.StatusConflict, "ACCOUNT_BLOCKED")
	e.call(t, "POST /admin/blocks/remove", mod(`{"xUserId":"`+xid("alice")+`"}`))
	if got, _ := e.store.Post(ctx, "1001"); got == nil || !got.Purged || got.State != "hidden" {
		t.Fatalf("purged row = %+v", got)
	}
	// モデレーターには、中身を消したことを伝える (表示に戻すと取り直す)。
	show := plugintest.Request{UserID: "mod", Moderator: true, Body: `{"postId":"1001"}`}
	if post := e.call(t, "POST /show", show)["post"].(map[string]any); post["contentPurged"] != true || post["state"] != "hidden" {
		t.Fatalf("show = %v", post)
	}

	// 取り直せないあいだは、表示に戻さない。
	e.api.paused = true
	_, err = e.do(t, "POST /admin/posts/visibility", reveal)
	wantErrorCode(t, err, http.StatusServiceUnavailable, "FETCH_UNAVAILABLE")
	e.api.paused = false
	// Xから消えていれば、それを伝えて戻さない。
	e.x.status[statusEndpoint+"1001"] = http.StatusNotFound
	_, err = e.do(t, "POST /admin/posts/visibility", reveal)
	wantErrorCode(t, err, http.StatusNotFound, "NO_SUCH_POST")
	if got, _ := e.store.Post(ctx, "1001"); got.State != "hidden" {
		t.Fatalf("revealed without content: %+v", got)
	}

	// 取り直せれば、中身を戻してから表示に戻す。
	delete(e.x.status, statusEndpoint+"1001")
	e.x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "back again"))
	e.call(t, "POST /admin/posts/visibility", reveal)
	got, _ := e.store.Post(ctx, "1001")
	if got.State != "visible" || got.Purged || got.Post.Text != "back again" || got.Post.Author.Name == "" {
		t.Fatalf("revealed = %+v", got)
	}
	if post := e.call(t, "POST /show", show)["post"].(map[string]any); post["contentPurged"] != nil {
		t.Fatalf("show after reveal = %v", post)
	}
}

func TestPurgedPostsStayOutOfListsUntilFetchedAgain(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	ctx := context.Background()
	// 印の無かった版で、中身を消したまま表示に戻した行。
	if _, err := e.store.db.Exec(`UPDATE xm_post SET content_purged = true WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	u1 := plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`}
	for _, p := range e.call(t, "POST /timeline", u1)["posts"].([]any) {
		if p.(map[string]any)["id"] == "1001" {
			t.Fatal("listed a purged post")
		}
	}
	replies := e.call(t, "POST /profile/posts", plugintest.Request{UserID: "u1", Body: `{"handle":"alice","feed":"replies"}`})
	for _, p := range replies["posts"].([]any) {
		if p.(map[string]any)["id"] == "1001" {
			t.Fatal("listed a purged post on the profile")
		}
	}
	// 詳細を開くと、取り直してから出す。
	e.x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "fetched again"))
	got := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})
	if post := got["post"].(map[string]any); post["text"] != "fetched again" {
		t.Fatalf("show = %v", post)
	}
	if stored, _ := e.store.Post(ctx, "1001"); stored.Purged {
		t.Fatal("still marked as purged")
	}
}

func TestMissingHandlesAreTrustedOnlyBriefly(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	// FxTwitter の名前での問い合わせだけが、どの名前にも404を返している。
	x.nameDown = true
	if _, err := p.resolveHandle(ctx, "gina", "feed", now); err != errNoSuchAccount {
		t.Fatalf("missing = %v", err)
	}
	asked := x.count(profileEndpoint + "gina")
	// 「無い」は短い間だけ使い、過ぎたら聞き直す。
	if _, err := p.resolveHandle(ctx, "gina", "feed", now.Add(handleMissingRefresh-time.Minute)); err != errNoSuchAccount || x.count(profileEndpoint+"gina") != asked {
		t.Fatalf("asked again too soon: %v", err)
	}
	x.nameDown = false
	if id, err := p.resolveHandle(ctx, "gina", "feed", now.Add(handleMissingRefresh+time.Minute)); err != nil || id != xid("gina") {
		t.Fatalf("after FxTwitter came back = %q, %v", id, err)
	}

	// 前にIDを知っていた名前は、名前で引けなくても、IDで引いてまだその名前なら使う。
	if err := s.LearnHandle(ctx, xid("frank"), "frank", now.Add(-handleLookupRefresh-time.Hour)); err != nil {
		t.Fatal(err)
	}
	x.nameDown = true
	if id, err := p.resolveHandle(ctx, "frank", "feed", now); err != nil || id != xid("frank") {
		t.Fatalf("known handle = %q, %v", id, err)
	}
	if l, _ := s.HandleLookup(ctx, "frank"); l.XUserID != xid("frank") || !l.CheckedAt.Equal(now) {
		t.Fatalf("lookup = %+v", l)
	}
	// IDで引いて別の名前になっていたら (改名して名前が空いた)、無いとする。
	if err := s.LearnHandle(ctx, xid("hana"), "hana", now.Add(-handleLookupRefresh-time.Hour)); err != nil {
		t.Fatal(err)
	}
	x.renamed[xid("hana")] = "hana_new"
	if _, err := p.resolveHandle(ctx, "hana", "feed", now); err != errNoSuchAccount {
		t.Fatalf("renamed away = %v", err)
	}
}

func TestAuthorsPollPutsRepostedPostsIntoTheirTimeline(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	approvedAccount(t, s, "carol", nil, "u2")
	lastActive(t, s, "u1", now)
	lastActive(t, s, "u2", now)
	// alice が carol のポストをリポストし、carol より先に alice を巡回した。
	x.feeds["alice"] = []string{"8100"}
	x.feeds["carol"] = []string{"8100"}
	x.statuses["8100"] = statusJSON(t, statusMap("carol", "8100", "by carol", at(now.Add(-time.Hour))))
	due := dueFor("alice")
	if err := p.pollAccount(ctx, due, now); err != nil {
		t.Fatal(err)
	}
	if got := timelineEntries(t, s, "u2", "", 10); len(got) != 0 {
		t.Fatalf("carol's timeline before her poll = %v", got)
	}
	// carol の巡回で自分の一覧に出てきたら、保存済みでも carol のタイムラインに入れる。
	if err := p.pollAccount(ctx, dueFor("carol"), now); err != nil {
		t.Fatal(err)
	}
	if got := timelineEntries(t, s, "u2", "", 10); !slices.Equal(got, []string{"8100"}) {
		t.Fatalf("carol's timeline = %v", got)
	}
	// alice の一覧ではリポストのまま (alice の巡回では、タイムラインに入れない)。
	if _, err := s.db.Exec(`UPDATE xm_post SET in_timeline = false WHERE post_id = '8100'`); err != nil {
		t.Fatal(err)
	}
	if err := p.pollAccount(ctx, due, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := timelineEntries(t, s, "u2", "", 10); len(got) != 0 {
		t.Fatalf("alice's poll put carol's post into her timeline: %v", got)
	}
}

func TestEntriesAtTheSameTimeFollowTheirKeys(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	alice := xid("alice")
	if err := s.SavePost(ctx, alice, testPost("alice", "6100", now), true, now); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePost(ctx, xid("bob"), testPost("bob", "6050", now.Add(-time.Hour)), false, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordRepost(ctx, alice, "6050", "", now, now); err != nil {
		t.Fatal(err)
	}
	// 同じ時刻なら一覧のキーの順。続きを読む位置もキーで決まるので、ずれない。
	want := []string{"r" + alice + "_6050 by @alice", "6100"}
	if got := timelineEntries(t, s, "u1", "", 10); !slices.Equal(got, want) {
		t.Fatalf("timeline = %v", got)
	}
	if got := timelineEntries(t, s, "u1", "r"+alice+"_6050", 10); !slices.Equal(got, want[1:]) {
		t.Fatalf("next page = %v", got)
	}
}
