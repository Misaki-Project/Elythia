// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"testing"
	"time"
)

func insertLegacyVideoCache(t *testing.T, s *store, postID, payload string, now time.Time) {
	t.Helper()
	_, err := s.db.Exec(`
		INSERT INTO public_post_cache (post_id, state, payload, fetched_at, next_fetch_at, last_success_payload, last_success_at)
		VALUES ($1, 'ready', $2::jsonb, $3, $4, $2::jsonb, $3)
	`, postID, payload, now, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeMetadataRefreshSupportsQuoteOnlyAndPreservesTrustedStaleOnBudgetedFailure(t *testing.T) {
	s, now := testStore(t)
	s.cfg.VideoPlaybackMode = "nativeProxy"
	insertLegacyVideoCache(t, s, "1234567890", `{"hasVideo":false,"quote":{"hasVideo":true,"videos":[{"provider":"x"}]}}`, now)
	insertLegacyVideoCache(t, s, "2234567890", `{"hasVideo":false,"quote":{"hasVideo":true,"videos":[{"provider":"x"}]}}`, now)
	insertLegacyVideoCache(t, s, "3234567890", `{"hasVideo":false,"quote":{"hasVideo":true,"videos":[{"provider":"youtube"}]}}`, now)
	for _, id := range []string{"1234567890", "2234567890"} {
		needs, err := s.NeedsNativeVideoMetadata(context.Background(), id)
		if err != nil || !needs {
			t.Fatalf("quote-only native metadata need for %s = %v, %v", id, needs, err)
		}
	}
	if needs, err := s.NeedsNativeVideoMetadata(context.Background(), "3234567890"); err != nil || needs {
		t.Fatalf("YouTube-only quote incorrectly required native metadata: %v, %v", needs, err)
	}
	limits := coldFetchBudget{PerHour: 1, PerDay: 1}
	lease, err := s.AcquireNativeMetadataRefreshWithBudget(context.Background(), "1234567890", "refresh-user", limits, now)
	if err != nil || lease == nil {
		t.Fatalf("quote-only refresh lease = %#v, %v", lease, err)
	}
	if _, err := s.AcquireNativeMetadataRefreshWithBudget(context.Background(), "2234567890", "refresh-user", limits, now); err != errRateLimited {
		t.Fatalf("second refresh did not enforce checked budget: %v", err)
	}
	if _, err := s.CompleteUnavailable(context.Background(), *lease, "network", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	entry, err := s.ReadPublic(context.Background(), "1234567890")
	if err != nil || entry == nil || !entry.Stale || entry.Post == nil || entry.Post.Quote == nil {
		t.Fatalf("trusted stale quote was not retained after transient refresh failure: %#v, %v", entry, err)
	}
}
