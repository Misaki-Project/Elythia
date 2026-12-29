// SPDX-FileCopyrightText: Elythia-Network
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
)

// 動画を一括で読まずに、ブラウザが Range で求めた部分だけを中継する (#154)。
//
// 再生の始めに POST /media/video-stream で、ログイン中の利用者だけが開ける再生用の
// URL (plugin.MediaURL) を出す。ブラウザの <video> はその URL へ、再生とシークに
// 合わせて Range を付けて取りに来る。どこまで先読みするかはブラウザに任せ、
// こちらは1回の応答の大きさ (nativeVideoChunkBytes) だけを決める。
const (
	// nativeVideoChunkBytes is the largest part returned for one Range request.
	nativeVideoChunkBytes = fxvideo.ChunkBytes
	// nativeVideoProbeBytes is what the start of playback reads to check the source.
	nativeVideoProbeBytes = fxvideo.ProbeBytes
	// nativeVideoStreamTTL is how long a playback URL works. 長い動画を一時停止
	// してから再開しても続きを取れる長さにする。
	nativeVideoStreamTTL = plugin.MaxMediaURLTTL
	// 1回の再生で何度も来るので、再生の始め (nativeVideoUserPerMinute) とは別に
	// 数える。4 MiB × 240 回で、1分に約 1 GiB まで。
	nativeVideoChunkUserPerMinute   = 240
	nativeVideoChunkGlobalPerMinute = 1200
)

var processNativeVideoChunkLimiter = newVideoProxyLimiter(nativeVideoChunkUserPerMinute, nativeVideoChunkGlobalPerMinute)

// videoStreamPath is the plugin-relative path the playback URL is issued for.
func videoStreamPath(postID, target string, index int, noteID, digest string) string {
	q := url.Values{}
	q.Set("postId", postID)
	q.Set("target", target)
	q.Set("index", strconv.Itoa(index))
	q.Set("noteId", noteID)
	q.Set("src", digest)
	return "/media/video-range?" + q.Encode()
}

