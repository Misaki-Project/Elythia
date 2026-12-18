// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func allowPreviewPolicies() map[string]any {
	return map[string]any{
		"canUseFxTwitterPreview":      true,
		"fxTwitterColdFetchesPerHour": 100,
		"fxTwitterColdFetchesPerDay":  600,
	}
}

func testVideoMP4FTYP() []byte {
	return []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0}
}

func TestSelectNativeVideoSourceChoosesSafeBoundedMP4(t *testing.T) {
	got := selectVideoSource(fxVideo{
		Duration: 120,
		Formats: []fxVideoFormat{
			{URL: "https://video.example/low.mp4", Container: "mp4", Codec: "h264", Bitrate: 400_000},
			{URL: "https://video.example/high.mp4?tag=14", Container: "mp4", Codec: "avc1", Bitrate: 900_000},
			{URL: "https://video.example/list.m3u8", Container: "m3u8", Codec: "h264", Bitrate: 1_000_000},
			{URL: "https://evil.example/evil.mp4", Container: "mp4", Codec: "h264", Bitrate: 1_100_000},
			// Range で少しずつ流すので、長さで画質を絞らない。上限のビットレートちょうど
			// までは選び、超えるものは選ばない (#154)。
			{URL: "https://video.example/at-cap.mp4?tag=21", Container: "mp4", Codec: "h264", Bitrate: nativeVideoMaxBitrate},
			{URL: "https://video.example/over-cap.mp4", Container: "mp4", Codec: "h264", Bitrate: nativeVideoMaxBitrate + 1},
		},
	}, testHosts)
	if got.URL != "https://video.example/at-cap.mp4?tag=21" {
		t.Fatalf("selected source = %q", got.URL)
	}
	for _, raw := range []string{
		"http://video.example/a.mp4", "https://video.example.evil.example/a.mp4",
		"https://user@video.example/a.mp4", "https://video.example:443/a.mp4",
		"https://video.example/a.m3u8", "https://evil.example/a.mp4",
	} {
		if _, ok := safeNativeVideoURL(raw, testHosts); ok {
			t.Errorf("accepted unsafe video URL %q", raw)
		}
	}
}

func TestNativeVideoCacheKeepsSourcesPrivateAndResolvesOneMainOrQuoteIndex(t *testing.T) {
	s, now := testStore(t)
	s.cfg.VideoPlaybackMode = "nativeProxy"
	l, err := s.AcquireFetch(context.Background(), "1234567890", "u1", now)
	if err != nil || l == nil {
		t.Fatalf("lease = %#v, %v", l, err)
	}
	post := PublicPost{
		ID: l.PostID, Text: "main", Author: PublicAuthor{ID: "111111111", Name: "A", ScreenName: "a"}, HasVideo: true,
		Video:  &PublicVideo{Provider: "x"},
		Videos: []PublicVideoMetadata{{Provider: "x"}, {Provider: "x"}},
		Quote:  &PublicQuotedPost{ID: "2234567890", Text: "quote", Author: PublicAuthor{ID: "222222222", Name: "Q", ScreenName: "q"}, HasVideo: true, Video: &PublicVideo{Provider: "x"}, Videos: []PublicVideoMetadata{{Provider: "x"}}},
		privateVideoSources: privateVideoSources{Version: 1,
			Main:  []privateVideoSource{{URL: "https://video.example/main-0.mp4"}, {URL: "https://video.example/main-1.mp4"}},
			Quote: []privateVideoSource{{URL: "https://video.example/quote-0.mp4"}},
		},
	}
	if _, err := s.CompleteReady(context.Background(), *l, post, now); err != nil {
		t.Fatal(err)
	}
	entry, err := s.ReadPublic(context.Background(), l.PostID)
	if err != nil || entry == nil || entry.Post == nil || entry.PlaybackToken == "" {
		t.Fatalf("ready entry/capability = %#v, %v", entry, err)
	}
	if !entry.Post.Videos[0].PlaybackAvailable || !entry.Post.Videos[1].PlaybackAvailable || !entry.Post.Quote.Videos[0].PlaybackAvailable {
		t.Fatalf("video availability did not preserve positions: %#v / %#v", entry.Post.Videos, entry.Post.Quote.Videos)
	}
	for _, tc := range []struct {
		target string
		index  int
		want   string
	}{
		{"main", 1, "https://video.example/main-1.mp4"},
		{"quote", 0, "https://video.example/quote-0.mp4"},
	} {
		got, err := s.ResolveNativeVideoSource(context.Background(), l.PostID, entry.PlaybackToken, tc.target, tc.index, now)
		if err != nil || got != tc.want {
			t.Fatalf("ResolveNativeVideoSource(%s,%d) = %q, %v; want %q", tc.target, tc.index, got, err, tc.want)
		}
	}
	if _, err := s.ResolveNativeVideoSource(context.Background(), l.PostID, strings.Repeat("0", 32), "main", 0, now); err == nil {
		t.Fatal("accepted mismatched playback capability")
	}
	if _, err := s.ResolveNativeVideoSource(context.Background(), l.PostID, entry.PlaybackToken, "main", 4, now); err == nil {
		t.Fatal("accepted out-of-range video index")
	}
	if _, err := s.ResolveNativeVideoSource(context.Background(), l.PostID, entry.PlaybackToken, "quote", 1, now); err == nil {
		t.Fatal("accepted out-of-range quote video index")
	}
	if _, err := s.ResolveNativeVideoSource(context.Background(), l.PostID, entry.PlaybackToken, "main", 0, now.Add(time.Hour)); err == nil {
		t.Fatal("accepted expired cache capability")
	}
	publicEntry := publicEntryForMode(entry, "note1", "nativeProxy")
	if len(publicEntry.Post.Videos) != 2 || len(publicEntry.Post.Quote.Videos) != 1 || publicEntry.Post.Videos[0].PlaybackURL == "" || publicEntry.Post.Videos[1].PlaybackURL == "" || publicEntry.Post.Quote.Videos[0].PlaybackURL == "" {
		t.Fatalf("same-origin playback URLs missing: %#v", publicEntry.Post)
	}
	raw, err := json.Marshal(publicEntry)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"video.example", "_fxVideoSources", `"playbackToken"`} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("private source or standalone token leaked: %q in %s", secret, raw)
		}
	}
	var normalized string
	if err := s.db.QueryRow(`SELECT payload::text FROM x_post WHERE post_id='1234567890'`).Scan(&normalized); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(normalized, "video.example") || strings.Contains(normalized, "_fxVideoSources") {
		t.Fatalf("private video source entered normalized X post: %s", normalized)
	}
}

func TestVideoProxyLimiterDoesNotResetWindowForOutOfOrderTimestamp(t *testing.T) {
	limiter := newVideoProxyLimiter(3, 3)
	base := time.Date(2026, time.November, 14, 10, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{base.Add(time.Minute), base, base.Add(time.Minute)} {
		if !limiter.Allow("same-user", at) {
			t.Fatalf("request at %s was rejected before quota exhausted", at)
		}
	}
	if limiter.Allow("same-user", base.Add(time.Minute)) {
		t.Fatal("out-of-order timestamp reset the user's current window")
	}
	if limiter.Allow("other-user", base.Add(time.Minute)) {
		t.Fatal("out-of-order timestamp reset the global window")
	}
}
