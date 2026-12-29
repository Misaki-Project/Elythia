package xmirror

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

func profileMediaPath(xUserID, kind string) string {
	return "/api/plugin/x-mirror/profile-media/" + xUserID + "/" + kind
}

// profileDTO is a profile as the frontend sees it. 画像は同一オリジンのプロキシを指す。
func profileDTO(p profile) profile {
	if p.AvatarURL != "" {
		p.AvatarURL = profileMediaPath(p.ID, "avatar")
	}
	if p.BannerURL != "" {
		p.BannerURL = profileMediaPath(p.ID, "banner")
	}
	// バッジの種類は、取得先の呼び名ではなく4つに揃えた名前で返す (#169)。
	if kind := badgeOf(&p); kind == badgeNone {
		p.Verified = nil
	} else {
		v := *p.Verified
		v.Type = string(kind)
		p.Verified = &v
	}
	return p
}

func bindProfileHandle(req plugin.Request, into any, handle *string) error {
	if err := plugin.BindStrict(req, into); err != nil {
		return badRequest("invalid profile request")
	}
	h, ok := normalizeHandle(*handle)
	if !ok {
		return badRequest("invalid handle")
	}
	*handle = h
	return nil
}

// profileAccount finds the account that uses handle now and refreshes its
// stored profile. プロフィールはIDで取るので、手元の対応が古く、その人が改名して
// いたと取った後で分かったら、ハンドルを1度だけ引き直す。
//
// IDが分からないとき(Xに無い・聞けない)は errNoSuchAccount / errFetchUnavailable。
func (srv *server) profileAccount(ctx context.Context, handle string, now time.Time) (string, *storedProfile, error) {
	for attempt := 0; ; attempt++ {
		xUserID, err := srv.poller.resolveHandle(ctx, handle, "tree", now)
		if err != nil {
			return "", nil, err
		}
		if err := srv.poller.FetchProfile(ctx, xUserID, handle, now); err != nil {
			return "", nil, err
		}
		stored, err := srv.store.Profile(ctx, xUserID)
		if err != nil {
			return "", nil, err
		}
		if attempt == 0 && stored != nil && stored.Handle != handle {
			continue
		}
		return xUserID, stored, nil
	}
}

// staleProfileOwner returns who used handle last as far as known, without
// asking X. 名前とIDの対応があればそれを使い (「無い」と記録していれば無し)、
// 対応が無ければ、そのハンドルで保存したプロフィールの持ち主にする。
func (srv *server) staleProfileOwner(ctx context.Context, handle string) (string, error) {
	cached, err := srv.store.HandleLookup(ctx, handle)
	if err != nil {
		return "", err
	}
	if cached != nil {
		return cached.XUserID, nil
	}
	return srv.store.ProfileIDByHandle(ctx, handle)
}

