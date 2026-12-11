package xmirror

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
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
	lendErr   error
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
	case "plugin/fxtwitter-preview/internal/usage":
		if a.lendErr != nil {
			return nil, a.lendErr
		}
		out := map[string]any{"borrowed": len(a.borrowed)}
		if a.paused {
			out["pause"] = map[string]any{"until": "2026-12-11T13:00:00Z", "reportedBy": "fxtwitter-preview"}
		}
		return json.Marshal(out)
	case "plugin/fxtwitter-preview/internal/report-429":
		a.reports = append(a.reports, int(p["retryAfterSeconds"].(float64)))
		return json.Marshal(map[string]any{})
	case "notes/create":
		a.notes = append(a.notes, p)
		a.noteUsers = append(a.noteUsers, c.user)
		if text, _ := p["text"].(string); strings.HasPrefix(text, "fail") {
			return nil, &plugin.APIError{Endpoint: endpoint, Status: 400, Body: json.RawMessage(`{}`)}
		}
		return json.Marshal(map[string]any{"createdNote": map[string]any{"id": fmt.Sprintf("note%d", len(a.notes))}})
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

// fakeX serves feeds and statuses from maps and counts requests.
type fakeX struct {
	mu       sync.Mutex
	feeds    map[string][]string
	statuses map[string]string
	convs    map[string]string
	bodies   map[string]string // URL そのままで引く応答
	status   map[string]int
	requests []string
}

func newFakeX() *fakeX {
	return &fakeX{feeds: map[string][]string{}, statuses: map[string]string{}, convs: map[string]string{}, bodies: map[string]string{}, status: map[string]int{}}
}

func (x *fakeX) client() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		x.mu.Lock()
		defer x.mu.Unlock()
		url := r.URL.String()
		x.requests = append(x.requests, url)
		if code, ok := x.status[url]; ok {
			res := response(code, "application/json", `{}`)
			if code == http.StatusTooManyRequests {
				res.Header.Set("Retry-After", "120")
			}
			return res, nil
		}
		if body, ok := x.bodies[url]; ok {
			return response(200, "application/json", body), nil
		}
		if strings.HasPrefix(url, profileEndpoint) {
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
		if strings.HasPrefix(url, "https://pbs.twimg.com/") {
			return response(200, "image/png", "png-bytes"), nil
		}
		return nil, fmt.Errorf("unexpected request %s", url)
	})}
}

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

func quoting(q map[string]any) statusOpt {
	return func(m map[string]any) { m["quote"] = q }
}

func withPhoto(m map[string]any) {
	m["media"] = map[string]any{"photos": []map[string]any{{"url": "https://pbs.twimg.com/media/a.jpg", "width": 10, "height": 10}}}
}

func statusMap(handle, id, text string, opts ...statusOpt) map[string]any {
	m := map[string]any{
		"id": id, "text": text, "created_timestamp": 1765000000 + int64(len(id)) + int64(id[len(id)-1]),
		"likes": 1, "reposts": 2, "replies": 3, "quotes": 4,
		"author": map[string]any{"id": "1" + id, "name": strings.ToUpper(handle), "screen_name": handle, "avatar_url": "https://pbs.twimg.com/profile/" + handle + ".jpg"},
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

func testCfg() config {
	return config{
		ExternalFetchEnabled: true, FeedURLTemplate: defaultFeedURLTemplate, StatusEndpoint: statusEndpoint, ConversationEndpoint: conversationEndpoint, ProfileEndpoint: profileEndpoint,
		FeedPerHour: 100, TreePerHour: 10, RequestTimeout: time.Second, MaxResponseBytes: 1 << 20,
		MediaMaxBytes: 1 << 20, PollAccountsPerRun: 5, NewPostsPerPoll: 10, Lender: lenderPlugin,
	}
}

func testPost(handle, id string, at time.Time) post {
	return post{
		ID: id, URL: statusURL(handle, id), Text: "post " + id, CreatedAt: at,
		Author: author{ID: "a" + handle, Name: handle, ScreenName: handle, AvatarURL: "https://pbs.twimg.com/profile/" + handle + ".jpg"},
		Photos: []photo{},
	}
}

// profileJSON builds a /2/profile response. 「このアカウントについて」まで埋める。
func profileJSON(t *testing.T, handle string, edit func(map[string]any)) string {
	t.Helper()
	user := map[string]any{
		"type": "profile", "id": "42", "name": "Alice " + handle, "screen_name": handle,
		"avatar_url": "https://pbs.twimg.com/profile_images/a.jpg", "banner_url": "https://pbs.twimg.com/profile_banners/b.jpg",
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
