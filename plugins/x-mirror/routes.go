package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxtext"
	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/fxvideo"
	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

const (
	maxChainDepth = 5
	pageLimit     = 40
)

var customEmojiPattern = regexp.MustCompile(`^:[A-Za-z0-9_+-]{1,64}(@\.)?:$`)

// normalizeReaction stores a local custom emoji as `:name@.:`, the form the
// host's reactions use (#92)。本体のピッカーは `:name:` を返すが、本体の
// リアクションの部品 (`MkReactionsViewer`) は `@.` の付いた形をローカルの
// カスタム絵文字として描く。Unicode 絵文字はそのまま返す。
func normalizeReaction(r string) string {
	if customEmojiPattern.MatchString(r) && !strings.HasSuffix(r, "@.:") {
		return strings.TrimSuffix(r, ":") + "@.:"
	}
	return r
}

// validReaction accepts a local custom emoji (:name: or :name@.:) or a short run
// of non-ASCII characters (Unicode絵文字)。本体のリアクションとは別に、この表にだけ残す。
func validReaction(r string) bool {
	if customEmojiPattern.MatchString(r) {
		return true
	}
	if r == "" || utf8.RuneCountInString(r) > 8 || !utf8.ValidString(r) {
		return false
	}
	for _, c := range r {
		if c < 0x80 || unicode.IsSpace(c) || unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// videoDTO is a video as the browser sees it. 中継先の URL は出さない。
type videoDTO struct {
	Thumb      string `json:"thumb,omitempty"`
	DurationMS int64  `json:"durationMs,omitempty"`
	// Available tells that the video can be relayed. 古い版で保存した行は、
	// 中継先を再生するときに探すので、まだ分からなくても真にする。
	Available bool `json:"available"`
}

type postDTO struct {
	post
	State string `json:"state"`
	// HiddenReason is why a hidden post is hidden (moderator / block /
	// protected、#158)。画面の注記を出し分ける。
	HiddenReason string   `json:"hiddenReason,omitempty"`
	Quote        *postDTO `json:"quote,omitempty"`
	// ReplyTo is the stored post this one replies to, for the timelines (本体の
	// ノートと同じく、返信元を上に小さく出す。#94)。保存していなければ無い。
	ReplyTo   *postDTO        `json:"replyTo,omitempty"`
	Reactions *localReactions `json:"reactions,omitempty"`
	// ContentPurged tells moderators that a purging block emptied the content
	// (表示に戻すと取り直す)。
	ContentPurged bool `json:"contentPurged,omitempty"`
	// VideoAvailable tells that the first video can be relayed (videoPlaybackMode が
	// nativeProxy のときに、その場で再生できる。#95)。Videos の1本目と同じ。
	VideoAvailable bool `json:"videoAvailable,omitempty"`
	// Videos are all the videos, in the order of the post (post.Videos を隠す)。
	Videos []videoDTO `json:"videos"`
	// EntryID and RepostedBy are set in lists. EntryID は一覧の中で一意な値で、
	// 続きを読むときの untilId に使う (リポストは元のポストのIDと別になる)。
	EntryID    string    `json:"entryId,omitempty"`
	RepostedBy *reposter `json:"repostedBy,omitempty"`
}

// listPost is publicPost for a list entry.
func listPost(sp storedPost) *postDTO {
	dto := storedDTO(sp)
	dto.EntryID = sp.Key
	dto.RepostedBy = sp.RepostedBy
	return dto
}

// validListCursor reports whether untilId names a list entry: ポストのIDか、
// リポストの一覧のキー。
func validListCursor(untilID string) bool {
	return untilID == "" || statusIDPattern.MatchString(untilID) || repostKeyPattern.MatchString(untilID)
}

func mediaPath(postID, kind string, index int) string {
	return fmt.Sprintf("/api/plugin/x-mirror/media/%s/%s/%d", postID, kind, index)
}

// storedDTO is publicPost for a stored post, with why it is hidden.
func storedDTO(sp storedPost) *postDTO {
	dto := publicPost(sp.Post, sp.State)
	dto.HiddenReason = sp.HiddenReason
	return dto
}

// hiddenDTO is the stub shown in place of a post the viewer may not see:
// IDと状態と隠した理由だけで、中身は出さない。
func hiddenDTO(id string, sp storedPost) *postDTO {
	return &postDTO{post: post{ID: id}, State: sp.State, HiddenReason: sp.HiddenReason}
}

// publicPost rewrites media to the same-origin proxy. 利用者のブラウザから
// Xへ直接リクエストを出させない。
func publicPost(p post, state string) *postDTO {
	out := &postDTO{post: p, State: state}
	if p.TextVersion < textVersionFxtext && p.TextEntities == nil {
		// #91 より前に保存した行。本文から作る (引用のURLを消し、ハッシュタグを拾う)。
		out.Text, out.TextEntities = fxtext.Text(p.Text, fxtext.RawText{}, p.QuoteID)
	}
	// 印は保存用で、応答には出さない。
	out.TextVersion = 0
	if p.Author.AvatarURL != "" {
		out.Author.AvatarURL = mediaPath(p.ID, "avatar", 0)
	}
	out.Photos = make([]photo, len(p.Photos))
	for i, ph := range p.Photos {
		ph.URL = mediaPath(p.ID, "photo", i)
		ph.Thumb = mediaPath(p.ID, "thumb", i)
		out.Photos[i] = ph
	}
	// 中継先の MP4 の URL は出さず、中継できるかだけを伝える (#95)。
	stale := p.MediaVersion < mediaVersionCurrent
	out.Videos = []videoDTO{}
	out.VideoThumb, out.VideoDurationMS = "", 0
	for i, v := range p.videos() {
		dto := videoDTO{DurationMS: v.DurationMS, Available: v.Source != "" || stale}
		if v.Thumb != "" {
			dto.Thumb = mediaPath(p.ID, "video", i)
		}
		out.Videos = append(out.Videos, dto)
	}
	if len(out.Videos) > 0 {
		first := out.Videos[0]
		out.VideoThumb, out.VideoAvailable, out.VideoDurationMS = first.Thumb, first.Available, first.DurationMS
	}
	out.VideoSource = ""
	out.MediaVersion = 0
	return out
}

type server struct {
	store  *store
	poller *poller
	cfg    config
	api    plugin.API
	http   *http.Client
	log    *slog.Logger
	pctx   plugin.Context
	// translations keeps recent translations of posts (translate.go)。
	translations translationCache

	videoMu     sync.Mutex
	videoMode   string
	videoModeAt time.Time
}

func requireUser(req plugin.Request) error {
	if req.UserID() == "" {
		return plugin.NewCodedStatusError(http.StatusUnauthorized, "login required", "LOGIN_REQUIRED")
	}
	return nil
}

func badRequest(msg string) error {
	return plugin.NewCodedStatusError(http.StatusBadRequest, msg, "INVALID_REQUEST")
}

func requireModerator(req plugin.Request) error {
	if !req.IsModerator() {
		return plugin.NewCodedStatusError(http.StatusForbidden, "moderator only", "FORBIDDEN")
	}
	return nil
}

func routes(ctx plugin.Context, r plugin.Router) error {
	cfg, err := loadConfig(ctx)
	if err != nil {
		return err
	}
	s := newStore(ctx.Storage().DB())
	srv := &server{
		// 画像と動画の中継だけに使う client。mediaProxy を設定すると、画像と動画の
		// ホストへの取得は、その proxy を経由する。
		store: s, cfg: cfg, api: ctx.API(), http: xmedia.Client(ctx.HTTP(), cfg.MediaProxy, cfg.Media), log: ctx.Logger(), pctx: ctx,
		poller: &poller{store: s, client: newFxClient(ctx.HTTP(), cfg), x: newXAPIClient(ctx.HTTP(), cfg, s), lender: lender{api: ctx.API(), name: cfg.Lender}, cfg: cfg, log: ctx.Logger()},
	}
	srv.register(r)
	return nil
}

func (srv *server) register(r plugin.Router) {
	r.POST("/activity", srv.activity)
	r.POST("/me", srv.me)
	r.POST("/subscribe", srv.subscribe)
	r.POST("/unsubscribe", srv.unsubscribe)
	r.POST("/timeline", srv.timeline)
	r.POST("/translate", srv.translate)
	r.POST("/show", srv.show)
	r.POST("/react", srv.react)
	r.POST("/reactions/summary", srv.reactionSummary)
	r.POST("/unreact", srv.unreact)
	r.POST("/reactions", srv.reactions)
	r.POST("/related", srv.related)
	r.POST("/profile", srv.profile)
	r.POST("/profile/posts", srv.profilePosts)
	r.GET("/profile-media/:xUserId/:kind", srv.profileMedia)
	r.POST("/renote", srv.renote)
	r.POST("/local-quotes", srv.localQuotes)
	r.GET("/media/:postId/:kind/:index", srv.media)
	r.GET("/video/:postId", srv.video)
	r.POST("/admin/settings", srv.adminSettings)
	r.POST("/admin/settings/update", srv.adminUpdateSettings)
	r.POST("/admin/accounts", srv.adminAccounts)
	r.POST("/admin/accounts/approved", srv.adminApprovedAccounts)
	r.POST("/admin/accounts/pending", srv.adminPendingAccounts)
	r.POST("/admin/account", srv.adminAccount)
	r.POST("/admin/account/subscribers", srv.adminAccountSubscribers)
	r.POST("/admin/account/subscribers/remove", srv.adminRemoveSubscriber)
	r.POST("/admin/user/subscriptions", srv.adminUserSubscriptions)
	r.POST("/admin/user/subscription-log", srv.adminUserSubscriptionLog)
	r.POST("/admin/fetch-status", srv.adminFetchStatus)
	r.POST("/admin/review", srv.adminReview)
	r.POST("/admin/posts/visibility", srv.adminPostVisibility)
	r.POST("/admin/blocks", srv.adminBlocks)
	r.POST("/admin/blocks/add", srv.adminBlock)
	r.POST("/admin/blocks/remove", srv.adminUnblock)
}

func (srv *server) activity(req plugin.Request) (any, error) {
	if _, err := allow(req, canAny, "x-mirror"); err != nil {
		return nil, err
	}
	cfg, err := srv.store.Settings(req.Context())
	if err != nil {
		return nil, err
	}
	returning, err := srv.store.TouchActivity(req.Context(), req.UserID(), cfg, time.Now())
	if err != nil {
		return nil, err
	}
	return map[string]any{"returning": returning}, nil
}

func (srv *server) me(req plugin.Request) (any, error) {
	if err := requireUser(req); err != nil {
		return nil, err
	}
	cfg, err := srv.store.Settings(req.Context())
	if err != nil {
		return nil, err
	}
	subs, err := srv.store.Subscriptions(req.Context(), req.UserID())
	if err != nil {
		return nil, err
	}
	policy, err := readPolicy(req)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"subscriptions":        subs,
		"maxSubscriptions":     policy.SubscriptionLimit,
		"policy":               policy,
		"moderator":            req.IsModerator(),
		"mode":                 cfg.Mode,
		"externalFetchEnabled": srv.cfg.ExternalFetchEnabled,
		// 動画の再生方式は fxtwitter-preview に揃える (#95)。
		"videoPlaybackMode": srv.currentVideoMode(req.Context()),
	}, nil
}

type handleBody struct {
	Handle string `json:"handle"`
}

// accountBody names an X account by ID (一覧から) or by handle (プロフィールから).
type accountBody struct {
	XUserID string `json:"xUserId"`
	Handle  string `json:"handle"`
}

// accountFromBody validates an accountBody. ハンドルだけなら、IDは手元の対応から
// 引く(取りに行かない。見つからなければ空)。
func (srv *server) accountFromBody(ctx context.Context, body accountBody) (xUserID, handle string, err error) {
	if body.XUserID != "" {
		if !userIDPattern.MatchString(body.XUserID) {
			return "", "", badRequest("invalid account id")
		}
		xUserID = body.XUserID
	}
	if body.Handle != "" {
		h, ok := normalizeHandle(body.Handle)
		if !ok {
			return "", "", badRequest("invalid handle")
		}
		handle = h
	}
	if xUserID == "" && handle == "" {
		return "", "", badRequest("invalid account")
	}
	if xUserID == "" {
		xUserID, err = srv.poller.knownID(ctx, handle)
	}
	return xUserID, handle, err
}

// lookupError turns a failed handle lookup into the error the routes return.
func lookupError(err error) error {
	switch {
	case errors.Is(err, errNoSuchAccount):
		return plugin.NewCodedStatusError(http.StatusNotFound, "no such X account", "NO_SUCH_ACCOUNT")
	case errors.Is(err, errFetchUnavailable):
		return plugin.NewCodedStatusError(http.StatusServiceUnavailable, "could not look up the account now", "FETCH_UNAVAILABLE")
	}
	return err
}

func (srv *server) subscribe(req plugin.Request) (any, error) {
	policy, err := allow(req, canSubscribe, "subscribing to X accounts")
	if err != nil {
		return nil, err
	}
	var body handleBody
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid handle")
	}
	handle, ok := normalizeHandle(body.Handle)
	if !ok {
		return nil, badRequest("invalid handle")
	}
	ctx := req.Context()
	now := time.Now()
	// 購読はアカウントIDに対して行う。今そのハンドルを使っている人を確かめる。
	xUserID, err := srv.poller.resolveHandle(ctx, handle, "feed", now)
	if err != nil {
		return nil, lookupError(err)
	}
	if blocked, err := srv.store.BlockedFor(ctx, xUserID, handle); err != nil {
		return nil, err
	} else if blocked != nil {
		return nil, plugin.NewCodedStatusError(http.StatusForbidden, "account is blocked by a moderator", "ACCOUNT_BLOCKED")
	}
	cfg, err := srv.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := srv.store.Subscribe(ctx, req.UserID(), xUserID, handle, cfg, policy.SubscriptionLimit, now)
	switch {
	case errors.Is(err, errSubscriptionLimit):
		return nil, plugin.NewCodedStatusError(http.StatusConflict, "subscription limit reached", "SUBSCRIPTION_LIMIT")
	case errors.Is(err, errAccountLimit):
		return nil, plugin.NewCodedStatusError(http.StatusConflict, "account limit reached", "ACCOUNT_LIMIT")
	case errors.Is(err, errAccountRejected):
		return nil, plugin.NewCodedStatusError(http.StatusForbidden, "account is not allowed", "ACCOUNT_REJECTED")
	case err != nil:
		return nil, err
	}
	return sub, nil
}

