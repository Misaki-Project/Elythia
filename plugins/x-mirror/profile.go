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

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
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

// toProfile validates and narrows a profile. 画像は post と同じく画像のホストの
// https だけを残す。
func (fp fxProfile) toProfile(hosts xmedia.Hosts) (profile, error) {
	if _, ok := normalizeHandle(fp.ScreenName); !ok || !userIDPattern.MatchString(fp.ID) {
		return profile{}, errors.New("invalid profile")
	}
	p := profile{
		ID:          fp.ID,
		Name:        cleanText(fp.Name, maxProfileShort),
		ScreenName:  fp.ScreenName,
		AvatarURL:   allowedImage(deref(fp.AvatarURL), hosts),
		BannerURL:   allowedImage(deref(fp.BannerURL), hosts),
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

// idRef names an account by its ID in FxTwitter's profile routes. フィード
// (feed.xml) はハンドルでしか引けないが、/2/profile の経路は "id:" を受ける。
func idRef(xUserID string) string { return "id:" + xUserID }

// Profile fetches the profile of whoever uses handle now, with "このアカウントについて".
func (c *fxClient) Profile(ctx context.Context, handle string) (profile, error) {
	if _, ok := normalizeHandle(handle); !ok {
		return profile{}, &fetchError{class: "invalid_handle", err: errors.New("invalid handle")}
	}
	p, err := c.fetchProfile(ctx, handle)
	if err == nil && normalizedScreenName(p.ScreenName) != handle {
		return profile{}, &fetchError{class: "schema", err: errors.New("profile handle mismatch")}
	}
	return p, err
}

// ProfileByID fetches a profile by account ID. 改名していても同じ人を引ける。
func (c *fxClient) ProfileByID(ctx context.Context, xUserID string) (profile, error) {
	if !userIDPattern.MatchString(xUserID) {
		return profile{}, &fetchError{class: "invalid_handle", err: errors.New("invalid account id")}
	}
	p, err := c.fetchProfile(ctx, idRef(xUserID))
	if err == nil && p.ID != xUserID {
		return profile{}, &fetchError{class: "schema", err: errors.New("profile id mismatch")}
	}
	return p, err
}

func (c *fxClient) fetchProfile(ctx context.Context, ref string) (profile, error) {
	body, err := c.get(ctx, c.cfg.ProfileEndpoint+ref+"?about_account=1", []string{"application/json"})
	if err != nil {
		return profile{}, err
	}
	var res struct {
		User *fxProfile `json:"user"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.User == nil {
		return profile{}, &fetchError{class: "schema", err: errors.New("missing user")}
	}
	p, err := res.User.toProfile(c.cfg.Media)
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

func (c *fxClient) feedURL(xUserID string, feed profileFeed) string {
	base := c.cfg.ProfileEndpoint + idRef(xUserID)
	switch feed {
	case feedReplies:
		return base + "/statuses?count=20&with_replies=1"
	case feedMedia:
		return base + "/media?count=20"
	}
	return base + "/statuses?count=20"
}

// ProfileFeed fetches the first page of a profile list by account ID. ほかの人の
// ポストのリポストも混ざるので、引用先と同じくそのまま保存し、一覧は保存した側から読む。
func (c *fxClient) ProfileFeed(ctx context.Context, xUserID string, feed profileFeed) (posts []post, quoted []post, err error) {
	if !userIDPattern.MatchString(xUserID) || !feed.valid() {
		return nil, nil, &fetchError{class: "invalid_handle", err: errors.New("invalid profile feed")}
	}
	body, err := c.get(ctx, c.feedURL(xUserID, feed), []string{"application/json"})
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
		p, err := item.toPost(item.ID, c.cfg.Media)
		if err != nil {
			continue
		}
		posts = append(posts, p)
		if item.Quote != nil {
			if q, err := item.Quote.toPost(item.Quote.ID, c.cfg.Media); err == nil {
				quoted = append(quoted, q)
			}
		}
	}
	return posts, quoted, nil
}

// --- 保存 ---

type storedProfile struct {
	Profile   *profile
	Handle    string // 最後に確かめたハンドル
	State     string // ok / not_found
	FetchedAt time.Time
	LastError string
	// Protected is the last known protected state (#158)。中身が消えても残る。
	Protected bool
}

// ProfileIDByHandle returns the account whose stored profile last used handle,
// or "" (#96)。FxTwitter が名前での問い合わせに一時的に404を返したときに、
// 保存済みのプロフィールを出すため。
func (s *store) ProfileIDByHandle(ctx context.Context, handle string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `
		SELECT x_user_id FROM xm_profile WHERE handle = $1 AND payload IS NOT NULL AND x_user_id IS NOT NULL
		ORDER BY fetched_at DESC LIMIT 1
	`, normalizedScreenName(handle)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *store) Profile(ctx context.Context, xUserID string) (*storedProfile, error) {
	var raw []byte
	var out storedProfile
	var lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT payload, handle, state, fetched_at, last_error, protected FROM xm_profile WHERE x_user_id = $1`, xUserID).
		Scan(&raw, &out.Handle, &out.State, &out.FetchedAt, &lastError, &out.Protected)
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
// (取れなくなっても、前の表示を消さない)。アカウントが無くなっていたときは中身も消す。
func (s *store) SaveProfile(ctx context.Context, xUserID, handle string, p *profile, state, errClass string, now time.Time) error {
	var payload []byte
	if p != nil {
		var err error
		if payload, err = json.Marshal(p); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	_, err = tx.ExecContext(ctx, `
		INSERT INTO xm_profile (x_user_id, handle, payload, state, fetched_at, last_error, protected)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7)
		ON CONFLICT (x_user_id) DO UPDATE SET
			handle = EXCLUDED.handle,
			payload = CASE WHEN EXCLUDED.payload IS NOT NULL OR EXCLUDED.state = 'not_found' THEN EXCLUDED.payload ELSE xm_profile.payload END,
			-- 鍵の状態は、中身が取れたときにだけ書き換える (#158)。アカウントが
			-- 見つからなくなって中身を消しても、最後に分かった状態を残す。
			protected = CASE WHEN EXCLUDED.payload IS NOT NULL THEN EXCLUDED.protected ELSE xm_profile.protected END,
			state = EXCLUDED.state,
			fetched_at = EXCLUDED.fetched_at,
			last_error = EXCLUDED.last_error
	`, xUserID, handle, payload, state, now.UTC(), errClass, p != nil && p.Protected)
	if err != nil {
		return err
	}
	// 中身が取れたときだけ、鍵アカウントかどうかに合わせてポストを隠す・戻す (#158)。
	// 取れなかったとき・アカウントが無くなったときは、前の状態のままにする。
	if p != nil {
		if err := applyProtection(ctx, tx, xUserID, p.Protected, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// applyProtection hides the visible posts of an account that turned
// protected, and restores the ones hidden for it once it is public again (#158)。
//
// 隠すのは表示中のポストだけで、理由を protected にする。戻すのは protected の
// 理由で隠した分だけで、モデレーターの非表示 (moderator) と取得の停止 (block) は
// 触らない。取得を止めているあいだに公開に戻ったときは、取得の停止の理由に
// 付け替える (取得を再開したときに戻る)。
func applyProtection(ctx context.Context, tx *sql.Tx, xUserID string, protected bool, now time.Time) error {
	if protected {
		_, err := tx.ExecContext(ctx, `
			UPDATE xm_post SET state = 'hidden', hidden_at = $2, hidden_by = NULL, hidden_reason = 'protected'
			WHERE owner_id = $1 AND state = 'visible'
		`, xUserID, now.UTC())
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE xm_post SET
			state = CASE WHEN b.blocked THEN 'hidden' ELSE 'visible' END,
			hidden_at = CASE WHEN b.blocked THEN xm_post.hidden_at END,
			hidden_by = NULL,
			hidden_reason = CASE WHEN b.blocked THEN 'block' END
		FROM (SELECT EXISTS (SELECT 1 FROM xm_block WHERE x_user_id = $1) AS blocked) b
		WHERE owner_id = $1 AND state = 'hidden' AND hidden_reason = 'protected'
	`, xUserID)
	return err
}

type feedState struct {
	FetchedAt time.Time
	LastError string
}

func (s *store) ProfileFeedState(ctx context.Context, xUserID string, feed profileFeed) (*feedState, error) {
	var st feedState
	var lastError sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT fetched_at, last_error FROM xm_profile_feed WHERE x_user_id = $1 AND feed = $2`, xUserID, string(feed)).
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

func (s *store) MarkProfileFeed(ctx context.Context, xUserID string, feed profileFeed, errClass string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_profile_feed (x_user_id, feed, fetched_at, last_error) VALUES ($1, $2, $3, NULLIF($4, ''))
		ON CONFLICT (x_user_id, feed) DO UPDATE SET fetched_at = EXCLUDED.fetched_at, last_error = EXCLUDED.last_error
	`, xUserID, string(feed), now.UTC(), errClass)
	return err
}

// ProfilePosts lists the stored posts of an account for one of the three lists.
// 取得した分も購読で取り込んだ分も、アカウントIDで絞って新しい順に並べる。
// 「ポスト」と「返信を含むポスト」にはその人のリポストも、リポストした時刻で
// 混ぜる (Xと同じ)。「メディア」には混ぜない。中身を消した行は出さず、
// 削除済み・非表示はモデレーターにだけ出す (withDeleted)。
func (s *store) ProfilePosts(ctx context.Context, xUserID string, feed profileFeed, untilID string, withDeleted bool, limit int) ([]storedPost, error) {
	filter := "p.reply_to_post_id IS NULL"
	switch feed {
	case feedReplies:
		filter = "true"
	case feedMedia:
		filter = "(jsonb_array_length(COALESCE(p.payload->'photos', '[]'::jsonb)) > 0 OR COALESCE((p.payload->>'hasVideo')::boolean, false))"
	}
	entries := `
		SELECT p.post_id AS key, p.post_id, p.posted_at AS sort_at, NULL::text AS reposter_id
		FROM xm_post p
		WHERE p.owner_id = $1 AND ` + filter + ` AND ($2 OR p.state = 'visible') AND NOT p.content_purged`
	if feed != feedMedia {
		entries += `
		UNION ALL
		SELECT ` + repostKeySQL + `, r.post_id, r.reposted_at, r.reposter_id
		FROM xm_repost r
		JOIN xm_post p ON p.post_id = r.post_id
		WHERE r.reposter_id = $1 AND ($2 OR p.state = 'visible') AND NOT p.content_purged`
	}
	return s.listEntries(ctx, entries, untilID, limit, xUserID, withDeleted)
}

// --- 取りに行く ---

const (
	// プロフィールはめったに変わらないので、半日は取り直さない。
	profileRefresh = 12 * time.Hour
	// 一覧は返信の一覧と同じ間隔にする。
	profileFeedRefresh = conversationRefresh
)

// spend checks the pause and takes one from one of x-mirror's own budgets
// ("feed" か "tree")。取れなければ false を返す(呼び出し側は手元の分だけを出す)。
func (p *poller) spend(ctx context.Context, scope string, now time.Time) (bool, error) {
	open, err := p.fetchOpen(ctx)
	if err != nil || !open {
		return false, err
	}
	return p.takeBudget(ctx, scope, now)
}

// takeBudget takes one from one of x-mirror's own budgets, with the limit the
// admin page set (無ければ設定ファイルの値)。保存し直せば、再起動なしで効く。
func (p *poller) takeBudget(ctx context.Context, scope string, now time.Time) (bool, error) {
	s, err := p.store.Settings(ctx)
	if err != nil {
		return false, err
	}
	return p.store.TakeBudget(ctx, scope, s.budgetLimit(p.cfg, scope), now)
}

// saveFetchedProfile records a profile fetched by handle or by ID. ハンドルとIDの
// 対応は必ず覚え、取得を止めたアカウントなら中身は保存しない。
func (p *poller) saveFetchedProfile(ctx context.Context, got profile, now time.Time) error {
	handle := normalizedScreenName(got.ScreenName)
	if err := p.store.LearnHandle(ctx, got.ID, handle, now); err != nil {
		return err
	}
	if b, err := p.store.BlockedFor(ctx, got.ID, handle); err != nil || b != nil {
		return err
	}
	if err := p.store.SaveProfile(ctx, got.ID, handle, &got, "ok", "", now); err != nil {
		return err
	}
	p.reportProtection(ctx)
	return nil
}

// FetchProfile fetches a profile for the profile page when the stored one is old.
// IDで引くので、改名していれば新しいハンドルを覚える。
func (p *poller) FetchProfile(ctx context.Context, xUserID, handle string, now time.Time) error {
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	if b, err := p.store.BlockedFor(ctx, xUserID, handle); err != nil || b != nil {
		return err
	}
	last, err := p.store.Profile(ctx, xUserID)
	if err != nil {
		return err
	}
	if last != nil && now.Sub(last.FetchedAt) < profileRefresh {
		return nil
	}
	if ok, err := p.spend(ctx, "tree", now); err != nil || !ok {
		return err
	}
	got, err := p.sourceProfileByID(ctx, xUserID)
	switch {
	case err == nil:
		return p.saveFetchedProfile(ctx, got, now)
	case p.handle429(ctx, err) != nil, errors.Is(err, errPaused):
		return nil
	case errorClass(err) == "not_found":
		return p.store.SaveProfile(ctx, xUserID, handle, nil, "not_found", "not_found", now)
	}
	p.log.Info("x-mirror could not fetch a profile", "xUserId", xUserID, "class", errorClass(err))
	state := "ok"
	if last != nil {
		state = last.State
	}
	return p.store.SaveProfile(ctx, xUserID, handle, nil, state, errorClass(err), now)
}

// FetchProfileFeed fetches the first page of a profile list when it is old.
func (p *poller) FetchProfileFeed(ctx context.Context, xUserID, handle string, feed profileFeed, now time.Time) error {
	if !p.cfg.ExternalFetchEnabled {
		return nil
	}
	if b, err := p.store.BlockedFor(ctx, xUserID, handle); err != nil || b != nil {
		return err
	}
	last, err := p.store.ProfileFeedState(ctx, xUserID, feed)
	if err != nil {
		return err
	}
	if last != nil && now.Sub(last.FetchedAt) < profileFeedRefresh {
		return nil
	}
	if ok, err := p.spend(ctx, "tree", now); err != nil || !ok {
		return err
	}
	// 「ポスト」のタブは既定のタイムラインを使う。既定が落ちている間は、返信を含む
	// 方を取って保存し、一覧の側で返信を除いて出す (ProfilePosts は返信を出さない)。
	source := feed
	fallback := p.feedFallback()
	if feed == feedPosts && fallback.active(now) {
		source = feedReplies
	}
	posts, quoted, err := p.sourceProfileFeed(ctx, xUserID, source)
	if err != nil && source == feedPosts && fallbackWorthy(errorClass(err)) {
		p.log.Warn("x-mirror switched to the timeline with replies", "xUserId", xUserID, "class", errorClass(err), "for", feedFallbackWindow)
		fallback.start(now)
		if ok, spendErr := p.spend(ctx, "tree", now); spendErr != nil || !ok {
			return spendErr
		}
		posts, quoted, err = p.sourceProfileFeed(ctx, xUserID, feedReplies)
	}
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil || errors.Is(err, errPaused) {
			return nil
		}
		p.log.Info("x-mirror could not fetch a profile list", "xUserId", xUserID, "feed", feed, "class", errorClass(err))
		return p.store.MarkProfileFeed(ctx, xUserID, feed, errorClass(err), now)
	}
	for _, q := range append(quoted, posts...) {
		if err := p.store.SavePost(ctx, q.Author.ID, q, false, now); err != nil {
			return err
		}
	}
	// この人のリポスト (reposted_by がこの人) を記録する。返信先として一緒に返る
	// 他人のポストは、並びの手掛かりにしない。
	var items []listItem
	for _, q := range posts {
		switch {
		case q.Author.ID == xUserID:
			items = append(items, listItem{postID: q.ID, created: q.CreatedAt, known: true})
		case q.RepostedByID == xUserID:
			items = append(items, listItem{postID: q.ID, created: q.CreatedAt, repost: true, known: true})
		}
	}
	if err := p.recordReposts(ctx, xUserID, items, now); err != nil {
		return err
	}
	return p.store.MarkProfileFeed(ctx, xUserID, feed, "", now)
}
