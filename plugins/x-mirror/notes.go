package xmirror

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxtext"
	"github.com/elythia-network/elythia/plugin"
)

// urlInText finds http(s) URLs in a note body. 本文のURLの終わりは空白か、
// URLに使われない文字。
var urlInText = regexp.MustCompile(`https?://[^\s<>"'()（）「」]+`)

// trailingProse is the sentence punctuation that may follow a URL in prose
// (「…/status/1。」の「。」など)。URLの終わりから外してから読む。
const trailingProse = ".,!?;:。、！？；：…)）]】』」"

// linkedPost returns the first X post the text links to, and whether the text
// is nothing but that link (リノート) or has more (引用)。
//
// 本体のノートとして普通に書かれたものも、x-mirror のボタンから作ったものも
// 区別しない (#93)。
func linkedPost(text string) (postID string, onlyLink bool) {
	for _, loc := range urlInText.FindAllStringIndex(text, -1) {
		loc[1] = loc[0] + len(strings.TrimRight(text[loc[0]:loc[1]], trailingProse))
		id := fxtext.StatusIDOfURL(text[loc[0]:loc[1]])
		if id == "" {
			continue
		}
		rest := strings.TrimSpace(text[:loc[0]] + text[loc[1]:])
		return id, rest == ""
	}
	return "", false
}

// noteEvents records local notes that link to a stored X post as reactions to
// the post, and forgets them when the notes are deleted (#93)。
// countedVisibility reports whether a note of the visibility is recorded as a
// reaction to an X post. 誰でも見られるノート (パブリックとホーム) だけを数える。
// フォロワー限定や宛先を指定したノートは、見られない人にも「あること」と作者が
// 詳細の一覧から伝わってしまう。
func countedVisibility(v string) bool {
	return v == "public" || v == "home"
}

func noteEvents(ctx plugin.Context) (plugin.NoteEventsRegistration, error) {
	s := newStore(ctx.Storage().DB())
	return plugin.NoteEventsRegistration{
		Created: func(c context.Context, n plugin.NoteEvent) error {
			if !countedVisibility(n.Visibility) {
				return nil
			}
			postID, onlyLink := linkedPost(n.Text)
			if postID == "" {
				return nil
			}
			kind := "quote"
			if onlyLink {
				kind = "renote"
			}
			return s.RecordLocalQuote(c, n.ID, postID, n.UserID, kind, time.Now())
		},
		Deleted: func(c context.Context, ids []string) error {
			return s.ForgetLocalQuotes(c, ids)
		},
	}, nil
}
