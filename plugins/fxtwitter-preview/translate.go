// SPDX-FileCopyrightText: Elythia-Network
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/elythia-network/elythia/plugin"
)

// カードの「…」の「翻訳」と「コミュニティノートを翻訳」(#145)。本体のノートの翻訳と
// 同じ翻訳 (DeepL の設定) とロールのポリシーを使う。訳すのは、そのノートを見られる人が
// カードで見ている内容 (キャッシュ済みのポスト) だけにする。

// policyCanUseTranslator is the host's own policy for the note translation.
const policyCanUseTranslator = "canUseTranslator"

// langPattern is a language tag as the browser gives it (ja、en、zh-CN、ja-JP など)。
var langPattern = regexp.MustCompile(`^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})?$`)

var errTranslatorUnavailable = plugin.NewCodedStatusError(http.StatusBadRequest, "Translate of posts unavailable.", "UNAVAILABLE")

// translationCacheSize bounds the translations kept in memory. 同じポストを何人もが
// 訳しても、DeepL の文字数は1回分で済むようにする。
const translationCacheSize = 2000

type translationKey struct{ postID, text, lang string }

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

func registerTranslateRoute(ctx plugin.Context, r plugin.Router, s *store) {
	cache := &translationCache{}
	r.POST("/translate", func(req plugin.Request) (any, error) {
		if req.UserID() == "" {
			return nil, plugin.NewCodedStatusError(http.StatusUnauthorized, "login required", "LOGIN_REQUIRED")
		}
		var body struct {
			NoteID     string `json:"noteId"`
			PostID     string `json:"postId"`
			TargetLang string `json:"targetLang"`
			// Part is what to translate: 空か "post" ならポストの本文、"communityNote" なら
			// コミュニティノート。
			Part string `json:"part"`
		}
		if err := plugin.BindStrict(req, &body); err != nil || body.NoteID == "" || !statusIDPattern.MatchString(body.PostID) || !langPattern.MatchString(body.TargetLang) ||
			(body.Part != "" && body.Part != "post" && body.Part != "communityNote") {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid translation request", "INVALID_REQUEST")
		}
		allowed, _, policyErr := checkedPreviewPolicy(req)
		if policyErr != nil {
			return nil, plugin.NewCodedStatusError(http.StatusInternalServerError, "preview policy resolution failed", "POLICY_UNAVAILABLE")
		}
		if !allowed {
			return nil, plugin.NewCodedStatusError(http.StatusForbidden, "Fx preview is not permitted", "PREVIEW_FORBIDDEN")
		}
		// 本体の notes/translate と同じく、ロールで翻訳を止めた利用者には使えないと返す。
		policyReq, ok := req.(plugin.CheckedRolePolicyRequest)
		if !ok {
			return nil, plugin.NewCodedStatusError(http.StatusInternalServerError, "translator policy resolution failed", "POLICY_UNAVAILABLE")
		}
		values, err := policyReq.CheckedRolePolicies(policyCanUseTranslator)
		if err != nil {
			return nil, plugin.NewCodedStatusError(http.StatusInternalServerError, "translator policy resolution failed", "POLICY_UNAVAILABLE")
		}
		if can, _ := values[policyCanUseTranslator].(bool); !can {
			return nil, errTranslatorUnavailable
		}
		// カードと同じく、そのノートを見られて、ノートにそのポストのリンクがあるときだけ。
		if err := verifyVisibleCard(req.Context(), req, ctx.API(), s, body.NoteID, body.PostID, cardMain); err != nil {
			return nil, plugin.NewCodedStatusError(http.StatusNotFound, "note is unavailable", "NOTE_UNAVAILABLE")
		}
		entry, err := s.ReadPublic(req.Context(), body.PostID)
		if err != nil {
			return nil, err
		}
		if entry == nil || entry.Post == nil {
			return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
		}
		text := entry.Post.Text
		if body.Part == "communityNote" {
			text = ""
			if entry.Post.CommunityNote != nil {
				text = entry.Post.CommunityNote.Text
			}
		}
		if strings.TrimSpace(text) == "" {
			return map[string]any{"sourceLang": "", "text": ""}, nil
		}
		translator, ok := ctx.(plugin.TranslatorContext)
		if !ok {
			return nil, errTranslatorUnavailable
		}
		// 本文が変わったら (取り直し) 訳し直すよう、本文も鍵に入れる。
		key := translationKey{postID: body.PostID, text: text, lang: strings.ToLower(body.TargetLang)}
		if t, ok := cache.get(key); ok {
			return map[string]any{"sourceLang": t.SourceLang, "text": t.Text}, nil
		}
		t, err := translator.Translate(req.Context(), text, body.TargetLang)
		if errors.Is(err, plugin.ErrTranslatorUnavailable) {
			return nil, errTranslatorUnavailable
		}
		if err != nil {
			ctx.Logger().Warn("fxtwitter-preview could not translate a post", "postId", body.PostID, "err", err)
			return nil, plugin.NewCodedStatusError(http.StatusInternalServerError, "Translation failed.", "TRANSLATION_FAILED")
		}
		cache.put(key, t)
		return map[string]any{"sourceLang": t.SourceLang, "text": t.Text}, nil
	})
}
