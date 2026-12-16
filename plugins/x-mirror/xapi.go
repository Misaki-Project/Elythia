package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
)

// X API (公式の v2) を取得先の1つとして使う (#133)。
//
// 応答は FxTwitter の形 (fxStatus / fxProfile) に写してから、FxTwitter と同じ
// toPost / toProfile で検査する。保存する形と検査は、取得先によらず1つにする。
//
// X API は従量課金なので、読んだポストとアカウントの数を月ごとに数え、設定の
// 上限 (xApiMonthlyReads) に達したら使わない。429・認証の失敗・落ちているときは、
// しばらく使わずに FxTwitter に任せる。

const (
	// xapiTweetFields are what a post needs. 返信先・引用・リポストは referenced_tweets から。
	xapiTweetFields = "created_at,author_id,lang,possibly_sensitive,public_metrics,entities,attachments,referenced_tweets,in_reply_to_user_id,note_tweet"
	xapiExpansions  = "author_id,attachments.media_keys,referenced_tweets.id,referenced_tweets.id.author_id,referenced_tweets.id.attachments.media_keys,in_reply_to_user_id"
	xapiMediaFields = "type,url,preview_image_url,width,height,alt_text,duration_ms,variants"
	xapiUserFields  = "name,username,profile_image_url,profile_banner_url,description,location,protected,verified,verified_type,created_at,public_metrics,url,entities"
	// xapiPageSize is how many posts one timeline or search reads (課金を抑えるため小さく)。
	xapiPageSize = 20
	// xapiCacheTTL is how long posts read with a timeline are kept for FeedStatus.
	xapiCacheTTL = 10 * time.Minute
	// xapiDownFor is how long the X API rests after it failed.
	xapiDownFor = 5 * time.Minute
)

type xapiClient struct {
	http  *http.Client
	cfg   config
	store *store
	now   func() time.Time

	mu        sync.Mutex
	downUntil time.Time
	// cache keeps posts read with a timeline, so that FeedStatus does not read
	// them again (同じポストに2回課金しない)。
	cache map[string]xapiCached
	// ids remembers the account ID of a handle, to read a timeline by handle.
	ids map[string]string
}

type xapiCached struct {
	post     post
	quote    *post
	repostID string
	until    time.Time
}

