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

func TestAdminApprovedAccountsSortAndPage(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { v := now.Add(time.Duration(-h) * time.Hour); return &v }
	// alice: 購読者2・ポスト2・最新1時間前・取得2時間前
	// bob:   購読者1・ポスト1・最新5時間前・未取得・エラー
	// carol: 購読者3・ポスト無し・取得1時間前・取りこぼし
	approvedAccount(t, e.store, "alice", at(2), "u1", "u2")
	approvedAccount(t, e.store, "bob", nil, "u3")
	approvedAccount(t, e.store, "carol", at(1), "u4", "u5", "u6")
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u1", Body: `{"handle":"zed"}`})
	if _, err := e.store.db.Exec(`UPDATE xm_account SET status = 'pending' WHERE handle = 'zed'`); err != nil {
		t.Fatal(err)
	}
	for i, h := range []string{"alice", "bob", "carol"} {
		if _, err := e.store.db.Exec(`UPDATE xm_account SET reviewed_at = $2 WHERE handle = $1`, h, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.store.db.Exec(`UPDATE xm_account SET last_error = 'upstream_5xx' WHERE handle = 'bob'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.db.Exec(`UPDATE xm_account SET gap_detected_at = $1 WHERE handle = 'carol'`, now); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		handle, id string
		ago        int
	}{{"alice", "1001", 1}, {"alice", "1002", 3}, {"bob", "2001", 5}} {
		if err := e.store.SavePost(ctx, xid(p.handle), testPost(p.handle, p.id, now.Add(time.Duration(-p.ago)*time.Hour)), true, now); err != nil {
			t.Fatal(err)
		}
	}
	list := func(body string) (handles []string, total any, rows []map[string]any) {
		got := e.call(t, "POST /admin/accounts/approved", plugintest.Request{UserID: "mod", Moderator: true, Body: body})
		for _, a := range got["accounts"].([]any) {
			row := a.(map[string]any)
			handles = append(handles, row["handle"].(string))
			rows = append(rows, row)
		}
		return handles, got["total"], rows
	}
	for _, c := range []struct {
		sort string
		desc bool
		want []string
	}{
		{"subscribers", true, []string{"carol", "alice", "bob"}},
		{"subscribers", false, []string{"bob", "alice", "carol"}},
		{"lastPolled", true, []string{"carol", "alice", "bob"}},
		{"lastPolled", false, []string{"bob", "alice", "carol"}},
		{"handle", false, []string{"alice", "bob", "carol"}},
		{"handle", true, []string{"carol", "bob", "alice"}},
		{"reviewed", true, []string{"carol", "bob", "alice"}},
		{"posts", true, []string{"alice", "bob", "carol"}},
		{"latestPost", true, []string{"alice", "bob", "carol"}},
		{"latestPost", false, []string{"carol", "bob", "alice"}},
	} {
		got, total, _ := list(fmt.Sprintf(`{"sort":%q,"desc":%t}`, c.sort, c.desc))
		if !slices.Equal(got, c.want) || total != float64(3) {
			t.Fatalf("%s desc=%t = %v (total %v), want %v", c.sort, c.desc, got, total, c.want)
		}
	}
	// エラーを先に出すと、エラーと取りこぼしのある bob と carol が先に来る。
	if got, _, _ := list(`{"sort":"error","desc":true}`); got[2] != "alice" {
		t.Fatalf("errors first = %v", got)
	}
	_, _, rows := list(`{"sort":"handle","desc":false}`)
	if rows[0]["posts"] != float64(2) || rows[0]["latestPostAt"] == nil || rows[0]["reviewedAt"] == nil || rows[2]["posts"] != nil || rows[2]["latestPostAt"] != nil {
		t.Fatalf("rows = %v", rows)
	}
	// 既定は承認した日時の新しい順。ページを分けても、全部が1回ずつ出る。
	var paged []string
	for offset := 0; ; offset += 2 {
		got, total, _ := list(fmt.Sprintf(`{"offset":%d,"limit":2}`, offset))
		if total != float64(3) {
			t.Fatalf("total on page %d = %v", offset, total)
		}
		if len(got) == 0 {
			break
		}
		paged = append(paged, got...)
	}
	if !slices.Equal(paged, []string{"carol", "bob", "alice"}) {
		t.Fatalf("pages = %v", paged)
	}
	for _, bad := range []string{`{"sort":"a.handle; DROP TABLE xm_post"}`, `{"offset":-1}`, `{"limit":0}`, `{"limit":101}`, `{"extra":1}`} {
		_, err := e.do(t, "POST /admin/accounts/approved", plugintest.Request{UserID: "mod", Moderator: true, Body: bad})
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err := e.do(t, "POST /admin/accounts/approved", plugintest.Request{UserID: "u1", Body: `{}`})
	wantStatus(t, err, http.StatusForbidden)
}

func TestAdminPendingAccountsSortAndPage(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	approvedAccount(t, e.store, "done", nil, "u1")
	// 申請の順: zed → yui → amy。購読希望: zed 1人、yui 3人、amy 2人。
	for i, sub := range []struct {
		handle string
		users  []string
	}{{"zed", []string{"u1"}}, {"yui", []string{"u2", "u3", "u4"}}, {"amy", []string{"u5", "u6"}}} {
		if _, err := e.store.db.Exec(`INSERT INTO xm_account (x_user_id, handle, status, requested_by, created_at) VALUES ($1, $2, 'pending', $3, $4)`,
			xid(sub.handle), sub.handle, sub.users[0], now.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
		for _, u := range sub.users {
			if _, err := e.store.db.Exec(`INSERT INTO xm_subscription (user_id, x_user_id, created_at) VALUES ($1, $2, $3)`, u, xid(sub.handle), now); err != nil {
				t.Fatal(err)
			}
		}
	}
	list := func(body string) ([]string, any) {
		got := e.call(t, "POST /admin/accounts/pending", plugintest.Request{UserID: "mod", Moderator: true, Body: body})
		var handles []string
		for _, a := range got["accounts"].([]any) {
			handles = append(handles, a.(map[string]any)["handle"].(string))
		}
		return handles, got["total"]
	}
	for body, want := range map[string][]string{
		`{}`:                                 {"zed", "yui", "amy"},
		`{"sort":"requested","desc":true}`:   {"amy", "yui", "zed"},
		`{"sort":"subscribers","desc":true}`: {"yui", "amy", "zed"},
		`{"sort":"handle"}`:                  {"amy", "yui", "zed"},
	} {
		if got, total := list(body); !slices.Equal(got, want) || total != float64(3) {
			t.Fatalf("%s = %v (total %v), want %v", body, got, total, want)
		}
	}
	if got, total := list(`{"offset":2,"limit":2}`); !slices.Equal(got, []string{"amy"}) || total != float64(3) {
		t.Fatalf("second page = %v (total %v)", got, total)
	}
	// 購読中の一覧だけの並べ替えは、承認待ちでは受けない。逆も同じ。
	for _, bad := range []string{`{"sort":"posts"}`, `{"sort":"lastPolled"}`, `{"limit":0}`} {
		_, err := e.do(t, "POST /admin/accounts/pending", plugintest.Request{UserID: "mod", Moderator: true, Body: bad})
		wantStatus(t, err, http.StatusBadRequest)
	}
	_, err := e.do(t, "POST /admin/accounts/approved", plugintest.Request{UserID: "mod", Moderator: true, Body: `{"sort":"requested"}`})
	wantStatus(t, err, http.StatusBadRequest)
	_, err = e.do(t, "POST /admin/accounts/pending", plugintest.Request{UserID: "u1", Body: `{}`})
	wantStatus(t, err, http.StatusForbidden)
}
