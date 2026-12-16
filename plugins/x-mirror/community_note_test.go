package xmirror

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func noteOpt(text string, facets ...map[string]any) statusOpt {
	return func(m map[string]any) {
		m["community_note"] = map[string]any{"text": text, "facets": facets}
	}
}

// FxTwitter の community_note を、本文と同じくリンクを元に戻して保存し、詳細に出す。
func TestCommunityNoteIsKeptAndShown(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	ctx := context.Background()
	note := "Context: see https://t.co/abc for details"
	e.x.statuses["6001"] = statusJSON(t, statusMap("alice", "6001", "claim", noteOpt(note, map[string]any{
		"type": "url", "indices": []int{13, 29}, "original": "https://t.co/abc", "replacement": "https://example.test/source", "display": "example.test/source",
	})))
	got := e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"6001"}`})["post"].(map[string]any)
	cn, ok := got["communityNote"].(map[string]any)
	if !ok || cn["text"] != "Context: see https://example.test/source for details" {
		t.Fatalf("community note = %v", got["communityNote"])
	}
	ents := cn["entities"].([]any)
	if len(ents) != 1 || ents[0].(map[string]any)["href"] != "https://example.test/source" {
		t.Fatalf("note links = %v", ents)
	}
	stored, err := e.store.Post(ctx, "6001")
	if err != nil || stored.Post.CommunityNote == nil {
		t.Fatalf("stored = %+v, %v", stored, err)
	}

	// コミュニティノートの分からない取得先 (X API) で取り直しても、前のノートを残す。
	refreshed := stored.Post
	refreshed.CommunityNote, refreshed.NoteUnknown = nil, true
	refreshed.Counts.Likes = 99
	if err := e.store.SavePost(ctx, xid("alice"), refreshed, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if again, _ := e.store.Post(ctx, "6001"); again.Post.CommunityNote == nil || again.Post.Counts.Likes != 99 {
		t.Fatalf("after an X API refresh = %+v", again.Post)
	}
	// FxTwitter がノート無しと答えたら (ノートが外れた)、消す。
	refreshed.NoteUnknown = false
	if err := e.store.SavePost(ctx, xid("alice"), refreshed, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if again, _ := e.store.Post(ctx, "6001"); again.Post.CommunityNote != nil {
		t.Fatalf("a removed note was kept: %+v", again.Post.CommunityNote)
	}

	// 空のノートは無いものとし、壊れたノートのポストは受けない。
	st := fxStatus{}
	if err := decodeStatusForTest(t, statusMap("alice", "6002", "x", noteOpt("  ")), &st); err != nil {
		t.Fatal(err)
	}
	if p, err := st.toPost("6002", testHosts); err != nil || p.CommunityNote != nil {
		t.Fatalf("blank note = %+v, %v", p.CommunityNote, err)
	}
	big := make([]map[string]any, maxFacets+1)
	for i := range big {
		big[i] = map[string]any{"type": "url", "indices": []int{0, 1}}
	}
	if err := decodeStatusForTest(t, statusMap("alice", "6003", "x", noteOpt("n", big...)), &st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.toPost("6003", testHosts); err == nil {
		t.Fatal("a note with too many facets was accepted")
	}
}

// コミュニティノートも、ポストと同じ翻訳で訳せる。
func TestTranslateCommunityNote(t *testing.T) {
	var sent string
	e := newRouteEnv(t, map[string]any{}, func(h *plugintest.Harness) *plugintest.Harness {
		return h.WithTranslator(func(_ context.Context, text, lang string) (plugin.Translation, error) {
			sent = text
			return plugin.Translation{SourceLang: "EN", Text: "訳したノート"}, nil
		})
	})
	ctx := context.Background()
	p := testPost("alice", "6101", time.Now())
	p.Text = "post body"
	p.CommunityNote = &communityNote{Text: "note body"}
	if err := e.store.SavePost(ctx, xid("alice"), p, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "6102", time.Now()), true, time.Now()); err != nil {
		t.Fatal(err)
	}
	req := func(body string) plugintest.Request {
		pol := allowAll()
		pol[policyCanUseTranslator] = true
		return plugintest.Request{UserID: "u1", Body: body, CheckedRolePolicies: pol}
	}
	got := e.call(t, "POST /translate", req(`{"postId":"6101","targetLang":"ja","part":"communityNote"}`))
	if got["text"] != "訳したノート" || sent != "note body" {
		t.Fatalf("note translation = %v (sent %q)", got, sent)
	}
	e.call(t, "POST /translate", req(`{"postId":"6101","targetLang":"ja","part":"post"}`))
	if sent != "post body" {
		t.Fatalf("post translation sent %q", sent)
	}
	// ノートの無いポストは、空の訳を返す (訳しに行かない)。
	sent = ""
	if got := e.call(t, "POST /translate", req(`{"postId":"6102","targetLang":"ja","part":"communityNote"}`)); got["text"] != "" || sent != "" {
		t.Fatalf("no note = %v (sent %q)", got, sent)
	}
	_, err := e.do(t, "POST /translate", req(`{"postId":"6101","targetLang":"ja","part":"quote"}`))
	wantStatus(t, err, http.StatusBadRequest)
}

func decodeStatusForTest(t *testing.T, m map[string]any, out *fxStatus) error {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	*out = fxStatus{}
	return json.Unmarshal(b, out)
}