func (srv *server) unsubscribe(req plugin.Request) (any, error) {
	if err := requireUser(req); err != nil {
		return nil, err
	}
	var body accountBody
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid account")
	}
	xUserID, _, err := srv.accountFromBody(req.Context(), body)
	if err != nil || xUserID == "" {
		return nil, err
	}
	return nil, srv.store.Unsubscribe(req.Context(), req.UserID(), xUserID, time.Now())
}

func (srv *server) withLocal(ctx context.Context, userID string, posts []*postDTO) error {
	ids := make([]string, 0, len(posts))
	for _, p := range posts {
		ids = append(ids, p.ID)
	}
	reactions, err := srv.store.Reactions(ctx, userID, ids)
	if err != nil {
		return err
	}
	for _, p := range posts {
		p.Reactions = reactions[p.ID]
	}
	return srv.withCurrentHandles(ctx, posts)
}

// withCurrentHandles rewrites the authors' handles to the ones they use now.
// ポストには取ったときのハンドルが残るので、改名した人の古いポストは、古いハンドル
// (今は空いているか、別の人が使っているかもしれない) を指してしまう。作者の ID で
// 今のハンドルを引き、ハンドルとポストの URL を差し替える。引用と返信元も同じ。
func (srv *server) withCurrentHandles(ctx context.Context, posts []*postDTO) error {
	var all []*postDTO
	for _, p := range posts {
		for _, q := range []*postDTO{p, p.Quote, p.ReplyTo} {
			if q != nil && q.Author.ID != "" {
				all = append(all, q)
			}
		}
	}
	if len(all) == 0 {
		return nil
	}
	ids := make([]string, 0, len(all))
	for _, p := range all {
		ids = append(ids, p.Author.ID)
	}
	handles, err := srv.store.CurrentHandles(ctx, ids)
	if err != nil {
		return err
	}
	for _, p := range all {
		now, ok := handles[p.Author.ID]
		if !ok || now == normalizedScreenName(p.Author.ScreenName) {
			continue
		}
		p.Author.ScreenName = now
		p.URL = statusURL(now, p.ID)
	}
	return nil
}

