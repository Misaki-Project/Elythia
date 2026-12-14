// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestLendCapReservesPreviewBudgetAndOrdersPriorities(t *testing.T) {
	cases := []struct {
		name     string
		global   int
		reserve  int
		priority lendPriority
		want     int
	}{
		{"interactive uses the whole lendable share", 300, 100, lendInteractive, 200},
		{"poll stops earlier", 300, 100, lendPoll, 160},
		{"recheck stops earliest", 300, 100, lendRecheck, 100},
		{"reserve covering the budget lends nothing", 100, 100, lendInteractive, 0},
		{"reserve above the budget lends nothing", 50, 100, lendInteractive, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lendCap(tc.global, tc.reserve, tc.priority); got != tc.want {
				t.Fatalf("lendCap(%d, %d, %s) = %d, want %d", tc.global, tc.reserve, tc.priority, got, tc.want)
			}
		})
	}
}

func lendStore(t *testing.T, global, reserve int) *store {
	t.Helper()
	cfg := testConfig()
	cfg.GlobalBudget = global
	cfg.LendReservePerHour = reserve
	return newStore(migratedDB(t), cfg)
}

func grantCount(t *testing.T, s *store, priority lendPriority, now time.Time, attempts int) int {
	t.Helper()
	granted := 0
	for range attempts {
		decision, err := s.Lend(context.Background(), "x-mirror", priority, now)
		if err != nil {
			t.Fatal(err)
		}
		if decision.Granted {
			granted++
		} else if decision.Reason != "budget" || decision.RetryAt == nil {
			t.Fatalf("denial = %#v", decision)
		}
	}
	return granted
}

func TestLendStopsLowerPrioritiesFirstAndLeavesTheReserve(t *testing.T) {
	s := lendStore(t, 10, 4)
	now := time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC)

	if got := grantCount(t, s, lendRecheck, now, 5); got != 3 {
		t.Fatalf("recheck grants = %d, want 3", got)
	}
	if got := grantCount(t, s, lendPoll, now, 5); got != 1 {
		t.Fatalf("poll grants after recheck = %d, want 1", got)
	}
	if got := grantCount(t, s, lendInteractive, now, 5); got != 2 {
		t.Fatalf("interactive grants after poll = %d, want 2", got)
	}
	// 貸し出しで6件使っても、プレビュー自身には予約の4件が残る。
	for i := range 4 {
		l, err := s.AcquireFetch(context.Background(), "12345678"+string(rune('0'+i))+"0", "viewer", now)
		if err != nil || l == nil {
			t.Fatalf("preview acquire %d = %#v, %v", i, l, err)
		}
	}
	if _, err := s.AcquireFetch(context.Background(), "1234567899", "viewer", now); !errors.Is(err, errRateLimited) {
		t.Fatalf("preview beyond the global budget = %v", err)
	}
	if got := grantCount(t, s, lendInteractive, now.Add(time.Hour), 1); got != 1 {
		t.Fatalf("next hour grants = %d, want 1", got)
	}
}

func TestLendRejectsUnknownPriority(t *testing.T) {
	s := lendStore(t, 10, 0)
	if _, err := s.Lend(context.Background(), "x-mirror", "urgent", time.Now()); err == nil {
		t.Fatal("unknown priority was accepted")
	}
}

func TestLendWithoutLendableBudgetDoesNotTouchTheCounter(t *testing.T) {
	s := lendStore(t, 5, 5)
	now := time.Now().UTC()
	decision, err := s.Lend(context.Background(), "x-mirror", lendInteractive, now)
	if err != nil || decision.Granted || decision.Reason != "budget" {
		t.Fatalf("decision = %#v, %v", decision, err)
	}
	for i := range 5 {
		if l, err := s.AcquireFetch(context.Background(), "22345678"+string(rune('0'+i))+"0", "viewer", now); err != nil || l == nil {
			t.Fatalf("preview acquire %d = %#v, %v", i, l, err)
		}
	}
}