// newXAPIClient returns nil when the X API is not configured.
func newXAPIClient(base *http.Client, cfg config, s *store) *xapiClient {
	if !cfg.XAPI.enabled() {
		return nil
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &xapiClient{http: &client, cfg: cfg, store: s, now: time.Now, cache: map[string]xapiCached{}, ids: map[string]string{}}
}

// ready reports whether the X API may be used now: 設定があり、休んでおらず、
// 今月の上限に達していない。
func (c *xapiClient) ready(ctx context.Context) bool {
	if c == nil || !c.cfg.XAPI.enabled() {
		return false
	}
	c.mu.Lock()
	down := c.now().Before(c.downUntil)
	c.mu.Unlock()
	if down {
		return false
	}
	used, err := c.store.XAPIReads(ctx, c.now())
	return err == nil && used < c.cfg.XAPI.MonthlyReads
}

func (c *xapiClient) rest(until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until.After(c.downUntil) {
		c.downUntil = until
	}
}

// xapiResponse is the envelope of every X API answer.
type xapiResponse struct {
	Data     json.RawMessage `json:"data"`
	Includes struct {
		Users  []xapiUser  `json:"users"`
		Tweets []xapiTweet `json:"tweets"`
		Media  []xapiMedia `json:"media"`
	} `json:"includes"`
	Errors []struct {
		Type  string `json:"type"`
		Title string `json:"title"`
	} `json:"errors"`
}

type xapiURL struct {
	URL         string `json:"url"`
	ExpandedURL string `json:"expanded_url"`
	MediaKey    string `json:"media_key"`
}

type xapiTweet struct {
	ID                string `json:"id"`
	Text              string `json:"text"`
	CreatedAt         string `json:"created_at"`
	AuthorID          string `json:"author_id"`
	Lang              string `json:"lang"`
	PossiblySensitive bool   `json:"possibly_sensitive"`
	InReplyToUserID   string `json:"in_reply_to_user_id"`
	PublicMetrics     struct {
		Retweets int64 `json:"retweet_count"`
		Replies  int64 `json:"reply_count"`
		Likes    int64 `json:"like_count"`
		Quotes   int64 `json:"quote_count"`
	} `json:"public_metrics"`
	Entities struct {
		URLs []xapiURL `json:"urls"`
	} `json:"entities"`
	NoteTweet *struct {
		Text     string `json:"text"`
		Entities struct {
			URLs []xapiURL `json:"urls"`
		} `json:"entities"`
	} `json:"note_tweet"`
	Attachments struct {
		MediaKeys []string `json:"media_keys"`
	} `json:"attachments"`
	ReferencedTweets []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"referenced_tweets"`
}

type xapiMedia struct {
	MediaKey        string `json:"media_key"`
	Type            string `json:"type"`
	URL             string `json:"url"`
	PreviewImageURL string `json:"preview_image_url"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	AltText         string `json:"alt_text"`
	DurationMS      int64  `json:"duration_ms"`
	Variants        []struct {
		BitRate     int    `json:"bit_rate"`
		ContentType string `json:"content_type"`
		URL         string `json:"url"`
	} `json:"variants"`
}

type xapiUser struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Username         string `json:"username"`
	ProfileImageURL  string `json:"profile_image_url"`
	ProfileBannerURL string `json:"profile_banner_url"`
	Description      string `json:"description"`
	Location         string `json:"location"`
	Protected        bool   `json:"protected"`
	Verified         bool   `json:"verified"`
	VerifiedType     string `json:"verified_type"`
	CreatedAt        string `json:"created_at"`
	URL              string `json:"url"`
	PublicMetrics    struct {
		Followers int64 `json:"followers_count"`
		Following int64 `json:"following_count"`
		Tweets    int64 `json:"tweet_count"`
		Likes     int64 `json:"like_count"`
		Media     int64 `json:"media_count"`
	} `json:"public_metrics"`
	Entities struct {
		URL struct {
			URLs []struct {
				ExpandedURL string `json:"expanded_url"`
				DisplayURL  string `json:"display_url"`
			} `json:"urls"`
		} `json:"url"`
	} `json:"entities"`
}

// get calls the X API. 呼ぶ前に今月の上限を確かめ、読んだ数は応答から数えて足す。
func (c *xapiClient) get(ctx context.Context, path string, query url.Values) (*xapiResponse, error) {
	if !c.ready(ctx) {
		return nil, &fetchError{class: "x_api_unavailable", err: errors.New("the X API is not available now")}
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.RequestTimeout)
	defer cancel()
	target := c.cfg.XAPI.Endpoint + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &fetchError{class: "request", err: err}
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.XAPI.BearerToken)
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		c.rest(c.now().Add(xapiDownFor))
		return nil, &fetchError{class: "network", err: err}
	}
	defer res.Body.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		// 次に使える時刻は x-rate-limit-reset (UNIX秒)。無ければ15分休む。
		until := c.now().Add(15 * time.Minute)
		if reset, err := strconv.ParseInt(res.Header.Get("X-Rate-Limit-Reset"), 10, 64); err == nil && reset > 0 {
			until = time.Unix(reset, 0)
		}
		c.rest(until)
		return nil, &fetchError{class: "x_api_429", err: errors.New("status 429")}
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusPaymentRequired:
		// 認証情報・契約・残高の問題は、すぐには直らない。
		c.rest(c.now().Add(time.Hour))
		return nil, &fetchError{class: "x_api_auth", err: fmt.Errorf("status %d", res.StatusCode)}
	case res.StatusCode == http.StatusNotFound:
		return nil, &fetchError{class: "not_found", err: errors.New("status 404")}
	case res.StatusCode >= 500:
		c.rest(c.now().Add(xapiDownFor))
		return nil, &fetchError{class: "upstream_5xx", err: fmt.Errorf("status %d", res.StatusCode)}
	case res.StatusCode != http.StatusOK:
		return nil, &fetchError{class: "upstream_status", err: fmt.Errorf("status %d", res.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(c.cfg.MaxResponseBytes)+1))
	if err != nil {
		return nil, &fetchError{class: "read", err: err}
	}
	if len(body) > c.cfg.MaxResponseBytes {
		return nil, &fetchError{class: "response_too_large", err: errors.New("response exceeds the configured limit")}
	}
	var out xapiResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, &fetchError{class: "schema", err: err}
	}
	if err := c.store.AddXAPIReads(ctx, out.reads(), c.now()); err != nil {
		return nil, err
	}
	return &out, nil
}

