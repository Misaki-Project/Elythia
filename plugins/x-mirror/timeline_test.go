package xmirror

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// タイムラインの設定で、返信を出さないこともできる。リポストされた返信も外す。
func TestTimelineCanHideReplies(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	ctx := context.Background()
	now := time.Now()
	if err := e.store.RecordRepost(ctx, xid("bob"), "1001", "", now, now); err != nil {
		t.Fatal(err)
	}
	ids := func(body string) []string {
		var out []string
		for _, p := range e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: body})["posts"].([]any) {
			out = append(out, p.(map[string]any)["entryId"].(string))
		}
		return out
	}
	if got := ids(`{"scope":"all"}`); len(got) != 3 {
		t.Fatalf("with replies = %v", got)
	}
	if got := ids(`{"scope":"all","replies":"hide"}`); !reflect.DeepEqual(got, []string{"900"}) {
		t.Fatalf("without replies = %v", got)
	}
	_, err := e.do(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all","replies":"maybe"}`})
	wantStatus(t, err, http.StatusBadRequest)
}

func TestTimelineCanShowOneSubscribedAccount(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	seedTimeline(t, e)
	approvedAccount(t, e.store, "bob", nil, "u1")
	ctx := context.Background()
	now := time.Now()
	if err := e.store.RecordRepost(ctx, xid("alice"), "900", "", now, now); err != nil {
		t.Fatal(err)
	}
	if err := e.store.RecordRepost(ctx, xid("bob"), "1001", "", now, now); err != nil {
		t.Fatal(err)
	}
	list := func(body string) ([]string, map[string]any) {
		got := e.call(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: body})
		var out []string
		for _, p := range got["posts"].([]any) {
			out = append(out, p.(map[string]any)["entryId"].(string))
		}
		return out, got
	}
	alice := xid("alice")
	// 選んだアカウントのポストとリポストだけ。範囲が「すべて」でも同じ。
	got, res := list(`{"scope":"all","xUserId":"` + alice + `"}`)
	if !reflect.DeepEqual(got, []string{"r" + alice + "_900", "1001"}) {
		t.Fatalf("one account = %v", got)
	}
	if acct := res["account"].(map[string]any); acct["handle"] != "alice" || acct["xUserId"] != alice || res["notSubscribed"] != nil {
		t.Fatalf("account = %v", res)
	}
	if got, _ := list(`{"scope":"subscribed","xUserId":"` + alice + `","replies":"hide"}`); !reflect.DeepEqual(got, []string{"r" + alice + "_900"}) {
		t.Fatalf("without replies = %v", got)
	}
	if got, _ := list(`{"scope":"subscribed","xUserId":"` + alice + `","reposts":"hide"}`); !reflect.DeepEqual(got, []string{"1001"}) {
		t.Fatalf("without reposts = %v", got)
	}
	// 購読していないアカウントは出さず、そのことを返す。
	got, res = list(`{"scope":"all","xUserId":"` + xid("carol") + `"}`)
	if len(got) != 0 || res["notSubscribed"] != true || res["account"] != nil {
		t.Fatalf("not subscribed = %v", res)
	}
	_, err := e.do(t, "POST /timeline", plugintest.Request{UserID: "u1", Body: `{"scope":"all","xUserId":"alice"}`})
	wantStatus(t, err, http.StatusBadRequest)
}
