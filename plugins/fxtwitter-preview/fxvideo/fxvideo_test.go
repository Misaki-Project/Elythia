package fxvideo

import (
	"testing"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

// 中継するのは video.example の H.264 の MP4 だけで、上限に収まるもののうち
// ビットレートが一番高いもの。
func TestSourcePicksTheBestRenditionThatFits(t *testing.T) {
	video := Video{
		URL:      "https://video.example/a/fallback.mp4",
		Duration: 60,
		Formats: []Format{
			{URL: "https://video.example/a/low.mp4", Container: "mp4", Codec: "h264", Bitrate: 800_000},
			{URL: "https://video.example/a/high.mp4", Container: "mp4", Codec: "h264", Bitrate: 2_000_000},
			{URL: "https://video.example/a/too-high.mp4", Container: "mp4", Codec: "h264", Bitrate: 3_000_000},
			{URL: "https://video.example/a/hevc.mp4", Container: "mp4", Codec: "hevc", Bitrate: 1_000_000},
			{URL: "https://video.example/a/list.m3u8", Container: "m3u8", Bitrate: 2_100_000},
			{URL: "https://evil.example/a/other.mp4", Container: "mp4", Bitrate: 2_200_000},
		},
	}
	if got := Source(video, testHosts); got != "https://video.example/a/high.mp4" {
		t.Fatalf("source = %q", got)
	}
	// 長い動画で上限を超えるものは選ばない。
	video.Duration = 200
	if got := Source(video, testHosts); got != "https://video.example/a/low.mp4" {
		t.Fatalf("source of a long video = %q", got)
	}
	// 少しずつ中継するときは長さで絞らない。ビットレートの上限と、型・ホストの
	// 制限はそのまま (#154)。
	video.Duration = 1500
	if got := StreamSource(video, testHosts); got != "https://video.example/a/high.mp4" {
		t.Fatalf("stream source of a long video = %q", got)
	}
	if got := StreamSource(Video{URL: "http://video.example/a/only.mp4"}, testHosts); got != "" {
		t.Fatalf("an unsafe stream source was chosen: %q", got)
	}
	if got := Source(Video{URL: "https://video.example/a/only.mp4"}, testHosts); got != "https://video.example/a/only.mp4" {
		t.Fatalf("fallback source = %q", got)
	}
	if got := Source(Video{URL: "http://video.example/a/only.mp4"}, testHosts); got != "" {
		t.Fatalf("an unsafe source was chosen: %q", got)
	}
	for _, bad := range []string{"", "https://video.example:443/a.mp4", "https://u@video.example/a.mp4", "https://video.example/a.mp4#x", "https://video.example/a.m3u8", "https://video.example.evil.example/a.mp4"} {
		if _, ok := SafeURL(bad, testHosts); ok {
			t.Errorf("SafeURL(%q, testHosts) accepted", bad)
		}
	}
}

func TestValidMP4(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"ftyp box", "\x00\x00\x00\x0cftypisom", true},
		{"too short", "\x00\x00\x00\x0cftyp", false},
		{"no ftyp", "\x00\x00\x00\x0cmoovisom", false},
		{"box smaller than its header", "\x00\x00\x00\x08ftypisom", false},
		{"box past the body", "\x00\x00\x00\x20ftypisom", false},
	} {
		if got := ValidMP4([]byte(tc.body)); got != tc.want {
			t.Errorf("%s: ValidMP4 = %v", tc.name, got)
		}
	}
}

var testHosts = xmedia.Hosts{Image: "media.example", Video: "video.example"}
