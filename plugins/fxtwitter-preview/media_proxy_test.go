package fxtwitterpreview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

func TestLoadConfigMediaProxy(t *testing.T) {
	base := &http.Client{}
	ctx := plugintest.New(t).WithHTTPClient(base).WithConfig(withTestHosts(map[string]any{})).Context()
	cfg, err := loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.mediaHTTP(ctx) != base {
		t.Fatal("without mediaProxy the host client must fetch media")
	}
	proxied := plugintest.New(t).WithHTTPClient(base).WithConfig(withTestHosts(map[string]any{"mediaProxy": "http://100.64.0.1:3128"})).Context()
	cfg, err = loadConfig(proxied)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.mediaHTTP(proxied) == base {
		t.Fatal("mediaProxy was ignored")
	}
	if _, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{"mediaProxy": "ftp://proxy.example"})).Context()); err == nil {
		t.Fatal("invalid mediaProxy accepted")
	}
}

func TestMediaRouteFetchesThroughTheMediaProxy(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.Host)
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	db := migratedDB(t)
	s := newStore(db, testConfig())
	mediaCache(t, s, time.Now().UTC(), "https://media.example/a.png")
	a := &stubAPI{body: `{"id":"note1","text":"https://x.com/a/status/1234567890"}`}
	direct := 0
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		direct++
		return response(200, "image/png", string(tinyImage(t, "png"))), nil
	})}
	routes := plugintest.New(t).WithName("fxtwitter-preview").WithDB(db).WithAPI(a).WithHTTPClient(client).
		WithConfig(withTestHosts(map[string]any{"externalFetchEnabled": true, "mediaProxy": proxy.URL})).Routes(Plugin)
	// 要求の context に終わりが無いと、取りに行く前に断る (経路の確認なので終わりを付ける)。
	requestCtx, requestDone := context.WithCancel(context.Background())
	defer requestDone()
	req := plugintest.Request{Ctx: requestCtx, UserID: "u1", Params: map[string]string{"postId": "1234567890", "kind": "image", "index": "0"}, Query: map[string]string{"noteId": "note1"}, CheckedRolePolicies: allowPreviewPolicies()}
	_, err := routes.Call(t, "GET /media/:postId/:kind/:index", req)
	if err == nil {
		t.Fatal("the proxy refused, but the media was served")
	}
	mu.Lock()
	defer mu.Unlock()
	if direct != 0 || len(seen) != 1 || seen[0] != "CONNECT media.example:443" {
		t.Fatalf("direct=%d proxy saw %v", direct, seen)
	}
}

func TestLoadConfigRequiresTheMediaHostsWhileFetching(t *testing.T) {
	if _, err := loadConfig(plugintest.New(t).WithConfig(map[string]any{"externalFetchEnabled": true}).Context()); err == nil {
		t.Fatal("external fetching started without the media hosts")
	}
	cfg, err := loadConfig(plugintest.New(t).WithConfig(map[string]any{}).Context())
	if err != nil || cfg.Media != (xmedia.Hosts{}) {
		t.Fatalf("hosts are optional while external fetching is off: %+v, %v", cfg.Media, err)
	}
	cfg, err = loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{"externalFetchEnabled": true})).Context())
	if err != nil || cfg.Media != testHosts {
		t.Fatalf("hosts = %+v, %v", cfg.Media, err)
	}
	if _, err := loadConfig(plugintest.New(t).WithConfig(map[string]any{"mediaImageHost": "https://media.example"}).Context()); err == nil {
		t.Fatal("a URL was accepted as a host")
	}
}