// attachQuote embeds a stored quoted post. 引用の引用は埋め込まない。
func (srv *server) attachQuote(ctx context.Context, dto *postDTO, viewerIsModerator bool) error {
	if dto.QuoteID == "" {
		return nil
	}
	quoted, err := srv.store.Post(ctx, dto.QuoteID)
	if err != nil || quoted == nil {
		return err
	}
	if quoted.State != "visible" && !viewerIsModerator {
		dto.Quote = hiddenDTO(quoted.Post.ID, *quoted)
		return nil
	}
	dto.Quote = storedDTO(*quoted)
	return nil
}

// attachReply embeds the stored post a list entry replies to (#94)。
// 取りに行かない。返信元の返信元や引用は埋め込まない。見られない返信元は出さない。
func (srv *server) attachReply(ctx context.Context, dto *postDTO, viewerIsModerator bool) error {
	if dto.ReplyToID == "" {
		return nil
	}
	parent, err := srv.store.Post(ctx, dto.ReplyToID)
	if err != nil || parent == nil {
		return err
	}
	if parent.State != "visible" && !viewerIsModerator {
		return nil
	}
	dto.ReplyTo = storedDTO(*parent)
	return nil
}

func (srv *server) timeline(req plugin.Request) (any, error) {
	if _, err := allow(req, canTimeline, "the X timeline"); err != nil {
		return nil, err
	}
	var body struct {
		Scope   string `json:"scope"`
		UntilID string `json:"untilId"`
		Limit   int    `json:"limit"`
		// Reposts は show か hide (省くと show)。タイムラインの設定で選ぶ (#94)。
		Reposts string `json:"reposts"`
		// Replies は show か hide (省くと show)。リポストされた返信も含めて外す。
		Replies string `json:"replies"`
		// XUserID narrows the list to one account the user subscribes to (デッキの
		// カラムで選ぶ)。購読していなければ、空の一覧と notSubscribed を返す。
		XUserID string `json:"xUserId"`
	}
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid timeline request")
	}
	if body.Scope != "subscribed" && body.Scope != "all" {
		return nil, badRequest("scope must be subscribed or all")
	}
	if body.Reposts != "" && body.Reposts != "show" && body.Reposts != "hide" {
		return nil, badRequest("reposts must be show or hide")
	}
	if body.Replies != "" && body.Replies != "show" && body.Replies != "hide" {
		return nil, badRequest("replies must be show or hide")
	}
	if !validListCursor(body.UntilID) {
		return nil, badRequest("invalid untilId")
	}
	if body.Limit <= 0 || body.Limit > pageLimit {
		body.Limit = 20
	}
	q := timelineQuery{UserID: req.UserID(), Subscribed: body.Scope == "subscribed", HideReposts: body.Reposts == "hide", HideReplies: body.Replies == "hide", UntilID: body.UntilID, Limit: body.Limit}
	var account *subscription
	if body.XUserID != "" {
		if !userIDPattern.MatchString(body.XUserID) {
			return nil, badRequest("invalid xUserId")
		}
		subs, err := srv.store.Subscriptions(req.Context(), req.UserID())
		if err != nil {
			return nil, err
		}
		for i := range subs {
			if subs[i].XUserID == body.XUserID {
				account = &subs[i]
			}
		}
		if account == nil {
			return map[string]any{"posts": []*postDTO{}, "notSubscribed": true}, nil
		}
		// 選んだアカウントだけを出す。購読しているので、範囲は「購読中」と同じ。
		q.Subscribed, q.Account = true, body.XUserID
	}
	posts, err := srv.store.Timeline(req.Context(), q)
	if err != nil {
		return nil, err
	}
	out := make([]*postDTO, 0, len(posts))
	for _, p := range posts {
		dto := listPost(p)
		if err := srv.attachQuote(req.Context(), dto, req.IsModerator()); err != nil {
			return nil, err
		}
		if err := srv.attachReply(req.Context(), dto, req.IsModerator()); err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	if err := srv.withLocal(req.Context(), req.UserID(), out); err != nil {
		return nil, err
	}
	if account != nil {
		return map[string]any{"posts": out, "account": map[string]string{"xUserId": account.XUserID, "handle": account.Handle}}, nil
	}
	return map[string]any{"posts": out}, nil
}

