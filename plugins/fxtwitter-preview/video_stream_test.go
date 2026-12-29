// SPDX-FileCopyrightText: Elythia-Network
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
)

// testVideoBytes is a fake MP4 whose first bytes are an ftyp box.
func testVideoBytes(n int) []byte {
	b := make([]byte, n)
	copy(b, testVideoMP4FTYP())
	for i := len(testVideoMP4FTYP()); i < n; i++ {
		b[i] = byte(i % 251)
	}
	return b
}

// rangeServer answers Range requests for video like the video host does.
type rangeServer struct {
	mu       sync.Mutex
	video    []byte
	requests []string
	// answer, when set, replaces the response.
	answer func(r *http.Request) *http.Response
}

func (s *rangeServer) client() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		s.mu.Lock()
		s.requests = append(s.requests, r.URL.String()+" "+r.Header.Get("Range"))
		s.mu.Unlock()
		if s.answer != nil {
			return s.answer(r), nil
		}
		want, ok := plugin.ParseByteRange(r.Header.Get("Range"))
		if !ok || want.Start >= int64(len(s.video)) {
			return response(http.StatusRequestedRangeNotSatisfiable, "text/plain", ""), nil
		}
		end := want.End
		if end < 0 || end >= int64(len(s.video)) {
			end = int64(len(s.video)) - 1
		}
		res := response(http.StatusPartialContent, "video/mp4", string(s.video[want.Start:end+1]))
		res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", want.Start, end, len(s.video)))
		return res, nil
	})}
}

func (s *rangeServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// newStreamEnv caches a post whose main video is at https://video.example/clip.mp4.
func newStreamEnv(t *testing.T, videoBytes int) (plugintest.Handlers, *stubAPI, *rangeServer, *store, string, string) {
	t.Helper()
	db := migratedDB(t)
	now := time.Now().UTC()
	cfg := testConfig()
	cfg.VideoPlaybackMode = "nativeProxy"
	s := newStore(db, cfg)
	lease, err := s.AcquireFetch(context.Background(), "1234567890", "u1", now)
	if err != nil || lease == nil {
		t.Fatalf("lease=%#v err=%v", lease, err)
	}
	post := PublicPost{
		ID: lease.PostID, Text: "video", Author: PublicAuthor{ID: "111111111", Name: "A", ScreenName: "a"}, HasVideo: true,
		Video: &PublicVideo{Provider: "x"}, Videos: []PublicVideoMetadata{{Provider: "x"}},
		privateVideoSources: privateVideoSources{Version: 1, Main: []privateVideoSource{{URL: "https://video.example/clip.mp4"}}},
	}
	if _, err := s.CompleteReady(context.Background(), *lease, post, now); err != nil {
		t.Fatal(err)
	}
	entry, err := s.ReadPublic(context.Background(), post.ID)
	if err != nil || entry == nil || entry.PlaybackToken == "" {
		t.Fatalf("cache entry=%#v err=%v", entry, err)
	}
	api := &stubAPI{body: `{"id":"note1","text":"https://x.com/a/status/1234567890"}`}
	src := &rangeServer{video: testVideoBytes(videoBytes)}
	config := map[string]any{"externalFetchEnabled": true, "videoPlaybackMode": "nativeProxy"}
	routes := plugintest.New(t).WithName("fxtwitter-preview").WithDB(db).WithAPI(api).WithHTTPClient(src.client()).WithConfig(withTestHosts(config)).Routes(Plugin)
	return routes, api, src, s, post.ID, entry.PlaybackToken
}

// streamUser gives each test its own user, since the playback limiters are
// shared by the whole process.
func streamUser(t *testing.T) string {
	return "u-" + t.Name()
}

func startRequest(t *testing.T, postID, token string) plugintest.Request {
	return plugintest.Request{
		UserID: streamUser(t),
		Body: fmt.Sprintf(`{"noteId":"note1","postId":%q,"target":"main","index":0,"playbackUrl":%q}`,
			postID, videoPlaybackPath(postID, "main", 0, "note1", token)),
		CheckedRolePolicies: allowPreviewPolicies(),
	}
}

// rangeRequest turns a playback URL of plugintest into a request of the range route.
func rangeRequest(t *testing.T, playbackURL, rangeHeader string) plugintest.Request {
	t.Helper()
	u, err := url.Parse(playbackURL)
	if err != nil || u.Path != plugintest.MediaURLPrefix+"/media/video-range" {
		t.Fatalf("playback URL = %q", playbackURL)
	}
	query := map[string]string{}
	for k, v := range u.Query() {
		query[k] = v[0]
	}
	return plugintest.Request{
		UserID: streamUser(t), ViaMediaURL: true, Query: query,
		Headers:             map[string]string{"Range": rangeHeader},
		CheckedRolePolicies: allowPreviewPolicies(),
	}
}

func startPlayback(t *testing.T, routes plugintest.Handlers, postID, token string) string {
	t.Helper()
	res, err := routes.Call(t, "POST /media/video-stream", startRequest(t, postID, token))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := res.(map[string]any)["url"].(string)
	return u
}

// 長い動画も、ブラウザが求めた部分だけを、1回の応答の上限までで返す。どの位置へも
// 飛べる (#154)。
func TestVideoStreamServesRangesWithinTheChunkLimit(t *testing.T) {
	size := nativeVideoChunkBytes*2 + 1000
	routes, _, src, _, postID, token := newStreamEnv(t, size)
	playback := startPlayback(t, routes, postID, token)
	if src.count() != 1 {
		t.Fatalf("starting playback made %d source requests, want the probe only", src.count())
	}
	for _, tc := range []struct {
		header     string
		start, end int
	}{
		{"bytes=0-", 0, nativeVideoChunkBytes - 1},
		{"", 0, nativeVideoChunkBytes - 1},
		{"bytes=100-199", 100, 199},
		// 読んでいない後ろの方へも飛べる。
		{fmt.Sprintf("bytes=%d-", nativeVideoChunkBytes*2), nativeVideoChunkBytes * 2, size - 1},
		{fmt.Sprintf("bytes=%d-%d", size-10, size+100), size - 10, size - 1},
	} {
		res, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, tc.header))
		if err != nil {
			t.Fatalf("%q: %v", tc.header, err)
		}
		blob := res.(plugin.Blob)
		if blob.ContentRange == nil || blob.ContentRange.Start != int64(tc.start) || blob.ContentRange.Total != int64(size) || len(blob.Body) != tc.end-tc.start+1 {
			t.Fatalf("%q: range = %+v, %d bytes", tc.header, blob.ContentRange, len(blob.Body))
		}
		if len(blob.Body) > nativeVideoChunkBytes || blob.ContentType != "video/mp4" || blob.CacheControl != "private, no-store" {
			t.Fatalf("%q: blob = %s %s %d bytes", tc.header, blob.ContentType, blob.CacheControl, len(blob.Body))
		}
		if string(blob.Body) != string(src.video[tc.start:tc.end+1]) {
			t.Fatalf("%q: wrong bytes", tc.header)
		}
	}
	for _, header := range []string{"bytes=-500", "bytes=0-1,5-9", "items=0-1"} {
		_, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, header))
		if status, _ := plugin.ExtractStatusError(err); status == nil || status.Status != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("%q: err = %v", header, err)
		}
	}
	_, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, fmt.Sprintf("bytes=%d-", size)))
	if status, _ := plugin.ExtractStatusError(err); status == nil || status.Status != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("past the end: err = %v", err)
	}
}

