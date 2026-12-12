package fxtwitterpreview

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

func TestDeletePreviewReadsWhatIsAboutToBeDeleted(t *testing.T) {
	db := migratedDB(t)
	s := newStore(db, config{})
	ctx := context.Background()
	now := time.Now().UTC()

	cached := PublicPost{ID: "111", Text: "公開キャッシュの本文", Author: PublicAuthor{Name: "A", ScreenName: "a"},
		Images: []PublicImage{{}, {}}, Videos: []PublicVideoMetadata{{Provider: "x"}}}
	payload, err := json.Marshal(cached)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO public_post_cache (post_id, state, payload, fetched_at, next_fetch_at)
		VALUES ('111', 'ready', $1, $2, $2)`, payload, now); err != nil {
		t.Fatal(err)
	}
	var older, newer int64
	for _, row := range []struct {
		post, body string
		at         time.Time
		id         *int64
	}{
		{"111", "監査の本文", now, nil},
		{"222", "古い版", now.Add(-time.Hour), &older},
		{"222", "新しい版", now, &newer},
	} {
		var id int64
		if err := db.QueryRow(`INSERT INTO audit_body_snapshot (post_id, body, content_hash, observed_at)
			VALUES ($1, $2, $2, $3) RETURNING id`, row.post, row.body, row.at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if row.id != nil {
			*row.id = id
		}
	}

	cases := []struct {
		name     string
		postID   string
		snapshot *int64
		want     *plugin.ModerationLogPreview
	}{
		{"public cache wins and knows the media", "111", nil, &plugin.ModerationLogPreview{Text: "公開キャッシュの本文", MediaCount: 3}},
		{"without a public cache the newest audit body is used", "222", nil, &plugin.ModerationLogPreview{Text: "新しい版", MediaCount: plugin.ModerationLogMediaUnknown}},
		{"a snapshot gives its own body", "", &older, &plugin.ModerationLogPreview{Text: "古い版", MediaCount: plugin.ModerationLogMediaUnknown}},
		{"a snapshot of the named post", "222", &newer, &plugin.ModerationLogPreview{Text: "新しい版", MediaCount: plugin.ModerationLogMediaUnknown}},
		{"a snapshot of another post is not read", "111", &older, nil},
		{"nothing stored", "333", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := s.DeletePreview(ctx, c.postID, c.snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Errorf("DeletePreview = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestPublicMediaCount(t *testing.T) {
	cases := []struct {
		name string
		post PublicPost
		want int
	}{
		{"none", PublicPost{}, 0},
		{"photos", PublicPost{Images: []PublicImage{{}, {}}}, 2},
		{"every video is counted", PublicPost{Images: []PublicImage{{}}, Videos: []PublicVideoMetadata{{}, {}}}, 3},
		{"old cache with only hasVideo", PublicPost{HasVideo: true}, 1},
		{"old cache with only video", PublicPost{Video: &PublicVideo{}}, 1},
		{"videos list is not counted twice", PublicPost{HasVideo: true, Videos: []PublicVideoMetadata{{}}}, 1},
	}
	for _, c := range cases {
		if got := publicMediaCount(&c.post); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
