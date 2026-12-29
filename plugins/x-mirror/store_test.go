package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestPollIntervalPicksTheFirstMatchingTierAndStopsWhenNobodyIsAround(t *testing.T) {
	tiers := defaultSettings().Tiers
	cases := []struct {
		name string
		a    activity
		want time.Duration
		ok   bool
	}{
		{"three online", activity{Online: 3, Active: 3}, 30 * time.Minute, true},
		{"one online", activity{Online: 1, Active: 4}, time.Hour, true},
		{"active only", activity{Active: 2}, 12 * time.Hour, true},
		{"everyone offline", activity{}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := pollInterval(tiers, tc.a)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("pollInterval(%+v) = %v, %v", tc.a, got, ok)
			}
		})
	}
}

func TestSettingsValidation(t *testing.T) {
	valid := defaultSettings()
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	mutations := map[string]func(*settings){
		"unknown mode":            func(s *settings) { s.Mode = "free" },
		"too many accounts":       func(s *settings) { s.MaxAccounts = 100001 },
		"zero online window":      func(s *settings) { s.OnlineWindowMinutes = 0 },
		"active shorter":          func(s *settings) { s.OnlineWindowMinutes = 120; s.ActiveWindowHours = 1 },
		"zero active window":      func(s *settings) { s.ActiveWindowHours = 0 },
		"tier without condition":  func(s *settings) { s.Tiers = []tier{{IntervalMinutes: 30}} },
		"tier interval too short": func(s *settings) { s.Tiers = []tier{{MinOnline: 1, IntervalMinutes: 4}} },
		"negative threshold":      func(s *settings) { s.Tiers = []tier{{MinOnline: -1, IntervalMinutes: 30}} },
		"too many tiers":          func(s *settings) { s.Tiers = make([]tier, maxTiers+1) },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			s := defaultSettings()
			mutate(&s)
			if err := s.validate(); err == nil {
				t.Fatalf("settings %+v were accepted", s)
			}
		})
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	got, err := s.Settings(ctx)
	if err != nil || got.Mode != "approval" || len(got.Tiers) != 3 {
		t.Fatalf("default settings = %+v, %v", got, err)
	}
	want := defaultSettings()
	want.Mode = "open"
	want.Tiers = []tier{{MinActive: 2, IntervalMinutes: 90}}
	if _, err := s.UpdateSettings(ctx, "admin", want, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err = s.Settings(ctx)
	if err != nil || got.Mode != "open" || len(got.Tiers) != 1 || got.Tiers[0].IntervalMinutes != 90 || got.UpdatedBy != "admin" {
		t.Fatalf("stored settings = %+v, %v", got, err)
	}
	bad := want
	bad.Mode = "x"
	if _, err := s.UpdateSettings(ctx, "admin", bad, time.Now()); err == nil {
		t.Fatal("invalid settings were stored")
	}
	empty := want
	empty.Tiers = nil
	if out, err := s.UpdateSettings(ctx, "admin", empty, time.Now()); err != nil || out.Tiers == nil {
		t.Fatalf("empty tiers = %+v, %v", out, err)
	}
}