// profile returns an X account's profile and the viewer's subscription to it.
//
// state は ok(取れた)・not_found(X上に無い)・unavailable(まだ一度も取れていない)。
// 取れなかったときも前に取れた中身があれば返し、stale で知らせる。
func (srv *server) profile(req plugin.Request) (any, error) {
	if _, err := allow(req, canProfile, "X profiles"); err != nil {
		return nil, err
	}
	var body struct {
		Handle string `json:"handle"`
	}
	if err := bindProfileHandle(req, &body, &body.Handle); err != nil {
		return nil, err
	}
	ctx := req.Context()
	moderator := req.IsModerator()
	out := map[string]any{"handle": body.Handle, "state": "unavailable", "url": "https://x.com/" + body.Handle}
	xUserID, stored, err := srv.profileAccount(ctx, body.Handle, time.Now())
	switch {
	case errors.Is(err, errNoSuchAccount):
		// FxTwitter は実在するアカウントにも一時的に404を返すので、404だけで「無い」と
		// 決めず、「いまは表示できない」にする (#96)。ただし古い中身は出さない。ここに
		// 来るのは、名前で引けず、前の持ち主がIDで見て別のハンドルを使っていると
		// 分かったか、前の持ち主を知らないとき。前の持ち主のプロフィールを、この
		// ハンドルの人として出してしまわないため。
		out["stale"] = true
		xUserID = ""
	case errors.Is(err, errFetchUnavailable):
		// 取れない (止まっている・聞けない・IDでも確かめられない) あいだは、この
		// ハンドルの持ち主として最後に分かっている人の保存済みのプロフィールを、古い
		// 中身として出す。持ち主が分からなければ出さない (#96)。
		if xUserID, err = srv.staleProfileOwner(ctx, body.Handle); err != nil {
			return nil, err
		}
		if xUserID != "" {
			if stored, err = srv.store.Profile(ctx, xUserID); err != nil {
				return nil, err
			}
		}
		out["stale"] = true
	case err != nil:
		return nil, err
	}
	blocked, err := srv.store.BlockedFor(ctx, xUserID, body.Handle)
	if err != nil {
		return nil, err
	}
	if blocked != nil && !moderator {
		// 取得を止めたアカウントは、中身を見せずに止めていることだけを伝える。
		return map[string]any{"handle": body.Handle, "state": "blocked", "url": "https://x.com/" + body.Handle}, nil
	}
	if blocked != nil {
		out["blocked"] = blocked
	}
	if xUserID == "" {
		return out, nil
	}
	out["xUserId"] = xUserID
	if stored != nil {
		out["fetchedAt"] = stored.FetchedAt
		out["stale"] = out["stale"] == true || stored.LastError != ""
		// 最後に分かった鍵の状態 (#158)。アカウントが見つからなくなっても残る。
		out["protected"] = stored.Protected
		if stored.State == "not_found" {
			out["state"] = "not_found"
		} else if stored.Profile != nil {
			out["state"] = "ok"
			out["profile"] = profileDTO(*stored.Profile)
		}
	}
	// 購読しているアカウントの巡回が失敗していれば、タイムラインに新しいポストが
	// 入らない理由として、購読していない人にも出す (原因の分類は管理画面だけ)。
	failing, lastPolled, err := srv.store.PollFailing(ctx, xUserID)
	if err != nil {
		return nil, err
	}
	if failing {
		poll := map[string]any{"failing": true}
		if lastPolled != nil {
			poll["lastPolledAt"] = lastPolled
		}
		out["poll"] = poll
	}
	// 購読者の数は誰にでも出す (誰が購読しているかはモデレーターの画面だけ)。
	count, err := srv.store.SubscriberCount(ctx, xUserID)
	if err != nil {
		return nil, err
	}
	out["subscriberCount"] = count
	if moderator {
		// 「…」のメニューで、「すべて」に出すかを選ぶため (#169)。
		if account, err := srv.store.Account(ctx, xUserID); err != nil {
			return nil, err
		} else if account != nil {
			out["allTimeline"] = account.AllTimeline
		}
	}
	subs, err := srv.store.Subscriptions(ctx, req.UserID())
	if err != nil {
		return nil, err
	}
	for _, sub := range subs {
		if sub.XUserID == xUserID {
			out["subscription"] = sub
		}
	}
	return out, nil
}

const profilePageSize = 20

