// SPDX-FileCopyrightText: Elythia-Network
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

const (
	protectedMainAuthor  = "111111111"
	protectedQuoteAuthor = "222222222"
)

// cardEnv caches a post with an image and a video that quotes another post with
// an image and a video.
type cardEnv struct {
	native, embed plugintest.Handlers
	store         *store
	entry         *CacheEntry
	users         int
}

func newCardEnv(t *testing.T) *cardEnv {
	t.Helper()
	// 再生の回数の上限はプロセス全体で数えるので、このテストの分を別にする。
	limiter := processNativeVideoLimiter
	processNativeVideoLimiter = newVideoProxyLimiter(100, 100)
	t.Cleanup(func() { processNativeVideoLimiter = limiter })
	db := migratedDB(t)
	now := time.Now().UTC()
	cfg := testConfig()
	cfg.VideoPlaybackMode = "nativeProxy"
	s := newStore(db, cfg)
	lease, err := s.AcquireFetch(context.Background(), "1234567890", "u1", now)
	if err != nil || lease == nil {
		t.Fatalf("lease = %#v, %v", lease, err)
	}
	post := PublicPost{
		ID: lease.PostID, Text: "main body", Author: PublicAuthor{ID: protectedMainAuthor, Name: "A", ScreenName: "a"},
		Images: []PublicImage{{URL: "https://media.example/main.png"}}, HasVideo: true,
		Video: &PublicVideo{Provider: "x"}, Videos: []PublicVideoMetadata{{Provider: "x"}},
		Quote: &PublicQuotedPost{
			ID: "2234567890", Text: "quoted body", Author: PublicAuthor{ID: protectedQuoteAuthor, Name: "Q", ScreenName: "q"},
			Images: []PublicImage{{URL: "https://media.example/quote.png"}}, HasVideo: true,
			Video: &PublicVideo{Provider: "x"}, Videos: []PublicVideoMetadata{{Provider: "x"}},
		},
		privateVideoSources: privateVideoSources{
			Version: 1, Main: []privateVideoSource{{URL: "https://video.example/main.mp4"}}, Quote: []privateVideoSource{{URL: "https://video.example/quote.mp4"}},
		},
	}
	if _, err := s.CompleteReady(context.Background(), *lease, post, now); err != nil {
		t.Fatal(err)
	}
	entry, err := s.ReadPublic(context.Background(), post.ID)
	if err != nil || entry == nil || entry.PlaybackToken == "" {
		t.Fatalf("entry = %#v, %v", entry, err)
	}
	png, video := string(tinyImage(t, "png")), testVideoBytes(4096)
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "video.example" {
			return (&rangeServer{video: video}).client().Transport.RoundTrip(r)
		}
		return response(http.StatusOK, "image/png", png), nil
	})}
	open := func(mode string) plugintest.Handlers {
		return plugintest.New(t).WithName("fxtwitter-preview").WithDB(db).WithHTTPClient(client).
			WithAPI(&stubAPI{body: `{"id":"note1","text":"https://x.com/a/status/1234567890"}`}).
			WithConfig(withTestHosts(map[string]any{"externalFetchEnabled": true, "videoPlaybackMode": mode, "lendBorrowers": []string{"x-mirror"}})).
			WithTranslator(func(context.Context, string, string) (plugin.Translation, error) {
				return plugin.Translation{SourceLang: "EN", Text: "訳文"}, nil
			}).Routes(Plugin)
	}
	return &cardEnv{native: open("nativeProxy"), embed: open("officialEmbed"), store: s, entry: entry}
}

func (e *cardEnv) report(t *testing.T, accounts string) {
	t.Helper()
	if _, err := e.native.Call(t, "POST /internal/protected-accounts", plugintest.Request{InternalCaller: "x-mirror", Body: `{"accounts":[` + accounts + `]}`}); err != nil {
		t.Fatal(err)
	}
}

// visible lists every way to read the card that answers, as "what part".
func (e *cardEnv) visible(t *testing.T, moderator bool) []string {
	t.Helper()
	e.users++
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	policies := allowPreviewPolicies()
	policies[policyCanUseTranslator] = true
	req := func(body string) plugintest.Request {
		// 回数の上限はプロセスで共有するので、調べるたびに別の利用者にする。
		return plugintest.Request{Ctx: ctx, UserID: fmt.Sprintf("%s-%d", t.Name(), e.users), Moderator: moderator, Body: body, CheckedRolePolicies: policies}
	}
	const ids = `"noteId":"note1","postId":"1234567890"`
	out := map[string]bool{}
	card, err := e.native.Call(t, "POST /preview", req(`{`+ids+`}`))
	if err != nil {
		t.Fatal(err)
	}
	encoded := mustJSON(t, card)
	out["text main"], out["text quote"] = strings.Contains(encoded, "main body"), strings.Contains(encoded, "quoted body")
	_, err = e.native.Call(t, "POST /translate", req(`{`+ids+`,"targetLang":"ja"}`))
	out["translation main"] = err == nil
	for part, kind := range map[string]string{"main": "image", "quote": "quote-image"} {
		media := req("")
		media.Params, media.Query = map[string]string{"postId": "1234567890", "kind": kind, "index": "0"}, map[string]string{"noteId": "note1"}
		_, err := e.native.Call(t, "GET /media/:postId/:kind/:index", media)
		out["media "+part] = err == nil
		_, err = e.native.Call(t, "POST /media/prepare", req(`{`+ids+`,"kind":"`+kind+`","index":0}`))
		out["published media "+part] = err == nil

		_, err = e.native.Call(t, "POST /media/video-stream", req(fmt.Sprintf(`{%s,"target":%q,"index":0,"playbackUrl":%q}`, ids, part, videoPlaybackPath("1234567890", part, 0, "note1", e.entry.PlaybackToken))))
		out["video "+part] = err == nil

		_, err = e.embed.Call(t, "POST /embed/shell", req(`{`+ids+`,"target":"`+part+`","token":"`+e.entry.PlaybackToken+`","theme":"dark","lang":"ja","nonce":"0123456789abcdef0123456789abcdef"}`))
		out["embed "+part] = err == nil
	}
	maps.DeleteFunc(out, func(_ string, ok bool) bool { return !ok })
	return slices.Sorted(maps.Keys(out))
}

