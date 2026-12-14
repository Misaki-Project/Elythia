package xmedia

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

var testHosts = Hosts{Image: "media.example", Video: "video.example"}

func TestParseHosts(t *testing.T) {
	h, err := ParseHosts(" Media.Example ", "video.example", true)
	if err != nil || h != testHosts {
		t.Fatalf("hosts = %+v, %v", h, err)
	}
	if h, err := ParseHosts("", "", false); err != nil || h != (Hosts{}) {
		t.Fatalf("optional empty = %+v, %v", h, err)
	}
	for name, c := range map[string][2]string{
		"missing image": {"", "video.example"},
		"missing video": {"media.example", ""},
		"scheme":        {"https://media.example", "video.example"},
		"port":          {"media.example:443", "video.example"},
		"path":          {"media.example/a", "video.example"},
		"no dot":        {"localhost", "video.example"},
		"spaces":        {"media .example", "video.example"},
	} {
		if _, err := ParseHosts(c[0], c[1], true); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestHostChecks(t *testing.T) {
	for raw, want := range map[string][2]bool{
		"https://media.example/a.jpg":       {true, false},
		"https://MEDIA.example/a.jpg":       {true, false},
		"https://video.example/a.mp4":       {false, true},
		"http://media.example/a.jpg":        {false, false},
		"https://media.example:8443/a.jpg":  {false, false},
		"https://u:p@media.example/a.jpg":   {false, false},
		"https://media.example.evil/a.jpg":  {false, false},
		"https://other.example/a.jpg":       {false, false},
		"https://video.example.evil/a.mp4":  {false, false},
		"https://video.example:443/a.mp4":   {false, false},
		"https://sub.media.example/a.jpg":   {false, false},
		"https://media.example@evil/a.jpg":  {false, false},
		"https://evil/?media.example/a.jpg": {false, false},
	} {
		u, _ := url.Parse(raw)
		if got := [2]bool{testHosts.IsImage(u), testHosts.IsVideo(u)}; got != want {
			t.Errorf("%s = %v, want %v", raw, got, want)
		}
	}
	if (Hosts{}).IsMedia(&url.URL{Scheme: "https", Host: ""}) {
		t.Error("unset hosts must match nothing")
	}
	if testHosts.ImagePrefix() != "https://media.example/" || (Hosts{}).ImagePrefix() != "" {
		t.Error("image prefix")
	}
}

func TestParseProxy(t *testing.T) {
	for _, ok := range []string{"http://100.64.0.1:3128", "https://proxy.example:8443/", "socks5://relay.tailnet.ts.net:1080", "socks5h://user:pass@proxy.example:1080"} {
		if u, err := ParseProxy(ok); err != nil || u == nil {
			t.Errorf("ParseProxy(%q) = %v, %v", ok, u, err)
		}
	}
	if u, err := ParseProxy("  "); err != nil || u != nil {
		t.Errorf("empty = %v, %v", u, err)
	}
	for _, bad := range []string{"ftp://proxy.example", "proxy.example:3128", "http://", "http://proxy.example/path", "http://proxy.example?x=1", "http://proxy.example#a", "http://user:secret@proxy.example/x"} {
		_, err := ParseProxy(bad)
		if err == nil {
			t.Errorf("ParseProxy(%q) accepted", bad)
			continue
		}
		// 認証情報を含むURLを、エラーに出さない。
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("error leaks the URL: %v", err)
		}
	}
}

type recordingTransport struct {
	mu   sync.Mutex
	hits []string
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits = append(r.hits, req.URL.Host)
	return nil, errors.New("base transport")
}

func TestClientSendsOnlyXMediaThroughTheProxy(t *testing.T) {
	var mu sync.Mutex
	var connects []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connects = append(connects, r.Method+" "+r.Host)
		mu.Unlock()
		// 宛先にはつながず、proxy に届いたことだけを記録する。
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	proxyURL, err := ParseProxy(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	base := &recordingTransport{}
	client := Client(&http.Client{Transport: base}, proxyURL, testHosts)

	for _, target := range []string{"https://media.example/a.jpg", "https://video.example/a.mp4"} {
		if res, err := client.Get(target); err == nil {
			_ = res.Body.Close()
			t.Fatalf("%s: the proxy refused, but the fetch succeeded", target)
		}
	}
	if _, err := client.Get("https://other.example/a.jpg"); err == nil || !strings.Contains(err.Error(), "base transport") {
		t.Fatalf("other hosts must use the base transport: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(connects) != 2 || connects[0] != "CONNECT media.example:443" || connects[1] != "CONNECT video.example:443" {
		t.Fatalf("proxy saw %v", connects)
	}
	if len(base.hits) != 1 || base.hits[0] != "other.example" {
		t.Fatalf("base saw %v", base.hits)
	}
}

func TestClientWithoutProxyIsTheBase(t *testing.T) {
	base := &http.Client{}
	if Client(base, nil, testHosts) != base {
		t.Fatal("without a proxy the base client must be used as is")
	}
}
