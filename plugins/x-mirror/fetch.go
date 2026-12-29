package xmirror

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxtext"
	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

// fetchError classifies an outbound failure. class が "upstream_429" のときは
// fxtwitter-preview に報告して全体を止める。
type fetchError struct {
	class      string
	retryAfter time.Duration
	err        error
}

func (e *fetchError) Error() string { return e.class + ": " + e.err.Error() }
func (e *fetchError) Unwrap() error { return e.err }

func errorClass(err error) string {
	var fe *fetchError
	if errors.As(err, &fe) {
		return fe.class
	}
	return "internal"
}

type fxClient struct {
	http *http.Client
	cfg  config
}

func newFxClient(base *http.Client, cfg config) *fxClient {
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &fxClient{http: &client, cfg: cfg}
}

func (c *fxClient) get(ctx context.Context, url string, accept []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &fetchError{class: "request", err: err}
	}
	req.Header.Set("Accept", strings.Join(accept, ", "))
	res, err := c.http.Do(req)
	if err != nil {
		return nil, &fetchError{class: "network", err: err}
	}
	defer res.Body.Close() //nolint:errcheck // 応答を読み終えたら閉じるだけ
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		retry, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return nil, &fetchError{class: "upstream_429", retryAfter: time.Duration(retry) * time.Second, err: errors.New("status 429")}
	case res.StatusCode == http.StatusNotFound:
		return nil, &fetchError{class: "not_found", err: errors.New("status 404")}
	case res.StatusCode >= 500:
		return nil, &fetchError{class: "upstream_5xx", err: fmt.Errorf("status %d", res.StatusCode)}
	case res.StatusCode < 200 || res.StatusCode >= 300:
		return nil, &fetchError{class: "upstream_status", err: fmt.Errorf("status %d", res.StatusCode)}
	}
	mediaType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || !contains(accept, mediaType) {
		return nil, &fetchError{class: "content_type", err: fmt.Errorf("unexpected content type %q", res.Header.Get("Content-Type"))}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(c.cfg.MaxResponseBytes)+1))
	if err != nil {
		return nil, &fetchError{class: "read", err: err}
	}
	if len(body) > c.cfg.MaxResponseBytes {
		return nil, &fetchError{class: "response_too_large", err: errors.New("response exceeds the configured limit")}
	}
	return body, nil
}

func contains(values []string, v string) bool {
	for _, value := range values {
		if value == v {
			return true
		}
	}
	return false
}

// --- フィード ---

var feedStatusPattern = regexp.MustCompile(`/status(?:es)?/([0-9]{2,20})`)

type feedDocument struct {
	Items []struct {
		Link string `xml:"link"`
		GUID string `xml:"guid"`
	} `xml:"channel>item"`
	Entries []struct {
		Links []struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
		ID string `xml:"id"`
	} `xml:"entry"`
}

// parseFeed returns status IDs in feed order. RSS 2.0 と Atom のどちらでも、
// リンクに含まれるstatusのIDだけを拾う(本文は使わず、statusの取得で埋める)。
func parseFeed(body []byte) ([]string, error) {
	var doc feedDocument
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	add := func(candidates ...string) {
		for _, c := range candidates {
			if m := feedStatusPattern.FindStringSubmatch(c); m != nil {
				if !seen[m[1]] {
					seen[m[1]] = true
					ids = append(ids, m[1])
				}
				return
			}
		}
	}
	for _, item := range doc.Items {
		add(item.Link, item.GUID)
	}
	for _, entry := range doc.Entries {
		candidates := []string{entry.ID}
		for _, link := range entry.Links {
			candidates = append([]string{link.Href}, candidates...)
		}
		add(candidates...)
	}
	return ids, nil
}

func (c *fxClient) Feed(ctx context.Context, handle string) ([]string, error) {
	url := strings.Replace(c.cfg.FeedURLTemplate, "{handle}", handle, 1)
	body, err := c.get(ctx, url, []string{"application/rss+xml", "application/atom+xml", "application/xml", "text/xml"})
	if err != nil {
		return nil, err
	}
	ids, err := parseFeed(body)
	if err != nil {
		return nil, &fetchError{class: "schema", err: err}
	}
	return ids, nil
}

// --- status ---

