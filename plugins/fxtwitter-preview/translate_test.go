// SPDX-FileCopyrightText: Elythia-Network
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestFxClientReadsCommunityNote(t *testing.T) {
	body := []byte(`{"code":200,"status":{"id":"1234567890","text":"claim","lang":"en","author":{"name":"a","screen_name":"b"},` +
		`"community_note":{"text":"Context: see https://t.co/abc","facets":[{"type":"url","indices":[13,29],"original":"https://t.co/abc","replacement":"https://example.test/source","display":"example.test/source"}]}}}`)
	post, err := parseFxResponse(body, "1234567890", testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if post.Lang != "en" || post.CommunityNote == nil || post.CommunityNote.Text != "Context: see https://example.test/source" ||
		len(post.CommunityNote.Entities) != 1 || post.CommunityNote.Entities[0].Href != "https://example.test/source" {
		t.Fatalf("post = %+v note = %+v", post, post.CommunityNote)
	}
	// 空のノートと読めない言語は無いものとする。
	blank, err := parseFxResponse([]byte(`{"code":200,"status":{"id":"1234567890","text":"x","lang":"日本語","author":{"name":"a","screen_name":"b"},"community_note":{"text":"  ","facets":[]}}}`), "1234567890", testHosts)
	if err != nil || blank.CommunityNote != nil || blank.Lang != "" {
		t.Fatalf("blank note = %+v, %v", blank, err)
	}
	// 大きすぎるノートは、本文と同じく受けない。
	huge := `{"code":200,"status":{"id":"1234567890","text":"x","author":{"name":"a","screen_name":"b"},"community_note":{"text":"` + strings.Repeat("a", maxFxTextBytes+1) + `","facets":[]}}}`
	if _, err := parseFxResponse([]byte(huge), "1234567890", testHosts); err == nil {
		t.Fatal("a huge community note was accepted")
	}
	longFacet := `{"code":200,"status":{"id":"1234567890","text":"x","author":{"name":"a","screen_name":"b"},"community_note":{"text":"n","facets":[{"type":"` + strings.Repeat("u", 40) + `","indices":[0,1]}]}}}`
	if _, err := parseFxResponse([]byte(longFacet), "1234567890", testHosts); err == nil {
		t.Fatal("a community note facet over the limit was accepted")
	}
}

func TestTranslateCardTextAndCommunityNote(t *testing.T) {
	db := migratedDB(t)
	now := time.Now().UTC()
	s := newStore(db, testConfig())
	lease, err := s.AcquireFetch(context.Background(), "1234567890", "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	post := PublicPost{ID: "1234567890", Text: "post body", Author: PublicAuthor{Name: "A", ScreenName: "a"}, CommunityNote: &PublicCommunityNote{Text: "note body"}}
	if _, err := s.CompleteReady(context.Background(), *lease, post, now); err != nil {
		t.Fatal(err)
	}
	calls := 0
	var sent string
	failing := false
	a := &stubAPI{body: `{"id":"note1","text":"https://x.com/a/status/1234567890"}`}
	h := plugintest.New(t).WithName("fxtwitter-preview").WithDB(db).WithAPI(a).WithConfig(withTestHosts(map[string]any{"externalFetchEnabled": true})).
		WithTranslator(func(_ context.Context, text, lang string) (plugin.Translation, error) {
			calls++
			sent = lang + "|" + text
			if failing {
				return plugin.Translation{}, errors.New("deepl down")
			}
			return plugin.Translation{SourceLang: "EN", Text: "訳文"}, nil
		})
	routes := h.Routes(Plugin)
	policies := func(translate bool) map[string]any {
		p := allowPreviewPolicies()
		p[policyCanUseTranslator] = translate
		return p
	}
	call := func(body string, translate bool) (any, error) {
		return routes.Call(t, "POST /translate", plugintest.Request{UserID: "u1", Body: body, CheckedRolePolicies: policies(translate)})
	}
	got, err := call(`{"noteId":"note1","postId":"1234567890","targetLang":"ja-JP"}`, true)
	if err != nil || got.(map[string]any)["text"] != "訳文" || sent != "ja-JP|post body" || a.endpoint != "notes/show" {
		t.Fatalf("post translation = %v, %v (sent %q)", got, err, sent)
	}
	if _, err := call(`{"noteId":"note1","postId":"1234567890","targetLang":"ja","part":"communityNote"}`, true); err != nil || sent != "ja|note body" {
		t.Fatalf("note translation sent %q, %v", sent, err)
	}
	// 同じ本文と言語は、もう一度送らない。
	if _, err := call(`{"noteId":"note1","postId":"1234567890","targetLang":"JA","part":"communityNote"}`, true); err != nil || calls != 2 {
		t.Fatalf("calls after a cached translation = %d, %v", calls, err)
	}
	status := func(err error) int {
		var se *plugin.StatusError
		if errors.As(err, &se) {
			return se.Status
		}
		return 0
	}
	// ロールで翻訳を止めた利用者には、本体と同じく使えないと返す。
	if _, err := call(`{"noteId":"note1","postId":"1234567890","targetLang":"ja"}`, false); status(err) != http.StatusBadRequest {
		t.Fatalf("without the policy = %v", err)
	}
	// ノートにそのポストのリンクが無ければ訳さない。
	a.body = `{"id":"note1","text":"https://x.com/a/status/9999999999"}`
	if _, err := call(`{"noteId":"note1","postId":"1234567890","targetLang":"ja"}`, true); status(err) != http.StatusNotFound {
		t.Fatalf("link not in note = %v", err)
	}
	a.body = `{"id":"note1","text":"https://x.com/a/status/1234567890 https://x.com/a/status/2234567890"}`
	if _, err := call(`{"noteId":"note1","postId":"2234567890","targetLang":"ja"}`, true); status(err) != http.StatusNotFound {
		t.Fatalf("uncached post = %v", err)
	}
	for _, bad := range []string{`{"noteId":"note1","postId":"x","targetLang":"ja"}`, `{"noteId":"note1","postId":"1234567890","targetLang":"日本語"}`, `{"noteId":"note1","postId":"1234567890","targetLang":"ja","part":"quote"}`, `{"postId":"1234567890","targetLang":"ja"}`} {
		if _, err := call(bad, true); status(err) != http.StatusBadRequest {
			t.Fatalf("%s = %v", bad, err)
		}
	}
	failing = true
	if _, err := call(`{"noteId":"note1","postId":"1234567890","targetLang":"en"}`, true); status(err) != http.StatusInternalServerError {
		t.Fatalf("failing translator = %v", err)
	}
	if _, err := routes.Call(t, "POST /translate", plugintest.Request{Body: `{"noteId":"note1","postId":"1234567890","targetLang":"ja"}`}); status(err) != http.StatusUnauthorized {
		t.Fatalf("anonymous = %v", err)
	}
}
