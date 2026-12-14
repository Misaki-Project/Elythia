// Package xmedia holds where X's images and videos come from, shared by
// fxtwitter-preview and x-mirror: 画像と動画のホスト名 (設定ファイルの
// mediaImageHost / mediaVideoHost) と、その取得に経由する proxy (mediaProxy)。
//
// ホスト名はソースに書かず、運営者が設定ファイルに書く。保存するURLの検査と、
// 取りに行く先の検査は、どちらもここで決めたホストだけを通す。
package xmedia

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Hosts are the hosts X serves images and videos from.
type Hosts struct {
	Image string
	Video string
}

// hostPattern is a DNS name with at least one dot (ポートやパスは付けない)。
var hostPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

// ParseHosts validates mediaImageHost and mediaVideoHost. required のときは
// どちらも必須にする (外への取得をするとき)。そうでなければ空でもよい。
func ParseHosts(image, video string, required bool) (Hosts, error) {
	h := Hosts{Image: strings.ToLower(strings.TrimSpace(image)), Video: strings.ToLower(strings.TrimSpace(video))}
	for _, c := range []struct{ key, value string }{{"mediaImageHost", h.Image}, {"mediaVideoHost", h.Video}} {
		if c.value == "" {
			if required {
				return Hosts{}, fmt.Errorf("%s is required when externalFetchEnabled is true", c.key)
			}
			continue
		}
		if len(c.value) > 253 || !hostPattern.MatchString(c.value) {
			return Hosts{}, fmt.Errorf("%s must be a host name such as media.example (no scheme, port or path)", c.key)
		}
	}
	return h, nil
}

// on reports whether u is an https URL on host, with nothing that could send
// the request elsewhere (ポート・認証情報は付けさせない)。
func on(u *url.URL, host string) bool {
	return host != "" && u != nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && strings.EqualFold(u.Host, host)
}

// IsImage reports whether u is on the image host.
func (h Hosts) IsImage(u *url.URL) bool { return on(u, h.Image) }

// IsVideo reports whether u is on the video host.
func (h Hosts) IsVideo(u *url.URL) bool { return on(u, h.Video) }

// IsMedia reports whether u is on either host.
func (h Hosts) IsMedia(u *url.URL) bool { return h.IsImage(u) || h.IsVideo(u) }

// ImagePrefix is the URL prefix of the image host ("https://<host>/")。未設定なら空。
func (h Hosts) ImagePrefix() string {
	if h.Image == "" {
		return ""
	}
	return "https://" + h.Image + "/"
}

// ParseProxy validates the mediaProxy setting. 空なら nil (直接取りに行く)。
// エラーにはURLを含めない (proxy の認証情報が入っていることがある)。
func ParseProxy(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("mediaProxy must be a URL")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("mediaProxy must be an http, https, socks5 or socks5h URL")
	}
	if u.Hostname() == "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("mediaProxy must be a proxy address such as http://host:port")
	}
	return u, nil
}

// Client returns a client that fetches X's media (h の2つのホスト) through
// proxy and everything else with base. proxy が nil なら base をそのまま返す。
//
// 作った client は使い回す (接続を持ち回すため、要求のたびに作らない)。
func Client(base *http.Client, proxy *url.URL, h Hosts) *http.Client {
	if proxy == nil {
		return base
	}
	next := base.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client := *base
	client.Transport = &routed{base: next, via: viaProxy(proxy), hosts: h}
	return &client
}

// viaProxy is the transport to the proxy. 宛先は IsMedia で X のメディアに
// 限ってから渡すので、本体の SSRF ガードは通さない (Tailscale などの proxy は
// プライベートなアドレスにあり、ガードを通すとつなげない)。
func viaProxy(proxy *url.URL) *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyURL(proxy),
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

type routed struct {
	base  http.RoundTripper
	via   http.RoundTripper
	hosts Hosts
}

func (r *routed) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.hosts.IsMedia(req.URL) {
		return r.via.RoundTrip(req)
	}
	return r.base.RoundTrip(req)
}
