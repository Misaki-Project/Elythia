package fxvideo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

const (
	// ChunkBytes is the largest part returned for one Range request (#152)。
	// どこまで先読みするかはブラウザに任せ、こちらは1回の応答の大きさだけを決める。
	ChunkBytes = 4 << 20
	// ProbeBytes is what the start of playback reads to check the source.
	ProbeBytes = 1 << 10
)

// ErrRangeNotSatisfiable means the requested range is outside the video.
var ErrRangeNotSatisfiable = errors.New("video range not satisfiable")

// SourceError は、動画と画像のホストから動画や画像を取れなかった原因を表す
// (#57、#62)。利用者に見せる文言と、再試行しても直らないかどうかを、原因ごとに分けるために使う。
type SourceError struct {
	Reason string // dmca / forbidden / gone / timeout / failed
	Status int    // 取得先の状態コード。応答が無かったときは 0
	cause  error  // 応答が無かったときの元のエラー (context.Canceled など)
}

func (e *SourceError) Unwrap() error { return e.cause }

func (e *SourceError) Error() string {
	return fmt.Sprintf("media source %s (status %d)", e.Reason, e.Status)
}

const sourceErrorBodyLimit = 4 << 10

// ClassifyStatus turns an unexpected answer of the media host into a SourceError.
func ClassifyStatus(res *http.Response) error {
	switch res.StatusCode {
	case http.StatusForbidden:
		// 著作権の申し立てで削除された動画は 403 {"error_code":2,"error_response":"Dmcaed"} を返す。
		var body struct {
			ErrorResponse string `json:"error_response"`
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, sourceErrorBodyLimit))
		if json.Unmarshal(raw, &body) == nil && strings.EqualFold(body.ErrorResponse, "Dmcaed") {
			return &SourceError{Reason: "dmca", Status: res.StatusCode}
		}
		return &SourceError{Reason: "forbidden", Status: res.StatusCode}
	case http.StatusNotFound, http.StatusGone:
		return &SourceError{Reason: "gone", Status: res.StatusCode}
	default:
		return &SourceError{Reason: "failed", Status: res.StatusCode}
	}
}

// ClassifyTransport turns a failed request to the media host into a SourceError.
func ClassifyTransport(err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &SourceError{Reason: "timeout", cause: err}
	}
	return &SourceError{Reason: "failed", cause: err}
}

// Unavailable is what the routes answer when the video could not be read.
// 状態コードはどの原因でも 404 にし、原因はエラーコードで分ける。
func Unavailable(err error) error {
	var source *SourceError
	if !errors.As(err, &source) {
		return plugin.ErrNotFound("video unavailable")
	}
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

// DigestPattern matches Digest.
var DigestPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Digest pins a playback URL to the source it was issued for. 取り直しで別の
// 動画に変わったら、途中から別の動画の続きを返さない。
func Digest(rawURL string) string {
	sum := sha256.Sum256([]byte("fx-video-source\x00" + rawURL))
	return hex.EncodeToString(sum[:16])
}

// FetchRange fetches the part want of the video at rawURL. want は呼び出し側で
// 大きさに上限を付けておく (plugin.ByteRange.Limit)。
//
// 取得元が Range に 206 で答えたら、その範囲を返す。200 で全体を返してきたときは、
// 先頭から読むときだけ受け、上限までで読むのをやめる。返す範囲は求めた範囲より
// 短くてよい (ブラウザは Content-Range を見て続きを取りに来る)。
func FetchRange(ctx context.Context, base *http.Client, hosts xmedia.Hosts, rawURL string, want plugin.ByteRange) (plugin.Blob, error) {
	u, ok := SafeURL(rawURL, hosts)
	if !ok {
		return plugin.Blob{}, errors.New("video source is not allowlisted")
	}
	if want.Start < 0 || want.End < want.Start {
		return plugin.Blob{}, errors.New("video range is not bounded")
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return plugin.Blob{}, err
	}
	httpReq.Header.Set("Range", want.Header())
	res, err := client.Do(httpReq)
	if err != nil {
		return plugin.Blob{}, ClassifyTransport(err)
	}
	defer res.Body.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	var start, total int64
	limit := want.End - want.Start + 1
	switch res.StatusCode {
	case http.StatusPartialContent:
		var end int64
		start, end, total, ok = ParseContentRange(res.Header.Get("Content-Range"))
		if !ok || start != want.Start || end > want.End || end-start+1 > limit {
			return plugin.Blob{}, errors.New("video source answered an unexpected range")
		}
		limit = end - start + 1
	case http.StatusOK:
		// Range を無視して全体を返す取得元。先頭からだけ受ける。
		if want.Start != 0 || res.ContentLength <= 0 {
			return plugin.Blob{}, errors.New("video source ignored the range")
		}
		total = res.ContentLength
		limit = min(limit, total)
	case http.StatusRequestedRangeNotSatisfiable:
		return plugin.Blob{}, ErrRangeNotSatisfiable
	default:
		return plugin.Blob{}, ClassifyStatus(res)
	}
	contentType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || contentType != "video/mp4" {
		return plugin.Blob{}, errors.New("video content type is not allowed")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit))
	if err != nil {
		return plugin.Blob{}, err
	}
	if int64(len(body)) != limit {
		return plugin.Blob{}, fmt.Errorf("video source returned %d of %d bytes", len(body), limit)
	}
	if start == 0 && !ValidMP4(body) {
		return plugin.Blob{}, errors.New("video content is not a supported MP4")
	}
	return plugin.Blob{
		ContentType: "video/mp4", Body: body, CacheControl: "private, no-store", WriteTimeout: WriteTimeout,
		ContentRange: &plugin.ContentRange{Start: start, Total: total},
	}, nil
}

// ParseContentRange parses "bytes <start>-<end>/<total>". 全体の大きさが分から
// ない ("*") 応答は受けない。
func ParseContentRange(header string) (start, end, total int64, ok bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(header), "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rangePart, totalPart, found := strings.Cut(spec, "/")
	if !found {
		return 0, 0, 0, false
	}
	first, last, found := strings.Cut(rangePart, "-")
	if !found {
		return 0, 0, 0, false
	}
	var err error
	if start, err = strconv.ParseInt(first, 10, 64); err != nil || start < 0 {
		return 0, 0, 0, false
	}
	if end, err = strconv.ParseInt(last, 10, 64); err != nil || end < start {
		return 0, 0, 0, false
	}
	if total, err = strconv.ParseInt(totalPart, 10, 64); err != nil || total <= end {
		return 0, 0, 0, false
	}
	return start, end, total, true
}
