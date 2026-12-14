package plugin

import (
	"context"
	"errors"
)

// Translation is a text translated by the host's translator.
type Translation struct {
	// SourceLang is the language the translator detected (DeepL の言語コード)。
	SourceLang string
	Text       string
}

// ErrTranslatorUnavailable means the host has no translator set up (管理画面で
// DeepL の認証キーが設定されていない)。利用者には、本体の notes/translate と同じく
// 翻訳を使えないことを伝える。
var ErrTranslatorUnavailable = errors.New("plugin: the translator is unavailable")

// TranslatorContext is an optional Context extension that translates text
// with the host's translator (本体のノートの翻訳と同じ DeepL の設定)。
//
// 本体の notes/translate と違い、**誰が翻訳してよいかは見ない。** ロールの
// canUseTranslator は、プラグインが Request の CheckedRolePolicies で確かめる。
// 翻訳するのは、利用者が見てよいとプラグインが確かめた本文だけにする。
type TranslatorContext interface {
	Context
	// Translate translates text into targetLang (例: "ja-JP"。地域の部分は本体が落とす)。
	// 翻訳の設定が無ければ ErrTranslatorUnavailable を返す。
	Translate(ctx context.Context, text, targetLang string) (Translation, error)
}