type fxStatus struct {
	ID               string `json:"id"`
	URL              string `json:"url"`
	Text             string `json:"text"`
	CreatedTimestamp int64  `json:"created_timestamp"`
	Likes            int64  `json:"likes"`
	Reposts          int64  `json:"reposts"`
	Quotes           int64  `json:"quotes"`
	Replies          int64  `json:"replies"`
	Sensitive        *bool  `json:"possibly_sensitive"`
	Lang             string `json:"lang"`
	Author           struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		ScreenName string `json:"screen_name"`
		AvatarURL  string `json:"avatar_url"`
	} `json:"author"`
	Media struct {
		Photos []struct {
			URL     string `json:"url"`
			Width   int    `json:"width"`
			Height  int    `json:"height"`
			AltText string `json:"altText"`
		} `json:"photos"`
		// 動画の選び方は fxtwitter-preview と同じ (#95)。
		Videos []fxvideo.Video `json:"videos"`
	} `json:"media"`
	// 返信先の形は版によって違う(IDの文字列か、screen_nameとstatusを持つ
	// オブジェクト)。どちらも受ける。
	ReplyingTo       json.RawMessage `json:"replying_to"`
	ReplyingToStatus json.RawMessage `json:"replying_to_status"`
	Quote            *fxStatus       `json:"quote"`
	RawText          fxtext.RawText  `json:"raw_text"`
	// CommunityNote is the X Community Note shown on the post (FxTwitter の
	// community_note。本文の raw_text と同じ text と facets の形)。無ければ null。
	CommunityNote *fxtext.RawText `json:"community_note"`
	// RepostedBy is set when the status came in a timeline as a repost. ポストの
	// 中身は元のポストのもので、リポスト自体のIDと時刻は無い。
	RepostedBy *struct {
		ID string `json:"id"`
	} `json:"reposted_by"`
}

const (
	maxTextBytes = 64 << 10
	// fxtwitter-preview の上限(maxFxPhotoItems)に揃える。表示は6枚目までで、残りは「+n」。
	maxPhotos = 20
	// fxtwitter-preview の上限(maxFxTextFacets)に揃える。
	maxFacets = 64
	// fxtwitter-preview の上限(maxFxVideoItems)に揃える。
	maxVideos = 4
)

func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func (st fxStatus) replyTarget() (id, handle string) {
	var obj struct {
		ScreenName string `json:"screen_name"`
		Status     string `json:"status"`
	}
	if json.Unmarshal(st.ReplyingTo, &obj) == nil && (obj.ScreenName != "" || obj.Status != "") {
		id, handle = obj.Status, obj.ScreenName
	} else {
		handle = rawString(st.ReplyingTo)
	}
	if s := rawString(st.ReplyingToStatus); s != "" {
		id = s
	}
	if !statusIDPattern.MatchString(id) {
		id = ""
	}
	if _, ok := normalizeHandle(handle); !ok {
		handle = ""
	}
	return id, handle
}