// reads counts the posts and accounts an answer carries (課金の単位に合わせる)。
func (r *xapiResponse) reads() int {
	n := len(r.Includes.Tweets) + len(r.Includes.Users)
	trimmed := strings.TrimSpace(string(r.Data))
	switch {
	case strings.HasPrefix(trimmed, "["):
		var items []json.RawMessage
		if json.Unmarshal(r.Data, &items) == nil {
			n += len(items)
		}
	case strings.HasPrefix(trimmed, "{"):
		n++
	}
	return n
}

// notFound reports an answer without data whose errors say the thing is gone.
func (r *xapiResponse) notFound() bool {
	for _, e := range r.Errors {
		if strings.HasSuffix(e.Type, "/resource-not-found") || strings.EqualFold(e.Title, "Not Found Error") {
			return true
		}
	}
	return false
}

func tweetQuery() url.Values {
	return url.Values{
		"tweet.fields": {xapiTweetFields},
		"expansions":   {xapiExpansions},
		"media.fields": {xapiMediaFields},
		"user.fields":  {"name,username,profile_image_url"},
	}
}

// --- X API の応答を FxTwitter の形に写す ---

var xapiEscapes = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">")

// xapiText makes the text FxTwitter would give: 短縮URLを元のURLに戻し、
// メディアのURLは消す (画像と動画は別に出す)。長文は note_tweet を使う。
func xapiText(t xapiTweet) string {
	text, urls := t.Text, t.Entities.URLs
	if t.NoteTweet != nil && t.NoteTweet.Text != "" {
		text, urls = t.NoteTweet.Text, t.NoteTweet.Entities.URLs
	}
	for _, u := range urls {
		if u.URL == "" {
			continue
		}
		replacement := u.ExpandedURL
		if u.MediaKey != "" {
			replacement = ""
		}
		text = strings.Replace(text, u.URL, replacement, 1)
	}
	return strings.TrimSpace(xapiEscapes.Replace(text))
}

func (r *xapiResponse) user(id string) *xapiUser {
	for i := range r.Includes.Users {
		if r.Includes.Users[i].ID == id {
			return &r.Includes.Users[i]
		}
	}
	return nil
}

func (r *xapiResponse) tweet(id string) *xapiTweet {
	for i := range r.Includes.Tweets {
		if r.Includes.Tweets[i].ID == id {
			return &r.Includes.Tweets[i]
		}
	}
	return nil
}

func (r *xapiResponse) media(key string) *xapiMedia {
	for i := range r.Includes.Media {
		if r.Includes.Media[i].MediaKey == key {
			return &r.Includes.Media[i]
		}
	}
	return nil
}

func (t xapiTweet) ref(kind string) string {
	for _, ref := range t.ReferencedTweets {
		if ref.Type == kind {
			return ref.ID
		}
	}
	return ""
}

