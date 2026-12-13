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