// toPost validates and narrows a status. 画像のURLは画像のホスト (mediaImageHost) の https
// だけを残す(表示は同一オリジンのプロキシ越しで、取りに行く先を固定するため)。
func (st fxStatus) toPost(wantID string, hosts xmedia.Hosts) (post, error) {
	if st.ID != wantID || !statusIDPattern.MatchString(st.ID) {
		return post{}, errors.New("status id mismatch")
	}
	if len(st.Text) > maxTextBytes || !utf8.ValidString(st.Text) || len(st.RawText.Text) > maxTextBytes || !utf8.ValidString(st.RawText.Text) || len(st.RawText.Facets) > maxFacets {
		return post{}, errors.New("invalid text")
	}
	if n := st.CommunityNote; n != nil && (len(n.Text) > maxTextBytes || !utf8.ValidString(n.Text) || len(n.Facets) > maxFacets) {
		return post{}, errors.New("invalid community note")
	}
	// 作者のIDが無いと、どのアカウントのポストか(改名をまたいで)決められない。
	if _, ok := normalizeHandle(st.Author.ScreenName); !ok || !userIDPattern.MatchString(st.Author.ID) {
		return post{}, errors.New("invalid author")
	}
	p := post{
		ID:        st.ID,
		URL:       statusURL(st.Author.ScreenName, st.ID),
		Text:      st.Text,
		CreatedAt: time.Unix(st.CreatedTimestamp, 0).UTC(),
		Author: author{
			ID: st.Author.ID, Name: truncate(st.Author.Name, 200), ScreenName: st.Author.ScreenName,
			AvatarURL: allowedImage(st.Author.AvatarURL, hosts),
		},
		Photos:    []photo{},
		HasVideo:  len(st.Media.Videos) > 0,
		Counts:    counts{Likes: st.Likes, Reposts: st.Reposts, Replies: st.Replies, Quotes: st.Quotes},
		Sensitive: st.Sensitive != nil && *st.Sensitive,
		Lang:      normalizeLang(st.Lang),
	}
	if st.CreatedTimestamp <= 0 {
		return post{}, errors.New("missing created_timestamp")
	}
	for _, ph := range st.Media.Photos {
		if len(p.Photos) == maxPhotos {
			break
		}
		if u := allowedImage(ph.URL, hosts); u != "" {
			p.Photos = append(p.Photos, photo{URL: u, Width: ph.Width, Height: ph.Height, Alt: truncate(ph.AltText, 1000)})
		}
	}
	for _, v := range st.Media.Videos {
		if len(p.Videos) == maxVideos {
			break
		}
		// 中継する MP4 は保存だけし、画面には出さない (publicPost が外す)。
		item := video{Thumb: allowedImage(v.ThumbnailURL, hosts), Source: fxvideo.StreamSource(v, hosts)}
		if v.Duration > 0 && v.Duration < 24*60*60 {
			item.DurationMS = int64(math.Round(v.Duration * 1000))
		}
		p.Videos = append(p.Videos, item)
	}
	if len(p.Videos) > 0 {
		first := p.Videos[0]
		p.VideoThumb, p.VideoSource, p.VideoDurationMS = first.Thumb, first.Source, first.DurationMS
	}
	p.MediaVersion = mediaVersionCurrent
	p.ReplyToID, p.ReplyToHandle = st.replyTarget()
	if st.Quote != nil && statusIDPattern.MatchString(st.Quote.ID) {
		p.QuoteID = st.Quote.ID
	}
	// 本文とリンクは fxtwitter-preview のカードと同じ作り方にする (#91)。
	p.Text, p.TextEntities = fxtext.Text(st.Text, st.RawText, p.QuoteID)
	p.TextVersion = textVersionFxtext
	// コミュニティノートのリンクも、本文と同じく元のURLに戻して拾う。
	if n := st.CommunityNote; n != nil && strings.TrimSpace(n.Text) != "" {
		note := &communityNote{}
		note.Text, note.Entities = fxtext.Text(n.Text, *n, "")
		p.CommunityNote = note
	}
	if st.RepostedBy != nil && userIDPattern.MatchString(st.RepostedBy.ID) {
		p.RepostedByID = st.RepostedBy.ID
	}
	return p, nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// allowedImage returns raw when it is an https URL on the image host, else "".
func allowedImage(raw string, hosts xmedia.Hosts) string {
	if prefix := hosts.ImagePrefix(); prefix != "" && strings.HasPrefix(raw, prefix) && !strings.ContainsAny(raw, " \"'<>\\") {
		return raw
	}
	return ""
}

// Status fetches one post. 引用されたポストも同じ応答に入っているので、
// 取れていれば quote として返す(別の取得をしない)。
func (c *fxClient) Status(ctx context.Context, id string) (post, *post, error) {
	p, quote, _, err := c.fetchStatus(ctx, id, false)
	return p, quote, err
}

// FeedStatus fetches a post found in a feed. フィードの「RT @…」の形の項目は
// リポスト自体のIDを指していて、FxTwitter は元のポストを返す。そのときは元の
// ポストと、頼んだID (リポスト自体のID) を repostID で返す。
func (c *fxClient) FeedStatus(ctx context.Context, id string) (p post, quote *post, repostID string, err error) {
	return c.fetchStatus(ctx, id, true)
}

func (c *fxClient) fetchStatus(ctx context.Context, id string, allowRepost bool) (post, *post, string, error) {
	if !statusIDPattern.MatchString(id) {
		return post{}, nil, "", &fetchError{class: "invalid_id", err: errors.New("invalid status id")}
	}
	body, err := c.get(ctx, c.cfg.StatusEndpoint+id, []string{"application/json"})
	if err != nil {
		return post{}, nil, "", err
	}
	var res struct {
		Code   int       `json:"code"`
		Status *fxStatus `json:"status"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Status == nil {
		return post{}, nil, "", &fetchError{class: "schema", err: errors.New("missing status")}
	}
	want, repostID := id, ""
	// リポストは元のポストより後にできるので、元のポストのIDは頼んだIDより小さい。
	if allowRepost && res.Status.ID != id && statusIDPattern.MatchString(res.Status.ID) && newerID(id, res.Status.ID) {
		want, repostID = res.Status.ID, id
	}
	p, err := res.Status.toPost(want, c.cfg.Media)
	if err != nil {
		return post{}, nil, "", &fetchError{class: "schema", err: err}
	}
	var quote *post
	if res.Status.Quote != nil {
		if q, err := res.Status.Quote.toPost(res.Status.Quote.ID, c.cfg.Media); err == nil {
			quote = &q
		}
	}
	return p, quote, repostID, nil
}

// --- 返信の一覧 ---

// maxConversationReplies caps how many replies one fetch keeps.
const maxConversationReplies = 40

// conversationItem is one entry of replies. 取れなかったポストは type が
// "tombstone" の印で返るので、それは読み飛ばす。
type conversationItem struct {
	Type string `json:"type"`
	fxStatus
}

// Conversation fetches the direct replies to a post (FxTwitter の /2/conversation)。
// 1ページ目だけを読む。返信に含まれる引用先も、取れていれば返す。
func (c *fxClient) Conversation(ctx context.Context, id string) (replies []post, quoted []post, err error) {
	if !statusIDPattern.MatchString(id) {
		return nil, nil, &fetchError{class: "invalid_id", err: errors.New("invalid status id")}
	}
	body, err := c.get(ctx, c.cfg.ConversationEndpoint+id, []string{"application/json"})
	if err != nil {
		return nil, nil, err
	}
	var res struct {
		Replies *[]conversationItem `json:"replies"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Replies == nil {
		return nil, nil, &fetchError{class: "schema", err: errors.New("missing replies")}
	}
	replies, quoted = []post{}, []post{}
	for _, item := range *res.Replies {
		if len(replies) == maxConversationReplies {
			break
		}
		if item.Type != "" && item.Type != "status" {
			continue
		}
		p, err := item.toPost(item.ID, c.cfg.Media)
		if err != nil {
			continue
		}
		// 直下の返信だけが返る。返信先が書かれていなくても、このポストへの返信として扱う。
		if p.ReplyToID == "" {
			p.ReplyToID = id
		}
		if p.ReplyToID != id {
			continue
		}
		replies = append(replies, p)
		if item.Quote != nil {
			if q, err := item.Quote.toPost(item.Quote.ID, c.cfg.Media); err == nil {
				quoted = append(quoted, q)
			}
		}
	}
	return replies, quoted, nil
}

// --- fxtwitter-preview から枠を借りる ---

type lender struct {
	api  plugin.API
	name string
}

type lendDecision struct {
	Granted bool       `json:"granted"`
	Reason  string     `json:"reason"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
}

var errLenderUnavailable = errors.New("fxtwitter-preview did not answer")

func (l lender) call(ctx context.Context, route string, params any, out any) error {
	raw, err := l.api.Anonymous().Call(ctx, "plugin/"+l.name+"/internal/"+route, params)
	if err != nil {
		return fmt.Errorf("%w: %w", errLenderUnavailable, err)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (l lender) Borrow(ctx context.Context, priority string) (lendDecision, error) {
	var d lendDecision
	err := l.call(ctx, "lend", map[string]string{"priority": priority}, &d)
	return d, err
}

func (l lender) Paused(ctx context.Context) (bool, error) {
	var res struct {
		Paused bool `json:"paused"`
	}
	err := l.call(ctx, "pause", map[string]any{}, &res)
	return res.Paused, err
}

// lenderUsage is what fxtwitter-preview tells a borrower about the current hour.
type lenderUsage struct {
	Borrowed int `json:"borrowed"`
	Pause    *struct {
		Until      time.Time `json:"until"`
		ReportedBy string    `json:"reportedBy"`
	} `json:"pause,omitempty"`
}

// Usage reads how much x-mirror borrowed this hour and the pause. 枠は使わない。
func (l lender) Usage(ctx context.Context) (lenderUsage, error) {
	var res lenderUsage
	err := l.call(ctx, "usage", map[string]any{}, &res)
	return res, err
}

// VideoMode reads fxtwitter-preview's videoPlaybackMode (#95)。
func (l lender) VideoMode(ctx context.Context) (string, error) {
	var res struct {
		Mode string `json:"videoPlaybackMode"`
	}
	err := l.call(ctx, "video-mode", map[string]any{}, &res)
	return res.Mode, err
}

func (l lender) Report429(ctx context.Context, retryAfter time.Duration) error {
	return l.call(ctx, "report-429", map[string]int{"retryAfterSeconds": int(retryAfter / time.Second)}, nil)
}