// 再生の始めは、カードを見られることと、表示用の合言葉を確かめる。断るときは
// 取得元へ取りに行かない (#154)。
func TestVideoStreamStartChecksAccess(t *testing.T) {
	routes, api, src, _, postID, token := newStreamEnv(t, 4096)
	call := func(req plugintest.Request) error {
		_, err := routes.Call(t, "POST /media/video-stream", req)
		return err
	}
	req := startRequest(t, postID, token)
	req.UserID = ""
	if call(req) == nil {
		t.Fatal("a signed-out request started playback")
	}
	req = startRequest(t, postID, token)
	req.CheckedRolePolicies = map[string]any{"canUseFxTwitterPreview": false, "fxTwitterColdFetchesPerHour": 100, "fxTwitterColdFetchesPerDay": 600}
	if call(req) == nil {
		t.Fatal("a denied role policy started playback")
	}
	if call(startRequest(t, postID, strings.Repeat("0", 32))) == nil {
		t.Fatal("a wrong capability started playback")
	}
	api.body = `{"id":"note1","text":"https://x.com/a/status/9999999999"}`
	if call(startRequest(t, postID, token)) == nil {
		t.Fatal("a note linking another post started playback")
	}
	api.body = `{"id":"note1","text":"https://x.com/a/status/1234567890"}`
	api.err = errors.New("private note")
	if call(startRequest(t, postID, token)) == nil {
		t.Fatal("an inaccessible note started playback")
	}
	if src.count() != 0 {
		t.Fatalf("refused starts made %d source requests", src.count())
	}
}