func TestPauseStopsBorrowersAndThePreviewAndNeverShrinks(t *testing.T) {
	s := lendStore(t, 100, 0)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	long := now.Add(30 * time.Minute)
	if err := s.Pause(context.Background(), "x-mirror", long, now); err != nil {
		t.Fatal(err)
	}
	if err := s.Pause(context.Background(), "fxtwitter-preview", now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}

	decision, err := s.Lend(context.Background(), "x-mirror", lendInteractive, now.Add(10*time.Minute))
	if err != nil || decision.Granted || decision.Reason != "paused" || decision.RetryAt == nil || !decision.RetryAt.Equal(long) {
		t.Fatalf("paused decision = %#v, %v", decision, err)
	}
	var reporter string
	if err := s.db.QueryRow(`SELECT reported_by FROM fetch_pause`).Scan(&reporter); err != nil || reporter != "x-mirror" {
		t.Fatalf("reporter = %q, %v", reporter, err)
	}
	if _, err := s.AcquireFetch(context.Background(), "3234567890", "viewer", now.Add(10*time.Minute)); !errors.Is(err, errRateLimited) {
		t.Fatalf("preview acquire while paused = %v", err)
	}
	if _, err := s.AcquireNativeMetadataRefreshWithBudget(context.Background(), "3234567891", "viewer", coldFetchBudget{PerHour: 10, PerDay: 10}, now.Add(10*time.Minute)); !errors.Is(err, errRateLimited) {
		t.Fatalf("metadata refresh while paused = %v", err)
	}

	after := long.Add(time.Second)
	if decision, err := s.Lend(context.Background(), "x-mirror", lendInteractive, after); err != nil || !decision.Granted {
		t.Fatalf("decision after the pause = %#v, %v", decision, err)
	}
	if l, err := s.AcquireFetch(context.Background(), "3234567892", "viewer", after); err != nil || l == nil {
		t.Fatalf("preview acquire after the pause = %#v, %v", l, err)
	}
}

func lendHarness(t *testing.T, config map[string]any) (plugintest.Handlers, *store) {
	t.Helper()
	db := migratedDB(t)
	h := plugintest.New(t).WithName("fxtwitter-preview").WithDB(db).WithConfig(withTestHosts(config))
	cfg, err := loadConfig(h.Context())
	if err != nil {
		t.Fatal(err)
	}
	return h.Routes(Plugin), newStore(db, cfg)
}

func requireStatus(t *testing.T, err error, status int) {
	t.Helper()
	var statusErr *plugin.StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != status {
		t.Fatalf("error = %v, want status %d", err, status)
	}
}