type postIDBody struct {
	PostID string `json:"postId"`
}

func bindPostID(req plugin.Request) (string, error) {
	var body postIDBody
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) {
		return "", badRequest("invalid postId")
	}
	return body.PostID, nil
}

func (srv *server) loadOrFetch(ctx context.Context, id string, now time.Time) (*storedPost, error) {
	stored, err := srv.store.Post(ctx, id)
	if err != nil {
		return nil, err
	}
	// 中身を消した行は、隠したままならそのまま (モデレーターにだけ空の行が見える)。
	// 表示に戻っているもの (印の無かった版で戻したもの) は、取り直してから出す。
	if stored != nil && !(stored.Purged && stored.State == "visible") {
		return stored, nil
	}
	fetched, err := srv.poller.FetchForDetail(ctx, id, now)
	if err != nil || fetched == nil {
		return nil, err
	}
	// 保存した行を読み直す。鍵アカウントの人のポストは隠して保存するので (#158)、
	// 取ってきたものをそのまま表示中として返さない。取得を止めた人のものなど、
	// 保存しなかったときだけ、取ってきたものを返す。
	if saved, err := srv.store.Post(ctx, id); err != nil {
		return nil, err
	} else if saved != nil {
		return saved, nil
	}
	return &storedPost{Post: *fetched, State: "visible", FetchedAt: now}, nil
}

// refreshStale fetches again a post saved by an older version (MediaVersion)
// and returns it. 取りに行けないとき (止まっている・枠が無い) は手元のものを返し、
// 次に開いたときにまた取り直す。Xに無かったものは、印だけ付けてもう取り直さない。
// 隠した行は取り直さない (表示に戻すときに取り直す)。
func (srv *server) refreshStale(ctx context.Context, stored *storedPost) *storedPost {
	if stored.Post.MediaVersion >= mediaVersionCurrent || stored.State != "visible" || !srv.cfg.ExternalFetchEnabled {
		return stored
	}
	got, err := srv.poller.FetchForDetail(ctx, stored.Post.ID, time.Now())
	if err != nil {
		if !errors.Is(err, errFetchUnavailable) {
			srv.log.Warn("x-mirror could not refresh a post", "postId", stored.Post.ID, "class", errorClass(err))
		}
		return stored
	}
	out := *stored
	if got == nil {
		if err := srv.store.MarkMediaVersion(ctx, stored.Post.ID); err != nil {
			srv.log.Warn("x-mirror could not mark a post", "postId", stored.Post.ID, "err", err)
		}
		out.Post.MediaVersion = mediaVersionCurrent
		return &out
	}
	out.Post = *got
	out.FetchedAt = time.Now()
	return &out
}

// engagementRefresh is how old a post may be before the detail view fetches it
// again to update the counts (いいね・返信・リポスト・引用)。
const engagementRefresh = time.Hour

// refreshEngagement fetches again a post fetched more than engagementRefresh
// ago and returns it (詳細を開いたときだけ)。取りに行けないとき (止まっている・枠が無い)
// やXに無かったときは、手元のものをそのまま返す。隠した行は取り直さない。
func (srv *server) refreshEngagement(ctx context.Context, stored *storedPost, now time.Time) *storedPost {
	if stored.State != "visible" || !srv.cfg.ExternalFetchEnabled || now.Sub(stored.FetchedAt) < engagementRefresh {
		return stored
	}
	got, err := srv.poller.FetchForDetail(ctx, stored.Post.ID, now)
	if err != nil {
		if !errors.Is(err, errFetchUnavailable) {
			srv.log.Warn("x-mirror could not refresh a post", "postId", stored.Post.ID, "class", errorClass(err))
		}
		return stored
	}
	if got == nil {
		return stored
	}
	out := *stored
	out.Post = *got
	return &out
}

