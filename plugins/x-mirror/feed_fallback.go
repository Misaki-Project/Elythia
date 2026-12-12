package xmirror

import (
	"sync"
	"time"
)

// feedFallbackWindow is how long the poller keeps using the timeline with
// replies after the default timeline failed.
//
// FxTwitter の既定のタイムライン (/2/profile/<handle>/statuses と、そこから作る
// feed.xml) だけが落ち、返信を含むもの (with_replies=1) は動き続けることがある
// (2026-12 に実際に起きた)。落ちている間に毎回まず既定を試すと、取得枠を倍使う
// ので、一度落ちたらこの間は返信を含む方だけを使い、過ぎたら既定に戻してみる。
const feedFallbackWindow = time.Hour

// feedFallback remembers until when the timeline with replies is used.
type feedFallback struct {
	mu    sync.Mutex
	until time.Time
}

func (f *feedFallback) active(now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return now.Before(f.until)
}

func (f *feedFallback) start(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.until = now.Add(feedFallbackWindow)
}

// sharedFeedFallback is used by every poller of the process (巡回のジョブと、
// 画面から呼ばれる取得は別の poller なので、どちらかが見た障害を両方に効かせる)。
var sharedFeedFallback = &feedFallback{}

func (p *poller) feedFallback() *feedFallback {
	if p.fallback != nil {
		return p.fallback
	}
	return sharedFeedFallback
}

// fallbackWorthy reports whether a failure of the default timeline should
// switch to the timeline with replies. 429 は全体を止める合図、404 はアカウントが
// 無い、通信の失敗はどちらを試しても同じなので、切り替えない。
func fallbackWorthy(class string) bool {
	switch class {
	case "upstream_5xx", "upstream_status", "content_type", "schema":
		return true
	}
	return false
}

// ownTimeline keeps what the default timeline would show: 本人のポスト、本人への
// 返信 (スレッドの続き)、本人のリポスト (reposted_by が本人)。他人への返信と、
// 返信先として一緒に返る他人のポストを落とす。返信先がIDだけで誰宛てか分からない
// 返信も、他人宛てとして落とす。
//
// 本人かどうかはIDで決め、宛先はそのポストに出ている本人の今のハンドルと比べる
// (改名をまたいでも、手元のハンドルが古くても決まる)。
func ownTimeline(xUserID string, posts []post) []post {
	out := make([]post, 0, len(posts))
	for _, p := range posts {
		if p.Author.ID != xUserID {
			if p.RepostedByID == xUserID {
				out = append(out, p)
			}
			continue
		}
		// 返信先の名前が空なら "" になり、本人の名前とは一致しないので落ちる。
		if p.ReplyToID != "" && normalizedScreenName(p.ReplyToHandle) != normalizedScreenName(p.Author.ScreenName) {
			continue
		}
		out = append(out, p)
	}
	return out
}
