package xmirror

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
)

// 動画は一括で読まずに、ブラウザが Range で求めた部分だけを中継する (#155)。
// 取り方と1回の応答の上限は、fxtwitter-preview のカードと共有する (fxvideo)。
//
// 再生の始めに POST /video/stream で、ログイン中の利用者だけが開ける再生用の URL
// (plugin.MediaURL) を出す。ブラウザの <video> は、その URL の GET /video/range へ
// 再生とシークに合わせて Range で取りに来る。

// videoStreamTTL is how long a playback URL works. 長い動画を一時停止してから
// 再開しても続きを取れる長さにする。
const videoStreamTTL = plugin.MaxMediaURLTTL

var (
	// videoStarts bounds how many videos are started: 1人が1分に始める数と、同時に
	// 取得元を確かめる数。fxtwitter-preview のカードと同じく1人4本まで。
	videoStarts = newRelayGate(4, 4, 4)
	// videoRanges bounds the parts relayed at once (1つ fxvideo.ChunkBytes までを
	// メモリに持つ) and per user. 1回の再生で何度も来るので、始める数とは別に数える。
	videoRanges = newRelayGate(8, 4, 240)
)

func errNoVideo() error {
	return plugin.NewCodedStatusError(http.StatusNotFound, "video not found", "NO_SUCH_MEDIA")
}

// playableVideo returns the stored post when the viewer may play its videos now.
// 再生の始めと、Range のたびに確かめる (隠された・ロールで止められた・設定が
// 変わったら、途中でも止める)。
func (srv *server) playableVideo(req plugin.Request, id string) (*storedPost, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	ctx := req.Context()
	if !srv.cfg.ExternalFetchEnabled || srv.currentVideoMode(ctx) != "nativeProxy" {
		return nil, errNoVideo()
	}
	stored, err := srv.store.Post(ctx, id)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !req.IsModerator()) {
		return nil, errNoVideo()
	}
	return stored, nil
}

// videoSource returns the MP4 to relay for the index-th video, or "".
func (srv *server) videoSource(p post, index int) string {
	videos := p.videos()
	if index < 0 || index >= len(videos) {
		return ""
	}
	u, ok := fxvideo.SafeURL(videos[index].Source, srv.cfg.Media)
	if !ok {
		return ""
	}
	return u.String()
}

// videoStream starts the playback of a video and returns the URL the browser
// reads it from. fxtwitter-preview が nativeProxy のときだけ。中継先は保存した
// ときに選んだもので、画面からは指せない。
func (srv *server) videoStream(req plugin.Request) (any, error) {
	if err := requireUser(req); err != nil {
		return nil, err
	}
	var body struct {
		PostID string `json:"postId"`
		Index  int    `json:"index"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) || body.Index < 0 || body.Index >= maxVideos {
		return nil, badRequest("invalid video")
	}
	stored, err := srv.playableVideo(req, body.PostID)
	if err != nil {
		return nil, err
	}
	release, ok := videoStarts.acquire(req.UserID(), time.Now())
	if !ok {
		return nil, plugin.NewCodedStatusError(http.StatusTooManyRequests, "too many videos", "RATE_LIMIT_EXCEEDED")
	}
	defer release()
	// 古い版で保存した行は、中継先を持たないか、長さで画質を絞ったものを持つ
	// ことがあるので、取り直してから選ぶ。
	stored = srv.refreshStale(req.Context(), stored)
	source := srv.videoSource(stored.Post, body.Index)
	if source == "" {
		return nil, errNoVideo()
	}
	// 先頭の少しだけを取って、取得元が答えるかを確かめる。消えた動画などは、
	// ビューアを開く前に理由を出す (ビューアの中の <video> は理由を受け取れない)。
	ctx, cancel := context.WithTimeout(req.Context(), srv.cfg.RequestTimeout)
	defer cancel()
	if _, err := fxvideo.FetchRange(ctx, srv.http, srv.cfg.Media, source, plugin.ByteRange{Start: 0, End: fxvideo.ProbeBytes - 1}); err != nil {
		srv.log.Warn("x-mirror could not start a video", "postId", body.PostID, "err", err)
		return nil, fxvideo.Unavailable(err)
	}
	q := url.Values{}
	q.Set("postId", body.PostID)
	q.Set("index", strconv.Itoa(body.Index))
	q.Set("src", fxvideo.Digest(source))
	u, err := plugin.MediaURL(req, "/video/range?"+q.Encode(), videoStreamTTL)
	if err != nil {
		srv.log.Warn("x-mirror could not issue a playback URL", "postId", body.PostID, "err", err)
		return nil, plugin.NewCodedStatusError(http.StatusServiceUnavailable, "video playback is unavailable", "VIDEO_BUSY")
	}
	return map[string]any{"url": u}, nil
}

// videoRange relays the part of the video the browser asks for, at most
// fxvideo.ChunkBytes at a time.
func (srv *server) videoRange(req plugin.Request) (any, error) {
	if err := requireUser(req); err != nil {
		return nil, err
	}
	id, digest := req.Query("postId"), req.Query("src")
	index, err := strconv.Atoi(req.Query("index"))
	if err != nil || index < 0 || index >= maxVideos || !statusIDPattern.MatchString(id) || !fxvideo.DigestPattern.MatchString(digest) {
		return nil, badRequest("invalid video")
	}
	raw, ok := req.(plugin.RawRequest)
	if !ok {
		return nil, errNoVideo()
	}
	outside := plugin.NewCodedStatusError(http.StatusRequestedRangeNotSatisfiable, "range not satisfiable", "RANGE_NOT_SATISFIABLE")
	want, ok := plugin.ParseByteRange(raw.Header("Range"))
	if !ok {
		return nil, outside
	}
	want = want.Limit(fxvideo.ChunkBytes)
	if want.End < 0 {
		// 上限を付けられないほど大きな開始位置。
		return nil, outside
	}
	stored, err := srv.playableVideo(req, id)
	if err != nil {
		return nil, err
	}
	source := srv.videoSource(stored.Post, index)
	// 取り直しで別の動画に変わったら、途中から別の動画の続きを返さない。
	if source == "" || fxvideo.Digest(source) != digest {
		return nil, errNoVideo()
	}
	release, ok := videoRanges.acquire(req.UserID(), time.Now())
	if !ok {
		return nil, plugin.NewCodedStatusError(http.StatusTooManyRequests, "too many videos", "RATE_LIMIT_EXCEEDED")
	}
	ctx, cancel := context.WithTimeout(req.Context(), srv.cfg.RequestTimeout)
	defer cancel()
	blob, err := fxvideo.FetchRange(ctx, srv.http, srv.cfg.Media, source, want)
	if err != nil {
		release()
		if errors.Is(err, fxvideo.ErrRangeNotSatisfiable) {
			return nil, outside
		}
		srv.log.Warn("x-mirror could not relay a video", "postId", id, "err", err)
		return nil, fxvideo.Unavailable(err)
	}
	// 枠は、取ってきた部分を書き終えるまで (リクエストが終わるまで) 持つ。返した
	// 時点で放すと、読むのが遅い相手に書いているあいだのメモリが数に入らない。
	if req.Context().Done() == nil {
		release()
	} else {
		context.AfterFunc(req.Context(), release)
	}
	return blob, nil
}