func (srv *server) show(req plugin.Request) (any, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	id, err := bindPostID(req)
	if err != nil {
		return nil, err
	}
	ctx := req.Context()
	now := time.Now()
	stored, err := srv.loadOrFetch(ctx, id, now)
	if errors.Is(err, errFetchUnavailable) {
		return nil, plugin.NewCodedStatusError(http.StatusServiceUnavailable, "fetching from X is paused for now", "FETCH_UNAVAILABLE")
	}
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	moderator := req.IsModerator()
	if stored.State != "visible" && !moderator {
		return map[string]any{"post": hiddenDTO(id, *stored)}, nil
	}
	// 古い版で保存したポストは、開いたときに取り直す (複数の動画などを読み直す)。
	// 新しい版でも、1時間より前に取ったものは数が古いので取り直す。
	stored = srv.refreshStale(ctx, stored)
	stored = srv.refreshEngagement(ctx, stored, now)
	main := storedDTO(*stored)
	main.ContentPurged = stored.Purged
	if err := srv.attachQuote(ctx, main, moderator); err != nil {
		return nil, err
	}

	// 返信先をさかのぼる。手元に無ければ、詳細を開いたときだけ取りに行く。
	// 返信先が無くても null ではなく空の配列で返す(frontend は配列として読む)。
	chain := []*postDTO{}
	parent := stored.Post.ReplyToID
	for depth := 0; parent != "" && depth < maxChainDepth; depth++ {
		p, err := srv.loadOrFetch(ctx, parent, now)
		if errors.Is(err, errFetchUnavailable) {
			// 返信先を取れないだけなら、本体のポストは出す。
			break
		}
		if err != nil {
			return nil, err
		}
		if p == nil {
			break
		}
		if p.State != "visible" && !moderator {
			chain = append([]*postDTO{hiddenDTO(parent, *p)}, chain...)
			break
		}
		dto := storedDTO(*p)
		chain = append([]*postDTO{dto}, chain...)
		parent = p.Post.ReplyToID
	}
	all := append([]*postDTO{main}, chain...)
	if err := srv.withLocal(ctx, req.UserID(), all); err != nil {
		return nil, err
	}
	// 反応の一覧は /local-quotes で順に読む。ここでは種類ごとの数だけを返す (#102)。
	counts, err := srv.store.LocalQuoteCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"post":        main,
		"ancestors":   chain,
		"localCounts": counts,
	}, nil
}

func (srv *server) react(req plugin.Request) (any, error) {
	policy, err := allow(req, canAny, "x-mirror")
	if err != nil {
		return nil, err
	}
	var body struct {
		PostID   string `json:"postId"`
		Reaction string `json:"reaction"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) || !validReaction(body.Reaction) {
		return nil, badRequest("invalid reaction")
	}
	// まだ保存していないポストを取りに行くのは、ポストの詳細を見られる人だけ。
	err = srv.reactFetching(req.Context(), req.UserID(), body.PostID, normalizeReaction(body.Reaction), policy.Post, time.Now())
	if errors.Is(err, errNotFound) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	return nil, err
}

func (srv *server) unreact(req plugin.Request) (any, error) {
	if _, err := allow(req, canAny, "x-mirror"); err != nil {
		return nil, err
	}
	id, err := bindPostID(req)
	if err != nil {
		return nil, err
	}
	return nil, srv.store.Unreact(req.Context(), req.UserID(), id)
}

const (
	defaultReactionUsers = 30
	maxReactionUsers     = 100
)

// reactions lists who reacted to a post. 消えたポストは、管理者以外には無いものとして扱う。
func (srv *server) reactions(req plugin.Request) (any, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	var body struct {
		PostID   string `json:"postId"`
		Reaction string `json:"reaction"`
		Limit    int    `json:"limit"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) ||
		(body.Reaction != "" && !validReaction(body.Reaction)) || body.Limit < 0 || body.Limit > maxReactionUsers {
		return nil, badRequest("invalid reactions query")
	}
	if body.Limit == 0 {
		body.Limit = defaultReactionUsers
	}
	stored, err := srv.store.Post(req.Context(), body.PostID)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !req.IsModerator()) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	return srv.store.ReactionUsers(req.Context(), body.PostID, normalizeReaction(body.Reaction), body.Limit)
}

const maxRelatedPosts = 40

// noteIDPattern is the shape of a note ID of this server. 設定の id によって、aid / aidx /
// meid / objectid は小文字、ulid は大文字の英数字になる。
var noteIDPattern = regexp.MustCompile(`^[0-9A-Za-z]{1,32}$`)

// maxQuoteScan bounds the records one /local-quotes request reads. 見ている人に
// 見えないノートが続いても、1回で読む数はここまでにし、続きは次の呼び出しに回す。
const maxQuoteScan = 100

// localQuotes lists the notes of this server reacting to a post, newest first, one
// page at a time (#102)。記録したノートを見ている人として本体から読み、見られる
// ものだけを返す (ログインしていなければ匿名で)。本体の notes/show は、見られない
// 公開範囲のノートも伏せて (isHidden) 返すので、それは出さない。消えたノート
// (NO_SUCH_NOTE) は記録からも消す。
func (srv *server) localQuotes(req plugin.Request) (any, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	var body struct {
		PostID  string `json:"postId"`
		Kind    string `json:"kind"`
		UntilID string `json:"untilId"`
		Limit   int    `json:"limit"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) ||
		(body.Kind != "quote" && body.Kind != "renote") || body.Limit < 1 || body.Limit > 20 ||
		(body.UntilID != "" && !noteIDPattern.MatchString(body.UntilID)) {
		return nil, badRequest("invalid local quotes")
	}
	ctx := req.Context()
	// 詳細と同じく、非表示・削除済みのポストの反応はモデレーターにだけ見せる。
	// ほかの人には、保存していないポストと同じに答える (非表示であることも伝えない)。
	stored, err := srv.store.Post(ctx, body.PostID)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !req.IsModerator()) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	// 詳細はログインした人だけが開ける (canPost)。
	caller := srv.api.AsUser(req.UserID())
	notes := []json.RawMessage{}
	var gone []string
	cursor := body.UntilID
	more := true
	for scanned := 0; more && len(notes) < body.Limit && scanned < maxQuoteScan; {
		rows, err := srv.store.LocalQuotePage(ctx, body.PostID, body.Kind, cursor, body.Limit)
		if err != nil {
			return nil, err
		}
		more = len(rows) == body.Limit
		for i, r := range rows {
			scanned++
			cursor = r.NoteID
			note, ok, err := visibleNote(ctx, caller, r.NoteID)
			if errors.Is(err, errNoteGone) {
				gone = append(gone, r.NoteID)
				continue
			}
			if err != nil {
				return nil, err
			}
			if ok {
				notes = append(notes, note)
			}
			if len(notes) == body.Limit {
				// 読み残しがあるかは次の呼び出しで分かる。
				more = more || i < len(rows)-1
				break
			}
		}
	}
	if len(gone) > 0 {
		if err := srv.store.ForgetLocalQuotes(ctx, gone); err != nil {
			return nil, err
		}
	}
	return map[string]any{"notes": notes, "untilId": cursor, "more": more}, nil
}

var errNoteGone = errors.New("note is gone")

// visibleNote reads a note as the caller. 見られないもの (伏せられたもの、ほかの
// 理由で断られたもの) は ok=false、消えたものは errNoteGone。
func visibleNote(ctx context.Context, caller plugin.Caller, noteID string) (json.RawMessage, bool, error) {
	raw, err := caller.Call(ctx, "notes/show", map[string]any{"noteId": noteID})
	if err != nil {
		var apiErr *plugin.APIError
		if errors.As(err, &apiErr) && apiErr.Status < 500 {
			if strings.Contains(string(apiErr.Body), `"NO_SUCH_NOTE"`) {
				return nil, false, errNoteGone
			}
			return nil, false, nil
		}
		return nil, false, err
	}
	var hidden struct {
		IsHidden bool `json:"isHidden"`
	}
	if err := json.Unmarshal(raw, &hidden); err != nil {
		return nil, false, err
	}
	return raw, !hidden.IsHidden, nil
}

// related lists the X-side replies or quotes of a post.
//
// 返信は FxTwitter の /2/conversation から取りに行く。引用の一覧は FxTwitter 側で
// 取れない(X の検索を使うため無効になっている)ので、手元に取り込んだポストのうち
// このポストを引用しているものだけを出す。complete はその区別を frontend に伝える。
func (srv *server) related(req plugin.Request) (any, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	var body struct {
		PostID string      `json:"postId"`
		Kind   relatedKind `json:"kind"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) ||
		(body.Kind != relatedReplies && body.Kind != relatedQuotes) {
		return nil, badRequest("invalid related query")
	}
	ctx := req.Context()
	moderator := req.IsModerator()
	stored, err := srv.store.Post(ctx, body.PostID)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !moderator) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	now := time.Now()
	if body.Kind == relatedReplies {
		if err := srv.poller.FetchConversation(ctx, body.PostID, now); err != nil {
			return nil, err
		}
	}
	found, err := srv.store.Related(ctx, body.PostID, body.Kind, moderator, maxRelatedPosts)
	if err != nil {
		return nil, err
	}
	posts := make([]*postDTO, 0, len(found))
	for _, sp := range found {
		dto := storedDTO(sp)
		if err := srv.attachQuote(ctx, dto, moderator); err != nil {
			return nil, err
		}
		posts = append(posts, dto)
	}
	if err := srv.withLocal(ctx, req.UserID(), posts); err != nil {
		return nil, err
	}
	out := map[string]any{"posts": posts, "complete": body.Kind == relatedReplies, "url": stored.Post.URL}
	if body.Kind == relatedReplies {
		last, err := srv.store.Conversation(ctx, body.PostID)
		if err != nil {
			return nil, err
		}
		// 最後の取得が成功していなければ、手元にある分は一部でしかない。
		out["complete"] = last != nil && last.LastError == ""
		if last != nil {
			out["fetchedAt"] = last.FetchedAt
		}
	}
	return out, nil
}

