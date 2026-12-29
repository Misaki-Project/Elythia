package xmirror

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
)

// resetVideoGates gives the test its own relay limits (プロセスで共有するため)。
func resetVideoGates(t *testing.T) {
	t.Helper()
	starts, ranges := videoStarts, videoRanges
	videoStarts, videoRanges = newRelayGate(4, 4, 100), newRelayGate(8, 4, 240)
	t.Cleanup(func() { videoStarts, videoRanges = starts, ranges })
}

// startVideo starts a playback and returns its URL.
func (e routeEnv) startVideo(t *testing.T, user, id string, index int) string {
	t.Helper()
	got := e.call(t, "POST /video/stream", plugintest.Request{UserID: user, Body: fmt.Sprintf(`{"postId":%q,"index":%d}`, id, index)})
	u, _ := got["url"].(string)
	return u
}

// rangeOf turns a playback URL into the request the browser's <video> makes.
func rangeOf(t *testing.T, playbackURL, user, header string) plugintest.Request {
	t.Helper()
	u, err := url.Parse(playbackURL)
	if err != nil || u.Path != plugintest.MediaURLPrefix+"/video/range" {
		t.Fatalf("playback URL = %q", playbackURL)
	}
	query := map[string]string{}
	for k, v := range u.Query() {
		query[k] = v[0]
	}
	return plugintest.Request{UserID: user, ViaMediaURL: true, Query: query, Headers: map[string]string{"Range": header}}
}

func (e routeEnv) readVideo(t *testing.T, playbackURL, user, header string) (plugin.Blob, error) {
	t.Helper()
	got, err := e.do(t, "GET /video/range", rangeOf(t, playbackURL, user, header))
	blob, _ := got.(plugin.Blob)
	return blob, err
}

func setVideoSource(t *testing.T, e routeEnv, id, source string) {
	t.Helper()
	if _, err := e.store.db.ExecContext(context.Background(), `UPDATE xm_post SET payload = jsonb_set(payload, '{videos,0,source}', to_jsonb($2::text)) WHERE post_id = $1`, id, source); err != nil {
		t.Fatal(err)
	}
}

const seededVideo = "https://video.example/ext_tw_video/1/pu/vid/720x1280/v.mp4"

func newVideoEnv(t *testing.T) routeEnv {
	t.Helper()
	resetVideoGates(t)
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	e.api.videoMode = "nativeProxy"
	seedTimeline(t, e)
	return e
}

