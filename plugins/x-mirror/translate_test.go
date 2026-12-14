package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestTranslatePost(t *testing.T) {
	calls := 0
	var sent string
	failing := false
	e := newRouteEnv(t, map[string]any{}, func(h *plugintest.Harness) *plugintest.Harness {
		return h.WithTranslator(func(_ context.Context, text, lang string) (plugin.Translation, error) {
			calls++
			sent = lang + "|" + text
			if failing {
				return plugin.Translation{}, errors.New("deepl down")
			}
			return plugin.Translation{SourceLang: "EN", Text: "訳文"}, nil
		})
	})
	seedTimeline(t, e)
	withTranslator := func(body string) plugintest.Request {
		p := allowAll()
		p[policyCanUseTranslator] = true
		return plugintest.Request{UserID: "u1", Body: body, CheckedRolePolicies: p}
	}
	got := e.call(t, "POST /translate", withTranslator(`{"postId":"900","targetLang":"ja-JP"}`))
	if got["sourceLang"] != "EN" || got["text"] != "訳文" || calls != 1 || sent != "ja-JP|post 900" {
		t.Fatalf("translation = %v (calls %d, sent %q)", got, calls, sent)
	}
	// 同じポストと言語は、もう一度 DeepL に送らない。
	e.call(t, "POST /translate", withTranslator(`{"postId":"900","targetLang":"ja-jp"}`))
	if calls != 1 {
		t.Fatalf("calls after a cached translation = %d", calls)
	}

	// ロールで翻訳を止めた利用者には、本体と同じく使えないと返す。
	_, err := e.do(t, "POST /translate", plugintest.Request{UserID: "u1", Body: `{"postId":"900","targetLang":"ja"}`})
	wantStatus(t, err, http.StatusBadRequest)
	// 保存していない・非表示のポストは訳さない。
	_, err = e.do(t, "POST /translate", withTranslator(`{"postId":"555","targetLang":"ja"}`))
	wantStatus(t, err, http.StatusNotFound)
	if err := e.store.SetPostHidden(context.Background(), "1001", "mod", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /translate", withTranslator(`{"postId":"1001","targetLang":"ja"}`))
	wantStatus(t, err, http.StatusNotFound)
	for _, bad := range []string{`{"postId":"x","targetLang":"ja"}`, `{"postId":"900","targetLang":"日本語"}`, `{"postId":"900"}`} {
		_, err := e.do(t, "POST /translate", withTranslator(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	failing = true
	_, err = e.do(t, "POST /translate", withTranslator(`{"postId":"900","targetLang":"en"}`))
	wantStatus(t, err, http.StatusInternalServerError)
	if calls != 2 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestTranslateWithoutTheServerTranslator(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	p := allowAll()
	p[policyCanUseTranslator] = true
	_, err := e.do(t, "POST /translate", plugintest.Request{UserID: "u1", Body: `{"postId":"900","targetLang":"ja"}`, CheckedRolePolicies: p})
	se, code := plugin.ExtractStatusError(err)
	if se == nil || se.Status != http.StatusBadRequest || code != "UNAVAILABLE" {
		t.Fatalf("error = %v", err)
	}
}

func TestNormalizeLang(t *testing.T) {
	for raw, want := range map[string]string{"ja": "ja", "en": "en", "zh-CN": "zh-CN", "qme": "qme", "": "", "und ": "", "<b>": "", "english": ""} {
		if got := normalizeLang(raw); got != want {
			t.Errorf("normalizeLang(%q) = %q", raw, got)
		}
	}
}

func TestPostsKeepTheLanguageXGave(t *testing.T) {
	for raw, want := range map[string]string{"en": "en", "<script>": ""} {
		m := statusMap("alice", "1234", "hello")
		m["lang"] = raw
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var st fxStatus
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		p, err := st.toPost("1234", testHosts)
		if err != nil || p.Lang != want {
			t.Fatalf("lang %q -> %q, %v", raw, p.Lang, err)
		}
	}
}