var allowedVisibility = map[string]bool{"public": true, "home": true, "followers": true}

// renote posts a local note carrying the X URL. 擬似ノートそのものは連合させず、
// リモートからはリンク付きのノートに見える。
func (srv *server) renote(req plugin.Request) (any, error) {
	if _, err := allow(req, canAny, "x-mirror"); err != nil {
		return nil, err
	}
	var body struct {
		PostID     string `json:"postId"`
		Text       string `json:"text"`
		Visibility string `json:"visibility"`
		// LocalOnly は本体のリノートと同じく、利用者の設定から画面が決める (#93)。
		LocalOnly bool `json:"localOnly"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !statusIDPattern.MatchString(body.PostID) {
		return nil, badRequest("invalid renote")
	}
	if body.Visibility == "" {
		body.Visibility = "public"
	}
	if !allowedVisibility[body.Visibility] || len(body.Text) > 3000 || !utf8.ValidString(body.Text) {
		return nil, badRequest("invalid renote")
	}
	stored, err := srv.store.Post(req.Context(), body.PostID)
	if err != nil {
		return nil, err
	}
	if stored == nil || stored.State != "visible" {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "post not found", "NO_SUCH_POST")
	}
	text := stored.Post.URL
	kind := "renote"
	if body.Text != "" {
		text = body.Text + "\n\n" + stored.Post.URL
		kind = "quote"
	}
	raw, err := srv.api.AsUser(req.UserID()).Call(req.Context(), "notes/create", map[string]any{"text": text, "visibility": body.Visibility, "localOnly": body.LocalOnly})
	if err != nil {
		var apiErr *plugin.APIError
		if errors.As(err, &apiErr) && apiErr.Status < 500 {
			return nil, plugin.NewCodedStatusError(apiErr.Status, "could not post the note", "NOTE_CREATE_FAILED")
		}
		return nil, err
	}
	var created struct {
		CreatedNote struct {
			ID         string `json:"id"`
			Visibility string `json:"visibility"`
		} `json:"createdNote"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.CreatedNote.ID == "" {
		return nil, errors.New("notes/create returned no note")
	}
	// ノートの作成の知らせと同じく、公開範囲によらず記録する (#102)。知らせは応答の
	// 後に別に動くので、ここでも記録しておく (同じ組は1行にまとまる)。
	// 公開範囲は、頼んだものではなく本体が作ったノートのものを記録する。サイレンス
	// された人の公開のノートはホームになるなど、本体が狭めることがあるため。
	visibility := created.CreatedNote.Visibility
	if visibility == "" {
		visibility = body.Visibility
	}
	if err := srv.store.RecordLocalQuote(req.Context(), created.CreatedNote.ID, body.PostID, req.UserID(), kind, visibility, time.Now()); err != nil {
		return nil, err
	}
	return map[string]any{"noteId": created.CreatedNote.ID, "kind": kind}, nil
}

// smallImage returns the small rendition of an image on the image host (name=small)。
// 一覧の小さい表示で原寸(数百KB〜1MB)を運ばないため。形式(format)などほかの
// 指定は残す。読めないURLは空にする(proxyImage が 404 で返す)。
func smallImage(raw string, hosts xmedia.Hosts) string {
	u, err := url.Parse(raw)
	if err != nil || allowedImage(raw, hosts) == "" {
		return ""
	}
	q := u.Query()
	q.Set("name", "small")
	u.RawQuery = q.Encode()
	return u.String()
}

var allowedImageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true}