// status turns a post into FxTwitter's shape. withQuote は引用先も写すか
// (引用先の中の引用までは写さない。FxTwitter も1段だけ)。
func (r *xapiResponse) status(t xapiTweet, withQuote bool) fxStatus {
	var st fxStatus
	st.ID = t.ID
	st.Text = xapiText(t)
	if created, err := time.Parse(time.RFC3339, t.CreatedAt); err == nil {
		st.CreatedTimestamp = created.Unix()
	}
	st.Likes, st.Reposts, st.Replies, st.Quotes = t.PublicMetrics.Likes, t.PublicMetrics.Retweets, t.PublicMetrics.Replies, t.PublicMetrics.Quotes
	sensitive := t.PossiblySensitive
	st.Sensitive = &sensitive
	st.Lang = t.Lang
	if u := r.user(t.AuthorID); u != nil {
		st.Author.ID, st.Author.Name, st.Author.ScreenName, st.Author.AvatarURL = u.ID, u.Name, u.Username, u.ProfileImageURL
	}
	for _, key := range t.Attachments.MediaKeys {
		m := r.media(key)
		if m == nil {
			continue
		}
		switch m.Type {
		case "photo":
			st.Media.Photos = append(st.Media.Photos, struct {
				URL     string `json:"url"`
				Width   int    `json:"width"`
				Height  int    `json:"height"`
				AltText string `json:"altText"`
			}{URL: m.URL, Width: m.Width, Height: m.Height, AltText: m.AltText})
		case "video", "animated_gif":
			v := fxvideo.Video{Type: "video", ThumbnailURL: m.PreviewImageURL, Duration: float64(m.DurationMS) / 1000}
			if m.Type == "animated_gif" {
				v.Type = "gif"
			}
			for _, variant := range m.Variants {
				if variant.ContentType == "video/mp4" {
					v.Formats = append(v.Formats, fxvideo.Format{URL: variant.URL, Container: "mp4", Bitrate: variant.BitRate})
				}
			}
			st.Media.Videos = append(st.Media.Videos, v)
		}
	}
	if id := t.ref("replied_to"); id != "" {
		st.ReplyingToStatus, _ = json.Marshal(id)
	}
	if u := r.user(t.InReplyToUserID); u != nil {
		st.ReplyingTo, _ = json.Marshal(u.Username)
	}
	if id := t.ref("quoted"); id != "" && withQuote {
		if q := r.tweet(id); q != nil {
			quote := r.status(*q, false)
			st.Quote = &quote
		}
	}
	return st
}

// post validates a post read from the X API. リポストなら元のポストを返し、
// repostID にリポスト自体のIDを入れる (FxTwitter のフィードと同じ扱い)。
func (r *xapiResponse) post(t xapiTweet, hosts func() config) (got post, quote *post, repostID string, err error) {
	cfg := hosts()
	if orig := t.ref("retweeted"); orig != "" {
		inner := r.tweet(orig)
		if inner == nil {
			return post{}, nil, "", &fetchError{class: "schema", err: errors.New("missing reposted post")}
		}
		repostID, t = t.ID, *inner
	}
	st := r.status(t, true)
	got, err = st.toPost(t.ID, cfg.Media)
	if err != nil {
		return post{}, nil, "", &fetchError{class: "schema", err: err}
	}
	// X API ではコミュニティノートが分からないので、保存するときに前のノートを残す。
	got.NoteUnknown = true
	if st.Quote != nil {
		if q, err := st.Quote.toPost(st.Quote.ID, cfg.Media); err == nil {
			q.NoteUnknown = true
			quote = &q
		}
	}
	return got, quote, repostID, nil
}

func (r *xapiResponse) tweets() ([]xapiTweet, error) {
	if len(r.Data) == 0 || string(r.Data) == "null" {
		return []xapiTweet{}, nil
	}
	var out []xapiTweet
	if err := json.Unmarshal(r.Data, &out); err != nil {
		return nil, &fetchError{class: "schema", err: err}
	}
	return out, nil
}

func (u xapiUser) profile() fxProfile {
	fp := fxProfile{ID: u.ID, Name: u.Name, ScreenName: u.Username, Description: u.Description, Location: u.Location, Protected: u.Protected,
		Followers: u.PublicMetrics.Followers, Following: u.PublicMetrics.Following, Statuses: u.PublicMetrics.Tweets, Likes: u.PublicMetrics.Likes, MediaCount: u.PublicMetrics.Media, Joined: u.CreatedAt}
	if u.ProfileImageURL != "" {
		// X API の画像は小さい (_normal)。FxTwitter と同じく大きい方にする。
		avatar := strings.Replace(u.ProfileImageURL, "_normal.", "_400x400.", 1)
		fp.AvatarURL = &avatar
	}
	if u.ProfileBannerURL != "" {
		banner := u.ProfileBannerURL
		fp.BannerURL = &banner
	}
	if urls := u.Entities.URL.URLs; len(urls) > 0 && urls[0].ExpandedURL != "" {
		fp.Website = &struct {
			URL        string `json:"url"`
			DisplayURL string `json:"display_url"`
		}{URL: urls[0].ExpandedURL, DisplayURL: urls[0].DisplayURL}
	}
	if u.Verified {
		kind := u.VerifiedType
		fp.Verification = &struct {
			Verified   bool    `json:"verified"`
			Type       *string `json:"type"`
			VerifiedAt *string `json:"verified_at"`
		}{Verified: true, Type: &kind}
	}
	return fp
}

