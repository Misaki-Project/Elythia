package xmirror

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestAdminUserSubscriptionsAndHistory(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	ctx := context.Background()
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	approvedAccount(t, e.store, "alice", nil, "u1")
	approvedAccount(t, e.store, "bob", nil, "u2")
	// 承認制のまま購読すると承認待ちで入る。
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u1", Body: `{"handle":"zed"}`})
	e.call(t, "POST /admin/review", mod(`{"xUserId":"`+xid("zed")+`","approve":false}`))
	e.call(t, "POST /unsubscribe", plugintest.Request{UserID: "u1", Body: `{"xUserId":"` + xid("zed") + `"}`})
	e.call(t, "POST /unsubscribe", plugintest.Request{UserID: "u1", Body: `{"xUserId":"` + xid("zed") + `"}`}) // 無い購読の解除は残さない
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u1", Body: `{"handle":"bob"}`})
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u1", Body: `{"handle":"bob"}`}) // 同じ購読は2回残さない
	e.call(t, "POST /admin/account/subscribers/remove", mod(`{"xUserId":"`+xid("alice")+`","userId":"u1"}`))
	// 他の人の操作は u1 の履歴に入らない。審査は購読者全員に残る。
	e.call(t, "POST /unsubscribe", plugintest.Request{UserID: "u2", Body: `{"xUserId":"` + xid("bob") + `"}`})

	got := e.call(t, "POST /admin/user/subscriptions", mod(`{"userId":"u1"}`))
	subs := got["subscriptions"].([]any)
	if len(subs) != 1 || subs[0].(map[string]any)["handle"] != "bob" || subs[0].(map[string]any)["status"] != "approved" || subs[0].(map[string]any)["subscribedAt"] == nil {
		t.Fatalf("subscriptions = %v", subs)
	}

	type line struct{ handle, action, status, actor string }
	read := func(body string) ([]line, []string) {
		got := e.call(t, "POST /admin/user/subscription-log", mod(body))
		var out []line
		var ids []string
		for _, raw := range got["entries"].([]any) {
			m := raw.(map[string]any)
			status, _ := m["status"].(string)
			out = append(out, line{m["handle"].(string), m["action"].(string), status, m["actor"].(string)})
			ids = append(ids, m["id"].(string))
		}
		return out, ids
	}
	all, ids := read(`{"userId":"u1"}`)
	want := []line{
		{"alice", "removed", "", "mod"},
		{"bob", "subscribe", "approved", "u1"},
		{"zed", "unsubscribe", "", "u1"},
		{"zed", "rejected", "", "mod"},
		{"zed", "subscribe", "pending", "u1"},
		{"alice", "subscribe", "approved", "u1"},
	}
	if !slices.Equal(all, want) {
		t.Fatalf("history = %v, want %v", all, want)
	}
	// 古い方へページを分けて読める。
	first, firstIDs := read(`{"userId":"u1","limit":4}`)
	rest, _ := read(fmt.Sprintf(`{"userId":"u1","untilId":%q,"limit":4}`, firstIDs[3]))
	if !slices.Equal(append(first, rest...), want) || firstIDs[0] != ids[0] {
		t.Fatalf("pages = %v + %v", first, rest)
	}
	// 種類で絞れる。
	if only, _ := read(`{"userId":"u1","action":"subscribe"}`); len(only) != 3 || only[0].handle != "bob" || only[2].handle != "alice" {
		t.Fatalf("subscribe only = %v", only)
	}
	if only, _ := read(`{"userId":"u1","action":"rejected"}`); len(only) != 1 || only[0].handle != "zed" {
		t.Fatalf("rejected only = %v", only)
	}
	if u2, _ := read(`{"userId":"u2"}`); len(u2) != 2 || u2[0].action != "unsubscribe" {
		t.Fatalf("u2 history = %v", u2)
	}
	if err := e.store.Unsubscribe(ctx, "nobody", xid("alice"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if nobody, _ := read(`{"userId":"nobody"}`); len(nobody) != 0 {
		t.Fatalf("a missing subscription was recorded: %v", nobody)
	}
	for path, bads := range map[string][]string{
		"POST /admin/user/subscriptions":    {`{}`, `{"userId":"a-b"}`, `{"userId":"u1","x":1}`},
		"POST /admin/user/subscription-log": {`{}`, `{"userId":"u1","limit":0}`, `{"userId":"u1","limit":101}`, `{"userId":"u1","untilId":"-1"}`, `{"userId":"u1","action":"other"}`},
	} {
		for _, bad := range bads {
			_, err := e.do(t, path, mod(bad))
			wantStatus(t, err, http.StatusBadRequest)
		}
		_, err := e.do(t, path, plugintest.Request{UserID: "u1", Body: `{"userId":"u1"}`})
		wantStatus(t, err, http.StatusForbidden)
	}
}

// migration 11 は、それまでの購読を、始めた日時の「購読した」として履歴に入れる。
func TestMigrationSeedsSubscriptionLog(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	storage := plugintest.New(t).WithName("x-mirror").WithDB(db).Context().Storage()
	if err := storage.Migrate(ctx, migrations[:10]); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO xm_account (x_user_id, handle, status, requested_by, created_at) VALUES ('11', 'alice', 'approved', 'u1', '2026-01-01Z')`,
		`INSERT INTO xm_subscription (user_id, x_user_id, created_at) VALUES ('u1', '11', '2026-01-02Z'), ('u2', '11', '2026-01-03Z')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.Migrate(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	s := newStore(db)
	got, err := s.SubscriptionLog(ctx, "u2", "", 0, 10)
	if err != nil || len(got) != 1 || got[0].Handle != "alice" || got[0].Action != "subscribe" || got[0].Actor != "u2" || got[0].At.Year() != 2026 || got[0].At.Day() != 3 {
		t.Fatalf("seeded = %+v, %v", got, err)
	}
}
