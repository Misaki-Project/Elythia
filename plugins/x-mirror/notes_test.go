package xmirror

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestLinkedPosts(t *testing.T) {
	cases := []struct {
		text     string
		ids      []string
		onlyLink bool
	}{
		{"https://x.com/alice/status/1001", []string{"1001"}, true},
		{"  https://twitter.com/alice/status/1001?s=20\n", []string{"1001"}, true},
		{"これ見て https://x.com/alice/status/1001", []string{"1001"}, false},
		{"https://example.com/a https://x.com/alice/status/1001", []string{"1001"}, false},
		{"「https://x.com/alice/status/1001」", []string{"1001"}, false},
		{"見て https://x.com/alice/status/1001。", []string{"1001"}, false},
		{"https://x.com/alice/status/1001.", []string{"1001"}, false},
		{"(https://x.com/alice/status/1001)", []string{"1001"}, false},
		// 2つ以上のポストへのリンクは、それぞれに記録する。同じポストは1回 (#102)。
		{"https://x.com/alice/status/1001 https://x.com/bob/status/900", []string{"1001", "900"}, false},
		{"https://x.com/alice/status/1001 https://x.com/alice/status/1001", []string{"1001"}, false},
		{"https://x.com/alice/status/1001\nhttps://twitter.com/alice/status/1001?s=20", []string{"1001"}, false},
		{"https://x.com/alice", nil, false},
		{"リンクなし", nil, false},
		{"", nil, false},
	}
	for _, tc := range cases {
		ids, only := linkedPosts(tc.text)
		if !reflect.DeepEqual(ids, tc.ids) || only != tc.onlyLink {
			t.Errorf("linkedPosts(%q) = %v, %v; want %v, %v", tc.text, ids, only, tc.ids, tc.onlyLink)
		}
	}
}

func noteEventsFor(t *testing.T, e routeEnv) plugin.NoteEventsRegistration {
	t.Helper()
	reg, err := noteEvents(e.h.Context())
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// 普通に書いたノートも、Xのポストへのリンクを含めばポストへの反応として記録する
// (#93)。リンクだけならリノート、ほかに本文があれば引用。公開範囲によらず記録し、
// 数えるのはパブリック・ホーム・フォロワー限定 (ダイレクトは数えない) (#102)。
// 2つのポストへのリンクは両方に記録し、消したら両方から外す。まだ保存していない
// ポストへのリンクも記録し、保存したときに数と一覧に出る。
func TestNoteEventsRecordLinkedNotes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	reg := noteEventsFor(t, e)
	ctx := context.Background()
	for _, n := range []plugin.NoteEvent{
		{ID: "n1", UserID: "u1", Text: "https://x.com/alice/status/1001", Visibility: "public"},
		{ID: "n2", UserID: "u2", Text: "これ見て https://x.com/alice/status/1001", Visibility: "home"},
		{ID: "n3", UserID: "u3", Text: "https://x.com/alice/status/1001", Visibility: "specified"},
		{ID: "n4", UserID: "u3", Text: "これ https://x.com/alice/status/1001", Visibility: "followers"},
		{ID: "n5", UserID: "u1", Text: "両方 https://x.com/alice/status/1001 https://x.com/bob/status/900", Visibility: "public"},
		{ID: "n6", UserID: "u1", Text: "https://x.com/alice/status/4242", Visibility: "public"},
		{ID: "n7", UserID: "u1", Text: "ただの本文", Visibility: "public"},
		// 反応したノートを本体でリノート・引用しても、ポストへの反応には数えない。
		// 数えるのは、Xのリンクを本文に含むノートだけ。
		{ID: "n8", UserID: "u2", RenoteID: "n2", Visibility: "public"},
		{ID: "n9", UserID: "u2", Text: "いいね", RenoteID: "n2", Visibility: "public"},
	} {
		if err := reg.Created(ctx, n); err != nil {
			t.Fatalf("%s: %v", n.ID, err)
		}
	}
	recorded := func(postID string) map[string]string {
		out := map[string]string{}
		for _, kind := range []string{"quote", "renote"} {
			rows, err := e.store.LocalQuotePage(ctx, postID, kind, "", 20)
			if err != nil {
				t.Fatal(err)
			}
			for _, q := range rows {
				out[q.NoteID] = q.Kind + "/" + q.Visibility
			}
		}
		return out
	}
	want := map[string]string{"n1": "renote/public", "n2": "quote/home", "n3": "renote/specified", "n4": "quote/followers", "n5": "quote/public"}
	if got := recorded("1001"); !reflect.DeepEqual(got, want) {
		t.Fatalf("recorded for 1001 = %v", got)
	}
	if got := recorded("900"); !reflect.DeepEqual(got, map[string]string{"n5": "quote/public"}) {
		t.Fatalf("recorded for 900 = %v", got)
	}
	// まだ保存していないポストへのリンクも記録する。保存したときに反応が揃っている。
	if got := recorded("4242"); !reflect.DeepEqual(got, map[string]string{"n6": "renote/public"}) {
		t.Fatalf("a link to an unsaved post = %v", got)
	}
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "4242", time.Now()), false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if counts, err := e.store.LocalQuoteCounts(ctx, "4242"); err != nil || counts["renote"] != 1 {
		t.Fatalf("counts after saving = %v, %v", counts, err)
	}
	rs, err := e.store.Reactions(ctx, "u1", []string{"1001", "900"})
	if err != nil || rs["1001"].Quotes != 4 || rs["900"].Quotes != 1 {
		t.Fatalf("reactions = %+v / %+v, %v", rs["1001"], rs["900"], err)
	}
	if counts, err := e.store.LocalQuoteCounts(ctx, "1001"); err != nil || counts["quote"] != 3 || counts["renote"] != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}

	if err := reg.Deleted(ctx, []string{"n5", "n1"}); err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.store.Reactions(ctx, "u1", []string{"1001", "900"}); rs["1001"].Quotes != 2 || rs["900"].Quotes != 0 {
		t.Fatalf("after delete = %+v / %+v", rs["1001"], rs["900"])
	}
}

