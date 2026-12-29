// Package fxvideo picks the MP4 that the server relays for an X video, shared by
// fxtwitter-preview and x-mirror (#95)。どちらも同じ制限で中継する:
// 動画のホスト (設定ファイルの mediaVideoHost) の MP4 だけ、H.264 で、
// ビットレートに上限がある。丸ごと中継するときは大きさにも上限がある
// (Source)。Range で少しずつ中継するときは長さでは絞らない (StreamSource、#154)。
package fxvideo

import (
	"encoding/binary"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

const (
	// MaxBytes is the largest video relayed to a browser in one piece (Source)。
	MaxBytes = 32 << 20
	// MaxBitrate is the highest bitrate chosen.
	MaxBitrate = 2_500_000
	// WriteTimeout bounds writing a relayed video to the browser.
	WriteTimeout = 2 * time.Minute
)

// ValidMP4 reports whether body starts with an MP4 ftyp box.
func ValidMP4(body []byte) bool {
	if len(body) < 12 || string(body[4:8]) != "ftyp" {
		return false
	}
	size := binary.BigEndian.Uint32(body[:4])
	return size >= 12 && size <= uint32(len(body))
}

// Video is a video in a FxTwitter status (media.videos)。
type Video struct {
	Type         string   `json:"type"`
	Format       string   `json:"format"`
	URL          string   `json:"url"`
	ThumbnailURL string   `json:"thumbnail_url"`
	Duration     float64  `json:"duration"`
	Formats      []Format `json:"formats"`
}

// Format is one rendition of a Video.
type Format struct {
	URL       string `json:"url"`
	Container string `json:"container"`
	Codec     string `json:"codec"`
	Bitrate   int    `json:"bitrate"`
}

// Source returns the URL of the rendition to relay whole, or "" when none fits.
// MaxBytes に収まるもののうち、ビットレートが一番高いものを選ぶ。
func Source(video Video, hosts xmedia.Hosts) string {
	return pick(video, hosts, MaxBytes)
}

// StreamSource returns the URL of the rendition to relay in parts with Range
// (#154), or "" when none fits. 少しずつ中継するので長さでは絞らず、
// ビットレートの上限 (MaxBitrate) の中で一番高いものを選ぶ。
func StreamSource(video Video, hosts xmedia.Hosts) string {
	return pick(video, hosts, 0)
}

// pick chooses the best rendition. maxBytes が正なら、長さ×ビットレートが
// それを超えるものを外す。
func pick(video Video, hosts xmedia.Hosts, maxBytes float64) string {
	candidates := append([]Format(nil), video.Formats...)
	if video.URL != "" {
		candidates = append(candidates, Format{URL: video.URL, Container: "mp4"})
	}
	best := Format{}
	bestScore := -1
	for _, candidate := range candidates {
		container := strings.ToLower(candidate.Container)
		if container != "" && container != "mp4" {
			continue
		}
		if candidate.Bitrate < 0 || candidate.Bitrate > MaxBitrate || (candidate.Codec != "" && !strings.EqualFold(candidate.Codec, "h264") && !strings.EqualFold(candidate.Codec, "avc1")) {
			continue
		}
		if _, ok := SafeURL(candidate.URL, hosts); !ok {
			continue
		}
		if maxBytes > 0 && candidate.Bitrate > 0 && video.Duration > 0 && video.Duration*float64(candidate.Bitrate)/8 > maxBytes {
			continue
		}
		score := candidate.Bitrate
		if score == 0 {
			score = 1
		}
		if score > bestScore {
			best, bestScore = candidate, score
		}
	}
	if bestScore < 0 {
		return ""
	}
	u, _ := SafeURL(best.URL, hosts)
	return u.String()
}

// SafeURL accepts only an https MP4 on the video host.
func SafeURL(raw string, hosts xmedia.Hosts) (*url.URL, bool) {
	if len(raw) == 0 || len(raw) > 4096 {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || !hosts.IsVideo(u) || u.Fragment != "" || !strings.EqualFold(path.Ext(u.Path), ".mp4") {
		return nil, false
	}
	return u, true
}