// CurrentVideoSource returns the source URL of a cached video for streaming.
//
// 再生用の URL そのものが、再生の始めに確かめた許可になる。なので、表示用の
// 一時的な合言葉 (embed_token) とその期限は見ない。取り直しの最中 (pending) は
// 最後に取れた中身を使い、投稿が取れなくなった (unavailable) ら返さない。
func (s *store) CurrentVideoSource(ctx context.Context, postID, target string, index int) (string, error) {
	if !statusIDPattern.MatchString(postID) || index < 0 || index >= maxFxVideoItems {
		return "", errors.New("invalid video request")
	}
	var state string
	var payload []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT state, COALESCE(payload, last_success_payload) FROM public_post_cache WHERE post_id = $1
	`, postID).Scan(&state, &payload)
	if errors.Is(err, sql.ErrNoRows) || state == "unavailable" || payload == nil {
		return "", errors.New("video source unavailable")
	}
	if err != nil {
		return "", err
	}
	var cached cachedVideoPost
	if err := json.Unmarshal(payload, &cached); err != nil || cached.VideoSourcesVersion != 1 || cached.VideoSources.Version != 1 {
		return "", errors.New("video source unavailable")
	}
	var sources []privateVideoSource
	var available bool
	switch target {
	case "main":
		sources = cached.VideoSources.Main
		available = videoPlayable(cached.Videos, cached.Video, index)
	case "quote":
		if cached.Quote == nil {
			return "", errors.New("video source unavailable")
		}
		sources = cached.VideoSources.Quote
		available = videoPlayable(cached.Quote.Videos, cached.Quote.Video, index)
	default:
		return "", errors.New("invalid video target")
	}
	if index >= len(sources) || sources[index].URL == "" || !available {
		return "", errors.New("video source unavailable")
	}
	u, ok := safeNativeVideoURL(sources[index].URL, s.cfg.Media)
	if !ok {
		return "", errors.New("video source unavailable")
	}
	return u.String(), nil
}

func videoPlayable(videos []PublicVideoMetadata, single *PublicVideo, index int) bool {
	if len(videos) > 0 {
		return index < len(videos) && videos[index].Provider == "x" && videos[index].PlaybackAvailable
	}
	return index == 0 && single != nil && single.Provider == "x" && single.PlaybackAvailable
}

type videoStreamRequest struct {
	AuthToken   string `json:"i,omitempty"`
	NoteID      string `json:"noteId"`
	PostID      string `json:"postId"`
	Target      string `json:"target"`
	Index       int    `json:"index"`
	PlaybackURL string `json:"playbackUrl"`
}

func registerVideoStreamRoutes(ctx plugin.Context, r plugin.Router, s *store, cfg config) {
	// 再生の始め。カードを見られることを確かめてから、再生用の URL を出す。
	r.POST("/media/video-stream", func(req plugin.Request) (any, error) {
		if req.UserID() == "" {
			return nil, plugin.NewCodedStatusError(http.StatusUnauthorized, "login required", "LOGIN_REQUIRED")
		}
		if !cfg.ExternalFetchEnabled || cfg.VideoPlaybackMode != "nativeProxy" {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		var body videoStreamRequest
		if err := plugin.BindStrict(req, &body); err != nil {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid video request", "INVALID_REQUEST")
		}
		token, ok := parsePublishedVideoPlaybackURL(body.PlaybackURL, body.NoteID, body.PostID, body.Target, body.Index)
		if !ok {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		if !checkedPreviewAllowed(req) || verifyVisibleCard(req.Context(), req, ctx.API(), s, body.NoteID, body.PostID, cardPart(body.Target)) != nil {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		now := time.Now().UTC()
		if !processNativeVideoLimiter.Allow(req.UserID(), now) {
			return nil, plugin.NewCodedStatusError(http.StatusTooManyRequests, "video playback request limit exceeded; try again in a minute", "VIDEO_RATE_LIMITED")
		}
		rawURL, err := s.ResolveNativeVideoSource(req.Context(), body.PostID, token, body.Target, body.Index, now)
		if err != nil {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		// 先頭の少しだけを取って、取得元が答えるかを確かめる。著作権の申し立てで
		// 消えた動画などは、メディアビューアを開く前に、カードに理由を出す
		// (ビューアの中の <video> は理由を受け取れない)。
		probeCtx, cancelProbe := context.WithTimeout(req.Context(), cfg.RequestTimeout)
		defer cancelProbe()
		_, releaseProbe, err := fetchVideoRange(probeCtx, cfg.mediaHTTP(ctx), cfg, rawURL, plugin.ByteRange{Start: 0, End: nativeVideoProbeBytes - 1}, processNativeVideoAdmission)
		if err != nil {
			return nil, nativeVideoUnavailable(ctx.Logger(), body.PostID, err)
		}
		releaseProbe()
		u, err := plugin.MediaURL(req, videoStreamPath(body.PostID, body.Target, body.Index, body.NoteID, fxvideo.Digest(rawURL)), nativeVideoStreamTTL)
		if err != nil {
			ctx.Logger().Warn("failed to issue a video playback URL", "postId", body.PostID, "err", err)
			return nil, plugin.NewCodedStatusError(http.StatusServiceUnavailable, "video playback is unavailable", "VIDEO_BUSY")
		}
		return map[string]any{"url": u}, nil
	})

	// 再生中。ブラウザが Range で求めた部分を、1回 nativeVideoChunkBytes まで返す。
	r.GET("/media/video-range", func(req plugin.Request) (any, error) {
		if req.UserID() == "" {
			return nil, plugin.NewCodedStatusError(http.StatusUnauthorized, "login required", "LOGIN_REQUIRED")
		}
		if !cfg.ExternalFetchEnabled || cfg.VideoPlaybackMode != "nativeProxy" {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		postID, noteID, target, digest := req.Query("postId"), req.Query("noteId"), req.Query("target"), req.Query("src")
		index, err := strconv.Atoi(req.Query("index"))
		if err != nil || !statusIDPattern.MatchString(postID) || noteID == "" || (target != "main" && target != "quote") || index < 0 || index >= maxFxVideoItems || !fxvideo.DigestPattern.MatchString(digest) {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		raw, ok := req.(plugin.RawRequest)
		if !ok {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		want, ok := plugin.ParseByteRange(raw.Header("Range"))
		if !ok {
			return nil, plugin.NewCodedStatusError(http.StatusRequestedRangeNotSatisfiable, "unsupported range", "RANGE_NOT_SATISFIABLE")
		}
		want = want.Limit(nativeVideoChunkBytes)
		if want.End < 0 {
			// 上限を付けられないほど大きな開始位置。
			return nil, plugin.NewCodedStatusError(http.StatusRequestedRangeNotSatisfiable, "unsupported range", "RANGE_NOT_SATISFIABLE")
		}
		// ノートが消えた・見られなくなった・プレビューを使えなくなったら、再生の
		// 途中でも止める。
		if !checkedPreviewAllowed(req) || verifyVisibleCard(req.Context(), req, ctx.API(), s, noteID, postID, cardPart(target)) != nil {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		if !processNativeVideoChunkLimiter.Allow(req.UserID(), time.Now().UTC()) {
			return nil, plugin.NewCodedStatusError(http.StatusTooManyRequests, "video playback request limit exceeded; try again in a minute", "VIDEO_RATE_LIMITED")
		}
		rawURL, err := s.CurrentVideoSource(req.Context(), postID, target, index)
		if err != nil || fxvideo.Digest(rawURL) != digest {
			return nil, plugin.ErrNotFound("video unavailable")
		}
		waitCtx, cancelWait := context.WithTimeout(req.Context(), mediaQueueWaitBudget(mediaRequestCapacity, mediaBufferCapacity, mediaUserActiveLimit, nativeVideoChunkBytes, cfg.RequestTimeout, mediaQueueWaitTimeout))
		defer cancelWait()
		releaseUser, err := processNativeVideoRequestGate.acquire(waitCtx, req.UserID(), nativeVideoChunkBytes)
		if err != nil {
			return nil, plugin.NewCodedStatusError(http.StatusServiceUnavailable, "video playback capacity is busy; retry shortly", "VIDEO_BUSY")
		}
		fetchCtx, cancelFetch := context.WithTimeout(req.Context(), cfg.RequestTimeout)
		defer cancelFetch()
		blob, releaseVideo, err := fetchVideoRange(fetchCtx, cfg.mediaHTTP(ctx), cfg, rawURL, want, processNativeVideoAdmission)
		if err != nil {
			releaseUser()
			if errors.Is(err, fxvideo.ErrRangeNotSatisfiable) {
				return nil, plugin.NewCodedStatusError(http.StatusRequestedRangeNotSatisfiable, "range not satisfiable", "RANGE_NOT_SATISFIABLE")
			}
			return nil, nativeVideoUnavailable(ctx.Logger(), postID, err)
		}
		releaseMediaWhenRequestEnds(req.Context(), releaseVideo, releaseUser)
		return blob, nil
	})
}

// fetchVideoRange fetches the part want of the video at rawURL, holding a place
// in admission until the returned release is called. 取り方は x-mirror と共有する
// (fxvideo.FetchRange、#155)。
func fetchVideoRange(ctx context.Context, base *http.Client, cfg config, rawURL string, want plugin.ByteRange, admission *mediaAdmission) (plugin.Blob, func(), error) {
	release, err := admission.admit(ctx, nativeVideoChunkBytes)
	if err != nil {
		return plugin.Blob{}, nil, err
	}
	blob, err := fxvideo.FetchRange(ctx, base, cfg.Media, rawURL, want)
	if err != nil {
		release()
		return plugin.Blob{}, nil, err
	}
	return blob, release, nil
}