// 再生の途中でも、ノートが見られなくなった・プレビューを使えなくなった・取り直しで
// 別の動画に変わったら止める (#154)。
func TestVideoStreamRangeRechecksAccessAndSource(t *testing.T) {
	routes, api, src, s, postID, token := newStreamEnv(t, 4096)
	playback := startPlayback(t, routes, postID, token)
	ok := rangeRequest(t, playback, "bytes=0-99")
	if _, err := routes.Call(t, "GET /media/video-range", ok); err != nil {
		t.Fatal(err)
	}
	before := src.count()

	req := rangeRequest(t, playback, "bytes=0-99")
	req.CheckedRolePolicies = map[string]any{"canUseFxTwitterPreview": false, "fxTwitterColdFetchesPerHour": 100, "fxTwitterColdFetchesPerDay": 600}
	if _, err := routes.Call(t, "GET /media/video-range", req); err == nil {
		t.Fatal("a denied role policy kept streaming")
	}
	api.err = errors.New("deleted note")
	if _, err := routes.Call(t, "GET /media/video-range", ok); err == nil {
		t.Fatal("a deleted note kept streaming")
	}
	api.err = nil
	for key, value := range map[string]string{"postId": "1234567891", "target": "quote", "index": "1", "src": strings.Repeat("0", 32), "noteId": ""} {
		bad := rangeRequest(t, playback, "bytes=0-99")
		bad.Query[key] = value
		if _, err := routes.Call(t, "GET /media/video-range", bad); err == nil {
			t.Fatalf("changed %s kept streaming", key)
		}
	}
	// 取り直しで別の動画になったら、前の URL では続きを返さない。
	if _, err := s.db.Exec(`UPDATE public_post_cache SET payload = jsonb_set(payload, '{_fxVideoSources,main,0,url}', to_jsonb('https://video.example/other.mp4'::text), false) WHERE post_id = $1`, postID); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.Call(t, "GET /media/video-range", ok); err == nil {
		t.Fatal("a replaced video kept streaming")
	}
	if src.count() != before {
		t.Fatalf("refused ranges made %d source requests", src.count()-before)
	}
}

// 取り直しの最中 (pending) は、最後に取れた中身で続きを返す。表示用の合言葉の
// 期限が切れても止めない (#154)。
func TestVideoStreamSurvivesRefetchAndTokenExpiry(t *testing.T) {
	routes, _, _, s, postID, token := newStreamEnv(t, 4096)
	playback := startPlayback(t, routes, postID, token)
	if _, err := s.db.Exec(`UPDATE public_post_cache SET state = 'pending', payload = NULL, embed_token = NULL, embed_expires_at = NULL, next_fetch_at = now() - interval '1 hour' WHERE post_id = $1`, postID); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, "bytes=100-199")); err != nil {
		t.Fatalf("refetching cache stopped playback: %v", err)
	}
	// 投稿が取れなくなったら止める。
	if _, err := s.db.Exec(`UPDATE public_post_cache SET state = 'unavailable' WHERE post_id = $1`, postID); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.Call(t, "GET /media/video-range", rangeRequest(t, playback, "bytes=100-199")); err == nil {
		t.Fatal("an unavailable post kept streaming")
	}
}

// 外部への取得を切ったとき・再生の方式が違うときは、ノートも取得元も見ない (#154)。
func TestVideoStreamKillSwitchBlocksBeforeLookups(t *testing.T) {
	api := &stubAPI{body: `{"id":"note1","text":"https://x.com/a/status/1234567890"}`}
	src := &rangeServer{video: testVideoBytes(4096)}
	for _, config := range []map[string]any{
		{"externalFetchEnabled": false, "videoPlaybackMode": "nativeProxy"},
		{"externalFetchEnabled": true, "videoPlaybackMode": "linkOnly"},
	} {
		routes := plugintest.New(t).WithName("fxtwitter-preview").WithDB(migratedDB(t)).WithAPI(api).WithHTTPClient(src.client()).WithConfig(withTestHosts(config)).Routes(Plugin)
		if _, err := routes.Call(t, "POST /media/video-stream", startRequest(t, "1234567890", strings.Repeat("a", 32))); err == nil {
			t.Fatalf("start accepted disabled config %v", config)
		}
		if _, err := routes.Call(t, "GET /media/video-range", plugintest.Request{
			UserID: "u1", ViaMediaURL: true, CheckedRolePolicies: allowPreviewPolicies(),
			Query: map[string]string{"postId": "1234567890", "target": "main", "index": "0", "noteId": "note1", "src": strings.Repeat("a", 32)},
		}); err == nil {
			t.Fatalf("range accepted disabled config %v", config)
		}
	}
	if api.endpoint != "" || src.count() != 0 {
		t.Fatalf("disabled playback looked up the note or the source: endpoint=%q outbound=%d", api.endpoint, src.count())
	}
}