// media proxies only URLs already stored for the post. 任意のURLを受け取らない
// ので、外への取得先は保存時に検査した画像のホストに限られる。
func (srv *server) media(req plugin.Request) (any, error) {
	if _, err := allow(req, canAny, "x-mirror"); err != nil {
		return nil, err
	}
	id := req.Param("postId")
	index, err := strconv.Atoi(req.Param("index"))
	if !statusIDPattern.MatchString(id) || err != nil || index < 0 {
		return nil, badRequest("invalid media")
	}
	stored, err := srv.store.Post(req.Context(), id)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !req.IsModerator()) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "media not found", "NO_SUCH_MEDIA")
	}
	var target string
	switch kind := req.Param("kind"); {
	case kind == "avatar" && index == 0:
		target = stored.Post.Author.AvatarURL
	case kind == "photo" && index < len(stored.Post.Photos):
		target = stored.Post.Photos[index].URL
	case kind == "thumb" && index < len(stored.Post.Photos):
		target = smallImage(stored.Post.Photos[index].URL, srv.cfg.Media)
	case kind == "video" && index < len(stored.Post.videos()):
		target = stored.Post.videos()[index].Thumb
	}
	return srv.proxyImage(req.Context(), target)
}

// videoModeTTL is how long fxtwitter-preview's videoPlaybackMode is reused.
const videoModeTTL = time.Minute

// currentVideoMode returns fxtwitter-preview's videoPlaybackMode (#95)。設定は
// めったに変わらないので、しばらく覚えておく。聞けなければ linkOnly (再生しない)。
func (srv *server) currentVideoMode(ctx context.Context) string {
	srv.videoMu.Lock()
	defer srv.videoMu.Unlock()
	if srv.videoMode != "" && time.Since(srv.videoModeAt) < videoModeTTL {
		return srv.videoMode
	}
	mode, err := srv.poller.lender.VideoMode(ctx)
	if err != nil || (mode != "nativeProxy" && mode != "officialEmbed" && mode != "linkOnly") {
		return "linkOnly"
	}
	srv.videoMode, srv.videoModeAt = mode, time.Now()
	return mode
}

// videoRelay bounds the videos relayed at once, and per user per minute.
// fxtwitter-preview と同じく、1本32MiBまでをメモリに持つので、同時に運ぶ数を絞る。
var videoRelay = newRelayGate(2, 4)

// video relays the post's MP4 from the video host (#95)。fxtwitter-preview が
// nativeProxy のときだけ。中継先は保存したときに選んだもので、画面からは指せない。
func (srv *server) video(req plugin.Request) (any, error) {
	if _, err := allow(req, canPost, "X post details"); err != nil {
		return nil, err
	}
	id := req.Param("postId")
	// 何本目か (?index=、省くと1本目)。
	index := 0
	if raw := req.Query("index"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n >= maxVideos {
			return nil, badRequest("invalid video")
		}
		index = n
	}
	if !statusIDPattern.MatchString(id) {
		return nil, badRequest("invalid video")
	}
	ctx := req.Context()
	notFound := plugin.NewCodedStatusError(http.StatusNotFound, "video not found", "NO_SUCH_MEDIA")
	if srv.currentVideoMode(ctx) != "nativeProxy" || !srv.cfg.ExternalFetchEnabled {
		return nil, notFound
	}
	stored, err := srv.store.Post(ctx, id)
	if err != nil {
		return nil, err
	}
	if stored == nil || (stored.State != "visible" && !req.IsModerator()) || index >= len(stored.Post.videos()) {
		return nil, notFound
	}
	release, ok := videoRelay.acquire(req.UserID(), time.Now())
	if !ok {
		return nil, plugin.NewCodedStatusError(http.StatusTooManyRequests, "too many videos", "RATE_LIMIT_EXCEEDED")
	}
	// 枠は、取ってきた動画を書き終えるまで (リクエストが終わるまで) 持つ。返した
	// 時点で放すと、読むのが遅い相手に書いているあいだのメモリが数に入らない。
	keep := false
	defer func() {
		if !keep {
			release()
		}
	}()
	// 古い版で保存した行は中継先を持たないことがあるので、取り直してから選ぶ。
	stored = srv.refreshStale(ctx, stored)
	videos := stored.Post.videos()
	if index >= len(videos) {
		return nil, notFound
	}
	target, ok := fxvideo.SafeURL(videos[index].Source, srv.cfg.Media)
	if !ok {
		return nil, notFound
	}
	reqCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, srv.cfg.RequestTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	client := *srv.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(httpReq)
	if err != nil {
		return nil, plugin.NewCodedStatusError(http.StatusBadGateway, "video unavailable", "MEDIA_UNAVAILABLE")
	}
	defer res.Body.Close() //nolint:errcheck // 応答を読み終えたら閉じるだけ
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || mediaType != "video/mp4" || res.ContentLength > fxvideo.MaxBytes {
		return nil, plugin.NewCodedStatusError(http.StatusBadGateway, "video unavailable", "MEDIA_UNAVAILABLE")
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, fxvideo.MaxBytes+1))
	if err != nil || len(data) > fxvideo.MaxBytes || !fxvideo.ValidMP4(data) {
		return nil, plugin.NewCodedStatusError(http.StatusBadGateway, "video unavailable", "MEDIA_UNAVAILABLE")
	}
	keep = true
	if reqCtx.Done() == nil {
		release()
	} else {
		context.AfterFunc(reqCtx, release)
	}
	// 書き込みにも上限を置く (fxtwitter-preview と同じ)。無いと、読まない相手が
	// 動画をメモリに持たせたまま、いつまでも枠を塞げる。
	return plugin.Blob{ContentType: "video/mp4", Body: data, CacheControl: "private, no-store", WriteTimeout: fxvideo.WriteTimeout}, nil
}

// proxyImage fetches one image from the image host and returns it as is.
// 取りに行く先は allowedImage で画像のホスト (mediaImageHost) の https に限る。
func (srv *server) proxyImage(ctx context.Context, target string) (any, error) {
	if allowedImage(target, srv.cfg.Media) == "" || !srv.cfg.ExternalFetchEnabled {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "media not found", "NO_SUCH_MEDIA")
	}
	ctx, cancel := context.WithTimeout(ctx, srv.cfg.RequestTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	client := *srv.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(httpReq)
	if err != nil {
		return nil, plugin.NewCodedStatusError(http.StatusBadGateway, "media unavailable", "MEDIA_UNAVAILABLE")
	}
	defer res.Body.Close() //nolint:errcheck // 応答を読み終えたら閉じるだけ
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || !allowedImageTypes[mediaType] {
		return nil, plugin.NewCodedStatusError(http.StatusBadGateway, "media unavailable", "MEDIA_UNAVAILABLE")
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(srv.cfg.MediaMaxBytes)+1))
	if err != nil || len(data) > srv.cfg.MediaMaxBytes {
		return nil, plugin.NewCodedStatusError(http.StatusBadGateway, "media unavailable", "MEDIA_UNAVAILABLE")
	}
	return plugin.Blob{ContentType: mediaType, Body: data, CacheControl: "private, max-age=86400"}, nil
}