// profilePosts lists one of the three lists of a profile page.
//
// 1ページ目を開いたときだけ FxTwitter から取りに行き、一覧は手元に保存した分から
// 読む(購読や返信の取得で入ったポストも混ざる)。complete は、最後の取得が
// 成功したかどうか。
func (srv *server) profilePosts(req plugin.Request) (any, error) {
	if _, err := allow(req, canProfile, "X profiles"); err != nil {
		return nil, err
	}
	var body struct {
		Handle  string      `json:"handle"`
		Feed    profileFeed `json:"feed"`
		UntilID string      `json:"untilId"`
	}
	if err := bindProfileHandle(req, &body, &body.Handle); err != nil {
		return nil, err
	}
	if !body.Feed.valid() || !validListCursor(body.UntilID) {
		return nil, badRequest("invalid profile request")
	}
	ctx := req.Context()
	now := time.Now()
	moderator := req.IsModerator()
	xUserID, err := srv.poller.resolveHandle(ctx, body.Handle, "tree", now)
	switch {
	case errors.Is(err, errNoSuchAccount):
		return map[string]any{"posts": []*postDTO{}, "complete": true}, nil
	case errors.Is(err, errFetchUnavailable):
		return map[string]any{"posts": []*postDTO{}, "complete": false}, nil
	case err != nil:
		return nil, err
	}
	if !moderator {
		blocked, err := srv.store.BlockedFor(ctx, xUserID, body.Handle)
		if err != nil {
			return nil, err
		}
		if blocked != nil {
			return map[string]any{"posts": []*postDTO{}, "complete": true, "blocked": true}, nil
		}
		// 鍵アカウントは、一覧ごと出さない (#158)。ポストは隠してあるが、ほかの人の
		// ポストのリポストも、この人の活動なので出さない。Xから取りにも行かない
		// (鍵アカウントの一覧は取れない)。
		profile, err := srv.store.Profile(ctx, xUserID)
		if err != nil {
			return nil, err
		}
		if profile != nil && profile.Protected {
			return map[string]any{"posts": []*postDTO{}, "complete": true, "protected": true}, nil
		}
	}
	if body.UntilID == "" {
		if err := srv.poller.FetchProfileFeed(ctx, xUserID, body.Handle, body.Feed, now); err != nil {
			return nil, err
		}
	}
	found, err := srv.store.ProfilePosts(ctx, xUserID, body.Feed, body.UntilID, moderator, profilePageSize)
	if err != nil {
		return nil, err
	}
	posts := make([]*postDTO, 0, len(found))
	for _, sp := range found {
		dto := listPost(sp)
		if err := srv.attachQuote(ctx, dto, moderator); err != nil {
			return nil, err
		}
		if err := srv.attachReply(ctx, dto, moderator); err != nil {
			return nil, err
		}
		posts = append(posts, dto)
	}
	if err := srv.withLocal(ctx, req.UserID(), posts); err != nil {
		return nil, err
	}
	st, err := srv.store.ProfileFeedState(ctx, xUserID, body.Feed)
	if err != nil {
		return nil, err
	}
	return map[string]any{"posts": posts, "complete": st != nil && st.LastError == ""}, nil
}

// profileMedia serves a stored profile's avatar or banner.
func (srv *server) profileMedia(req plugin.Request) (any, error) {
	if _, err := allow(req, canProfile, "X profiles"); err != nil {
		return nil, err
	}
	xUserID := req.Param("xUserId")
	kind := req.Param("kind")
	if !userIDPattern.MatchString(xUserID) || (kind != "avatar" && kind != "banner") {
		return nil, badRequest("invalid media")
	}
	stored, err := srv.store.Profile(req.Context(), xUserID)
	if err != nil {
		return nil, err
	}
	if stored != nil && !req.IsModerator() {
		// 取得を止めたアカウントの画像は、プロフィールの画面と同じく出さない。
		// 止めたことも明かさないよう、画像が無いときと同じ404で返す。
		blocked, err := srv.store.BlockedFor(req.Context(), xUserID, stored.Handle)
		if err != nil {
			return nil, err
		}
		if blocked != nil {
			stored = nil
		}
	}
	target := ""
	if stored != nil && stored.Profile != nil {
		// プロフィールの画面は大きく出すので、大きい版を取る (#94)。保存済みの
		// URLが小さい版(_normal など)でも、ここで置き換える。
		target = largeAvatar(stored.Profile.AvatarURL, srv.cfg.Media)
		if kind == "banner" {
			target = stored.Profile.BannerURL
		}
	}
	if target == "" {
		return nil, plugin.NewCodedStatusError(http.StatusNotFound, "media not found", "NO_SUCH_MEDIA")
	}
	return srv.proxyImage(req.Context(), target)
}

// avatarSizeSuffix is the size part of an X profile image name
// (name_normal.jpg、name_bigger.png、name_200x200.jpg など)。
var avatarSizeSuffix = regexp.MustCompile(`_(?:normal|bigger|mini|reasonably_small|[0-9]{2,4}x[0-9]{2,4})(\.[A-Za-z]{3,4})$`)

// largeAvatar returns the 400x400 rendition of an X profile image URL under
// <画像のホスト>/profile_images/。形の違うURLはそのまま返す。
func largeAvatar(raw string, hosts xmedia.Hosts) string {
	if prefix := hosts.ImagePrefix(); prefix == "" || !strings.HasPrefix(raw, prefix+"profile_images/") {
		return raw
	}
	return avatarSizeSuffix.ReplaceAllString(raw, "_400x400$1")
}
