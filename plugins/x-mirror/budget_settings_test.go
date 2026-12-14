package xmirror

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestAdminPageOverridesTheBudgetLimits(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	p.cfg.TreePerHour = 10

	// 管理画面で決めた値が、設定ファイルの値より優先される。
	cfg := defaultSettings()
	zero := 0
	cfg.TreePerHour = &zero
	if _, err := s.UpdateSettings(ctx, "admin", cfg, now); err != nil {
		t.Fatal(err)
	}
	if err := p.FetchConversation(ctx, "1002", now); err != nil {
		t.Fatal(err)
	}
	if n := x.count(conversationEndpoint + "1002"); n != 0 {
		t.Fatalf("fetched past the admin page's limit: %d", n)
	}
	// 空 (null) に戻すと、設定ファイルの値に戻る。
	cfg.TreePerHour = nil
	if _, err := s.UpdateSettings(ctx, "admin", cfg, now); err != nil {
		t.Fatal(err)
	}
	if err := p.FetchConversation(ctx, "1002", now); err != nil {
		t.Fatal(err)
	}
	if n := x.count(conversationEndpoint + "1002"); n != 1 {
		t.Fatalf("fetches after clearing the limit = %d", n)
	}
}

func TestAdminSettingsRoutesCarryTheBudgetLimits(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"feedPerHour": 120, "treePerHour": 30})
	mod := plugintest.Request{UserID: "mod", Moderator: true}
	got := e.call(t, "POST /admin/settings", mod)
	defaults, _ := got["configDefaults"].(map[string]any)
	if got["feedPerHour"] != nil || got["treePerHour"] != nil || defaults["feedPerHour"] != float64(120) || defaults["treePerHour"] != float64(30) {
		t.Fatalf("settings = %v", got)
	}

	admin := plugintest.Request{UserID: "admin", Administrator: true}
	cfg := defaultSettings()
	feed, tree := 240, 0
	cfg.FeedPerHour, cfg.TreePerHour = &feed, &tree
	raw, _ := json.Marshal(cfg)
	admin.Body = string(raw)
	if got := e.call(t, "POST /admin/settings/update", admin); got["feedPerHour"] != float64(240) || got["treePerHour"] != float64(0) || got["configDefaults"] == nil {
		t.Fatalf("updated = %v", got)
	}
	status := e.call(t, "POST /admin/fetch-status", mod)
	if status["feed"].(map[string]any)["perHour"] != float64(240) || status["tree"].(map[string]any)["perHour"] != float64(0) {
		t.Fatalf("fetch status = %v", status)
	}

	for _, bad := range []int{0, 10001} {
		cfg := defaultSettings()
		v := bad
		cfg.FeedPerHour = &v
		raw, _ := json.Marshal(cfg)
		admin.Body = string(raw)
		_, err := e.do(t, "POST /admin/settings/update", admin)
		wantStatus(t, err, http.StatusBadRequest)
	}
	cfg = defaultSettings()
	neg := -1
	cfg.TreePerHour = &neg
	raw, _ = json.Marshal(cfg)
	admin.Body = string(raw)
	_, err := e.do(t, "POST /admin/settings/update", admin)
	wantStatus(t, err, http.StatusBadRequest)
}
