package xmirror

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// verified returns a profile with a badge. kind は取得先の呼び名のまま。
func verified(handle, kind string) *profile {
	p := &profile{ID: xid(handle), ScreenName: handle, Name: handle}
	if kind != "" {
		p.Verified = &verification{Verified: true, Type: kind}
	}
	return p
}

func saveBadge(t *testing.T, s *store, handle, kind string) {
	t.Helper()
	if err := s.SaveProfile(context.Background(), xid(handle), handle, verified(handle, kind), "ok", "", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func setBadges(t *testing.T, s *store, badges ...badge) {
	t.Helper()
	cfg := defaultSettings()
	cfg.AllTimelineBadges = append([]badge{}, badges...)
	if _, err := s.UpdateSettings(context.Background(), "admin", cfg, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// timelineOf returns the post IDs, 新しい順。リポストは "ID<誰が" とする。
func timelineOf(t *testing.T, s *store, q timelineQuery) string {
	t.Helper()
	q.Limit = 50
	entries, err := s.Timeline(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		id := e.Post.ID
		if e.RepostedBy != nil {
			id += "<" + e.RepostedBy.Handle
		}
		out = append(out, id)
	}
	return strings.Join(out, " ")
}

func TestBadgeSQLMatchesBadgeOf(t *testing.T) {
	s := newStore(migratedDB(t))
	for _, tc := range []struct {
		name    string
		profile *profile
		want    badge
	}{
		{"FxTwitter government", verified("alice", "government"), badgeGovernment},
		{"multilateral", verified("alice", "multilateral"), badgeGovernment},
		{"FxTwitter organization", verified("alice", "organization"), badgeOrganization},
		{"X API business", verified("alice", "Business"), badgeOrganization},
		{"FxTwitter individual", verified("alice", "individual"), badgeIndividual},
		{"X API blue", verified("alice", "blue"), badgeIndividual},
		{"no kind", &profile{ID: xid("alice"), ScreenName: "alice", Verified: &verification{Verified: true}}, badgeIndividual},
		{"no badge", verified("alice", ""), badgeNone},
		{"not verified", &profile{ID: xid("alice"), ScreenName: "alice", Verified: &verification{Type: "business"}}, badgeNone},
	} {
		if got := badgeOf(tc.profile); got != tc.want {
			t.Errorf("%s: badgeOf = %s, want %s", tc.name, got, tc.want)
		}
		if err := s.SaveProfile(context.Background(), xid("alice"), "alice", tc.profile, "ok", "", time.Now()); err != nil {
			t.Fatal(err)
		}
		var got badge
		if err := s.db.QueryRow(`SELECT `+badgeSQL+` FROM xm_profile pr WHERE pr.x_user_id = $1`, xid("alice")).Scan(&got); err != nil || got != tc.want {
			t.Errorf("%s: SQL = %s (%v), want %s", tc.name, got, err, tc.want)
		}
	}
	if badgeOf(nil) != badgeNone {
		t.Error("an unread profile has a badge")
	}
}

func TestTheTimelineOfEveryoneFollowsTheBadges(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	// alice は金、bob は青、carol はプロフィールを取っていない。dave は購読していない。
	for i, handle := range []string{"alice", "bob", "carol"} {
		approvedAccount(t, s, handle, nil, "u1")
		if err := s.SavePost(ctx, xid(handle), testPost(handle, "10"+string(rune('1'+i)), now.Add(-time.Duration(i)*time.Minute)), true, now); err != nil {
			t.Fatal(err)
		}
	}
	saveBadge(t, s, "alice", "business")
	saveBadge(t, s, "bob", "blue")
	// bob が、バッジのある dave のポストをリポストした。決めるのは bob の方。
	if err := s.SavePost(ctx, xid("dave"), testPost("dave", "50", now.Add(-time.Hour)), false, now); err != nil {
		t.Fatal(err)
	}
	saveBadge(t, s, "dave", "business")
	if _, err := s.db.Exec(`INSERT INTO xm_repost (reposter_id, post_id, reposted_at, fetched_at) VALUES ($1, '50', $2, $2)`, xid("bob"), now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}

	all := timelineQuery{UserID: "u1"}
	const everything = "101 102 103 50<bob"
	if got := timelineOf(t, s, all); got != everything {
		t.Fatalf("default = %q", got)
	}
	for _, tc := range []struct {
		badges []badge
		want   string
	}{
		{[]badge{badgeOrganization}, "101"},
		{[]badge{badgeIndividual}, "102 50<bob"},
		{[]badge{badgeNone}, "103"},
		{[]badge{badgeNone, badgeOrganization}, "101 103"},
		{nil, ""},
	} {
		setBadges(t, s, tc.badges...)
		if got := timelineOf(t, s, all); got != tc.want {
			t.Errorf("badges %v = %q, want %q", tc.badges, got, tc.want)
		}
		// 「購読中」は変わらない。
		if got := timelineOf(t, s, timelineQuery{UserID: "u1", Subscribed: true}); got != everything {
			t.Errorf("subscribed with %v = %q", tc.badges, got)
		}
	}

	// アカウントごとの指定は、バッジの条件より優先される。
	setBadges(t, s, badgeOrganization)
	for handle, value := range map[string]string{"alice": allTimelineNever, "bob": allTimelineAlways} {
		if _, _, err := s.SetAllTimeline(ctx, xid(handle), value); err != nil {
			t.Fatal(err)
		}
	}
	if got := timelineOf(t, s, all); got != "102 50<bob" {
		t.Errorf("per account = %q", got)
	}
	if _, _, err := s.SetAllTimeline(ctx, xid("bob"), allTimelineNever); err != nil {
		t.Fatal(err)
	}
	setBadges(t, s, allBadges...)
	if got := timelineOf(t, s, all); got != "103" {
		t.Errorf("never = %q", got)
	}
	if got := timelineOf(t, s, timelineQuery{UserID: "u1", Subscribed: true}); got != everything {
		t.Errorf("subscribed = %q", got)
	}
}

func TestBadgeSettings(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	admin := func(cfg settings) plugintest.Request {
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return plugintest.Request{UserID: "admin", Administrator: true, Body: string(raw)}
	}
	badges := func(got map[string]any) []string {
		out := []string{}
		for _, b := range got["allTimelineBadges"].([]any) {
			out = append(out, b.(string))
		}
		return out
	}
	every := []string{"government", "organization", "individual", "none"}
	if got := badges(e.call(t, "POST /admin/settings", plugintest.Request{UserID: "mod", Moderator: true})); !slices.Equal(got, every) {
		t.Fatalf("default = %v", got)
	}
	cfg := defaultSettings()
	// 並びと重複は揃えて保存する。
	cfg.AllTimelineBadges = []badge{badgeNone, badgeGovernment, badgeNone}
	if got := badges(e.call(t, "POST /admin/settings/update", admin(cfg))); !slices.Equal(got, []string{"government", "none"}) {
		t.Fatalf("saved = %v", got)
	}
	cfg.AllTimelineBadges = []badge{}
	if got := badges(e.call(t, "POST /admin/settings/update", admin(cfg))); len(got) != 0 {
		t.Fatalf("no badge = %v", got)
	}
	// 項目の無い保存 (前の版の画面) は4つ全部。
	cfg.AllTimelineBadges = nil
	if got := badges(e.call(t, "POST /admin/settings/update", admin(cfg))); !slices.Equal(got, every) {
		t.Fatalf("missing = %v", got)
	}
	cfg.AllTimelineBadges = []badge{"blue"}
	_, err := e.do(t, "POST /admin/settings/update", admin(cfg))
	wantStatus(t, err, http.StatusBadRequest)
}

func TestModeratorsChooseTheTimelineOfEveryonePerAccount(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	approvedAccount(t, e.store, "alice", nil, "u1")
	saveBadge(t, e.store, "alice", "business")
	setBadges(t, e.store, badgeIndividual)
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	const set = "POST /admin/account/all-timeline"
	id := `"xUserId":"` + xid("alice") + `"`

	_, err := e.do(t, set, plugintest.Request{UserID: "u1", Body: `{` + id + `,"allTimeline":"never"}`})
	wantStatus(t, err, http.StatusForbidden)
	for _, bad := range []string{`{` + id + `}`, `{` + id + `,"allTimeline":"hide"}`, `{"allTimeline":"never"}`} {
		_, err := e.do(t, set, mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err = e.do(t, set, mod(`{"xUserId":"`+xid("nobody")+`","allTimeline":"never"}`))
	wantStatus(t, err, http.StatusNotFound)

	page := e.call(t, "POST /admin/account", mod(`{`+id+`}`))
	if page["account"].(map[string]any)["allTimeline"] != "default" || page["badge"] != "organization" || page["badgeInAllTimeline"] != false {
		t.Fatalf("page = %v", page)
	}
	if kind := page["profile"].(map[string]any)["verification"].(map[string]any)["type"]; kind != "organization" {
		t.Fatalf("badge of the profile = %v", kind)
	}
	e.call(t, set, mod(`{`+id+`,"allTimeline":"always"}`))
	e.call(t, set, mod(`{`+id+`,"allTimeline":"always"}`)) // 変わらない指定は記録しない
	if page := e.call(t, "POST /admin/account", mod(`{`+id+`}`)); page["account"].(map[string]any)["allTimeline"] != "always" {
		t.Fatalf("page after the change = %v", page)
	}
	logs := e.h.ModerationLogs()
	if len(logs) != 1 || logs[0].Action != "setAllTimeline" || logs[0].Target != "@alice" ||
		logs[0].Info["before"] != "default" || logs[0].Info["after"] != "always" {
		t.Fatalf("logs = %+v", logs)
	}

	// プロフィールでは、モデレーターにだけ今の指定を返す。
	if got := e.call(t, "POST /profile", mod(`{"handle":"alice"}`)); got["allTimeline"] != "always" {
		t.Fatalf("profile for moderators = %v", got)
	}
	if got := e.call(t, "POST /profile", plugintest.Request{UserID: "u1", Body: `{"handle":"alice"}`}); got["allTimeline"] != nil {
		t.Fatalf("profile for users = %v", got)
	}
}
