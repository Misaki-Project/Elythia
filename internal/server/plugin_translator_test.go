package server

import (
	"context"
	"errors"
	"testing"

	coretranslate "github.com/elythia-network/elythia/internal/core/translate"
	"github.com/elythia-network/elythia/plugin"
)

type fakeTranslator struct {
	res  *coretranslate.TranslateResult
	err  error
	text string
	lang string
}

func (f *fakeTranslator) Translate(_ context.Context, text, targetLang string) (*coretranslate.TranslateResult, error) {
	f.text, f.lang = text, targetLang
	return f.res, f.err
}

func TestPluginContextTranslate(t *testing.T) {
	ctx := context.Background()
	// 翻訳器がまだ無い (作られる前・設定されていない) ときは、使えないことを返す。
	for _, c := range []*pluginContext{{}, {translator: func() coretranslate.Translator { return nil }}} {
		if _, err := c.Translate(ctx, "hello", "ja-JP"); !errors.Is(err, plugin.ErrTranslatorUnavailable) {
			t.Fatalf("without a translator: %v", err)
		}
	}
	// キーが無い本体の翻訳器の応答も、同じく使えないことにする。
	notConfigured := &fakeTranslator{err: coretranslate.ErrNotConfigured}
	c := &pluginContext{translator: func() coretranslate.Translator { return notConfigured }}
	if _, err := c.Translate(ctx, "hello", "ja-JP"); !errors.Is(err, plugin.ErrTranslatorUnavailable) {
		t.Fatalf("not configured: %v", err)
	}
	failing := &fakeTranslator{err: errors.New("deepl down")}
	c = &pluginContext{translator: func() coretranslate.Translator { return failing }}
	if _, err := c.Translate(ctx, "hello", "ja-JP"); err == nil || errors.Is(err, plugin.ErrTranslatorUnavailable) {
		t.Fatalf("a failure must stay a failure: %v", err)
	}
	ok := &fakeTranslator{res: &coretranslate.TranslateResult{SourceLang: "EN", Text: "こんにちは"}}
	c = &pluginContext{translator: func() coretranslate.Translator { return ok }}
	got, err := c.Translate(ctx, "hello", "ja-JP")
	if err != nil || got != (plugin.Translation{SourceLang: "EN", Text: "こんにちは"}) || ok.text != "hello" || ok.lang != "ja-JP" {
		t.Fatalf("translation = %+v, %v (sent %q %q)", got, err, ok.text, ok.lang)
	}
}
