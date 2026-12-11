package xmirror

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// profile is what x-mirror keeps for one X account's profile. Fx の応答を
// そのまま保存せず、表示に使う項目だけに絞る(post と同じ方針)。
//
// 固定ポストと関連アカウントは、FxTwitter の応答に項目が無いので持たない。
type profile struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	ScreenName  string        `json:"screenName"`
	AvatarURL   string        `json:"avatarUrl,omitempty"`
	BannerURL   string        `json:"bannerUrl,omitempty"`
	Description string        `json:"description"`
	Location    string        `json:"location,omitempty"`
	Website     *profileLink  `json:"website,omitempty"`
	Protected   bool          `json:"protected"`
	Followers   int64         `json:"followers"`
	Following   int64         `json:"following"`
	Statuses    int64         `json:"statuses"`
	MediaCount  int64         `json:"mediaCount"`
	Likes       int64         `json:"likes"`
	JoinedAt    *time.Time    `json:"joinedAt,omitempty"`
	Birthday    *birthday     `json:"birthday,omitempty"`
	Verified    *verification `json:"verification,omitempty"`
	About       *aboutAccount `json:"about,omitempty"`
}

type profileLink struct {
	URL     string `json:"url"`
	Display string `json:"display"`
}

type birthday struct {
	Day   int `json:"day,omitempty"`
	Month int `json:"month,omitempty"`
	Year  int `json:"year,omitempty"`
}

type verification struct {
	Verified   bool       `json:"verified"`
	Type       string     `json:"type,omitempty"`
	VerifiedAt *time.Time `json:"verifiedAt,omitempty"`
}

// aboutAccount is X's "このアカウントについて". FxTwitter は取れたときだけ返す。
type aboutAccount struct {
	BasedIn          string     `json:"basedIn,omitempty"`
	LocationAccurate *bool      `json:"locationAccurate,omitempty"`
	Source           string     `json:"source,omitempty"`
	UsernameChanges  *int       `json:"usernameChanges,omitempty"`
	LastRenamedAt    *time.Time `json:"lastRenamedAt,omitempty"`
}

// --- FxTwitter の応答 ---

type fxUsernameChanges struct {
	Count         *int    `json:"count"`
	LastChangedAt *string `json:"last_changed_at"`
}

type fxProfile struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ScreenName  string  `json:"screen_name"`
	AvatarURL   *string `json:"avatar_url"`
	BannerURL   *string `json:"banner_url"`
	Description string  `json:"description"`
	Location    string  `json:"location"`
	Protected   bool    `json:"protected"`
	Followers   int64   `json:"followers"`
	Following   int64   `json:"following"`
	Statuses    int64   `json:"statuses"`
	MediaCount  int64   `json:"media_count"`
	Likes       int64   `json:"likes"`
	Joined      string  `json:"joined"`
	Website     *struct {
		URL        string `json:"url"`
		DisplayURL string `json:"display_url"`
	} `json:"website"`
	Birthday     *birthday `json:"birthday"`
	Verification *struct {
		Verified   bool    `json:"verified"`
		Type       *string `json:"type"`
		VerifiedAt *string `json:"verified_at"`
	} `json:"verification"`
	AboutAccount *struct {
		BasedIn          *string            `json:"based_in"`
		LocationAccurate *bool              `json:"location_accurate"`
		Source           *string            `json:"source"`
		UsernameChanges  *fxUsernameChanges `json:"username_changes"`
	} `json:"about_account"`
	// 資料では about_account の外にも置かれている。どちらにあっても読む。
	UsernameChanges *fxUsernameChanges `json:"username_changes"`
}

const (
	maxProfileText  = 2000
	maxProfileShort = 200
)