// 動画は、fxtwitter-preview が nativeProxy のときだけ中継する (#95)。中継先は保存した
// ときに選んだ MP4 で、画面には URL を出さず、中継できるかだけを返す。
func TestVideoPlaybackFollowsTheLendersMode(t *testing.T) {
	resetVideoGates(t)
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	seedTimeline(t, e)
	var first map[string]any
	for _, p := range e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["posts"].([]any) {
		if m := p.(map[string]any); m["id"] == "1001" {
			first = m
		}
	}
	if first["videoAvailable"] != true || first["videoDurationMs"] != float64(12300) || first["videoSource"] != nil {
		t.Fatalf("video fields = %v / %v / %v", first["videoAvailable"], first["videoDurationMs"], first["videoSource"])
	}
	if mode := e.call(t, "POST /me", plugintest.Request{UserID: "u1"})["videoPlaybackMode"]; mode != "linkOnly" {
		t.Fatalf("mode = %v", mode)
	}
	// linkOnly のあいだは始められない。
	_, err := e.do(t, "POST /video/stream", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","index":0}`})
	wantStatus(t, err, http.StatusNotFound)

	e2 := newVideoEnv(t)
	u := e2.startVideo(t, "u1", "1001", 0)
	if strings.Contains(u, "video.example") {
		t.Fatalf("the playback URL shows the source: %s", u)
	}
	// 再生方式はしばらく覚えておく (呼ぶたびに fxtwitter-preview へ聞かない)。
	e2.api.videoMode = "officialEmbed"
	if mode := e2.call(t, "POST /me", plugintest.Request{UserID: "u1"})["videoPlaybackMode"]; mode != "nativeProxy" {
		t.Fatalf("cached mode = %v", mode)
	}
	// 聞けないときや、知らない答えのときは再生しない。
	e3 := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	e3.api.videoMode = "somethingElse"
	if mode := e3.call(t, "POST /me", plugintest.Request{UserID: "u1"})["videoPlaybackMode"]; mode != "linkOnly" {
		t.Fatalf("unknown mode = %v", mode)
	}
}

// 長い動画でも一括で読まず、1回の応答は上限を超えない。どこへでもシークできる (#155)。
func TestVideoIsRelayedInBoundedParts(t *testing.T) {
	e := newVideoEnv(t)
	long := testMP4 + strings.Repeat("0123456789abcdef", (3*fxvideo.ChunkBytes)/16)
	e.x.longVideo = long
	u := e.startVideo(t, "u1", "1001", 0)

	first, err := e.readVideo(t, u, "u1", "bytes=0-")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Body) != fxvideo.ChunkBytes || first.ContentRange == nil || first.ContentRange.Start != 0 || first.ContentRange.Total != int64(len(long)) ||
		first.ContentType != "video/mp4" || first.CacheControl != "private, no-store" || first.WriteTimeout <= 0 {
		t.Fatalf("first part = %d bytes, %+v", len(first.Body), first.ContentRange)
	}
	seek := len(long) - 100
	last, err := e.readVideo(t, u, "u1", fmt.Sprintf("bytes=%d-", seek))
	if err != nil || string(last.Body) != long[seek:] || last.ContentRange.Start != int64(seek) {
		t.Fatalf("last part = %d bytes, %+v, %v", len(last.Body), last.ContentRange, err)
	}
	if part, err := e.readVideo(t, u, "u1", "bytes=32-47"); err != nil || string(part.Body) != long[32:48] {
		t.Fatalf("middle part = %q, %v", part.Body, err)
	}
	for _, header := range []string{fmt.Sprintf("bytes=%d-", len(long)), "bytes=-5", "bytes=9223372036854775807-", "bytes=0-1,4-5"} {
		_, err := e.readVideo(t, u, "u1", header)
		wantStatus(t, err, http.StatusRequestedRangeNotSatisfiable)
	}
}

// 再生の途中でも、見られなくなったら止める。
func TestVideoRangeChecksAccessEveryTime(t *testing.T) {
	e := newVideoEnv(t)
	u := e.startVideo(t, "u1", "1001", 0)
	if _, err := e.readVideo(t, u, "u1", ""); err != nil {
		t.Fatal(err)
	}
	// ロールで止められた。
	denied := rangeOf(t, u, "u1", "")
	denied.CheckedRolePolicies = allowAll()
	denied.CheckedRolePolicies[policyPost] = false
	_, err := e.do(t, "GET /video/range", denied)
	wantStatus(t, err, http.StatusForbidden)
	_, err = e.do(t, "GET /video/range", rangeOf(t, u, "", ""))
	wantStatus(t, err, http.StatusUnauthorized)
	// 別の動画に変わったら、続きを返さない。
	setVideoSource(t, e, "1001", "https://video.example/ext_tw_video/9/other.mp4")
	_, err = e.readVideo(t, u, "u1", "")
	wantStatus(t, err, http.StatusNotFound)
	setVideoSource(t, e, "1001", seededVideo)
	// 非表示のポストはモデレーターにだけ。
	if _, err := e.store.db.ExecContext(context.Background(), `UPDATE xm_post SET state = 'hidden' WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e.readVideo(t, u, "u1", "")
	wantStatus(t, err, http.StatusNotFound)
	_, err = e.do(t, "POST /video/stream", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","index":0}`})
	wantStatus(t, err, http.StatusNotFound)
	mod := rangeOf(t, u, "mod", "")
	mod.Moderator = true
	if _, err := e.do(t, "GET /video/range", mod); err != nil {
		t.Fatal(err)
	}
	// 形の違う値は取りに行く前に断る。
	for key, value := range map[string]string{"postId": "x", "index": "4", "src": "zz"} {
		bad := rangeOf(t, u, "u1", "")
		bad.Query[key] = value
		_, err := e.do(t, "GET /video/range", bad)
		wantStatus(t, err, http.StatusBadRequest)
	}
}

