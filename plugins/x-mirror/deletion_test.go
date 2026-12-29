package xmirror

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// checkedState returns "state misses" of a post, with "purged" when it is empty.
func checkedState(t *testing.T, s *store, id string) string {
	t.Helper()
	var state, text string
	var misses int
	var purged bool
	if err := s.db.QueryRow(`SELECT state, check_misses, content_purged, payload->>'text' FROM xm_post WHERE post_id = $1`, id).Scan(&state, &misses, &purged, &text); err != nil {
		t.Fatal(err)
	}
	if purged != (text == "") {
		t.Fatalf("purged = %v but the text is %q", purged, text)
	}
	if purged {
		return state + " purged"
	}
	return fmt.Sprintf("%s %d", state, misses)
}

func savePosts(t *testing.T, s *store, at time.Time, posts map[string]string) {
	t.Helper()
	for id, handle := range posts {
		if err := s.SavePost(context.Background(), xid(handle), testPost(handle, id, at), true, at); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostsDeletedOnXAreHiddenThenEmptied(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	p.cfg.DeletedRetention = 7 * 24 * time.Hour
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	check := func(at time.Time) {
		t.Helper()
		if err := p.CheckDeletions(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	savePosts(t, s, now, map[string]string{"1001": "alice", "1002": "alice"})
	x.statuses["1002"] = statusJSON(t, statusMap("alice", "1002", "still here"))

	// 番が来るまでは確かめない。
	check(now.Add(time.Hour))
	if n := len(api.borrowed); n != 0 {
		t.Fatalf("checked too early: %d", n)
	}
	at := now.Add(2 * time.Hour)
	check(at)
	if got := checkedState(t, s, "1001") + ", " + checkedState(t, s, "1002"); got != "visible 1, visible 0" {
		t.Fatalf("after one miss = %s", got)
	}
	if strings.Join(api.borrowed, " ") != "recheck recheck" {
		t.Fatalf("borrowed = %v", api.borrowed)
	}
	// 続けて3回見つからなければ、隠す。1時間は空ける。
	check(at.Add(30 * time.Minute))
	if got := checkedState(t, s, "1001"); got != "visible 1" {
		t.Fatalf("checked again too early = %s", got)
	}
	check(at.Add(time.Hour))
	if got := checkedState(t, s, "1001"); got != "visible 2" {
		t.Fatalf("after two misses = %s", got)
	}
	deletedAt := at.Add(2 * time.Hour)
	check(deletedAt)
	if got := checkedState(t, s, "1001"); got != "deleted 3" {
		t.Fatalf("after three misses = %s", got)
	}
	// 期限までは中身を残し、過ぎたら消す。
	check(deletedAt.Add(7*24*time.Hour - time.Minute))
	if got := checkedState(t, s, "1001"); got != "deleted 3" {
		t.Fatalf("before the retention = %s", got)
	}
	check(deletedAt.Add(7 * 24 * time.Hour))
	if got := checkedState(t, s, "1001"); got != "deleted purged" {
		t.Fatalf("after the retention = %s", got)
	}
}

func TestPostsFoundAgainComeBack(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	savePosts(t, s, now, map[string]string{"1001": "alice", "1002": "alice", "1003": "alice"})
	if _, err := s.db.Exec(`UPDATE xm_post SET check_misses = 2`); err != nil {
		t.Fatal(err)
	}
	// 一覧に載っていれば、1件ずつ確かめなくても数え直す。
	if err := s.MarkAlive(ctx, []string{"1003"}, now); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1003"); got != "visible 0" {
		t.Fatalf("seen in a list = %s", got)
	}
	x.statuses["1002"] = statusJSON(t, statusMap("alice", "1002", "still here"))
	x.statuses["1003"] = statusJSON(t, statusMap("alice", "1003", "still here"))
	if err := p.CheckDeletions(ctx, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1001") + ", " + checkedState(t, s, "1002") + ", " + checkedState(t, s, "1003"); got != "deleted 3, visible 0, visible 0" {
		t.Fatalf("states = %s", got)
	}
	// 中身を消す前にもう1度確かめ、Xにあれば表示に戻す。
	x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "back"))
	if err := p.CheckDeletions(ctx, now.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1001"); got != "visible 0" {
		t.Fatalf("found again = %s", got)
	}
	// 削除とみなした後に鍵アカウントになった人のポストは、隠して戻す。モデレーターが
	// 隠したものは、取れても隠したまま。
	if _, err := s.db.Exec(`UPDATE xm_post SET state = 'deleted', deleted_at = now() WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProfile(ctx, xid("alice"), "alice", &profile{ID: xid("alice"), ScreenName: "alice", Protected: true}, "ok", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE xm_post SET hidden_reason = 'moderator' WHERE post_id = '1002'`); err != nil {
		t.Fatal(err)
	}
	savePosts(t, s, now, map[string]string{"1001": "alice", "1002": "alice"})
	for id, reason := range map[string]string{"1001": "protected", "1002": "moderator"} {
		if got, err := s.Post(ctx, id); err != nil || got.State != "hidden" || got.HiddenReason != reason || got.DeletedAt != nil {
			t.Fatalf("%s = %+v, %v", id, got, err)
		}
	}
}

func TestSavingAgainKeepsWhatModeratorsHid(t *testing.T) {
	s := newStore(migratedDB(t))
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	savePosts(t, s, now, map[string]string{"1001": "alice"})
	if err := s.SetPostHidden(context.Background(), "1001", "mod", true, now); err != nil {
		t.Fatal(err)
	}
	savePosts(t, s, now, map[string]string{"1001": "alice"})
	if got := checkedState(t, s, "1001"); got != "hidden 0" {
		t.Fatalf("state = %s", got)
	}
}

func TestTheDeletionCheckJobRuns(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	savePosts(t, e.store, time.Now().Add(-time.Hour), map[string]string{"1001": "alice"})
	if _, err := e.store.db.Exec(`UPDATE xm_post SET next_check_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if err := e.h.Jobs(Plugin).Handlers["deletion-check"](context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, e.store, "1001"); got != "visible 1" {
		t.Fatalf("state = %s", got)
	}
}

func TestDeletionChecksDistrustAnOutage(t *testing.T) {
	x := newFakeX()
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, x, api)
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	savePosts(t, s, now, map[string]string{"1001": "alice", "1002": "bob", "1003": "carol"})
	at := now.Add(2 * time.Hour)
	// 違う人のポストが全部404なら、取得先がおかしい。
	if err := p.CheckDeletions(ctx, at); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1001", "1002", "1003"} {
		if got := checkedState(t, s, id); got != "visible 0" {
			t.Fatalf("%s = %s", id, got)
		}
	}
	// 404以外の失敗は数えず、番を先へ送る。
	x.status[statusEndpoint+"1001"] = http.StatusBadGateway
	x.statuses["1002"] = statusJSON(t, statusMap("bob", "1002", "here"))
	if err := p.CheckDeletions(ctx, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1001") + ", " + checkedState(t, s, "1003"); got != "visible 0, visible 1" {
		t.Fatalf("after a 502 = %s", got)
	}
	if due, err := s.PostsToCheck(ctx, at.Add(2*time.Hour), 10); err != nil || len(due) != 1 || due[0].ID != "1003" {
		t.Fatalf("due = %+v, %v", due, err)
	}
	// 枠が借りられなければ、何も数えずに次の回に回す。
	api.grants = 0
	if err := p.CheckDeletions(ctx, at.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1003"); got != "visible 1" {
		t.Fatalf("without a budget = %s", got)
	}
	// 取得を止めた設定では、確かめない。
	p.cfg.ExternalFetchEnabled = false
	api.grants, api.borrowed = -1, nil
	if err := p.CheckDeletions(ctx, at.Add(3*time.Hour)); err != nil || len(api.borrowed) != 0 {
		t.Fatalf("fetched while disabled: %v, %v", api.borrowed, err)
	}
}

func TestDeletedContentIsEmptiedEvenWhenItCannotBeChecked(t *testing.T) {
	t.Run("no budget", func(t *testing.T) { testOverdue(t, false) })
	t.Run("fetching is disabled", func(t *testing.T) { testOverdue(t, true) })
}

func testOverdue(t *testing.T, disabled bool) {
	t.Helper()
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: 0})
	p.cfg.DeletedRetention = 24 * time.Hour
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	savePosts(t, s, now, map[string]string{"1001": "alice"})
	if _, err := s.db.Exec(`UPDATE xm_post SET state = 'deleted', deleted_at = $1`, now); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		after time.Duration
		want  string
	}{{8*24*time.Hour - time.Minute, "deleted 0"}, {8 * 24 * time.Hour, "deleted purged"}} {
		p.cfg.ExternalFetchEnabled = !disabled
		if err := p.CheckDeletions(ctx, now.Add(step.after)); err != nil {
			t.Fatal(err)
		}
		if got := checkedState(t, s, "1001"); got != step.want {
			t.Fatalf("after %v = %s, want %s", step.after, got, step.want)
		}
	}
}

func TestPollingConfirmsThePostsInTheFeed(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	savePosts(t, s, now.Add(-3*time.Hour), map[string]string{"1001": "alice", "1002": "alice"})
	x.feeds["alice"] = []string{"1002"}
	if err := p.pollAccount(ctx, dueFor("alice"), now); err != nil {
		t.Fatal(err)
	}
	if due, err := s.PostsToCheck(ctx, now, 10); err != nil || len(due) != 1 || due[0].ID != "1001" {
		t.Fatalf("due = %+v, %v", due, err)
	}
}

func TestDeletedPostsInAFeedAreCheckedAgain(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	p.cfg.DeletedRetention = 7 * 24 * time.Hour
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "u1")
	savePosts(t, s, now, map[string]string{"1001": "alice", "1002": "alice"})
	if _, err := s.db.Exec(`UPDATE xm_post SET state = 'deleted', deleted_at = $1, check_misses = 3`, now); err != nil {
		t.Fatal(err)
	}
	if due, err := s.PostsToCheck(ctx, now.Add(24*time.Hour), 10); err != nil || len(due) != 0 {
		t.Fatalf("deleted posts are due = %+v, %v", due, err)
	}
	// 一覧にはどちらも載ったが、Xに本当にあるのは片方だけ。
	x.feeds["alice"] = []string{"1002", "1001"}
	x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "back"))
	if err := p.pollAccount(ctx, dueFor("alice"), now); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1001"); got != "deleted 0" {
		t.Fatalf("restored without checking = %s", got)
	}
	if err := p.CheckDeletions(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := checkedState(t, s, "1001") + ", " + checkedState(t, s, "1002"); got != "visible 0, deleted 1" {
		t.Fatalf("after the check = %s", got)
	}
	// 無かった方は、番に残らない。
	if due, err := s.PostsToCheck(ctx, now.Add(time.Hour), 10); err != nil || len(due) != 0 {
		t.Fatalf("due = %+v, %v", due, err)
	}
}

func TestDeletedPostsAreOnlyForModerators(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	if _, err := e.store.db.Exec(`UPDATE xm_post SET state = 'deleted', deleted_at = now() WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	user := plugintest.Request{UserID: "u1", Body: `{"scope":"subscribed"}`}
	if posts := e.call(t, "POST /timeline", user)["posts"].([]any); len(posts) != 0 {
		t.Fatalf("timeline = %v", posts)
	}
	got, _ := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})["post"].(map[string]any)
	if got["state"] != "deleted" || got["text"] != "" {
		t.Fatalf("users see %v", got)
	}
	got, _ = e.call(t, "POST /show", plugintest.Request{UserID: "mod", Moderator: true, Body: `{"postId":"1001"}`})["post"].(map[string]any)
	if got["state"] != "deleted" || got["text"] == "" {
		t.Fatalf("moderators see %v", got)
	}
}