func (srv *server) adminSettings(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	out, err := srv.store.Settings(req.Context())
	if err != nil {
		return nil, err
	}
	return srv.settingsResponse(out), nil
}

// settingsResponse adds the configuration file's limits, which the admin page
// shows for the limits left empty (保存するときは送り返さない)。
func (srv *server) settingsResponse(s settings) any {
	return struct {
		settings
		ConfigDefaults map[string]int `json:"configDefaults"`
	}{s, map[string]int{"feedPerHour": srv.cfg.FeedPerHour, "treePerHour": srv.cfg.TreePerHour}}
}

func (srv *server) adminUpdateSettings(req plugin.Request) (any, error) {
	if !req.IsAdministrator() {
		return nil, plugin.NewCodedStatusError(http.StatusForbidden, "administrator only", "FORBIDDEN")
	}
	var body settings
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid settings")
	}
	before, err := srv.store.Settings(req.Context())
	if err != nil {
		return nil, err
	}
	out, err := srv.store.UpdateSettings(req.Context(), req.UserID(), body, time.Now())
	if err != nil {
		if body.validate() != nil {
			return nil, badRequest(err.Error())
		}
		return nil, err
	}
	// 何をどう変えたかを残す(更新の時刻と人は、行そのものに残る)。
	before.UpdatedAt, before.UpdatedBy = time.Time{}, ""
	after := out
	after.UpdatedAt, after.UpdatedBy = time.Time{}, ""
	srv.modlog(req, "updateSettings", "", "", map[string]any{"before": before, "after": after})
	return srv.settingsResponse(out), nil
}

// adminFetchStatus shows the current hour's fetching to moderators: このプラグイン
// 自身の枠(フィード・返信と一覧)の使用数、fxtwitter-preview から借りた数、
// 止まっているか、既定のタイムラインから切り替えているか。
func (srv *server) adminFetchStatus(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	ctx := req.Context()
	now := time.Now()
	used, err := srv.store.BudgetUsed(ctx, now)
	if err != nil {
		return nil, err
	}
	cfg, err := srv.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"externalFetchEnabled": srv.cfg.ExternalFetchEnabled,
		"hourStart":            now.UTC().Truncate(time.Hour),
		"feed":                 map[string]int{"used": used["feed"], "perHour": cfg.budgetLimit(srv.cfg, "feed")},
		"tree":                 map[string]int{"used": used["tree"], "perHour": cfg.budgetLimit(srv.cfg, "tree")},
	}
	if srv.poller.x != nil {
		reads, err := srv.store.XAPIReads(ctx, now)
		if err != nil {
			return nil, err
		}
		status := map[string]any{"mode": srv.cfg.XAPI.Mode, "used": reads, "perMonth": srv.cfg.XAPI.MonthlyReads, "monthStart": monthStart(now)}
		out["xApi"] = status
	}
	if fb := srv.poller.feedFallback(); fb.active(now) {
		fb.mu.Lock()
		out["timelineFallbackUntil"] = fb.until.UTC()
		fb.mu.Unlock()
	}
	// 貸し手に聞けなくても、手元の分は出す。
	usage, err := srv.poller.lender.Usage(ctx)
	if err != nil {
		srv.poller.log.Info("x-mirror could not read the lender's usage", "error", err)
		out["lenderUnavailable"] = true
		return out, nil
	}
	out["borrowed"] = usage.Borrowed
	if usage.Pause != nil {
		out["pause"] = usage.Pause
	}
	return out, nil
}

func (srv *server) adminAccounts(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid status")
	}
	if body.Status != "" && body.Status != "pending" && body.Status != "approved" && body.Status != "rejected" {
		return nil, badRequest("invalid status")
	}
	accounts, err := srv.store.Accounts(req.Context(), body.Status)
	if err != nil {
		return nil, err
	}
	return map[string]any{"accounts": accounts}, nil
}

// adminApprovedAccounts returns one page of the approved accounts in the order
// asked (管理画面の「購読中のアカウント」のページ)。
func (srv *server) adminApprovedAccounts(req plugin.Request) (any, error) {
	return srv.adminAccountsPage(req, "reviewed", true, func(sort string) bool {
		_, ok := accountSorts[sort]
		return ok && sort != "requested"
	}, srv.store.ApprovedAccounts)
}

// adminPendingAccounts returns one page of the accounts waiting for review
// (管理画面の「承認待ちのアカウント」のページ)。既定は申請の古い順。
func (srv *server) adminPendingAccounts(req plugin.Request) (any, error) {
	return srv.adminAccountsPage(req, "requested", false, func(sort string) bool { return pendingSorts[sort] }, srv.store.PendingAccounts)
}

func (srv *server) adminAccountsPage(req plugin.Request, sort string, desc bool, allowed func(string) bool,
	list func(context.Context, string, bool, int, int) ([]accountRow, int, error)) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	body := struct {
		Sort   string `json:"sort"`
		Desc   bool   `json:"desc"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}{Sort: sort, Desc: desc, Limit: 20}
	if err := plugin.BindStrict(req, &body); err != nil {
		return nil, badRequest("invalid request")
	}
	if !allowed(body.Sort) || body.Offset < 0 || body.Limit < 1 || body.Limit > accountsPageMax {
		return nil, badRequest("invalid request")
	}
	accounts, total, err := list(req.Context(), body.Sort, body.Desc, body.Offset, body.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"accounts": accounts, "total": total}, nil
}

func (srv *server) adminReview(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		XUserID string `json:"xUserId"`
		Approve bool   `json:"approve"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || !userIDPattern.MatchString(body.XUserID) {
		return nil, badRequest("invalid review")
	}
	handle, err := srv.store.Review(req.Context(), req.UserID(), body.XUserID, body.Approve, time.Now())
	if errors.Is(err, errNotFound) {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "account not found", "NO_SUCH_ACCOUNT")
	}
	if err != nil {
		return nil, err
	}
	action := "rejectAccount"
	if body.Approve {
		action = "approveAccount"
	}
	srv.modlog(req, action, "@"+handle, "", map[string]any{"xUserId": body.XUserID})
	return nil, nil
}
