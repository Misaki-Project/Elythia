package xmirror

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

// fakeAPI answers the lender routes of fxtwitter-preview and notes/create.
type fakeAPI struct {
	mu        sync.Mutex
	grants    int // 残りの許可数。負なら無制限
	paused    bool
	reports   []int
	borrowed  []string
	notes     []map[string]any
	noteUsers []string
	shown     []string // notes/show を呼んだ人とノート ("user:noteId"、匿名は ":noteId")
	lendErr   error
	// videoMode is what fxtwitter-preview answers for videoPlaybackMode (空なら linkOnly)。
	videoMode string
	// protection is what fxtwitter-preview was told about accounts (#159)。
	protection []map[string]any
}

func (a *fakeAPI) Anonymous() plugin.Caller           { return &fakeCaller{api: a} }
func (a *fakeAPI) AsUser(userID string) plugin.Caller { return &fakeCaller{api: a, user: userID} }

type fakeCaller struct {
	api  *fakeAPI
	user string
}

func (c *fakeCaller) Call(_ context.Context, endpoint string, params any) (json.RawMessage, error) {
	a := c.api
	a.mu.Lock()
	defer a.mu.Unlock()
	raw, _ := json.Marshal(params)
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	switch endpoint {
	case "plugin/fxtwitter-preview/internal/pause":
		if a.lendErr != nil {
			return nil, a.lendErr
		}
		return json.Marshal(map[string]any{"paused": a.paused})
	case "plugin/fxtwitter-preview/internal/lend":
		if a.lendErr != nil {
			return nil, a.lendErr
		}
		a.borrowed = append(a.borrowed, p["priority"].(string))
		if a.paused {
			return json.Marshal(lendDecision{Reason: "paused"})
		}
		if a.grants == 0 {
			return json.Marshal(lendDecision{Reason: "budget"})
		}
		if a.grants > 0 {
			a.grants--
		}
		return json.Marshal(lendDecision{Granted: true, Reason: "ok"})
	case "plugin/fxtwitter-preview/internal/protected-accounts":
		if a.lendErr != nil {
			return nil, a.lendErr
		}
		for _, account := range p["accounts"].([]any) {
			a.protection = append(a.protection, account.(map[string]any))
		}
		return json.Marshal(map[string]any{"updated": len(p["accounts"].([]any))})
	case "plugin/fxtwitter-preview/internal/usage":
		if a.lendErr != nil {
			return nil, a.lendErr
		}
		out := map[string]any{"borrowed": len(a.borrowed)}
		if a.paused {
			out["pause"] = map[string]any{"until": "2026-12-11T13:00:00Z", "reportedBy": "fxtwitter-preview"}
		}
		return json.Marshal(out)
	case "plugin/fxtwitter-preview/internal/video-mode":
		if a.lendErr != nil {
			return nil, a.lendErr
		}
		mode := a.videoMode
		if mode == "" {
			mode = "linkOnly"
		}
		return json.Marshal(map[string]any{"videoPlaybackMode": mode})
	case "plugin/fxtwitter-preview/internal/report-429":
		a.reports = append(a.reports, int(p["retryAfterSeconds"].(float64)))
		return json.Marshal(map[string]any{})
	case "notes/create":
		a.notes = append(a.notes, p)
		a.noteUsers = append(a.noteUsers, c.user)
		if text, _ := p["text"].(string); strings.HasPrefix(text, "fail") {
			return nil, &plugin.APIError{Endpoint: endpoint, Status: 400, Body: json.RawMessage(`{}`)}
		}
		// 本体はサイレンスされた人の公開のノートをホームにする。quiet をその人とする。
		visibility, _ := p["visibility"].(string)
		if c.user == "quiet" && (visibility == "public" || visibility == "") {
			visibility = "home"
		}
		return json.Marshal(map[string]any{"createdNote": map[string]any{"id": fmt.Sprintf("note%d", len(a.notes)), "visibility": visibility}})
	case "notes/show":
		// ノートの ID の終わりの1文字で、本体の notes/show の答え方を変える。
		// g: 消えている、b: 本体が失敗する、p: fan にだけ見える (ほかには伏せて返す)、
		// s: 断られる (ログインが要るなど)。
		id, _ := p["noteId"].(string)
		a.shown = append(a.shown, c.user+":"+id)
		switch {
		case strings.HasSuffix(id, "g"):
			return nil, &plugin.APIError{Endpoint: endpoint, Status: 400, Body: json.RawMessage(`{"error":{"code":"NO_SUCH_NOTE"}}`)}
		case strings.HasSuffix(id, "b"):
			return nil, &plugin.APIError{Endpoint: endpoint, Status: 500, Body: json.RawMessage(`{}`)}
		case strings.HasSuffix(id, "p") && c.user != "fan":
			return json.Marshal(map[string]any{"id": id, "isHidden": true})
		case strings.HasSuffix(id, "s") && c.user == "fan":
			return nil, &plugin.APIError{Endpoint: endpoint, Status: 400, Body: json.RawMessage(`{"error":{"code":"CONTENT_RESTRICTED_BY_USER"}}`)}
		}
		return json.Marshal(map[string]any{"id": id, "isHidden": false})
	}
	return nil, fmt.Errorf("unexpected endpoint %s", endpoint)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// xidRegistry remembers which handle each fixture account ID belongs to, so that
// fakeX can answer FxTwitter's "id:" routes from the handle-keyed fixtures.
var xidRegistry sync.Map

// xid is the X account ID the fixtures give handle (ハンドルごとに決まる数字)。
func xid(handle string) string {
	handle = strings.ToLower(handle)
	h := fnv.New32a()
	_, _ = h.Write([]byte(handle))
	id := strconv.FormatUint(uint64(h.Sum32())+1000, 10)
	xidRegistry.LoadOrStore(id, handle)
	return id
}

// fakeX serves feeds and statuses from maps and counts requests.
//
// /2/profile の "id:<ID>" の経路は、そのIDのハンドルの経路に読み替えて答える
// (requests にも読み替えた形で残す)。ハンドルでプロフィールを聞かれて、fixture が
// 無ければ、xid のIDを持つ最小のプロフィールを返す (missing のハンドルは404)。
type fakeX struct {
	mu       sync.Mutex
	feeds    map[string][]string
	statuses map[string]string
	convs    map[string]string
	bodies   map[string]string // URL そのままで引く応答
	status   map[string]int
	requests []string
	raw      []string          // 読み替える前のURL
	renamed  map[string]string // ID → 今のハンドル (改名した人)
	owner    map[string]string // ハンドル → 今使っている人のID (別の人に渡ったもの)
	missing  map[string]bool   // Xに無いハンドル
	// nameDown makes every profile lookup by handle answer 404, the way
	// FxTwitter did for a while (IDでの問い合わせは答える)。
	nameDown bool
	// longVideo replaces testMP4 as the video the host serves.
	longVideo string
}

func newFakeX() *fakeX {
	return &fakeX{feeds: map[string][]string{}, statuses: map[string]string{}, convs: map[string]string{}, bodies: map[string]string{},
		status: map[string]int{}, renamed: map[string]string{}, owner: map[string]string{}, missing: map[string]bool{}}
}

// handleOf is the handle the account id uses now.
func (x *fakeX) handleOf(id string) (string, bool) {
	if h, ok := x.renamed[id]; ok {
		return h, true
	}
	h, ok := xidRegistry.Load(id)
	if !ok {
		return "", false
	}
	return h.(string), true
}

// idOf is the account that uses handle now: owner で別の人に渡したもの、改名して
// そのハンドルになった人、どちらでもなければ xid。
func (x *fakeX) idOf(handle string) string {
	if id, ok := x.owner[handle]; ok {
		return id
	}
	for id, h := range x.renamed {
		if h == handle {
			return id
		}
	}
	return xid(handle)
}

// translate rewrites a "/2/profile/id:<ID>..." URL to the handle form.
func (x *fakeX) translate(url string) string {
	rest, ok := strings.CutPrefix(url, profileEndpoint+"id:")
	if !ok {
		return url
	}
	end := strings.IndexAny(rest, "/?")
	if end < 0 {
		end = len(rest)
	}
	handle, ok := x.handleOf(rest[:end])
	if !ok {
		return url
	}
	return profileEndpoint + handle + rest[end:]
}

func minimalProfileJSON(id, handle string) string {
	b, _ := json.Marshal(map[string]any{"code": 200, "user": map[string]any{"id": id, "name": strings.ToUpper(handle), "screen_name": handle}})
	return string(b)
}

func (x *fakeX) client() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		x.mu.Lock()
		defer x.mu.Unlock()
		raw := r.URL.String()
		url := x.translate(raw)
		x.requests = append(x.requests, url)
		x.raw = append(x.raw, raw)
		if rest, ok := strings.CutPrefix(raw, profileEndpoint); ok && x.nameDown && !strings.HasPrefix(rest, "id:") && strings.HasSuffix(rest, "?about_account=1") {
			return response(404, "application/json", `{"code":404,"message":"User not found"}`), nil
		}
		for _, key := range []string{raw, url} {
			if code, ok := x.status[key]; ok {
				res := response(code, "application/json", `{}`)
				if code == http.StatusTooManyRequests {
					res.Header.Set("Retry-After", "120")
				}
				return res, nil
			}
		}
		for _, key := range []string{raw, url} {
			if body, ok := x.bodies[key]; ok {
				return response(200, "application/json", body), nil
			}
		}
		if rest, ok := strings.CutPrefix(url, profileEndpoint); ok {
			if handle, ok := strings.CutSuffix(rest, "?about_account=1"); ok && !x.missing[handle] {
				if _, valid := normalizeHandle(handle); valid {
					return response(200, "application/json", minimalProfileJSON(x.idOf(handle), handle)), nil
				}
			}
			return response(404, "application/json", `{"code":404}`), nil
		}
		if strings.HasPrefix(url, "https://fxtwitter.com/") && strings.HasSuffix(url, "/feed.xml") {
			handle := strings.TrimSuffix(strings.TrimPrefix(url, "https://fxtwitter.com/"), "/feed.xml")
			var items strings.Builder
			for _, id := range x.feeds[handle] {
				fmt.Fprintf(&items, "<item><link>https://x.com/%s/status/%s</link></item>", handle, id)
			}
			return response(200, "application/rss+xml", "<rss><channel>"+items.String()+"</channel></rss>"), nil
		}
		if id, ok := strings.CutPrefix(url, statusEndpoint); ok {
			if body, ok := x.statuses[id]; ok {
				return response(200, "application/json", body), nil
			}
			return response(404, "application/json", `{"code":404}`), nil
		}
		if id, ok := strings.CutPrefix(url, conversationEndpoint); ok {
			if body, ok := x.convs[id]; ok {
				return response(200, "application/json", body), nil
			}
			return response(404, "application/json", `{"code":404}`), nil
		}
		if strings.HasPrefix(url, "https://media.example/") {
			return response(200, "image/png", "png-bytes"), nil
		}
		if strings.HasPrefix(url, "https://video.example/") {
			if strings.Contains(url, "/html/") {
				return response(200, "text/html", "<html>"), nil
			}
			if strings.Contains(url, "/junk/") {
				return rangeResponse(r, "not an mp4 at all"), nil
			}
			return rangeResponse(r, x.video()), nil
		}
		return nil, fmt.Errorf("unexpected request %s", url)
	})}
}

