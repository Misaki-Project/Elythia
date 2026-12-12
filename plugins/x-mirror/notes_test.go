package xmirror

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestLinkedPost(t *testing.T) {
	cases := []struct {
		text     string
		id       string
		onlyLink bool
	}{
		{"https://x.com/alice/status/1001", "1001", true},
		{"  https://twitter.com/alice/status/1001?s=20\n", "1001", true},
		{"これ見て https://x.com/alice/status/1001", "1001", false},
		{"https://example.com/a https://x.com/alice/status/1001", "1001", false},
		{"「https://x.com/alice/status/1001」", "1001", false},
		{"見て https://x.com/alice/status/1001。", "1001", false},
		{"https://x.com/alice/status/1001.", "1001", false},
		{"(https://x.com/alice/status/1001)", "1001", false},
		{"https://x.com/alice", "", false},
		{"リンクなし", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		id, only := linkedPost(tc.text)
		if id != tc.id || only != tc.onlyLink {
			t.Errorf("linkedPost(%q) = %q, %v; want %q, %v", tc.text, id, only, tc.id, tc.onlyLink)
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

// 普通に書いたノートも、Xのポストへのリンクを含めばポストへの反応として数える (#93)。
// リンクだけならリノート、ほかに本文があれば引用。宛先を指定したノートと、
// 保存していないポストへのリンクは数えない。消したら数から外す。
func TestNoteEventsRecordLinkedNotes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	reg := noteEventsFor(t, e)
	ctx := context.Background()
	for _, n := range []plugin.NoteEvent{
		{ID: "n-renote", UserID: "u1", Text: "https://x.com/alice/status/1001", Visibility: "public"},
		{ID: "n-quote", UserID: "u2", Text: "これ見て https://x.com/alice/status/1001", Visibility: "home"},
		{ID: "n-dm", UserID: "u3", Text: "https://x.com/alice/status/1001", Visibility: "specified"},
		{ID: "n-followers", UserID: "u3", Text: "これ https://x.com/alice/status/1001", Visibility: "followers"},
		{ID: "n-unknown", UserID: "u1", Text: "https://x.com/alice/status/4242", Visibility: "public"},
		{ID: "n-plain", UserID: "u1", Text: "ただの本文", Visibility: "public"},
	} {
		if err := reg.Created(ctx, n); err != nil {
			t.Fatalf("%s: %v", n.ID, err)
		}
	}
	quotes, err := e.store.LocalQuotes(ctx, "1001", 100)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, q := range quotes {
		kinds[q.NoteID] = q.Kind
	}
	if len(kinds) != 2 || kinds["n-renote"] != "renote" || kinds["n-quote"] != "quote" {
		t.Fatalf("recorded = %v", kinds)
	}
	if other, err := e.store.LocalQuotes(ctx, "4242", 100); err != nil || len(other) != 0 {
		t.Fatalf("a link to an unsaved post was recorded: %v, %v", other, err)
	}
	rs, err := e.store.Reactions(ctx, "u1", []string{"1001"})
	if err != nil || rs["1001"].Quotes != 2 || !rs["1001"].Renoted {
		t.Fatalf("reactions = %+v, %v", rs["1001"], err)
	}
	if rs, _ := e.store.Reactions(ctx, "u2", []string{"1001"}); rs["1001"].Renoted {
		t.Fatal("a quote counted as the viewer's renote")
	}

	if err := reg.Deleted(ctx, []string{"n-renote"}); err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.store.Reactions(ctx, "u1", []string{"1001"}); rs["1001"].Quotes != 1 || rs["1001"].Renoted {
		t.Fatalf("after delete = %+v", rs["1001"])
	}
}

// リノート解除は、自分のリノートのノートを本体で消し、記録も消す。
func TestUnrenoteDeletesMyRenotes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	for _, q := range []struct{ note, user, kind string }{
		{"mine1", "u1", "renote"}, {"gone1", "u1", "renote"}, {"myquote", "u1", "quote"}, {"theirs", "u2", "renote"},
	} {
		if err := e.store.RecordLocalQuote(ctx, q.note, "1001", q.user, q.kind, time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	got := e.call(t, "POST /unrenote", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})
	if got["deleted"] != float64(2) && got["deleted"] != 2 {
		t.Fatalf("unrenote = %v", got)
	}
	if len(e.api.deleted) != 1 || e.api.deleted[0] != "mine1" {
		t.Fatalf("deleted notes = %v", e.api.deleted)
	}
	quotes, _ := e.store.LocalQuotes(ctx, "1001", 100)
	left := map[string]bool{}
	for _, q := range quotes {
		left[q.NoteID] = true
	}
	if len(left) != 2 || !left["myquote"] || !left["theirs"] {
		t.Fatalf("left = %v", left)
	}

	// 本体の削除が 400 以外で失敗したら、記録を残して失敗を返す。
	if err := e.store.RecordLocalQuote(ctx, "broken1", "1001", "u1", "renote", time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.do(t, "POST /unrenote", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`}); err == nil {
		t.Fatal("a failed delete was reported as success")
	}
	if notes, _ := e.store.MyRenotes(ctx, "u1", "1001"); len(notes) != 1 {
		t.Fatalf("records after a failed delete = %v", notes)
	}
	_, err := e.do(t, "POST /unrenote", plugintest.Request{UserID: "u1", Body: `{"postId":"x"}`})
	wantStatus(t, err, http.StatusBadRequest)
}

// リノートの公開範囲と localOnly は、画面が本体の決め方で決めたものをそのまま使う (#93)。
func TestRenotePassesVisibilityAndLocalOnly(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	e.call(t, "POST /renote", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","visibility":"home","localOnly":true}`})
	if n := e.api.notes[0]; n["visibility"] != "home" || n["localOnly"] != true {
		t.Fatalf("note = %v", n)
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

// 削除の知らせが届かなかったノートの記録は、詳細の画面が読めなかったノートを
// 知らせてきたときに本体に聞いて消す (#93)。消えたと分かったものだけを消し、聞け
// なかったものや別のポストの記録は残す。詳細を返すたびには確かめない。
func TestPruneQuotesForgetsOnlyGoneNotesOfThePost(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"alive1", "gone1", "broken1"} {
		if err := e.store.RecordLocalQuote(ctx, id, "1001", "u1", "quote", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.store.RecordLocalQuote(ctx, "gone2", "900", "u1", "quote", at); err != nil {
		t.Fatal(err)
	}
	if got := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"1001"}`})["localQuotes"].([]any); len(got) != 3 {
		t.Fatalf("show must not prune by itself: %v", got)
	}
	got := e.call(t, "POST /local-quotes/prune", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","noteIds":["alive1","gone1","broken1","gone2","unknown"]}`})
	if got["pruned"] != float64(1) && got["pruned"] != 1 {
		t.Fatalf("pruned = %v", got)
	}
	left, _ := e.store.LocalQuotes(ctx, "1001", 100)
	ids := map[string]bool{}
	for _, q := range left {
		ids[q.NoteID] = true
	}
	if len(ids) != 2 || !ids["alive1"] || !ids["broken1"] {
		t.Fatalf("records after pruning = %v", ids)
	}
	if other, _ := e.store.LocalQuotes(ctx, "900", 100); len(other) != 1 {
		t.Fatalf("a record of another post was pruned: %v", other)
	}
	for _, bad := range []string{`{"postId":"1001","noteIds":[]}`, `{"postId":"1001","noteIds":["A/B"]}`, `{"postId":"x","noteIds":["a"]}`} {
		_, err := e.do(t, "POST /local-quotes/prune", plugintest.Request{UserID: "u1", Body: bad})
		wantStatus(t, err, http.StatusBadRequest)
	}
}