func TestSubscribeFollowsModeAndLimits(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Now()
	cfg := defaultSettings()
	cfg.MaxAccounts = 3

	sub, err := s.Subscribe(ctx, "u1", xid("alice"), "alice", cfg, 2, now)
	if err != nil || sub.Status != "pending" {
		t.Fatalf("approval mode = %+v, %v", sub, err)
	}
	cfg.Mode = "open"
	sub, err = s.Subscribe(ctx, "u1", xid("bob"), "bob", cfg, 2, now)
	if err != nil || sub.Status != "approved" {
		t.Fatalf("open mode = %+v, %v", sub, err)
	}
	if sub, err := s.Subscribe(ctx, "u1", xid("bob"), "bob", cfg, 2, now); err != nil || sub.Status != "approved" {
		t.Fatalf("resubscribe = %+v, %v", sub, err)
	}
	if _, err := s.Subscribe(ctx, "u1", xid("carol"), "carol", cfg, 2, now); !errors.Is(err, errSubscriptionLimit) {
		t.Fatalf("third subscription = %v", err)
	}
	if _, err := s.Subscribe(ctx, "u2", xid("carol"), "carol", cfg, 2, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Subscribe(ctx, "u2", xid("dave"), "dave", cfg, 2, now); !errors.Is(err, errAccountLimit) {
		t.Fatalf("fourth account = %v", err)
	}
	if _, err := s.Review(ctx, "mod", xid("carol"), false, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Subscribe(ctx, "u3", xid("carol"), "carol", cfg, 2, now); !errors.Is(err, errAccountRejected) {
		t.Fatalf("rejected account = %v", err)
	}
	// 却下したアカウントは上限に数えない。
	if _, err := s.Subscribe(ctx, "u2", xid("dave"), "dave", cfg, 2, now); err != nil {
		t.Fatalf("account after a rejection = %v", err)
	}
	if _, err := s.Review(ctx, "mod", xid("nobody"), true, now); !errors.Is(err, errNotFound) {
		t.Fatalf("review of a missing account = %v", err)
	}

	subs, err := s.Subscriptions(ctx, "u1")
	if err != nil || len(subs) != 2 || subs[0].Handle != "alice" || subs[1].Status != "approved" {
		t.Fatalf("subscriptions = %+v, %v", subs, err)
	}
	if err := s.Unsubscribe(ctx, "u1", xid("alice"), now); err != nil {
		t.Fatal(err)
	}
	if subs, _ := s.Subscriptions(ctx, "u1"); len(subs) != 1 {
		t.Fatalf("after unsubscribe = %+v", subs)
	}
	accounts, err := s.Accounts(ctx, "pending")
	if err != nil || len(accounts) != 1 || accounts[0].Handle != "alice" || accounts[0].Subscribers != 0 {
		t.Fatalf("pending accounts = %+v, %v", accounts, err)
	}
	if all, err := s.Accounts(ctx, ""); err != nil || len(all) != 4 {
		t.Fatalf("all accounts = %+v, %v", all, err)
	}
}

func lastActive(t *testing.T, s *store, userID string, at time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO xm_activity (user_id, last_active_at) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET last_active_at = EXCLUDED.last_active_at`, userID, at.UTC()); err != nil {
		t.Fatal(err)
	}
}

func approvedAccount(t *testing.T, s *store, handle string, lastPolled *time.Time, subscribers ...string) {
	t.Helper()
	cfg := defaultSettings()
	cfg.Mode = "open"
	for _, user := range subscribers {
		if _, err := s.Subscribe(context.Background(), user, xid(handle), handle, cfg, 100, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE xm_account SET catchup_at = NULL, last_polled_at = $2 WHERE x_user_id = $1`, xid(handle), lastPolled); err != nil {
		t.Fatal(err)
	}
}

func TestDueAccountsFollowSubscriberActivity(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cfg := defaultSettings()

	polled := func(ago time.Duration) *time.Time { at := now.Add(-ago); return &at }
	for _, u := range []string{"on1", "on2", "on3"} {
		lastActive(t, s, u, now.Add(-time.Minute))
	}
	lastActive(t, s, "day", now.Add(-5*time.Hour))
	lastActive(t, s, "gone", now.Add(-48*time.Hour))

	approvedAccount(t, s, "busy", polled(35*time.Minute), "on1", "on2", "on3")                         // 30分の段で、来ている
	approvedAccount(t, s, "busyfresh", polled(20*time.Minute), "on1", "on2", "on3")                    // 30分の段で、まだ
	approvedAccount(t, s, "single", polled(70*time.Minute), "on1", "gone")                             // 60分の段で、来ている
	approvedAccount(t, s, "singlefresh", polled(40*time.Minute), "on1")                                // 60分の段で、まだ
	approvedAccount(t, s, "quiet", polled(13*time.Hour), "day")                                        // 12時間の段で、来ている
	approvedAccount(t, s, "quietfresh", polled(6*time.Hour), "day")                                    // 12時間の段で、まだ
	approvedAccount(t, s, "abandoned", polled(1000*time.Hour), "gone")                                 // 誰もいない
	approvedAccount(t, s, "never", nil, "day")                                                         // 一度も取っていない
	if _, err := s.Subscribe(ctx, "on1", xid("pendingone"), "pendingone", cfg, 100, now); err != nil { // 未承認
		t.Fatal(err)
	}

	due, err := s.DueAccounts(ctx, cfg, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range due {
		got[d.Handle] = d.Reason
	}
	want := map[string]string{"busy": "schedule", "single": "schedule", "quiet": "schedule", "never": "schedule"}
	if len(got) != len(want) {
		t.Fatalf("due = %v, want %v", got, want)
	}
	for h, reason := range want {
		if got[h] != reason {
			t.Fatalf("due = %v, want %v", got, want)
		}
	}
	if due[0].Handle != "never" {
		t.Fatalf("oldest first = %+v", due)
	}
	if limited, err := s.DueAccounts(ctx, cfg, now, 2); err != nil || len(limited) != 2 {
		t.Fatalf("limited = %+v, %v", limited, err)
	}
}

func TestReturningUserTriggersCatchupOnce(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cfg := defaultSettings()
	stale := now.Add(-48 * time.Hour)
	recent := now.Add(-5 * time.Minute)
	approvedAccount(t, s, "stale", &stale, "back")
	approvedAccount(t, s, "recent", &recent, "back")
	approvedAccount(t, s, "other", &stale, "someone")
	lastActive(t, s, "back", now.Add(-72*time.Hour))

	returning, err := s.TouchActivity(ctx, "back", cfg, now)
	if err != nil || !returning {
		t.Fatalf("returning = %v, %v", returning, err)
	}
	due, err := s.DueAccounts(ctx, cfg, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Handle != "stale" || due[0].Reason != "catchup" {
		t.Fatalf("due after return = %+v", due)
	}
	if err := s.MarkPolled(ctx, xid("stale"), "100", false, &author{Name: "Stale", AvatarURL: "https://media.example/s.jpg"}, "", now); err != nil {
		t.Fatal(err)
	}
	// 戻ってきた直後の2回目は、印を付け直さない。
	if returning, err := s.TouchActivity(ctx, "back", cfg, now.Add(time.Minute)); err != nil || returning {
		t.Fatalf("second touch = %v, %v", returning, err)
	}
	due, err = s.DueAccounts(ctx, cfg, now.Add(time.Minute), 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("due after the catch-up = %+v, %v", due, err)
	}
	if returning, err := s.TouchActivity(ctx, "newcomer", cfg, now); err != nil || !returning {
		t.Fatalf("first touch = %v, %v", returning, err)
	}
	accounts, err := s.Accounts(ctx, "approved")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if a.Handle == "stale" && (a.DisplayName != "Stale" || a.LastPolledAt == nil) {
			t.Fatalf("polled account = %+v", a)
		}
	}
}

func TestTimelineScopesAndPaging(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, s, "alice", nil, "me")
	approvedAccount(t, s, "bob", nil, "someone")
	if _, err := s.Subscribe(ctx, "me", xid("carol"), "carol", defaultSettings(), 100, now); err != nil { // 未承認
		t.Fatal(err)
	}
	save := func(handle, id string, at time.Time, inTimeline bool) {
		if err := s.SavePost(ctx, xid(handle), testPost(handle, id, at), inTimeline, now); err != nil {
			t.Fatal(err)
		}
	}
	save("alice", "1001", now.Add(-3*time.Minute), true)
	save("alice", "1002", now.Add(-2*time.Minute), true)
	save("bob", "2001", now.Add(-1*time.Minute), true)
	save("carol", "3001", now, true)
	save("alice", "1000", now, false) // 返信先として取っただけ
	save("alice", "1000", now, false)
	if _, err := s.db.Exec(`UPDATE xm_post SET state = 'deleted' WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}

	ids := func(q timelineQuery) []string {
		t.Helper()
		posts, err := s.Timeline(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, p := range posts {
			out = append(out, p.Post.ID)
		}
		return out
	}
	if got := ids(timelineQuery{UserID: "me", Subscribed: true, Limit: 10}); len(got) != 1 || got[0] != "1002" {
		t.Fatalf("subscribed = %v", got)
	}
	if got := ids(timelineQuery{UserID: "me", Limit: 10}); len(got) != 2 || got[0] != "2001" || got[1] != "1002" {
		t.Fatalf("all = %v", got)
	}
	if got := ids(timelineQuery{UserID: "me", Limit: 10, UntilID: "2001"}); len(got) != 1 || got[0] != "1002" {
		t.Fatalf("paged = %v", got)
	}
	// 一度タイムラインに入ったものは、返信先として取り直しても外れない。
	save("alice", "1002", now, false)
	if got := ids(timelineQuery{UserID: "me", Subscribed: true, Limit: 10}); len(got) != 1 {
		t.Fatalf("after refetch = %v", got)
	}
	if p, err := s.Post(ctx, "missing"); err != nil || p != nil {
		t.Fatalf("missing post = %+v, %v", p, err)
	}
}

func TestReactionsAreLocalAndOnePerUser(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Now()
	if err := s.SavePost(ctx, xid("alice"), testPost("alice", "1001", now), true, now); err != nil {
		t.Fatal(err)
	}
	for user, r := range map[string]string{"u1": "👍", "u2": "👍", "u3": ":blobcat:"} {
		if err := s.React(ctx, user, "1001", r, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.React(ctx, "u1", "1001", "🎉", now); err != nil {
		t.Fatal(err)
	}
	if err := s.React(ctx, "u1", "9999", "🎉", now); !errors.Is(err, errNotFound) {
		t.Fatalf("reaction to a missing post = %v", err)
	}
	if err := s.RecordLocalQuote(ctx, "n1", "1001", "u2", "quote", "public", now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordLocalQuote(ctx, "n1", "1001", "u2", "quote", "public", now); err != nil {
		t.Fatal(err)
	}
	got, err := s.Reactions(ctx, "u1", []string{"1001", "1002"})
	if err != nil {
		t.Fatal(err)
	}
	r := got["1001"]
	if r.Counts["👍"] != 1 || r.Counts["🎉"] != 1 || r.Counts[":blobcat:"] != 1 || r.Mine != "🎉" || r.Quotes != 1 {
		t.Fatalf("reactions = %+v", r)
	}
	if got["1002"] == nil || len(got["1002"].Counts) != 0 {
		t.Fatalf("empty reactions = %+v", got["1002"])
	}
	if err := s.Unreact(ctx, "u1", "1001"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Reactions(ctx, "u1", []string{"1001"})
	if got["1001"].Mine != "" {
		t.Fatalf("after unreact = %+v", got["1001"])
	}
	if empty, err := s.Reactions(ctx, "u1", nil); err != nil || len(empty) != 0 {
		t.Fatalf("no ids = %+v, %v", empty, err)
	}
	quotes, err := s.LocalQuotePage(ctx, "1001", "quote", "", 10)
	if err != nil || len(quotes) != 1 || quotes[0].NoteID != "n1" {
		t.Fatalf("local quotes = %+v, %v", quotes, err)
	}
	if _, err := s.db.Exec(`UPDATE xm_post SET state = 'deleted'`); err != nil {
		t.Fatal(err)
	}
	if err := s.React(ctx, "u9", "1001", "👍", now); !errors.Is(err, errNotFound) {
		t.Fatalf("reaction to a deleted post = %v", err)
	}
}

func TestOwnBudgetCountsPerHour(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for i := range 3 {
		ok, err := s.TakeBudget(ctx, "feed", 2, now)
		if err != nil || ok != (i < 2) {
			t.Fatalf("take %d = %v, %v", i, ok, err)
		}
	}
	if ok, err := s.TakeBudget(ctx, "tree", 2, now); err != nil || !ok {
		t.Fatalf("separate scope = %v, %v", ok, err)
	}
	if ok, err := s.TakeBudget(ctx, "feed", 2, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("next hour = %v, %v", ok, err)
	}
	if ok, err := s.TakeBudget(ctx, "tree", 0, now); err != nil || ok {
		t.Fatalf("zero budget = %v, %v", ok, err)
	}
}

func TestCatchupWaitsForTheMinimumGap(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-2 * time.Minute)
	approvedAccount(t, s, "alice", &recent, "u1")
	// 承認し直すと catchup_at が付くが、直前に取ったばかりなら待つ。
	if _, err := s.Review(ctx, "mod", xid("alice"), true, now); err != nil {
		t.Fatal(err)
	}
	if due, err := s.DueAccounts(ctx, defaultSettings(), now, 10); err != nil || len(due) != 0 {
		t.Fatalf("due right after a poll = %+v, %v", due, err)
	}
	if due, err := s.DueAccounts(ctx, defaultSettings(), now.Add(catchupMinGap), 10); err != nil || len(due) != 1 || due[0].Reason != "catchup" {
		t.Fatalf("due after the gap = %+v, %v", due, err)
	}
}

// 購読の一覧には、保存したプロフィールのアイコンを、同一オリジンのプロキシの
// パスで添える (#96)。プロフィールを保存していないアカウントには添えない。
func TestSubscriptionsCarryTheStoredAvatar(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Now()
	approvedAccount(t, s, "alice", nil, "u1")
	approvedAccount(t, s, "bob", nil, "u1")
	if err := s.SaveProfile(ctx, xid("alice"), "alice", &profile{ID: xid("alice"), ScreenName: "alice", AvatarURL: "https://media.example/profile_images/1/a_normal.jpg"}, "ok", "", now); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProfile(ctx, xid("bob"), "bob", &profile{ID: xid("bob"), ScreenName: "bob"}, "ok", "", now); err != nil {
		t.Fatal(err)
	}
	subs, err := s.Subscriptions(ctx, "u1")
	if err != nil || len(subs) != 2 {
		t.Fatalf("subscriptions = %+v, %v", subs, err)
	}
	avatars := map[string]string{}
	for _, sub := range subs {
		avatars[sub.Handle] = sub.AvatarURL
	}
	if avatars["alice"] != "/api/plugin/x-mirror/profile-media/"+xid("alice")+"/avatar" || avatars["bob"] != "" {
		t.Fatalf("avatars = %v", avatars)
	}

	// 改名しても、購読は ID で持つので同じ行のまま、今のハンドルで出す。
	if err := s.LearnHandle(ctx, xid("alice"), "alice_new", now); err != nil {
		t.Fatal(err)
	}
	subs, err = s.Subscriptions(ctx, "u1")
	if err != nil || len(subs) != 2 || subs[0].XUserID != xid("alice") || subs[0].Handle != "alice_new" || subs[0].AvatarURL == "" {
		t.Fatalf("renamed subscription = %+v, %v", subs, err)
	}
	if err := s.LearnHandle(ctx, xid("alice"), "alice", now); err != nil {
		t.Fatal(err)
	}
	// 取得を止めたアカウントは、IDで止めても、ハンドルだけで止めてもアイコンを出さない。
	for _, b := range [][2]string{{xid("alice"), "alice"}, {"", "alice"}} {
		if err := s.Block(ctx, b[0], b[1], "", "mod", false, now); err != nil {
			t.Fatal(err)
		}
		subs, err = s.Subscriptions(ctx, "u1")
		if err != nil || len(subs) != 2 || subs[0].Handle != "alice" || subs[0].AvatarURL != "" {
			t.Fatalf("blocked subscriptions = %+v, %v", subs, err)
		}
		if err := s.Unblock(ctx, b[0], b[1]); err != nil {
			t.Fatal(err)
		}
	}
}

// 同じ数の種類は、応答の JSON でも先に付いた順に並ぶ (画面が表示する種類を絞るため)。
func TestReactionsAreWrittenInTheOrderTheyWereAdded(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	if err := s.SavePost(ctx, xid("alice"), testPost("alice", "1001", now), true, now); err != nil {
		t.Fatal(err)
	}
	for i, r := range []string{"🎉", ":zebra@.:", "👍", ":ant@.:", "🎉"} {
		if err := s.React(ctx, "u"+string(rune('1'+i)), "1001", r, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Reactions(ctx, "u3", []string{"1001", "1002"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got["1001"])
	if want := `{"counts":{"🎉":2,":zebra@.:":1,"👍":1,":ant@.:":1},"mine":"👍","quotes":0}`; err != nil || string(raw) != want {
		t.Fatalf("json = %s (%v), want %s", raw, err, want)
	}
	if raw, err := json.Marshal(got["1002"]); err != nil || string(raw) != `{"counts":{},"quotes":0}` {
		t.Fatalf("no reactions = %s, %v", raw, err)
	}
}