// video is the MP4 the fake host serves (longVideo か testMP4)。
func (x *fakeX) video() string {
	if x.longVideo != "" {
		return x.longVideo
	}
	return testMP4
}

// rangeResponse answers a Range request like the video host does.
func rangeResponse(r *http.Request, body string) *http.Response {
	want, ok := plugin.ParseByteRange(r.Header.Get("Range"))
	if !ok || want.Start >= int64(len(body)) {
		return response(http.StatusRequestedRangeNotSatisfiable, "text/plain", "")
	}
	end := want.End
	if end < 0 || end >= int64(len(body)) {
		end = int64(len(body)) - 1
	}
	res := response(http.StatusPartialContent, "video/mp4", body[want.Start:end+1])
	res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", want.Start, end, len(body)))
	return res
}

// testMP4 starts with an ftyp box, as a relayed MP4 must.
const testMP4 = "\x00\x00\x00\x10ftypisom\x00\x00\x02\x00mp4-bytes"

func (x *fakeX) count(prefix string) int {
	x.mu.Lock()
	defer x.mu.Unlock()
	n := 0
	for _, r := range x.requests {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

type statusOpt func(map[string]any)

func replyTo(handle, id string) statusOpt {
	return func(m map[string]any) {
		m["replying_to"] = handle
		m["replying_to_status"] = id
	}
}

// repostedBy marks a status as a repost by handle, as FxTwitter's timelines do.
func repostedBy(handle string) statusOpt {
	return func(m map[string]any) {
		m["reposted_by"] = map[string]any{"id": xid(handle), "name": strings.ToUpper(handle), "screen_name": handle}
	}
}

func quoting(q map[string]any) statusOpt {
	return func(m map[string]any) { m["quote"] = q }
}

func withPhoto(m map[string]any) {
	m["media"] = map[string]any{"photos": []map[string]any{{"url": "https://media.example/media/a.jpg", "width": 10, "height": 10}}}
}

func statusMap(handle, id, text string, opts ...statusOpt) map[string]any {
	m := map[string]any{
		"id": id, "text": text, "created_timestamp": 1765000000 + int64(len(id)) + int64(id[len(id)-1]),
		"likes": 1, "reposts": 2, "replies": 3, "quotes": 4,
		"author": map[string]any{"id": xid(handle), "name": strings.ToUpper(handle), "screen_name": handle, "avatar_url": "https://media.example/profile/" + handle + ".jpg"},
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

func statusJSON(t *testing.T, m map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"code": 200, "status": m})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// conversationJSON builds a /2/conversation response whose replies are the given items.
func conversationJSON(t *testing.T, items ...map[string]any) string {
	t.Helper()
	for _, it := range items {
		if _, ok := it["type"]; !ok {
			it["type"] = "status"
		}
	}
	b, err := json.Marshal(map[string]any{"code": 200, "thread": []any{}, "replies": items, "cursor": map[string]any{"bottom": "c1"}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func likes(n int) statusOpt { return func(m map[string]any) { m["likes"] = n } }

// testHosts stand in for X's image and video hosts in tests.
var testHosts = xmedia.Hosts{Image: "media.example", Video: "video.example"}

// withTestHosts adds the media hosts that loadConfig requires while external
// fetching is on.
func withTestHosts(cfg map[string]any) map[string]any {
	out := map[string]any{"mediaImageHost": testHosts.Image, "mediaVideoHost": testHosts.Video}
	for k, v := range cfg {
		out[k] = v
	}
	return out
}

func testCfg() config {
	return config{
		Media:                testHosts,
		ExternalFetchEnabled: true, FeedURLTemplate: defaultFeedURLTemplate, StatusEndpoint: statusEndpoint, ConversationEndpoint: conversationEndpoint, ProfileEndpoint: profileEndpoint,
		FeedPerHour: 100, TreePerHour: 10, RequestTimeout: time.Second, MaxResponseBytes: 1 << 20,
		MediaMaxBytes: 1 << 20, PollAccountsPerRun: 5, NewPostsPerPoll: 10, Lender: lenderPlugin,
	}
}

func testPost(handle, id string, at time.Time) post {
	return post{
		ID: id, URL: statusURL(handle, id), Text: "post " + id, CreatedAt: at,
		Author: author{ID: xid(handle), Name: handle, ScreenName: handle, AvatarURL: "https://media.example/profile/" + handle + ".jpg"},
		Photos: []photo{}, MediaVersion: mediaVersionCurrent,
	}
}

// profileJSON builds a /2/profile response. 「このアカウントについて」まで埋める。
func profileJSON(t *testing.T, handle string, edit func(map[string]any)) string {
	t.Helper()
	user := map[string]any{
		"type": "profile", "id": xid(handle), "name": "Alice " + handle, "screen_name": handle,
		"avatar_url": "https://media.example/profile_images/a_normal.jpg", "banner_url": "https://media.example/profile_banners/b.jpg",
		"description": "公式アカウントです https://example.test", "location": "東京", "url": "https://t.co/x", "protected": false,
		"followers": 1200, "following": 30, "statuses": 4500, "media_count": 800, "likes": 10,
		"joined":       "Tue Mar 21 20:50:14 +0000 2006",
		"website":      map[string]any{"url": "https://example.test/", "display_url": "example.test"},
		"birthday":     map[string]any{"day": 3, "month": 4},
		"verification": map[string]any{"verified": true, "type": "organization", "verified_at": "2023-04-01T00:00:00.000Z"},
		"about_account": map[string]any{
			"based_in": "Japan", "location_accurate": true, "source": "Japan App Store",
			"username_changes": map[string]any{"count": 2, "last_changed_at": "2024-05-06T07:08:09Z"},
		},
	}
	if edit != nil {
		edit(user)
	}
	b, err := json.Marshal(map[string]any{"code": 200, "message": "OK", "user": user})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func resultsJSON(t *testing.T, items ...map[string]any) string {
	t.Helper()
	for _, it := range items {
		if _, ok := it["type"]; !ok {
			it["type"] = "status"
		}
	}
	b, err := json.Marshal(map[string]any{"code": 200, "results": items, "cursor": map[string]any{"top": nil, "bottom": "c"}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