// --- 取得先としての操作 (fxClient と同じ形) ---

func (c *xapiClient) remember(handle, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.ids) >= 10000 {
		// 名前で引いた人を覚え続けない。購読中の人は次の回にまた覚える。
		c.ids = map[string]string{}
	}
	c.ids[handle] = id
}

func (c *xapiClient) lookup(handle string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ids[handle]
}

func (c *xapiClient) cached(id string) (xapiCached, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	got, ok := c.cache[id]
	if !ok || c.now().After(got.until) {
		delete(c.cache, id)
		return xapiCached{}, false
	}
	return got, true
}

func (c *xapiClient) keep(id string, got xapiCached) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, v := range c.cache {
		if now.After(v.until) {
			delete(c.cache, k)
		}
	}
	got.until = now.Add(xapiCacheTTL)
	c.cache[id] = got
}

func (c *xapiClient) config() config { return c.cfg }

// Feed lists the newest posts of an account by handle. 一緒に読んだポストは
// 覚えておき、FeedStatus で読み直さない。
func (c *xapiClient) Feed(ctx context.Context, handle string) ([]string, error) {
	id := c.lookup(handle)
	if id == "" {
		p, err := c.Profile(ctx, handle)
		if err != nil {
			return nil, err
		}
		id = p.ID
	}
	q := tweetQuery()
	q.Set("max_results", strconv.Itoa(xapiPageSize))
	res, err := c.get(ctx, "/2/users/"+id+"/tweets", q)
	if err != nil {
		return nil, err
	}
	items, err := res.tweets()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, t := range items {
		got, quote, repostID, err := res.post(t, c.config)
		if err != nil {
			continue
		}
		ids = append(ids, t.ID)
		c.keep(t.ID, xapiCached{post: got, quote: quote, repostID: repostID})
	}
	return ids, nil
}

// cachedStatus returns a post Feed already read (課金しない)。
func (c *xapiClient) cachedStatus(id string) (post, *post, string, bool) {
	got, ok := c.cached(id)
	return got.post, got.quote, got.repostID, ok
}

// FeedStatus returns a post found by Feed, reading it only when it was not kept.
func (c *xapiClient) FeedStatus(ctx context.Context, id string) (post, *post, string, error) {
	if p, q, repostID, ok := c.cachedStatus(id); ok {
		return p, q, repostID, nil
	}
	return c.fetchStatus(ctx, id, true)
}

// Status reads one post.
func (c *xapiClient) Status(ctx context.Context, id string) (post, *post, error) {
	p, q, _, err := c.fetchStatus(ctx, id, false)
	return p, q, err
}

func (c *xapiClient) fetchStatus(ctx context.Context, id string, allowRepost bool) (post, *post, string, error) {
	if !statusIDPattern.MatchString(id) {
		return post{}, nil, "", &fetchError{class: "invalid_id", err: errors.New("invalid status id")}
	}
	res, err := c.get(ctx, "/2/tweets/"+id, tweetQuery())
	if err != nil {
		return post{}, nil, "", err
	}
	if len(res.Data) == 0 || string(res.Data) == "null" {
		if res.notFound() {
			return post{}, nil, "", &fetchError{class: "not_found", err: errors.New("post not found")}
		}
		return post{}, nil, "", &fetchError{class: "schema", err: errors.New("missing data")}
	}
	var t xapiTweet
	if err := json.Unmarshal(res.Data, &t); err != nil || t.ID != id {
		return post{}, nil, "", &fetchError{class: "schema", err: errors.New("post id mismatch")}
	}
	got, quote, repostID, err := res.post(t, c.config)
	if err != nil {
		return post{}, nil, "", err
	}
	if repostID != "" && !allowRepost {
		// 頼んだのはリポスト自体。元のポストを、元のIDのまま返す。
		repostID = ""
	}
	return got, quote, repostID, nil
}

