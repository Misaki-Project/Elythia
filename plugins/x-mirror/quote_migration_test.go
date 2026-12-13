package xmirror

import (
	"context"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// migration 8 は、反応の記録をノートとポストの組で1行にし、公開範囲を持たせる
// (#102)。これまでの行はパブリックとして引き継ぎ、同じノートを別のポストにも
// 記録できるようになる。
func TestMigrationKeepsLocalQuotesAsPublic(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	storage := plugintest.New(t).WithName("x-mirror").WithDB(db).Context().Storage()
	if err := storage.Migrate(ctx, migrations[:7]); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1001", "900"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO xm_post (post_id, owner_id, payload, posted_at, fetched_at, in_timeline) VALUES ($1, '9', '{}', now(), now(), true)`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO xm_local_quote (note_id, post_id, user_id, kind, created_at) VALUES ('n1', '1001', 'u1', 'quote', now())`); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	s := newStore(db)
	if err := s.RecordLocalQuote(ctx, "n1", "900", "u1", "quote", "public", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, postID := range []string{"1001", "900"} {
		rows, err := s.LocalQuotePage(ctx, postID, "quote", "", 10)
		if err != nil || len(rows) != 1 || rows[0].NoteID != "n1" || rows[0].Visibility != "public" {
			t.Fatalf("%s: %+v, %v", postID, rows, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO xm_local_quote (note_id, post_id, user_id, kind, created_at) VALUES ('n2', '1001', 'u1', 'quote', now())`); err == nil {
		t.Fatal("a row without a visibility was accepted")
	}
}
