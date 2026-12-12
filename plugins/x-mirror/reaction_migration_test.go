package xmirror

import (
	"context"
	"testing"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// migration 7 は、:name: で保存したローカルのカスタム絵文字のリアクションを
// 本体と同じ :name@.: に揃える (#92)。Unicode 絵文字と、既に揃った行は変えない。
func TestMigrationNormalizesLegacyCustomReactions(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	storage := plugintest.New(t).WithName("x-mirror").WithDB(db).Context().Storage()
	if err := storage.Migrate(ctx, migrations[:6]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO xm_post (post_id, owner_id, payload, posted_at, fetched_at, in_timeline) VALUES ('1001', '9', '{}', now(), now(), true)`); err != nil {
		t.Fatal(err)
	}
	for user, r := range map[string]string{"u1": ":blob:", "u2": ":blob@.:", "u3": "👍", "u4": ":a_b-c+d:"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO xm_reaction (post_id, user_id, reaction, created_at) VALUES ('1001', $1, $2, now())`, user, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"u1": ":blob@.:", "u2": ":blob@.:", "u3": "👍", "u4": ":a_b-c+d@.:"}
	rows, err := db.QueryContext(ctx, `SELECT user_id, reaction FROM xm_reaction`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	got := map[string]string{}
	for rows.Next() {
		var u, r string
		if err := rows.Scan(&u, &r); err != nil {
			t.Fatal(err)
		}
		got[u] = r
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %v", got)
	}
	for u, r := range want {
		if got[u] != r {
			t.Errorf("%s: %q, want %q", u, got[u], r)
		}
	}
}
