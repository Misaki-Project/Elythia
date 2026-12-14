package xmirror

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/elythia-network/elythia/plugin/plugintest"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

func TestMediaGoesThroughTheConfiguredProxy(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.Host)
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true, "mediaProxy": proxy.URL})
	seedTimeline(t, e)
	// 画像は proxy を経由し、本体の client (ここでは偽のX) には来ない。
	_, err := e.do(t, "GET /media/:postId/:kind/:index", plugintest.Request{UserID: "u1", Params: map[string]string{"postId": "1001", "kind": "photo", "index": "0"}})
	wantStatus(t, err, http.StatusBadGateway)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != "CONNECT media.example:443" {
		t.Fatalf("proxy saw %v", seen)
	}
}

func TestLoadConfigRejectsAnInvalidMediaProxy(t *testing.T) {
	if _, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{"mediaProxy": "proxy.example:3128"})).Context()); err == nil {
		t.Fatal("invalid mediaProxy accepted")
	}
	cfg, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{"mediaProxy": "socks5://100.64.0.1:1080"})).Context())
	if err != nil || cfg.MediaProxy == nil || cfg.MediaProxy.Host != "100.64.0.1:1080" {
		t.Fatalf("cfg = %+v, %v", cfg.MediaProxy, err)
	}
}

func TestLoadConfigRequiresTheMediaHostsWhileFetching(t *testing.T) {
	if _, err := loadConfig(plugintest.New(t).WithConfig(map[string]any{"externalFetchEnabled": true}).Context()); err == nil {
		t.Fatal("external fetching started without the media hosts")
	}
	if _, err := loadConfig(plugintest.New(t).WithConfig(map[string]any{}).Context()); err != nil {
		t.Fatalf("hosts are optional while external fetching is off: %v", err)
	}
	cfg, err := loadConfig(plugintest.New(t).WithConfig(withTestHosts(map[string]any{"externalFetchEnabled": true})).Context())
	if err != nil || cfg.Media != testHosts {
		t.Fatalf("hosts = %+v, %v", cfg.Media, err)
	}
}

func TestImagesAreLimitedToTheConfiguredHost(t *testing.T) {
	if allowedImage("https://media.example/media/a.jpg", testHosts) == "" {
		t.Fatal("an image on the image host was refused")
	}
	for _, raw := range []string{"https://other.example/media/a.jpg", "https://media.example.evil/a.jpg", "http://media.example/a.jpg"} {
		if allowedImage(raw, testHosts) != "" {
			t.Errorf("%s accepted", raw)
		}
	}
	if allowedImage("https://media.example/media/a.jpg", xmedia.Hosts{}) != "" {
		t.Fatal("an unset image host must accept nothing")
	}
	if got := largeAvatar("https://media.example/profile_images/1/a_normal.jpg", testHosts); got != "https://media.example/profile_images/1/a_400x400.jpg" {
		t.Fatalf("large avatar = %s", got)
	}
	if got := largeAvatar("https://other.example/profile_images/1/a_normal.jpg", testHosts); got != "https://other.example/profile_images/1/a_normal.jpg" {
		t.Fatalf("other host was rewritten: %s", got)
	}
}
