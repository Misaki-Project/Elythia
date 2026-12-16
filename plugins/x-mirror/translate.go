package xmirror

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/elythia-network/elythia/plugin"
)

// policyCanUseTranslator is the host's own policy for the note translation.
// ポストの翻訳も、本体のノートの翻訳と同じロールで許す。
const policyCanUseTranslator = "canUseTranslator"

// langPattern is a language tag as FxTwitter and the browser give it
// (ja、en、zh-CN、ja-JP など)。
var langPattern = regexp.MustCompile(`^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})?$`)

// normalizeLang keeps a language tag of a post, or "" when it is not one.
func normalizeLang(raw string) string {
	if !langPattern.MatchString(raw) {
		return ""
	}
	return raw
}

var errTranslatorUnavailable = plugin.NewCodedStatusError(http.StatusBadRequest, "Translate of posts unavailable.", "UNAVAILABLE")

// translationCacheSize bounds the translations kept in memory. 同じポストを
// 何人もが訳しても、DeepL の文字数は1回分で済むようにする。
const translationCacheSize = 2000

type translationKey struct{ postID, text, lang string }

// translationCache keeps recent translations, dropping the oldest when full.
type translationCache struct {
	mu    sync.Mutex
	items map[translationKey]plugin.Translation
	order []translationKey
}

func (c *translationCache) get(k translationKey) (plugin.Translation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.items[k]
	return t, ok
}

func (c *translationCache) put(k translationKey, t plugin.Translation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[translationKey]plugin.Translation{}
	}
	if _, ok := c.items[k]; ok {
		return
	}
	if len(c.order) >= translationCacheSize {
		delete(c.items, c.order[0])
		c.order = c.order[1:]
	}
	c.items[k] = t
	c.order = append(c.order, k)
}

// translate translates the text of a stored post with the host's translator
// (本体のノートの翻訳と同じ DeepL の設定)。訳すのは、利用者がその場で見られる
// ポストの本文だけにする。
func (srv *server) translate(req plugin.Request) (any, error) {
	if _, err := allow(req, canAny, "x-mirror"); err != nil {
		return nil, err
	}
	var body struct {
		PostID     string `json:"postId"`
		TargetLang string `json:"targetLang"`
		// Part is what to translate: 空か "post" ならポストの本文、"communityNote" なら
		// コミュニティノート。
		Part string `json:"part"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) || !langPattern.MatchString(body.TargetLang) ||
		(body.Part != "" && body.Part != "post" && body.Part != "communityNote") {
		return nil, badRequest("invalid translation request")
	}
	// 本体の notes/translate と同じく、ロールで翻訳を止めた利用者には使えないと返す。
	policyReq, ok := req.(plugin.CheckedRolePolicyRequest)
	if !ok {
		return nil, errPolicyUnavailable
	}
	values, err := policyReq.CheckedRolePolicies(policyCanUseTranslator)
	if err != nil {
		return nil, errPolicyUnavailable
	}
	if allowed, _ := values[policyCanUseTranslator].(bool); !allowed {
		return nil, errTranslatorUnavailable
	}
	ctx := req.Context()
	stored, err := srv.store.Post(ctx, body.PostID)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !req.IsModerator()) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	text := stored.Post.Text
	if body.Part == "communityNote" {
		text = ""
		if stored.Post.CommunityNote != nil {
			text = stored.Post.CommunityNote.Text
		}
	}
	if strings.TrimSpace(text) == "" {
		return map[string]any{"sourceLang": "", "text": ""}, nil
	}
	translator, ok := srv.pctx.(plugin.TranslatorContext)
	if !ok {
		return nil, errTranslatorUnavailable
	}
	// 本文が変わったら (編集・取り直し) 訳し直すよう、本文も鍵に入れる。
	key := translationKey{postID: body.PostID, text: text, lang: strings.ToLower(body.TargetLang)}
	if t, ok := srv.translations.get(key); ok {
		return map[string]any{"sourceLang": t.SourceLang, "text": t.Text}, nil
	}
	t, err := translator.Translate(ctx, text, body.TargetLang)
	if errors.Is(err, plugin.ErrTranslatorUnavailable) {
		return nil, errTranslatorUnavailable
	}
	if err != nil {
		srv.log.Warn("x-mirror could not translate a post", "postId", body.PostID, "error", err)
		return nil, plugin.NewCodedStatusError(http.StatusInternalServerError, "Translation failed.", "TRANSLATION_FAILED")
	}
	srv.translations.put(key, t)
	return map[string]any{"sourceLang": t.SourceLang, "text": t.Text}, nil
}
