package xmirror

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// カードは、見えるポストのリアクションだけをまとめて読む (#145)。
func TestReactionSummaryForCards(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	e.call(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"1001","reaction":"👍"}`})
	e.call(t, "POST /react", plugintest.Request{UserID: "u2", Body: `{"postId":"1001","reaction":"👍"}`})
	e.call(t, "POST /react", plugintest.Request{UserID: "u2", Body: `{"postId":"900","reaction":"🎉"}`})
	if err := e.store.SetPostHidden(ctx, "900", "mod", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	got := e.call(t, "POST /reactions/summary", plugintest.Request{UserID: "u1", Body: `{"postIds":["1001","1001","900","5555"]}`})["posts"].(map[string]any)
	if len(got) != 1 {
		t.Fatalf("summary = %v", got)
	}
	r := got["1001"].(map[string]any)
	if r["mine"] != "👍" || r["counts"].(map[string]any)["👍"] != float64(2) {
		t.Fatalf("1001 = %v", r)
	}
	tooMany := `{"postIds":["` + strings.Repeat(`1001","`, maxSummaryPosts) + `1001"]}`
	for _, bad := range []string{`{"postIds":[]}`, `{"postIds":["x"]}`, tooMany, `{}`} {
		_, err := e.do(t, "POST /reactions/summary", plugintest.Request{UserID: "u1", Body: bad})
		wantStatus(t, err, http.StatusBadRequest)
	}
	// ポストを見られないロールには返さない (カードは何も出さない)。
	noPost := allowAll()
	noPost[policyPost] = false
	_, err := e.do(t, "POST /reactions/summary", plugintest.Request{UserID: "u1", Body: `{"postIds":["1001"]}`, CheckedRolePolicies: noPost})
	wantStatus(t, err, http.StatusForbidden)
}

// カードから、まだ保存していないポストにリアクションすると、x-mirror が取って保存する。
func TestReactFetchesAMissingPost(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	ctx := context.Background()
	e.x.statuses["7001"] = statusJSON(t, statusMap("alice", "7001", "from a card"))
	e.call(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"7001","reaction":"👍"}`})
	stored, err := e.store.Post(ctx, "7001")
	if err != nil || stored == nil || stored.Post.Text != "from a card" {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	if got, _ := e.store.Reactions(ctx, "u1", []string{"7001"}); got["7001"].Mine != "👍" {
		t.Fatalf("reaction = %+v", got["7001"])
	}
	// 2回目は取りに行かない。
	e.call(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"7001","reaction":"🎉"}`})
	if n := e.x.count(statusEndpoint + "7001"); n != 1 {
		t.Fatalf("fetched %d times", n)
	}
	// Xに無いポスト・隠したポストには付けない。隠したポストは取り直さない。
	_, err = e.do(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"7002","reaction":"👍"}`})
	wantStatus(t, err, http.StatusNotFound)
	if err := e.store.SetPostHidden(ctx, "7001", "mod", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err = e.do(t, "POST /react", plugintest.Request{UserID: "u2", Body: `{"postId":"7001","reaction":"👍"}`})
	wantStatus(t, err, http.StatusNotFound)
	if n := e.x.count(statusEndpoint + "7001"); n != 1 {
		t.Fatalf("a hidden post was fetched again (%d)", n)
	}
	// ポストの詳細を見られないロールでは、取りに行かない。
	e.x.statuses["7003"] = statusJSON(t, statusMap("alice", "7003", "x"))
	timelineOnly := allowAll()
	timelineOnly[policyPost] = false
	_, err = e.do(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"7003","reaction":"👍"}`, CheckedRolePolicies: timelineOnly})
	wantStatus(t, err, http.StatusNotFound)
	if n := e.x.count(statusEndpoint + "7003"); n != 0 {
		t.Fatalf("a viewer without post access fetched (%d)", n)
	}
	// 取りに行けないとき (止まっている) は、後で試せるように 503 を返す。
	e.api.paused = true
	e.x.statuses["7004"] = statusJSON(t, statusMap("alice", "7004", "x"))
	_, err = e.do(t, "POST /react", plugintest.Request{UserID: "u1", Body: `{"postId":"7004","reaction":"👍"}`})
	wantStatus(t, err, http.StatusServiceUnavailable)
}