// 始めるときに取得元へ確かめ、動画でないものや消えたものは、理由を付けて断る。
func TestVideoStreamRefusesBadSources(t *testing.T) {
	e := newVideoEnv(t)
	start := func(id string) error {
		_, err := e.do(t, "POST /video/stream", plugintest.Request{UserID: "u1", Body: fmt.Sprintf(`{"postId":%q,"index":0}`, id)})
		return err
	}
	// 動画の無いポストと、無いポスト。
	wantStatus(t, start("900"), http.StatusNotFound)
	wantStatus(t, start("555"), http.StatusNotFound)
	for _, source := range []string{"https://video.example/html/v.mp4", "https://video.example/junk/v.mp4", "https://evil.example/v.mp4"} {
		setVideoSource(t, e, "1001", source)
		wantStatus(t, start("1001"), http.StatusNotFound)
	}
	setVideoSource(t, e, "1001", seededVideo)
	e.x.status[seededVideo] = http.StatusGone
	if err := start("1001"); err == nil || !strings.Contains(fmt.Sprintf("%+v", err), "deleted on X") {
		t.Fatalf("gone video = %+v", err)
	}
	if n := gateRunning(videoStarts); n != 0 {
		t.Fatalf("starts running after refusals = %d", n)
	}
}

func gateRunning(g *relayGate) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running
}

// 枠は、リクエストが終わる (書き終える) まで持つ。取れなかったときはすぐ放す。
func TestVideoRangeHoldsItsPlaceUntilTheRequestEnds(t *testing.T) {
	e := newVideoEnv(t)
	u := e.startVideo(t, "u1", "1001", 0)
	ctx, end := context.WithCancel(context.Background())
	defer end()
	req := rangeOf(t, u, "u1", "")
	req.Ctx = ctx
	if _, err := e.do(t, "GET /video/range", req); err != nil {
		t.Fatal(err)
	}
	if n := gateRunning(videoRanges); n != 1 {
		t.Fatalf("running while writing = %d", n)
	}
	end()
	for deadline := time.Now().Add(2 * time.Second); gateRunning(videoRanges) != 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := gateRunning(videoRanges); n != 0 {
		t.Fatalf("running after the request = %d", n)
	}
	e.x.status[seededVideo] = http.StatusBadGateway
	failed := rangeOf(t, u, "u1", "")
	live, stop := context.WithCancel(context.Background())
	defer stop()
	failed.Ctx = live
	_, err := e.do(t, "GET /video/range", failed)
	wantStatus(t, err, http.StatusNotFound)
	if n := gateRunning(videoRanges); n != 0 {
		t.Fatalf("running after a failure = %d", n)
	}
}

func TestVideoGatesRefuse(t *testing.T) {
	e := newVideoEnv(t)
	u := e.startVideo(t, "u1", "1001", 0)
	videoStarts, videoRanges = newRelayGate(1, 1, 0), newRelayGate(1, 1, 0)
	_, err := e.do(t, "POST /video/stream", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","index":0}`})
	wantStatus(t, err, http.StatusTooManyRequests)
	_, err = e.readVideo(t, u, "u1", "")
	wantStatus(t, err, http.StatusTooManyRequests)
}

// 同時に運ぶ数 (全体と1人) と、1人が1分に始める数を絞る。
func TestRelayGateBoundsActiveAndPerMinute(t *testing.T) {
	g := newRelayGate(3, 2, 3)
	now := time.Now()
	r1, ok1 := g.acquire("a", now)
	r2, ok2 := g.acquire("a", now)
	if _, ok := g.acquire("a", now); !ok1 || !ok2 || ok {
		t.Fatal("one user took more places than the per-user limit")
	}
	r3, ok3 := g.acquire("b", now)
	if _, ok := g.acquire("c", now); !ok3 || ok {
		t.Fatal("more relays than the limit ran at once")
	}
	r1()
	r1()
	r2()
	r3()
	if g.running != 0 || len(g.active) != 0 {
		t.Fatalf("running = %d, active = %v", g.running, g.active)
	}
	if r, ok := g.acquire("a", now); !ok {
		t.Fatal("the third relay of a was refused")
	} else {
		r()
	}
	if _, ok := g.acquire("a", now); ok {
		t.Fatal("a started more than 3 in a minute")
	}
	// 1分たてば始められ、使わなくなった人の記録は残さない。
	if r, ok := g.acquire("a", now.Add(time.Minute)); !ok {
		t.Fatal("a was refused after a minute")
	} else {
		r()
	}
	if _, ok := g.started["b"]; ok {
		t.Fatal("a user idle for a minute was kept")
	}
}