func TestLendRoutesAcceptOnlyListedPluginsCallingInProcess(t *testing.T) {
	routes, _ := lendHarness(t, map[string]any{"externalFetchEnabled": true, "lendBorrowers": []string{"x-mirror"}})
	body := `{"priority":"poll"}`

	_, err := routes.Call(t, "POST /internal/lend", plugintest.Request{UserID: "admin", Administrator: true, Body: body})
	requireStatus(t, err, http.StatusForbidden)
	_, err = routes.Call(t, "POST /internal/lend", plugintest.Request{InternalCaller: "other-plugin", Body: body})
	requireStatus(t, err, http.StatusForbidden)
	_, err = routes.Call(t, "POST /internal/report-429", plugintest.Request{InternalCaller: "other-plugin", Body: `{"retryAfterSeconds":0}`})
	requireStatus(t, err, http.StatusForbidden)

	got, err := routes.Call(t, "POST /internal/lend", plugintest.Request{InternalCaller: "x-mirror", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if decision, ok := got.(lendDecision); !ok || !decision.Granted {
		t.Fatalf("decision = %#v", got)
	}
	for _, bad := range []string{`{"priority":"urgent"}`, `{}`, `{"priority":"poll","extra":1}`} {
		_, err = routes.Call(t, "POST /internal/lend", plugintest.Request{InternalCaller: "x-mirror", Body: bad})
		requireStatus(t, err, http.StatusBadRequest)
	}
}

func TestLendRouteReportsDisabledExternalFetch(t *testing.T) {
	routes, _ := lendHarness(t, map[string]any{"lendBorrowers": []string{"x-mirror"}})
	got, err := routes.Call(t, "POST /internal/lend", plugintest.Request{InternalCaller: "x-mirror", Body: `{"priority":"interactive"}`})
	if err != nil {
		t.Fatal(err)
	}
	if decision, ok := got.(lendDecision); !ok || decision.Granted || decision.Reason != "disabled" {
		t.Fatalf("decision = %#v", got)
	}
}

func TestReport429PausesForTheLongerOfConfigAndRetryAfter(t *testing.T) {
	routes, s := lendHarness(t, map[string]any{"externalFetchEnabled": true, "lendBorrowers": []string{"x-mirror"}, "pauseAfter429Minutes": 10})

	before := time.Now()
	if _, err := routes.Call(t, "POST /internal/report-429", plugintest.Request{InternalCaller: "x-mirror", Body: `{"retryAfterSeconds":60}`}); err != nil {
		t.Fatal(err)
	}
	var until time.Time
	if err := s.db.QueryRow(`SELECT paused_until FROM fetch_pause`).Scan(&until); err != nil {
		t.Fatal(err)
	}
	if until.Before(before.Add(10*time.Minute)) || until.After(time.Now().Add(10*time.Minute)) {
		t.Fatalf("short Retry-After paused until %v, want the configured 10 minutes", until)
	}

	if _, err := routes.Call(t, "POST /internal/report-429", plugintest.Request{InternalCaller: "x-mirror", Body: `{"retryAfterSeconds":3600}`}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT paused_until FROM fetch_pause`).Scan(&until); err != nil {
		t.Fatal(err)
	}
	if until.Before(before.Add(time.Hour)) {
		t.Fatalf("long Retry-After paused until %v, want an hour", until)
	}
	for _, bad := range []string{`{"retryAfterSeconds":-1}`, `{"retryAfterSeconds":86401}`, `{}x`} {
		_, err := routes.Call(t, "POST /internal/report-429", plugintest.Request{InternalCaller: "x-mirror", Body: bad})
		requireStatus(t, err, http.StatusBadRequest)
	}
}

func TestFetchJobPausesEveryoneOnUpstream429(t *testing.T) {
	db := migratedDB(t)
	h := plugintest.New(t).WithName("fxtwitter-preview").WithDB(db).
		WithConfig(withTestHosts(map[string]any{"externalFetchEnabled": true, "pauseAfter429Minutes": 20})).
		WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return response(http.StatusTooManyRequests, "application/json", `{}`), nil
		})})
	cfg, err := loadConfig(h.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := newStore(db, cfg)
	l, err := s.AcquireFetch(context.Background(), "4234567890", "u1", time.Now().UTC())
	if err != nil || l == nil {
		t.Fatalf("lease = %#v, %v", l, err)
	}
	if err := h.Jobs(Plugin).Run(t, "fetch-post", mustJSON(t, l)); err != nil {
		t.Fatal(err)
	}
	decision, err := s.Lend(context.Background(), "x-mirror", lendInteractive, time.Now().Add(19*time.Minute))
	if err != nil || decision.Reason != "paused" {
		t.Fatalf("decision after 429 = %#v, %v", decision, err)
	}
	var reporter string
	if err := db.QueryRow(`SELECT reported_by FROM fetch_pause`).Scan(&reporter); err != nil || reporter != "fxtwitter-preview" {
		t.Fatalf("reporter = %q, %v", reporter, err)
	}
}

func TestLoadConfigValidatesLendSettings(t *testing.T) {
	for name, raw := range map[string]map[string]any{
		"negative reserve":   {"lendReservePerHour": -1},
		"zero pause":         {"pauseAfter429Minutes": 0},
		"long pause":         {"pauseAfter429Minutes": 1441},
		"invalid borrower":   {"lendBorrowers": []string{"X Mirror"}},
		"huge reserve":       {"lendReservePerHour": 100001},
		"borrower too long":  {"lendBorrowers": []string{"a234567890123456789012345678901234567890123456789012345678901234567"}},
		"borrower uppercase": {"lendBorrowers": []string{"Xmirror"}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(raw)).Context()); err == nil {
				t.Fatalf("config %v was accepted", raw)
			}
		})
	}
	cfg, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{})).Context())
	if err != nil || cfg.LendReservePerHour != 100 || cfg.PauseAfter429 != 15*time.Minute || len(cfg.LendBorrowers) != 0 {
		t.Fatalf("defaults = %#v, %v", cfg, err)
	}
}

func TestPauseRouteReportsWithoutConsumingBudget(t *testing.T) {
	routes, s := lendHarness(t, map[string]any{"externalFetchEnabled": true, "lendBorrowers": []string{"x-mirror"}})
	_, err := routes.Call(t, "POST /internal/pause", plugintest.Request{InternalCaller: "other-plugin"})
	requireStatus(t, err, http.StatusForbidden)

	got, err := routes.Call(t, "POST /internal/pause", plugintest.Request{InternalCaller: "x-mirror"})
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := got.(map[string]any); !ok || m["paused"] != false {
		t.Fatalf("pause status = %#v", got)
	}
	now := time.Now()
	if err := s.Pause(context.Background(), "x-mirror", now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	got, err = routes.Call(t, "POST /internal/pause", plugintest.Request{InternalCaller: "x-mirror"})
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := got.(map[string]any); !ok || m["paused"] != true || m["pausedUntil"] == nil {
		t.Fatalf("pause status = %#v", got)
	}
	var used int
	if err := s.db.QueryRow(`SELECT count(*) FROM cold_fetch_budget`).Scan(&used); err != nil || used != 0 {
		t.Fatalf("budget rows = %d, %v", used, err)
	}
}

func TestUsageShowsThisHourAndWhoBorrowed(t *testing.T) {
	s := lendStore(t, 100, 10)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 30, 0, 0, time.UTC)
	// 前の1時間の分は数えない。
	if d, err := s.Lend(ctx, "x-mirror", lendPoll, now.Add(-time.Hour)); err != nil || !d.Granted {
		t.Fatalf("lend = %#v, %v", d, err)
	}
	for range 2 {
		if d, err := s.Lend(ctx, "x-mirror", lendInteractive, now); err != nil || !d.Granted {
			t.Fatalf("lend = %#v, %v", d, err)
		}
	}
	if d, err := s.Lend(ctx, "other", lendPoll, now); err != nil || !d.Granted {
		t.Fatalf("lend = %#v, %v", d, err)
	}
	if l, err := s.AcquireFetch(ctx, "4234567890", "viewer", now); err != nil || l == nil {
		t.Fatalf("preview acquire = %#v, %v", l, err)
	}
	got, err := s.Usage(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.GlobalUsed != 4 || got.GlobalPerHour != 100 || got.Reserve != 10 || !got.HourStart.Equal(now.Truncate(time.Hour)) ||
		len(got.Lent) != 2 || got.Lent["x-mirror"] != 2 || got.Lent["other"] != 1 || got.Pause != nil {
		t.Fatalf("usage = %+v", got)
	}

	// 停止は、明けるまでの間だけ、報告したプラグインと一緒に出す。
	if err := s.Pause(ctx, "x-mirror", now.Add(10*time.Minute), now); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Usage(ctx, now)
	if got.Pause == nil || got.Pause.ReportedBy != "x-mirror" || !got.Pause.Until.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("pause = %+v", got.Pause)
	}
	if got, _ := s.Usage(ctx, now.Add(11*time.Minute)); got.Pause != nil {
		t.Fatalf("an ended pause is shown: %+v", got.Pause)
	}
}

func TestUsageRouteShowsOnlyTheCallersBorrowing(t *testing.T) {
	routes, s := lendHarness(t, map[string]any{"externalFetchEnabled": true, "lendBorrowers": []string{"x-mirror", "other"}})
	_, err := routes.Call(t, "POST /internal/usage", plugintest.Request{InternalCaller: "stranger"})
	requireStatus(t, err, http.StatusForbidden)
	ctx := context.Background()
	now := time.Now()
	for _, name := range []string{"x-mirror", "x-mirror", "other"} {
		if d, err := s.Lend(ctx, name, lendPoll, now); err != nil || !d.Granted {
			t.Fatalf("lend = %#v, %v", d, err)
		}
	}
	got, err := routes.Call(t, "POST /internal/usage", plugintest.Request{InternalCaller: "x-mirror"})
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := got.(map[string]any); !ok || m["borrowed"] != 2 || m["pause"] != nil {
		t.Fatalf("usage = %#v", got)
	}
	if err := s.Pause(ctx, "other", now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	got, _ = routes.Call(t, "POST /internal/usage", plugintest.Request{InternalCaller: "x-mirror"})
	if m, _ := got.(map[string]any); m["pause"] == nil || !strings.Contains(mustJSON(t, m["pause"]), `"reportedBy":"other"`) {
		t.Fatalf("usage while paused = %#v", got)
	}
}

// 借り手に動画の再生方式を教える (#95)。外部取得が止まっていれば linkOnly と同じ。
func TestVideoModeRouteTellsBorrowersThePlaybackMode(t *testing.T) {
	for _, tc := range []struct {
		config map[string]any
		want   string
	}{
		{map[string]any{"externalFetchEnabled": true, "videoPlaybackMode": "nativeProxy", "lendBorrowers": []string{"x-mirror"}}, "nativeProxy"},
		{map[string]any{"externalFetchEnabled": true, "videoPlaybackMode": "officialEmbed", "lendBorrowers": []string{"x-mirror"}}, "officialEmbed"},
		{map[string]any{"externalFetchEnabled": false, "videoPlaybackMode": "nativeProxy", "lendBorrowers": []string{"x-mirror"}}, "linkOnly"},
	} {
		routes, _ := lendHarness(t, tc.config)
		_, err := routes.Call(t, "POST /internal/video-mode", plugintest.Request{InternalCaller: "stranger"})
		requireStatus(t, err, http.StatusForbidden)
		got, err := routes.Call(t, "POST /internal/video-mode", plugintest.Request{InternalCaller: "x-mirror"})
		if m, ok := got.(map[string]any); err != nil || !ok || m["videoPlaybackMode"] != tc.want {
			t.Fatalf("%v: video mode = %#v, %v", tc.config, got, err)
		}
	}
}