// parseFxTime reads the time formats FxTwitter uses (X の "Mon Jan 02 15:04:05 -0700 2006"
// と ISO 8601)。読めなければ nil にして、表示から外す。
func parseFxTime(raw string) *time.Time {
	for _, layout := range []string{time.RubyDate, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			t = t.UTC()
			return &t
		}
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func cleanText(s string, max int) string {
	if !utf8.ValidString(s) {
		return ""
	}
	return truncate(strings.TrimSpace(s), max)
}

// safeWebsite keeps only http(s) links. 表示する文字列は短くし、無ければURLから作る。
func safeWebsite(raw, display string) *profileLink {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(raw) > 2048 {
		return nil
	}
	display = cleanText(display, maxProfileShort)
	if display == "" {
		display = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	}
	return &profileLink{URL: raw, Display: display}
}

// toProfile validates and narrows a profile. 画像は post と同じく pbs.twimg.com の
// https だけを残す。
func (fp fxProfile) toProfile(wantHandle string) (profile, error) {
	handle, ok := normalizeHandle(fp.ScreenName)
	if !ok || handle != wantHandle {
		return profile{}, errors.New("profile handle mismatch")
	}
	p := profile{
		ID:          cleanText(fp.ID, 32),
		Name:        cleanText(fp.Name, maxProfileShort),
		ScreenName:  fp.ScreenName,
		AvatarURL:   allowedImage(deref(fp.AvatarURL)),
		BannerURL:   allowedImage(deref(fp.BannerURL)),
		Description: cleanText(fp.Description, maxProfileText),
		Location:    cleanText(fp.Location, maxProfileShort),
		Protected:   fp.Protected,
		Followers:   max(fp.Followers, 0),
		Following:   max(fp.Following, 0),
		Statuses:    max(fp.Statuses, 0),
		MediaCount:  max(fp.MediaCount, 0),
		Likes:       max(fp.Likes, 0),
		JoinedAt:    parseFxTime(fp.Joined),
	}
	if fp.Website != nil {
		p.Website = safeWebsite(fp.Website.URL, fp.Website.DisplayURL)
	}
	if b := fp.Birthday; b != nil && b.Month >= 1 && b.Month <= 12 && b.Day >= 1 && b.Day <= 31 && b.Year >= 0 {
		p.Birthday = &birthday{Day: b.Day, Month: b.Month, Year: b.Year}
	}
	if v := fp.Verification; v != nil && v.Verified {
		p.Verified = &verification{Verified: true, Type: cleanText(deref(v.Type), 32)}
		if v.VerifiedAt != nil {
			p.Verified.VerifiedAt = parseFxTime(*v.VerifiedAt)
		}
	}
	changes := fp.UsernameChanges
	var about aboutAccount
	if a := fp.AboutAccount; a != nil {
		about.BasedIn = cleanText(deref(a.BasedIn), maxProfileShort)
		about.LocationAccurate = a.LocationAccurate
		about.Source = cleanText(deref(a.Source), maxProfileShort)
		if a.UsernameChanges != nil {
			changes = a.UsernameChanges
		}
	}
	if changes != nil && changes.Count != nil && *changes.Count >= 0 {
		n := *changes.Count
		about.UsernameChanges = &n
		if changes.LastChangedAt != nil {
			about.LastRenamedAt = parseFxTime(*changes.LastChangedAt)
		}
	}
	if about != (aboutAccount{}) {
		p.About = &about
	}
	return p, nil
}

// Profile fetches an account's profile with "このアカウントについて".
func (c *fxClient) Profile(ctx context.Context, handle string) (profile, error) {
	if _, ok := normalizeHandle(handle); !ok {
		return profile{}, &fetchError{class: "invalid_handle", err: errors.New("invalid handle")}
	}
	body, err := c.get(ctx, c.cfg.ProfileEndpoint+handle+"?about_account=1", []string{"application/json"})
	if err != nil {
		return profile{}, err
	}
	var res struct {
		User *fxProfile `json:"user"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.User == nil {
		return profile{}, &fetchError{class: "schema", err: errors.New("missing user")}
	}
	p, err := res.User.toProfile(handle)
	if err != nil {
		return profile{}, &fetchError{class: "schema", err: err}
	}
	return p, nil
}

// profileFeed is one of the three lists on a profile page.
type profileFeed string

const (
	feedPosts   profileFeed = "posts"
	feedReplies profileFeed = "replies"
	feedMedia   profileFeed = "media"
)

const profileFeedCount = 20

func (f profileFeed) valid() bool { return f == feedPosts || f == feedReplies || f == feedMedia }

func (c *fxClient) feedURL(handle string, feed profileFeed) string {
	base := c.cfg.ProfileEndpoint + handle
	switch feed {
	case feedReplies:
		return base + "/statuses?count=20&with_replies=1"
	case feedMedia:
		return base + "/media?count=20"
	}
	return base + "/statuses?count=20"
}

// ProfileFeed fetches the first page of a profile list. ほかの人のポストの
// リポストも混ざるので、引用先と同じくそのまま保存し、一覧は保存した側から読む。
func (c *fxClient) ProfileFeed(ctx context.Context, handle string, feed profileFeed) (posts []post, quoted []post, err error) {
	if _, ok := normalizeHandle(handle); !ok || !feed.valid() {
		return nil, nil, &fetchError{class: "invalid_handle", err: errors.New("invalid profile feed")}
	}
	body, err := c.get(ctx, c.feedURL(handle, feed), []string{"application/json"})
	if err != nil {
		return nil, nil, err
	}
	var res struct {
		Results *[]conversationItem `json:"results"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Results == nil {
		return nil, nil, &fetchError{class: "schema", err: errors.New("missing results")}
	}
	posts, quoted = []post{}, []post{}
	for _, item := range *res.Results {
		if len(posts) == profileFeedCount {
			break
		}
		if item.Type != "" && item.Type != "status" {
			continue
		}
		p, err := item.toPost(item.ID)
		if err != nil {
			continue
		}
		posts = append(posts, p)
		if item.Quote != nil {
			if q, err := item.Quote.toPost(item.Quote.ID); err == nil {
				quoted = append(quoted, q)
			}
		}
	}
	return posts, quoted, nil
}

// --- 保存 ---

type storedProfile struct {
	Profile   *profile
	State     string // ok / not_found
	FetchedAt time.Time
	LastError string
}

func (s *store) Profile(ctx context.Context, handle string) (*storedProfile, error) {
	var raw []byte
	var out storedProfile
	var lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT payload, state, fetched_at, last_error FROM xm_profile WHERE handle = $1`, handle).
		Scan(&raw, &out.State, &out.FetchedAt, &lastError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out.LastError = lastError.String
	if raw != nil {
		var p profile
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		out.Profile = &p
	}
	return &out, nil
}

// SaveProfile records a fetch. p が nil なら、前に取れた中身は残して結果だけを書く
// (取れなくなっても、前の表示を消さない)。見つからなかったときは中身も消す。
func (s *store) SaveProfile(ctx context.Context, handle string, p *profile, state, errClass string, now time.Time) error {
	var payload []byte
	if p != nil {
		var err error
		if payload, err = json.Marshal(p); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_profile (handle, payload, state, fetched_at, last_error)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''))
		ON CONFLICT (handle) DO UPDATE SET
			payload = CASE WHEN EXCLUDED.payload IS NOT NULL OR EXCLUDED.state = 'not_found' THEN EXCLUDED.payload ELSE xm_profile.payload END,
			state = EXCLUDED.state,
			fetched_at = EXCLUDED.fetched_at,
			last_error = EXCLUDED.last_error
	`, handle, payload, state, now.UTC(), errClass)
	return err
}

type feedState struct {
	FetchedAt time.Time
	LastError string
}

func (s *store) ProfileFeedState(ctx context.Context, handle string, feed profileFeed) (*feedState, error) {
	var st feedState
	var lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT fetched_at, last_error FROM xm_profile_feed WHERE handle = $1 AND feed = $2`, handle, string(feed)).
		Scan(&st.FetchedAt, &lastError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.LastError = lastError.String
	return &st, nil
}

func (s *store) MarkProfileFeed(ctx context.Context, handle string, feed profileFeed, errClass string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_profile_feed (handle, feed, fetched_at, last_error) VALUES ($1, $2, $3, NULLIF($4, ''))
		ON CONFLICT (handle, feed) DO UPDATE SET fetched_at = EXCLUDED.fetched_at, last_error = EXCLUDED.last_error
	`, handle, string(feed), now.UTC(), errClass)
	return err
}

