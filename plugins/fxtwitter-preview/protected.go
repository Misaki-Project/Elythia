// SPDX-FileCopyrightText: Elythia-Network
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

// 鍵アカウントになった人のポストを、カードでもモデレーター以外に見せない (#159)。
//
// 鍵アカウントかどうかは、プロフィールを読む x-mirror が分かったときに知らせてくる。
// 保存済みのカードは消さずに隠すだけなので、公開に戻ったと知らされれば元に戻る。
// 知らせが無ければ表は空で、何も隠さない (x-mirror が無くても今までどおり動く)。

// reasonProtected is the unavailable reason of a card hidden this way.
const reasonProtected = "protected"

var errPostProtected = errors.New("the author's account is protected")

// maxProtectionChanges bounds one report.
const maxProtectionChanges = 500

type protectionChange struct {
	XUserID   string `json:"xUserId"`
	Protected bool   `json:"protected"`
}

// SetProtection records which accounts turned protected or public again.
func (s *store) SetProtection(ctx context.Context, reporter string, changes []protectionChange, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	for _, c := range changes {
		if c.Protected {
			_, err = tx.ExecContext(ctx, `
				INSERT INTO protected_account (x_user_id, reported_by, updated_at) VALUES ($1, $2, $3)
				ON CONFLICT (x_user_id) DO UPDATE SET reported_by = EXCLUDED.reported_by, updated_at = EXCLUDED.updated_at
			`, c.XUserID, reporter, now.UTC())
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM protected_account WHERE x_user_id = $1`, c.XUserID)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ProtectedParts reports which parts of the cached card of postID are by a
// protected account: the post itself and the post it quotes. 取り直しに失敗して
// 前の中身を出しているときは、その中身の作者で決める。
func (s *store) ProtectedParts(ctx context.Context, postID string) (main, quote bool, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT COALESCE(bool_or(p.x_user_id = c.main), false), COALESCE(bool_or(p.x_user_id = c.quote), false)
		FROM (
			SELECT card->'author'->>'id' AS main, card->'quote'->'author'->>'id' AS quote
			FROM (SELECT COALESCE(payload, last_success_payload) AS card FROM public_post_cache WHERE post_id = $1) cache
		) c
		JOIN protected_account p ON p.x_user_id IN (c.main, c.quote)
	`, postID).Scan(&main, &quote)
	return main, quote, err
}

// cardPart is the part of a card that a request reads.
type cardPart string

const (
	cardMain  cardPart = "main"
	cardQuote cardPart = "quote"
)

// mediaPart is the part a media kind (avatar、quote-image など) belongs to.
func mediaPart(kind string) cardPart {
	if strings.HasPrefix(kind, "quote-") {
		return cardQuote
	}
	return cardMain
}

// verifyVisibleCard checks that the user sees the note, that the note links
// the post, and that this part of the card is not hidden from them. カードの中身
// (メディア・動画・翻訳・埋め込み) を返す経路は、どれもこれで確かめる。
func verifyVisibleCard(ctx context.Context, req plugin.Request, api plugin.API, s *store, noteID, postID string, part cardPart) error {
	if err := verifyVisibleNote(ctx, api, req.UserID(), noteID, postID); err != nil {
		return err
	}
	if req.IsModerator() {
		return nil
	}
	main, quote, err := s.ProtectedParts(ctx, postID)
	if err != nil {
		return err
	}
	// ポスト自体が隠れているときは、引用先もまとめて隠す (カードごと出さないので)。
	if main || (quote && part == cardQuote) {
		return errPostProtected
	}
	return nil
}

// hideProtected removes what the viewer must not see from a card entry.
func (s *store) hideProtected(ctx context.Context, req plugin.Request, entry *CacheEntry) (*CacheEntry, error) {
	if entry == nil || entry.Post == nil || req.IsModerator() {
		return entry, nil
	}
	main, quote, err := s.ProtectedParts(ctx, entry.PostID)
	if err != nil {
		return nil, err
	}
	if main {
		return &CacheEntry{PostID: entry.PostID, State: "unavailable", UnavailableReason: reasonProtected}, nil
	}
	if quote && entry.Post.Quote != nil {
		hidden, post := *entry, *entry.Post
		post.Quote, post.QuoteUnavailableReason = nil, reasonProtected
		hidden.Post = &post
		return &hidden, nil
	}
	return entry, nil
}

// registerProtectionRoute lets the plugins named in lendBorrowers report
// protected accounts. ブラウザからは呼べない。
func registerProtectionRoute(r plugin.Router, s *store, cfg config) {
	r.POST("/internal/protected-accounts", func(req plugin.Request) (any, error) {
		name, ok := plugin.InternalCaller(req)
		if !ok || !cfg.lendsTo(name) {
			return nil, plugin.NewCodedStatusError(http.StatusForbidden, "internal route", "FORBIDDEN")
		}
		var body struct {
			Accounts []protectionChange `json:"accounts"`
		}
		if err := plugin.BindStrict(req, &body); err != nil || len(body.Accounts) == 0 || len(body.Accounts) > maxProtectionChanges {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid accounts", "INVALID_REQUEST")
		}
		for _, c := range body.Accounts {
			if !xUserIDPattern.MatchString(c.XUserID) {
				return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid xUserId", "INVALID_REQUEST")
			}
		}
		if err := s.SetProtection(req.Context(), name, body.Accounts, time.Now()); err != nil {
			return nil, err
		}
		return map[string]any{"updated": len(body.Accounts)}, nil
	})
}