// Conversation reads the direct replies to a post (直近7日の検索)。
func (c *xapiClient) Conversation(ctx context.Context, id string) (replies []post, quoted []post, err error) {
	if !statusIDPattern.MatchString(id) {
		return nil, nil, &fetchError{class: "invalid_id", err: errors.New("invalid status id")}
	}
	q := tweetQuery()
	q.Set("query", "conversation_id:"+id)
	q.Set("max_results", strconv.Itoa(xapiPageSize))
	res, err := c.get(ctx, "/2/tweets/search/recent", q)
	if err != nil {
		return nil, nil, err
	}
	items, err := res.tweets()
	if err != nil {
		return nil, nil, err
	}
	replies, quoted = []post{}, []post{}
	for _, t := range items {
		if t.ref("replied_to") != id || len(replies) == maxConversationReplies {
			continue
		}
		got, quote, _, err := res.post(t, c.config)
		if err != nil {
			continue
		}
		replies = append(replies, got)
		if quote != nil {
			quoted = append(quoted, *quote)
		}
	}
	return replies, quoted, nil
}

func (c *xapiClient) fetchUser(ctx context.Context, path string) (profile, error) {
	res, err := c.get(ctx, path, url.Values{"user.fields": {xapiUserFields}})
	if err != nil {
		return profile{}, err
	}
	if len(res.Data) == 0 || string(res.Data) == "null" {
		if res.notFound() {
			return profile{}, &fetchError{class: "not_found", err: errors.New("account not found")}
		}
		return profile{}, &fetchError{class: "schema", err: errors.New("missing user")}
	}
	var u xapiUser
	if err := json.Unmarshal(res.Data, &u); err != nil {
		return profile{}, &fetchError{class: "schema", err: err}
	}
	p, err := u.profile().toProfile(c.cfg.Media)
	if err != nil {
		return profile{}, &fetchError{class: "schema", err: err}
	}
	c.remember(normalizedScreenName(p.ScreenName), p.ID)
	return p, nil
}

// Profile reads whoever uses handle now.
func (c *xapiClient) Profile(ctx context.Context, handle string) (profile, error) {
	if _, ok := normalizeHandle(handle); !ok {
		return profile{}, &fetchError{class: "invalid_handle", err: errors.New("invalid handle")}
	}
	p, err := c.fetchUser(ctx, "/2/users/by/username/"+url.PathEscape(handle))
	if err == nil && normalizedScreenName(p.ScreenName) != handle {
		return profile{}, &fetchError{class: "schema", err: errors.New("profile handle mismatch")}
	}
	return p, err
}

// ProfileByID reads an account by its ID.
func (c *xapiClient) ProfileByID(ctx context.Context, xUserID string) (profile, error) {
	if !userIDPattern.MatchString(xUserID) {
		return profile{}, &fetchError{class: "invalid_handle", err: errors.New("invalid account id")}
	}
	p, err := c.fetchUser(ctx, "/2/users/"+xUserID)
	if err == nil && p.ID != xUserID {
		return profile{}, &fetchError{class: "schema", err: errors.New("profile id mismatch")}
	}
	return p, err
}

// ProfileFeed reads the first page of a profile list. 「メディア」は、読んだ
// 中から画像か動画のあるポストを残す (X API に絞り込みが無いため)。
func (c *xapiClient) ProfileFeed(ctx context.Context, xUserID string, feed profileFeed) (posts []post, quoted []post, err error) {
	if !userIDPattern.MatchString(xUserID) || !feed.valid() {
		return nil, nil, &fetchError{class: "invalid_handle", err: errors.New("invalid profile feed")}
	}
	q := tweetQuery()
	q.Set("max_results", strconv.Itoa(xapiPageSize))
	if feed == feedPosts {
		q.Set("exclude", "replies")
	}
	res, err := c.get(ctx, "/2/users/"+xUserID+"/tweets", q)
	if err != nil {
		return nil, nil, err
	}
	items, err := res.tweets()
	if err != nil {
		return nil, nil, err
	}
	posts, quoted = []post{}, []post{}
	for _, t := range items {
		got, quote, repostID, err := res.post(t, c.config)
		if err != nil {
			continue
		}
		if repostID != "" {
			got.RepostedByID = xUserID
		}
		if feed == feedMedia && (repostID != "" || (len(got.Photos) == 0 && len(got.Videos) == 0)) {
			continue
		}
		posts = append(posts, got)
		if quote != nil {
			quoted = append(quoted, *quote)
		}
	}
	return posts, quoted, nil
}