// リノートの公開範囲と localOnly は、画面が本体の決め方で決めたものをそのまま使う (#93)。
func TestRenotePassesVisibilityAndLocalOnly(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	e.call(t, "POST /renote", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","visibility":"home","localOnly":true}`})
	if n := e.api.notes[0]; n["visibility"] != "home" || n["localOnly"] != true {
		t.Fatalf("note = %v", n)
	}
	// フォロワー限定のリノートも記録し、数に入れる (#102)。
	e.call(t, "POST /renote", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","visibility":"followers"}`})
	rows, err := e.store.LocalQuotePage(context.Background(), "1001", "renote", "", 20)
	if err != nil || len(rows) != 2 || rows[0].Visibility != "followers" || rows[1].Visibility != "home" {
		t.Fatalf("recorded renotes = %+v, %v", rows, err)
	}
	// 記録するのは頼んだ公開範囲ではなく、本体が作ったノートの公開範囲。
	e.call(t, "POST /renote", plugintest.Request{UserID: "quiet", Body: `{"postId":"1001","visibility":"public"}`})
	rows, err = e.store.LocalQuotePage(context.Background(), "1001", "renote", "", 20)
	if err != nil || len(rows) != 3 || rows[0].Visibility != "home" {
		t.Fatalf("renote of a silenced user = %+v, %v", rows, err)
	}
}

// タイムラインでは、保存済みの返信元を本体のノートと同じく上に出すために返す (#94)。
// 見られない返信元は返さない(モデレーターには返す)。
func TestTimelineAttachesStoredReplyParent(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	byID := func(req plugintest.Request) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, p := range e.call(t, "POST /timeline", req)["posts"].([]any) {
			m := p.(map[string]any)
			out[m["id"].(string)] = m
		}
		return out
	}
	posts := byID(plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})
	parent, _ := posts["1001"]["replyTo"].(map[string]any)
	if parent == nil || parent["id"] != "900" || parent["replyTo"] != nil {
		t.Fatalf("replyTo of 1001 = %v", posts["1001"]["replyTo"])
	}
	if posts["900"]["replyTo"] != nil {
		t.Fatalf("a post without a reply target got one: %v", posts["900"]["replyTo"])
	}

	if _, err := e.store.db.ExecContext(context.Background(), `UPDATE xm_post SET state = 'hidden' WHERE post_id = '900'`); err != nil {
		t.Fatal(err)
	}
	if got := byID(plugintest.Request{UserID: "u1", Body: `{"scope":"all"}`})["1001"]["replyTo"]; got != nil {
		t.Fatalf("a hidden parent was shown: %v", got)
	}
	if got := byID(plugintest.Request{UserID: "mod", Moderator: true, Body: `{"scope":"all"}`})["1001"]["replyTo"]; got == nil {
		t.Fatal("a moderator did not see the hidden parent")
	}
}