// ProfilePosts lists the stored posts of an account for one of the three lists.
// 取得した分も購読で取り込んだ分も、作者で絞って新しい順に並べる。
func (s *store) ProfilePosts(ctx context.Context, handle string, feed profileFeed, untilID string, withDeleted bool, limit int) ([]storedPost, error) {
	filter := "reply_to_post_id IS NULL"
	switch feed {
	case feedReplies:
		filter = "true"
	case feedMedia:
		filter = "(jsonb_array_length(COALESCE(payload->'photos', '[]'::jsonb)) > 0 OR COALESCE((payload->>'hasVideo')::boolean, false))"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT payload, state, deleted_at FROM xm_post
		WHERE handle = $1 AND `+filter+` AND ($2 OR state = 'visible')
		  AND ($3 = '' OR (posted_at, post_id) < (SELECT posted_at, post_id FROM xm_post WHERE post_id = $3))
		ORDER BY posted_at DESC, post_id DESC
		LIMIT $4
	`, handle, withDeleted, untilID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []storedPost{}
	for rows.Next() {
		var raw []byte
		var sp storedPost
		if err := rows.Scan(&raw, &sp.State, &sp.DeletedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &sp.Post); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// --- 取りに行く ---

const (
	// プロフィールはめったに変わらないので、半日は取り直さない。
	profileRefresh = 12 * time.Hour
	// 一覧は返信の一覧と同じ間隔にする。
	profileFeedRefresh = conversationRefresh
)

// spend checks the pause and takes one from x-mirror's own "tree" budget.
// 取れなければ false を返す(呼び出し側は手元の分だけを出す)。
func (p *poller) spend(ctx context.Context, now time.Time) (bool, error) {
	paused, err := p.lender.Paused(ctx)
	if err != nil || paused {
		return false, err
	}
	return p.store.TakeBudget(ctx, "tree", p.cfg.TreePerHour, now)
}

// FetchProfile fetches a profile for the profile page when the stored one is old.
func (p *poller) FetchProfile(ctx context.Context, handle string, now time.Time) error {
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	if b, err := p.store.Blocked(ctx, handle); err != nil || b != nil {
		return err
	}
	last, err := p.store.Profile(ctx, handle)
	if err != nil {
		return err
	}
	if last != nil && now.Sub(last.FetchedAt) < profileRefresh {
		return nil
	}
	if ok, err := p.spend(ctx, now); err != nil || !ok {
		return err
	}
	got, err := p.client.Profile(ctx, handle)
	switch {
	case err == nil:
		return p.store.SaveProfile(ctx, handle, &got, "ok", "", now)
	case p.handle429(ctx, err) != nil:
		return nil
	case errorClass(err) == "not_found":
		return p.store.SaveProfile(ctx, handle, nil, "not_found", "not_found", now)
	}
	p.log.Info("x-mirror could not fetch a profile", "handle", handle, "class", errorClass(err))
	state := "ok"
	if last != nil {
		state = last.State
	}
	return p.store.SaveProfile(ctx, handle, nil, state, errorClass(err), now)
}

// FetchProfileFeed fetches the first page of a profile list when it is old.
func (p *poller) FetchProfileFeed(ctx context.Context, handle string, feed profileFeed, now time.Time) error {
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	if b, err := p.store.Blocked(ctx, handle); err != nil || b != nil {
		return err
	}
	last, err := p.store.ProfileFeedState(ctx, handle, feed)
	if err != nil {
		return err
	}
	if last != nil && now.Sub(last.FetchedAt) < profileFeedRefresh {
		return nil
	}
	if ok, err := p.spend(ctx, now); err != nil || !ok {
		return err
	}
	// 「ポスト」のタブは既定のタイムラインを使う。既定が落ちている間は、返信を含む
	// 方を取って保存し、一覧の側で返信を除いて出す (ProfilePosts は返信を出さない)。
	source := feed
	fallback := p.feedFallback()
	if feed == feedPosts && fallback.active(now) {
		source = feedReplies
	}
	posts, quoted, err := p.client.ProfileFeed(ctx, handle, source)
	if err != nil && source == feedPosts && fallbackWorthy(errorClass(err)) {
		p.log.Warn("x-mirror switched to the timeline with replies", "handle", handle, "class", errorClass(err), "for", feedFallbackWindow)
		fallback.start(now)
		if ok, spendErr := p.spend(ctx, now); spendErr != nil || !ok {
			return spendErr
		}
		posts, quoted, err = p.client.ProfileFeed(ctx, handle, feedReplies)
	}
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return nil
		}
		p.log.Info("x-mirror could not fetch a profile list", "handle", handle, "feed", feed, "class", errorClass(err))
		return p.store.MarkProfileFeed(ctx, handle, feed, errorClass(err), now)
	}
	for _, q := range append(quoted, posts...) {
		if err := p.store.SavePost(ctx, normalizedScreenName(q.Author.ScreenName), q, false, now); err != nil {
			return err
		}
	}
	return p.store.MarkProfileFeed(ctx, handle, feed, "", now)
}
