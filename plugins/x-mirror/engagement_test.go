package xmirror

import (
	"context"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// 詳細を開いたとき、1時間より前に取ったポストは取り直し、数を新しくする。
func TestShowRefreshesOldEngagement(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	ctx := context.Background()
	now := time.Now()
	for id, fetched := range map[string]time.Time{"5001": now.Add(-2 * time.Hour), "5002": now.Add(-30 * time.Minute), "5003": now.Add(-3 * time.Hour)} {
		if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", id, now.Add(-5*time.Hour)), true, fetched); err != nil {
			t.Fatal(err)
		}
	}
	fresh := func(id string) map[string]any {
		m := statusMap("alice", id, "same text")
		m["likes"], m["reposts"], m["replies"], m["quotes"] = 50, 60, 70, 80
		return m
	}
	e.x.statuses["5001"] = statusJSON(t, fresh("5001"))
	e.x.statuses["5002"] = statusJSON(t, fresh("5002"))
	show := func(id string) map[string]any {
		return e.call(t, "POST /show", plugintest.Request{UserID: "u1", Body: `{"postId":"` + id + `"}`})["post"].(map[string]any)
	}

	got := show("5001")
	counts := got["counts"].(map[string]any)
	if counts["likes"] != float64(50) || counts["reposts"] != float64(60) || counts["replies"] != float64(70) || counts["quotes"] != float64(80) {
		t.Fatalf("refreshed counts = %v", counts)
	}
	stored, err := e.store.Post(ctx, "5001")
	if err != nil || stored.FetchedAt.Before(now.Add(-time.Minute)) {
		t.Fatalf("fetched_at was not updated: %v, %v", stored, err)
	}
	// 取り直した後は、1時間たつまで取りに行かない。
	show("5001")
	if n := e.x.count(statusEndpoint + "5001"); n != 1 {
		t.Fatalf("5001 fetched %d times", n)
	}
	// 手元に無かったポストは1回だけ取り、続けて取り直さない。
	e.x.statuses["5005"] = statusJSON(t, fresh("5005"))
	if got := show("5005"); got["id"] != "5005" || e.x.count(statusEndpoint+"5005") != 1 {
		t.Fatalf("a new post was fetched %d times", e.x.count(statusEndpoint+"5005"))
	}
	// 古い版で保存した行は、版の取り直しと数の取り直しを1回で済ませる。
	stale := testPost("alice", "5006", now.Add(-5*time.Hour))
	stale.MediaVersion = 0
	if err := e.store.SavePost(ctx, xid("alice"), stale, true, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.x.statuses["5006"] = statusJSON(t, fresh("5006"))
	if got := show("5006"); got["counts"].(map[string]any)["likes"] != float64(50) || e.x.count(statusEndpoint+"5006") != 1 {
		t.Fatalf("a stale post was fetched %d times", e.x.count(statusEndpoint+"5006"))
	}
	// 1時間たっていなければ取りに行かない。
	if got := show("5002"); got["counts"].(map[string]any)["likes"] == float64(50) || e.x.count(statusEndpoint+"5002") != 0 {
		t.Fatalf("a fresh post was fetched again: %v", got)
	}
	// Xで取れなかったら、手元の数をそのまま出す。
	if got := show("5003"); got["id"] != "5003" || e.x.count(statusEndpoint+"5003") != 1 {
		t.Fatalf("missing on X = %v", got)
	}
	// 取りに行けないとき (止まっている) も、手元のものを出す。
	e.api.paused = true
	if err := e.store.SavePost(ctx, xid("alice"), testPost("alice", "5004", now), true, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := show("5004"); got["id"] != "5004" || e.x.count(statusEndpoint+"5004") != 0 {
		t.Fatalf("paused = %v", got)
	}
}
