// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

const (
	nativeVideoMaxBytes        = fxvideo.MaxBytes
	nativeVideoMaxBitrate      = fxvideo.MaxBitrate
	nativeVideoUserPerMinute   = 4
	nativeVideoGlobalPerMinute = 12
)

// 動画の選び方は x-mirror と共有する (#95)。
type (
	fxVideo       = fxvideo.Video
	fxVideoFormat = fxvideo.Format
)

type privateVideoSource struct {
	URL string `json:"url,omitempty"`
}

type privateVideoSources struct {
	Version int                  `json:"version"`
	Main    []privateVideoSource `json:"main"`
	Quote   []privateVideoSource `json:"quote"`
}

type cachedVideoPost struct {
	PublicPost
	VideoSourcesVersion int                 `json:"_fxVideoSourcesVersion"`
	VideoSources        privateVideoSources `json:"_fxVideoSources"`
}

func selectVideoSources(videos []fxVideo, hosts xmedia.Hosts) []privateVideoSource {
	sources := make([]privateVideoSource, len(videos))
	for i, video := range videos {
		sources[i] = selectVideoSource(video, hosts)
	}
	return sources
}

func selectVideoSource(video fxVideo, hosts xmedia.Hosts) privateVideoSource {
	return privateVideoSource{URL: fxvideo.Source(video, hosts)}
}

func safeNativeVideoURL(raw string, hosts xmedia.Hosts) (*url.URL, bool) {
	return fxvideo.SafeURL(raw, hosts)
}

