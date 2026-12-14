package xmirror

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestProfileCountsApprovedSubscribersForEveryone(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	approvedAccount(t, e.store, "alice", nil, "u1", "u2")
	other := plugintest.Request{UserID: "u9", Body: `{"handle":"alice"}`}
	if got := e.call(t, "POST /profile", other); got["subscriberCount"] != float64(2) {
		t.Fatalf("subscriberCount = %v", got["subscriberCount"])
	}
	// 購読すると増え、外すと減る。
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u9", Body: `{"handle":"alice"}`})
	if got := e.call(t, "POST /profile", other); got["subscriberCount"] != float64(3) {
		t.Fatalf("after subscribing = %v", got["subscriberCount"])
	}
	e.call(t, "POST /unsubscribe", plugintest.Request{UserID: "u1", Body: `{"xUserId":"` + xid("alice") + `"}`})
	if got := e.call(t, "POST /profile", other); got["subscriberCount"] != float64(2) {
		t.Fatalf("after unsubscribing = %v", got["subscriberCount"])
	}
	// 承認待ちのアカウントの購読は数えない。
	e.call(t, "POST /subscribe", plugintest.Request{UserID: "u1", Body: `{"handle":"zed"}`})
	if got := e.call(t, "POST /profile", plugintest.Request{UserID: "u9", Body: `{"handle":"zed"}`}); got["subscriberCount"] != float64(0) {
		t.Fatalf("pending account = %v", got["subscriberCount"])
	}
}

func TestAdminAccountPage(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	if err := e.store.SetPostHidden(ctx, "1001", "mod", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	got := e.call(t, "POST /admin/account", mod(`{"xUserId":"`+xid("alice")+`"}`))
	account, _ := got["account"].(map[string]any)
	posts, _ := got["posts"].(map[string]any)
	if got["handle"] != "alice" || account["status"] != "approved" || account["subscribers"] != float64(1) ||
		posts["total"] != float64(1) || posts["hidden"] != float64(1) || posts["deleted"] != float64(0) || got["blocked"] != nil {
		t.Fatalf("account page = %v", got)
	}
	// 審査の一覧に無くても、保存済みのポストがあれば開ける (carol は引用で入っただけ)。
	got = e.call(t, "POST /admin/account", mod(`{"xUserId":"`+xid("carol")+`"}`))
	if got["account"] != nil || got["posts"].(map[string]any)["total"] != float64(1) {
		t.Fatalf("unsubscribed account = %v", got)
	}
	e.call(t, "POST /admin/blocks/add", mod(`{"handle":"bob","reason":"申し立て","purge":false}`))
	if got := e.call(t, "POST /admin/account", mod(`{"xUserId":"`+xid("bob")+`"}`)); got["blocked"].(map[string]any)["reason"] != "申し立て" {
		t.Fatalf("blocked account = %v", got)
	}
	_, err := e.do(t, "POST /admin/account", mod(`{"xUserId":"`+xid("nobody")+`"}`))
	wantStatus(t, err, http.StatusNotFound)
	for _, bad := range []string{`{"xUserId":"x"}`, `{}`, `{"xUserId":"1","extra":1}`} {
		_, err := e.do(t, "POST /admin/account", mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
}

func TestAdminAccountSubscribers(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	approvedAccount(t, e.store, "alice", nil, "u1")
	time.Sleep(10 * time.Millisecond)
	approvedAccount(t, e.store, "alice", nil, "u2")
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	userIDs := func(got map[string]any) []string {
		out := []string{}
		for _, s := range got["subscribers"].([]any) {
			out = append(out, s.(map[string]any)["userId"].(string))
		}
		return out
	}
	// 新しく購読した人から並べる。
	if ids := userIDs(e.call(t, "POST /admin/account/subscribers", mod(`{"xUserId":"`+xid("alice")+`"}`))); len(ids) != 2 || ids[0] != "u2" || ids[1] != "u1" {
		t.Fatalf("subscribers = %v", ids)
	}
	if ids := userIDs(e.call(t, "POST /admin/account/subscribers", mod(`{"xUserId":"`+xid("alice")+`","offset":1}`))); len(ids) != 1 || ids[0] != "u1" {
		t.Fatalf("second page = %v", ids)
	}
	_, err := e.do(t, "POST /admin/account/subscribers", mod(`{"xUserId":"`+xid("alice")+`","offset":-1}`))
	wantStatus(t, err, http.StatusBadRequest)

	// 外すと一覧と数から消え、モデレーションログに残る。
	e.call(t, "POST /admin/account/subscribers/remove", mod(`{"xUserId":"`+xid("alice")+`","userId":"u1"}`))
	if ids := userIDs(e.call(t, "POST /admin/account/subscribers", mod(`{"xUserId":"`+xid("alice")+`"}`))); len(ids) != 1 || ids[0] != "u2" {
		t.Fatalf("after removing = %v", ids)
	}
	if got := e.call(t, "POST /profile", plugintest.Request{UserID: "u9", Body: `{"handle":"alice"}`}); got["subscriberCount"] != float64(1) {
		t.Fatalf("count after removing = %v", got["subscriberCount"])
	}
	_, err = e.do(t, "POST /admin/account/subscribers/remove", mod(`{"xUserId":"`+xid("alice")+`","userId":"u1"}`))
	wantStatus(t, err, http.StatusNotFound)
	_, err = e.do(t, "POST /admin/account/subscribers/remove", mod(`{"xUserId":"`+xid("alice")+`","userId":"bad id"}`))
	wantStatus(t, err, http.StatusBadRequest)
	logs := e.h.ModerationLogs()
	if len(logs) != 1 || logs[0].Action != "removeSubscriber" || logs[0].Target != "@alice" || logs[0].Info["userId"] != "u1" {
		t.Fatalf("logs = %+v", logs)
	}
}