func TestProtectedAccountsAreHiddenFromCards(t *testing.T) {
	e := newCardEnv(t)
	mainOnly := []string{"embed main", "media main", "published media main", "text main", "translation main", "video main"}
	everything := append(slices.Clone(mainOnly), "embed quote", "media quote", "published media quote", "text quote", "video quote")
	slices.Sort(everything)
	check := func(when string, want []string) {
		t.Helper()
		if got := e.visible(t, false); !slices.Equal(got, want) {
			t.Errorf("%s: users see %v, want %v", when, got, want)
		}
		if got := e.visible(t, true); !slices.Equal(got, everything) {
			t.Errorf("%s: moderators see %v", when, got)
		}
	}
	check("nothing reported", everything)
	e.report(t, `{"xUserId":"`+protectedQuoteAuthor+`","protected":true}`)
	check("the quoted account is protected", mainOnly)
	// ポスト自体が隠れているときは、公開の引用先もカードごと出さない。
	e.report(t, `{"xUserId":"`+protectedQuoteAuthor+`","protected":false},{"xUserId":"`+protectedMainAuthor+`","protected":true}`)
	check("the account is protected", []string{})
	e.report(t, `{"xUserId":"`+protectedMainAuthor+`","protected":false}`)
	check("public again", everything)
}

func TestProtectedCardsSayWhy(t *testing.T) {
	e := newCardEnv(t)
	call := func() map[string]any {
		t.Helper()
		got, err := e.native.Call(t, "POST /preview", plugintest.Request{UserID: "u1", Body: `{"noteId":"note1","postId":"1234567890"}`, CheckedRolePolicies: allowPreviewPolicies()})
		if err != nil {
			t.Fatal(err)
		}
		return decodeMap(t, got)
	}
	e.report(t, `{"xUserId":"`+protectedQuoteAuthor+`","protected":true}`)
	if got := call(); got["state"] != "ready" || got["post"].(map[string]any)["quoteUnavailableReason"] != "protected" {
		t.Fatalf("quoted = %v", got)
	}
	e.report(t, `{"xUserId":"`+protectedMainAuthor+`","protected":true}`)
	got := call()
	delete(got, "postId")
	if len(got) != 2 || got["state"] != "unavailable" || got["unavailableReason"] != "protected" {
		t.Fatalf("main = %v", got)
	}
	// 取り直しに失敗して前の中身を出しているあいだも隠す。
	if _, err := e.store.db.Exec(`UPDATE public_post_cache SET state = 'unavailable', payload = NULL, last_error_class = 'network'`); err != nil {
		t.Fatal(err)
	}
	if entry, err := e.store.ReadPublic(context.Background(), "1234567890"); err != nil || entry.State != "stale" {
		t.Fatalf("entry = %#v, %v", entry, err)
	}
	if got := call(); got["unavailableReason"] != "protected" || got["post"] != nil {
		t.Fatalf("stale = %v", got)
	}
}

func TestVideoPlaybackStopsWhenTheAccountTurnsProtected(t *testing.T) {
	routes, _, _, s, postID, token := newStreamEnv(t, 4096)
	playback := startPlayback(t, routes, postID, token)
	if _, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, "bytes=0-")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProtection(context.Background(), "x-mirror", []protectionChange{{XUserID: "111111111", Protected: true}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, "bytes=0-"))
	requireStatus(t, err, http.StatusNotFound)
}

func TestProtectionRouteAcceptsOnlyListedPlugins(t *testing.T) {
	routes, _ := lendHarness(t, map[string]any{"externalFetchEnabled": true, "lendBorrowers": []string{"x-mirror"}})
	const route = "POST /internal/protected-accounts"
	body := `{"accounts":[{"xUserId":"1","protected":true}]}`
	for _, req := range []plugintest.Request{{UserID: "admin", Administrator: true, Body: body}, {InternalCaller: "other-plugin", Body: body}} {
		_, err := routes.Call(t, route, req)
		requireStatus(t, err, http.StatusForbidden)
	}
	many := strings.TrimSuffix(strings.Repeat(`{"xUserId":"1","protected":true},`, maxProtectionChanges+1), ",")
	for _, bad := range []string{`{}`, `{"accounts":[]}`, `{"accounts":[{"xUserId":"a","protected":true}]}`, `{"accounts":[{"xUserId":"1","protected":true}],"extra":1}`, `{"accounts":[` + many + `]}`} {
		_, err := routes.Call(t, route, plugintest.Request{InternalCaller: "x-mirror", Body: bad})
		requireStatus(t, err, http.StatusBadRequest)
	}
}

func decodeMap(t *testing.T, v any) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, v)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