func marshalCachedPostPayload(post PublicPost, nativeProxy bool) ([]byte, error) {
	raw, err := json.Marshal(post)
	if err != nil || !nativeProxy {
		return raw, err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	version, _ := json.Marshal(post.privateVideoSources.Version)
	sources, err := json.Marshal(post.privateVideoSources)
	if err != nil {
		return nil, err
	}
	payload["_fxVideoSourcesVersion"] = version
	payload["_fxVideoSources"] = sources
	return json.Marshal(payload)
}

func hasVideoSource(sources []privateVideoSource) bool {
	for _, source := range sources {
		if source.URL != "" {
			return true
		}
	}
	return false
}

func setPlaybackAvailability(videos []PublicVideoMetadata, sources []privateVideoSource) {
	for i := range videos {
		videos[i].PlaybackAvailable = i < len(sources) && sources[i].URL != ""
	}
}

func (s *store) NeedsNativeVideoMetadata(ctx context.Context, postID string) (bool, error) {
	if !statusIDPattern.MatchString(postID) {
		return false, errors.New("invalid post id")
	}
	var needs bool
	err := s.db.QueryRowContext(ctx, `
		SELECT state = 'ready'
		   AND (COALESCE(payload->>'hasVideo', 'false') = 'true' OR COALESCE(payload->'quote'->>'hasVideo', 'false') = 'true')
		   AND (COALESCE(payload->'video'->>'provider' = 'x', false)
		        OR COALESCE(payload->'videos'->0->>'provider' = 'x', false)
		        OR COALESCE(payload->'quote'->'video'->>'provider' = 'x', false)
		        OR COALESCE(payload->'quote'->'videos'->0->>'provider' = 'x', false))
		   AND COALESCE(payload->>'_fxVideoSourcesVersion', '') <> '1'
	FROM public_post_cache WHERE post_id = $1
	`, postID).Scan(&needs)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return needs, err
}

func (s *store) ResolveNativeVideoSource(ctx context.Context, postID, token, target string, index int, now time.Time) (string, error) {
	if !statusIDPattern.MatchString(postID) || !embedNoncePattern.MatchString(token) || index < 0 || index >= maxFxVideoItems {
		return "", errors.New("invalid video capability request")
	}
	var storedToken string
	var payload []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT embed_token, payload FROM public_post_cache
		WHERE post_id = $1 AND state = 'ready' AND embed_token IS NOT NULL
		  AND embed_expires_at > $2 AND next_fetch_at > $2
	`, postID, now).Scan(&storedToken, &payload)
	if err != nil {
		return "", errors.New("video capability unavailable")
	}
	// Keep the stored nonce out of the SQL predicate so the fixed-length token
	// comparison is performed by Go's constant-time primitive.
	if !embedNoncePattern.MatchString(storedToken) || subtle.ConstantTimeCompare([]byte(token), []byte(storedToken)) != 1 {
		return "", errors.New("video capability unavailable")
	}
	var cached cachedVideoPost
	if err := json.Unmarshal(payload, &cached); err != nil || cached.VideoSourcesVersion != 1 || cached.VideoSources.Version != 1 {
		return "", errors.New("video source unavailable")
	}
	var source []privateVideoSource
	var publicAvailable bool
	switch target {
	case "main":
		source = cached.VideoSources.Main
		if len(cached.Videos) > 0 {
			publicAvailable = index < len(cached.Videos) && cached.Videos[index].Provider == "x" && cached.Videos[index].PlaybackAvailable
		} else {
			publicAvailable = index == 0 && cached.Video != nil && cached.Video.Provider == "x" && cached.Video.PlaybackAvailable
		}
	case "quote":
		if cached.Quote == nil {
			return "", errors.New("video target unavailable")
		}
		source = cached.VideoSources.Quote
		if len(cached.Quote.Videos) > 0 {
			publicAvailable = index < len(cached.Quote.Videos) && cached.Quote.Videos[index].Provider == "x" && cached.Quote.Videos[index].PlaybackAvailable
		} else {
			publicAvailable = index == 0 && cached.Quote.Video != nil && cached.Quote.Video.Provider == "x" && cached.Quote.Video.PlaybackAvailable
		}
	default:
		return "", errors.New("invalid video target")
	}
	if index >= len(source) || source[index].URL == "" || !publicAvailable {
		return "", errors.New("video source unavailable")
	}
	u, ok := safeNativeVideoURL(source[index].URL, s.cfg.Media)
	if !ok {
		return "", errors.New("video source unavailable")
	}
	return u.String(), nil
}

func fetchVideoWithAdmission(ctx context.Context, base *http.Client, hosts xmedia.Hosts, rawURL string, maxBytes int, admission *mediaAdmission) (plugin.Blob, func(), error) {
	u, ok := safeNativeVideoURL(rawURL, hosts)
	if !ok || maxBytes < 12 || maxBytes > nativeVideoMaxBytes {
		return plugin.Blob{}, nil, errors.New("video source is not allowlisted")
	}
	release, err := admission.admit(ctx, maxBytes)
	if err != nil {
		return plugin.Blob{}, nil, err
	}
	keepReservation := false
	defer func() {
		if !keepReservation {
			release()
		}
	}()
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return plugin.Blob{}, nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return plugin.Blob{}, nil, classifySourceTransportError(err)
	}
	defer res.Body.Close() //nolint:errcheck
	if res.StatusCode != http.StatusOK {
		return plugin.Blob{}, nil, classifySourceStatus(res)
	}
	contentType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || contentType != "video/mp4" {
		return plugin.Blob{}, nil, errors.New("video content type is not allowed")
	}
	if res.ContentLength > int64(maxBytes) {
		return plugin.Blob{}, nil, errNativeVideoTooLarge
	}
	body, err := readBoundedMediaBody(res.Body, maxBytes)
	if err != nil {
		if errors.Is(err, errMediaBodyTooLarge) {
			return plugin.Blob{}, nil, errNativeVideoTooLarge
		}
		return plugin.Blob{}, nil, err
	}
	if !validMP4FTYP(body) {
		return plugin.Blob{}, nil, errors.New("video content is not a supported MP4")
	}
	keepReservation = true
	return plugin.Blob{ContentType: "video/mp4", Body: body, CacheControl: "private, no-store", WriteTimeout: mediaResponseWriteTimeout}, release, nil
}

func validMP4FTYP(body []byte) bool {
	return fxvideo.ValidMP4(body)
}

type videoProxyLimiter struct {
	mu          sync.Mutex
	users       map[string]videoWindow
	global      videoWindow
	userLimit   int
	globalLimit int
}

type videoWindow struct {
	minute time.Time
	count  int
}

func newVideoProxyLimiter(userLimit, globalLimit int) *videoProxyLimiter {
	return &videoProxyLimiter{users: make(map[string]videoWindow), userLimit: userLimit, globalLimit: globalLimit}
}

func (l *videoProxyLimiter) Allow(userID string, now time.Time) bool {
	if userID == "" || l.userLimit < 1 || l.globalLimit < 1 {
		return false
	}
	minute := now.UTC().Truncate(time.Minute)
	l.mu.Lock()
	defer l.mu.Unlock()
	if minute.After(l.global.minute) {
		l.global = videoWindow{minute: minute}
	} else if minute.Before(l.global.minute) {
		minute = l.global.minute
	}
	for user, window := range l.users {
		if window.minute.Before(minute) {
			delete(l.users, user)
		}
	}
	window := l.users[userID]
	if !window.minute.Equal(minute) {
		window = videoWindow{minute: minute}
	}
	if window.count >= l.userLimit || l.global.count >= l.globalLimit {
		return false
	}
	window.count++
	l.users[userID] = window
	l.global.count++
	return true
}

var processNativeVideoAdmission = newMediaAdmission(2, 8, (64<<20)+2)
var processNativeVideoRequestGate = newMediaRequestGate(8, 0, 0, (64<<20)+2)
var processNativeVideoLimiter = newVideoProxyLimiter(nativeVideoUserPerMinute, nativeVideoGlobalPerMinute)
var errNativeVideoTooLarge = errors.New("video response exceeds the 32 MiB playback limit")

// mediaSourceError は、動画と画像のホストから動画や画像を取れなかった原因を表す
// (#57、#62)。利用者に見せる文言と、再試行しても直らないかどうかを、原因ごとに分けるために使う。
type mediaSourceError struct {
	Reason string // dmca / forbidden / gone / timeout / failed
	Status int    // 取得先の状態コード。応答が無かったときは 0
	cause  error  // 応答が無かったときの元のエラー (context.Canceled など)
}

func (e *mediaSourceError) Unwrap() error { return e.cause }

func (e *mediaSourceError) Error() string {
	return fmt.Sprintf("media source %s (status %d)", e.Reason, e.Status)
}

const sourceErrorBodyLimit = 4 << 10

func classifySourceStatus(res *http.Response) error {
	switch res.StatusCode {
	case http.StatusForbidden:
		// 著作権の申し立てで削除された動画は 403 {"error_code":2,"error_response":"Dmcaed"} を返す。
		var body struct {
			ErrorResponse string `json:"error_response"`
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, sourceErrorBodyLimit))
		if json.Unmarshal(raw, &body) == nil && strings.EqualFold(body.ErrorResponse, "Dmcaed") {
			return &mediaSourceError{Reason: "dmca", Status: res.StatusCode}
		}
		return &mediaSourceError{Reason: "forbidden", Status: res.StatusCode}
	case http.StatusNotFound, http.StatusGone:
		return &mediaSourceError{Reason: "gone", Status: res.StatusCode}
	default:
		return &mediaSourceError{Reason: "failed", Status: res.StatusCode}
	}
}

func classifySourceTransportError(err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &mediaSourceError{Reason: "timeout", cause: err}
	}
	return &mediaSourceError{Reason: "failed", cause: err}
}

// nativeVideoUnavailable は、動画を取れなかった原因を、利用者に返すエラーに変えて記録する。
// 状態コードはどの原因でも、これまでどおり 404 にし、原因はエラーコードで分ける。
func nativeVideoUnavailable(logger *slog.Logger, postID string, err error) error {
	// 大きさの上限超えは、どの経路でも同じコードで返す。画面はこれを見て再試行のボタンを出さない。
	if errors.Is(err, errNativeVideoTooLarge) {
		return plugin.NewCodedStatusError(http.StatusRequestEntityTooLarge, "video exceeds the in-app playback limit", "VIDEO_TOO_LARGE")
	}
	var source *mediaSourceError
	if !errors.As(err, &source) {
		logger.Warn("Fx video unavailable", "postId", postID, "reason", "invalid", "err", err)
		return plugin.ErrNotFound("video unavailable")
	}
	logger.Warn("Fx video unavailable", "postId", postID, "reason", source.Reason, "status", source.Status)
	switch source.Reason {
	case "dmca":
		return plugin.NewCodedStatusError(http.StatusNotFound, "video was removed on X in response to a copyright claim", "VIDEO_REMOVED_DMCA")
	case "forbidden":
		return plugin.NewCodedStatusError(http.StatusNotFound, "X refused to serve the video", "VIDEO_SOURCE_FORBIDDEN")
	case "gone":
		return plugin.NewCodedStatusError(http.StatusNotFound, "video was deleted on X", "VIDEO_SOURCE_GONE")
	case "timeout":
		return plugin.NewCodedStatusError(http.StatusNotFound, "X did not answer in time", "VIDEO_SOURCE_TIMEOUT")
	default:
		return plugin.NewCodedStatusError(http.StatusNotFound, "video could not be fetched from X", "VIDEO_SOURCE_FAILED")
	}
}
