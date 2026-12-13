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

// linkedPosts returns the X posts the text links to, each once, in order (#102)。
// 本文がリンク1つだけならリノート、ほかに何かあれば引用として扱う。
//
// 本体のノートとして普通に書かれたものも、x-mirror のボタンから作ったものも
// 区別しない (#93)。
func linkedPosts(text string) (postIDs []string, onlyLink bool) {
	var rest strings.Builder
	last, links := 0, 0
	seen := map[string]bool{}
	for _, loc := range urlInText.FindAllStringIndex(text, -1) {
		loc[1] = loc[0] + len(strings.TrimRight(text[loc[0]:loc[1]], trailingProse))
		id := fxtext.StatusIDOfURL(text[loc[0]:loc[1]])
		if id == "" {
			continue
		}
		rest.WriteString(text[last:loc[0]])
		last = loc[1]
		links++
		if !seen[id] {
			seen[id] = true
			postIDs = append(postIDs, id)
		}
	}
	rest.WriteString(text[last:])
	return postIDs, links == 1 && strings.TrimSpace(rest.String()) == ""
}

// noteEvents records local notes that link to stored X posts as reactions to
// each of them, and forgets them when the notes are deleted (#93, #102)。
// 公開範囲によらず記録し、数えるか・誰に見せるかは読むときに決める。
func noteEvents(ctx plugin.Context) (plugin.NoteEventsRegistration, error) {
	s := newStore(ctx.Storage().DB())
	return plugin.NoteEventsRegistration{
		Created: func(c context.Context, n plugin.NoteEvent) error {
			postIDs, onlyLink := linkedPosts(n.Text)
			kind := "quote"
			if onlyLink {
				kind = "renote"
			}
			for _, postID := range postIDs {
				if err := s.RecordLocalQuote(c, n.ID, postID, n.UserID, kind, n.Visibility, time.Now()); err != nil {
					return err
				}
			}
			return nil
		},
		Deleted: func(c context.Context, ids []string) error {
			return s.ForgetLocalQuotes(c, ids)
		},
	}, nil
}
