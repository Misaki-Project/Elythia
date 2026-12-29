package xmirror

import (
	"regexp"
	"strings"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxtext"
)

var (
	handlePattern   = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
	statusIDPattern = regexp.MustCompile(`^[0-9]{2,20}$`)
	// userIDPattern is an X account ID. ハンドルは変えられるので、アカウントはこれで扱う。
	userIDPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
)

func normalizeHandle(raw string) (string, bool) {
	handle := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if !handlePattern.MatchString(handle) {
		return "", false
	}
	return strings.ToLower(handle), true
}

// textVersionFxtext marks a post whose Text and TextEntities came from fxtext.Text (#91).
const textVersionFxtext = 1

// post is what x-mirror keeps for one X post. Fx の応答をそのまま保存せず、
// 表示に使う項目だけに絞る(取得元の形が変わっても保存済みの行は読める)。
type post struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	Text string `json:"text"`
	// TextEntities are the links in Text (fxtext). 保存済みの古い行には無く、
	// 返すときに本文から作る (publicPost)。
	TextEntities []fxtext.Entity `json:"textEntities,omitempty"`
	// TextVersion is textVersionFxtext once Text was built by fxtext. リンクの
	// 無い本文は TextEntities が空で保存されるので、作り済みかどうかはこちらで見る
	// (作り直すと &amp;lt; のような二重のエスケープが崩れる)。
	TextVersion int       `json:"textVersion,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	Author      author    `json:"author"`
	Photos      []photo   `json:"photos"`
	HasVideo    bool      `json:"hasVideo"`
	VideoThumb  string    `json:"videoThumb,omitempty"`
	// VideoSource is the MP4 on the video host to relay (保存だけで、画面には出さない)。
	VideoSource string `json:"videoSource,omitempty"`
	// VideoDurationMS is the length of the video (分かれば)。
	VideoDurationMS int64 `json:"videoDurationMs,omitempty"`
	// Videos are all the videos of the post (fxtwitter-preview と同じく複数持つ)。
	// 上の VideoThumb などは1本目で、Videos の無い前の版の行を読むために残す。
	Videos []video `json:"videos,omitempty"`
	// MediaVersion is mediaVersionCurrent when the media were read by this version.
	// 古い版で保存した行は、詳細を開いたときや再生するときに取り直す。
	MediaVersion  int    `json:"mediaVersion,omitempty"`
	ReplyToID     string `json:"replyToId,omitempty"`
	ReplyToHandle string `json:"replyToHandle,omitempty"`
	QuoteID       string `json:"quoteId,omitempty"`
	Counts        counts `json:"counts"`
	Sensitive     bool   `json:"sensitive"`
	// Lang is the language X gave the post (ja、en など)。分からなければ空で、
	// 画面は本文から日本語かどうかを決める (翻訳のボタンを出すか)。
	Lang string `json:"lang,omitempty"`
	// CommunityNote is the X Community Note on the post (FxTwitter から取ったときだけ
	// 分かる)。無ければ nil。
	CommunityNote *communityNote `json:"communityNote,omitempty"`
	// NoteUnknown is true when the source cannot tell the Community Note (X API)。
	// 保存するときに、前に取ったノートを残す。保存しない。
	NoteUnknown bool `json:"-"`
	// RepostedByID is who reposted this post, when it came in a timeline as a
	// repost (FxTwitter の reposted_by)。保存しない (リポストは xm_repost に持つ)。
	RepostedByID string `json:"-"`
}

// communityNote is the text of an X Community Note and its links (fxtext).
type communityNote struct {
	Text     string          `json:"text"`
	Entities []fxtext.Entity `json:"entities,omitempty"`
}

type author struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ScreenName string `json:"screenName"`
	AvatarURL  string `json:"avatarUrl,omitempty"`
}

type photo struct {
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Alt    string `json:"alt,omitempty"`
	// Thumb is set only in responses (一覧で使う縮小版の経路)。保存はしない。
	Thumb string `json:"thumbUrl,omitempty"`
}

type counts struct {
	Likes   int64 `json:"likes"`
	Reposts int64 `json:"reposts"`
	Replies int64 `json:"replies"`
	Quotes  int64 `json:"quotes"`
}

func statusURL(handle, id string) string {
	if handle == "" {
		handle = "i"
	}
	return "https://x.com/" + handle + "/status/" + id
}

// video is one video of a post.
type video struct {
	Thumb string `json:"thumb,omitempty"`
	// Source is the MP4 on the video host to relay (保存だけで、画面には出さない)。
	Source     string `json:"source,omitempty"`
	DurationMS int64  `json:"durationMs,omitempty"`
}

// mediaVersionCurrent marks rows whose media (複数の動画と中継先) were read by
// this version. 上げると、古い行は開いたときに取り直す。
//
// 2 から、中継先を長さで絞らずに選ぶ (#155)。1 までの行は、長い動画ほど低い画質の
// ものを持つか、中継先を持たない。
const mediaVersionCurrent = 2

// videos returns the videos of p, also of rows saved before Videos.
func (p post) videos() []video {
	if len(p.Videos) > 0 || !p.HasVideo {
		return p.Videos
	}
	return []video{{Thumb: p.VideoThumb, Source: p.VideoSource, DurationMS: p.VideoDurationMS}}
}