// 取得元の答えがおかしいときは返さず、取り置いた容量を戻す (#154)。
func TestFetchVideoRangeRejectsUnsafeResponsesAndReleasesAdmission(t *testing.T) {
	video := testVideoBytes(64)
	partial := func(start, end, total int, body string) *http.Response {
		r := response(http.StatusPartialContent, "video/mp4", body)
		r.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		return r
	}
	for _, tc := range []struct {
		name string
		want plugin.ByteRange
		resp *http.Response
	}{
		{"redirect", plugin.ByteRange{Start: 0, End: 15}, func() *http.Response {
			r := response(http.StatusFound, "video/mp4", "")
			r.Header.Set("Location", "https://video.example/other.mp4")
			return r
		}()},
		{"unsafe mime", plugin.ByteRange{Start: 0, End: 15}, func() *http.Response {
			r := partial(0, 15, 64, string(video[:16]))
			r.Header.Set("Content-Type", "application/octet-stream")
			return r
		}()},
		{"invalid ftyp", plugin.ByteRange{Start: 0, End: 15}, partial(0, 15, 64, strings.Repeat("x", 16))},
		{"another start", plugin.ByteRange{Start: 16, End: 31}, partial(0, 15, 64, string(video[:16]))},
		{"longer than asked", plugin.ByteRange{Start: 16, End: 31}, partial(16, 40, 64, string(video[16:41]))},
		{"short body", plugin.ByteRange{Start: 16, End: 31}, partial(16, 31, 64, string(video[16:20]))},
		{"unknown total", plugin.ByteRange{Start: 16, End: 31}, func() *http.Response {
			r := partial(16, 31, 64, string(video[16:32]))
			r.Header.Set("Content-Range", "bytes 16-31/*")
			return r
		}()},
		{"whole file from the middle", plugin.ByteRange{Start: 16, End: 31}, func() *http.Response {
			r := response(http.StatusOK, "video/mp4", string(video))
			r.ContentLength = 64
			return r
		}()},
		{"whole file of unknown size", plugin.ByteRange{Start: 0, End: 15}, response(http.StatusOK, "video/mp4", string(video))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admission := newMediaAdmission(1, 1, nativeVideoChunkBytes+2)
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return tc.resp, nil })}
			if _, release, err := fetchVideoRange(context.Background(), client, testConfig(), "https://video.example/clip.mp4", tc.want, admission); err == nil || release != nil {
				t.Fatalf("unsafe response = release:%v err:%v", release != nil, err)
			}
			// 断ったあと、容量が戻っている。
			src := &rangeServer{video: video}
			_, release, err := fetchVideoRange(context.Background(), src.client(), testConfig(), "https://video.example/clip.mp4", plugin.ByteRange{Start: 0, End: 15}, admission)
			if err != nil || release == nil {
				t.Fatalf("admission remained occupied: release:%v err:%v", release != nil, err)
			}
			release()
		})
	}
	// 取得元が Range を無視して全体を返したら、先頭からだけ、求めた分まで受ける。
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		r := response(http.StatusOK, "video/mp4", string(video))
		r.ContentLength = int64(len(video))
		return r, nil
	})}
	blob, release, err := fetchVideoRange(context.Background(), client, testConfig(), "https://video.example/clip.mp4", plugin.ByteRange{Start: 0, End: 15}, newMediaAdmission(1, 1, nativeVideoChunkBytes+2))
	if err != nil || blob.ContentRange == nil || blob.ContentRange.Start != 0 || blob.ContentRange.Total != 64 || len(blob.Body) != 16 {
		t.Fatalf("whole-file answer = %+v, %d bytes, %v", blob.ContentRange, len(blob.Body), err)
	}
	release()
	// 許可していないホストへは取りに行かない。
	if _, _, err := fetchVideoRange(context.Background(), client, testConfig(), "https://evil.example/clip.mp4", plugin.ByteRange{Start: 0, End: 15}, newMediaAdmission(1, 1, nativeVideoChunkBytes+2)); err == nil {
		t.Fatal("an unsafe source was fetched")
	}
}

func TestParseContentRange(t *testing.T) {
	for header, want := range map[string]string{
		"bytes 0-15/64":  "0 15 64 true",
		"bytes 16-63/64": "16 63 64 true",
		"bytes 0-63/64":  "0 63 64 true",
		"bytes 0-64/64":  "0 0 0 false",
		"bytes 5-4/64":   "0 0 0 false",
		"bytes 0-15/*":   "0 0 0 false",
		"bytes */64":     "0 0 0 false",
		"items 0-15/64":  "0 0 0 false",
		"bytes -1-15/64": "0 0 0 false",
	} {
		start, end, total, ok := fxvideo.ParseContentRange(header)
		if got := fmt.Sprintf("%d %d %d %v", start, end, total, ok); got != want {
			t.Errorf("ParseContentRange(%q) = %s, want %s", header, got, want)
		}
	}
}