// 詳細の反応の一覧は、新しい順に、見ている人が見られるノートだけを返す (#102)。
// 見られない公開範囲のノート (本体が伏せて返すもの) は飛ばし、
// 消えたノートは記録からも消す。続きは untilId で読む。
func TestLocalQuotesListsVisibleNotesNewestFirst(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	// 末尾の文字で、本体の答え方が変わる (helpers_test.go の notes/show)。
	for _, id := range []string{"n01", "n02p", "n03", "n04g", "n05s", "n06", "n07", "n08p", "n09"} {
		if err := e.store.RecordLocalQuote(ctx, id, "1001", "u1", "quote", "public", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.store.RecordLocalQuote(ctx, "n10", "1001", "u1", "renote", "public", at); err != nil {
		t.Fatal(err)
	}
	page := func(req plugintest.Request) ([]string, string, bool) {
		got := e.call(t, "POST /local-quotes", req)
		var ids []string
		for _, n := range got["notes"].([]any) {
			ids = append(ids, n.(map[string]any)["id"].(string))
		}
		return ids, got["untilId"].(string), got["more"].(bool)
	}

	ids, until, more := page(plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"quote","limit":3}`})
	if !reflect.DeepEqual(ids, []string{"n09", "n07", "n06"}) || until != "n06" || !more {
		t.Fatalf("first page = %v %q %v", ids, until, more)
	}
	ids, until, more = page(plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"quote","limit":3,"untilId":"` + until + `"}`})
	if !reflect.DeepEqual(ids, []string{"n05s", "n03", "n01"}) || until != "n01" {
		t.Fatalf("second page = %v %q %v", ids, until, more)
	}
	if ids, _, more = page(plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"quote","limit":3,"untilId":"n01"}`}); len(ids) != 0 || more {
		t.Fatalf("last page = %v %v", ids, more)
	}
	// 消えていたノートは記録から消え、数からも外れる。
	if counts, _ := e.store.LocalQuoteCounts(ctx, "1001"); counts["quote"] != 8 {
		t.Fatalf("counts after a gone note = %v", counts)
	}
	// 見ている人として読む。fan には、ほかの人には伏せられたノートが見え、断られたものは出ない。
	if ids, _, _ = page(plugintest.Request{UserID: "fan", Body: `{"postId":"1001","kind":"quote","limit":20}`}); !reflect.DeepEqual(ids, []string{"n09", "n08p", "n07", "n06", "n03", "n02p", "n01"}) {
		t.Fatalf("fan sees %v", ids)
	}
	// 断られただけのノートや伏せられたノートの記録は消さない。
	if counts, _ := e.store.LocalQuoteCounts(ctx, "1001"); counts["quote"] != 8 {
		t.Fatalf("counts after reading as fan = %v", counts)
	}
	for _, shown := range e.api.shown {
		if !strings.HasPrefix(shown, "fan:") && !strings.HasPrefix(shown, "u1:") && !strings.HasPrefix(shown, "mod:") {
			t.Fatalf("a note was read as someone else: %s", shown)
		}
	}
	_, err := e.do(t, "POST /local-quotes", plugintest.Request{Body: `{"postId":"1001","kind":"quote","limit":5}`})
	wantStatus(t, err, http.StatusUnauthorized)
	if ids, _, _ = page(plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"renote","limit":5}`}); !reflect.DeepEqual(ids, []string{"n10"}) {
		t.Fatalf("renotes = %v", ids)
	}
	// ulid の ID (大文字) も続きの起点にできる。
	if ids, _, _ = page(plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"quote","limit":5,"untilId":"01JF0Z"}`}); len(ids) != 0 {
		t.Fatalf("notes before an uppercase cursor = %v", ids)
	}

	// 非表示のポストの反応はモデレーターにだけ返し、ほかの人には無いポストと同じに答える。
	if _, err := e.store.db.ExecContext(ctx, `UPDATE xm_post SET state = 'hidden' WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /local-quotes", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"renote","limit":5}`})
	wantStatus(t, err, http.StatusNotFound)
	if ids, _, _ = page(plugintest.Request{UserID: "mod", Moderator: true, Body: `{"postId":"1001","kind":"renote","limit":5}`}); !reflect.DeepEqual(ids, []string{"n10"}) {
		t.Fatalf("a moderator sees %v", ids)
	}
	_, err = e.do(t, "POST /local-quotes", plugintest.Request{UserID: "u1", Body: `{"postId":"4242","kind":"quote","limit":5}`})
	wantStatus(t, err, http.StatusNotFound)
	if _, err := e.store.db.ExecContext(ctx, `UPDATE xm_post SET state = 'visible' WHERE post_id = '1001'`); err != nil {
		t.Fatal(err)
	}

	// 本体が失敗したら、記録を残して失敗を返す。
	if err := e.store.RecordLocalQuote(ctx, "n11b", "1001", "u1", "quote", "public", at); err != nil {
		t.Fatal(err)
	}
	if _, err = e.do(t, "POST /local-quotes", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"quote","limit":5}`}); err == nil {
		t.Fatal("a failed read was reported as success")
	}
	for _, bad := range []string{
		`{"postId":"1001","kind":"quote","limit":0}`,
		`{"postId":"1001","kind":"quote","limit":21}`,
		`{"postId":"1001","kind":"other","limit":5}`,
		`{"postId":"1001","kind":"quote","limit":5,"untilId":"A/B"}`,
		`{"postId":"x","kind":"quote","limit":5}`,
	} {
		_, err = e.do(t, "POST /local-quotes", plugintest.Request{UserID: "u1", Body: bad})
		wantStatus(t, err, http.StatusBadRequest)
	}
}

// 見ている人に見えないノートが続いても、1回で読むのは maxQuoteScan 件までにして、
// 続きを返す。
func TestLocalQuotesStopsScanningAtTheBound(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for i := range maxQuoteScan + 5 {
		if err := e.store.RecordLocalQuote(ctx, fmt.Sprintf("n%04dp", i), "1001", "u1", "quote", "followers", at); err != nil {
			t.Fatal(err)
		}
	}
	got := e.call(t, "POST /local-quotes", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","kind":"quote","limit":5}`})
	if len(got["notes"].([]any)) != 0 || got["more"] != true || len(e.api.shown) != maxQuoteScan {
		t.Fatalf("got %v after %d reads", got, len(e.api.shown))
	}
}
