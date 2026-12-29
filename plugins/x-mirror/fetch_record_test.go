package xmirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin/plugintest"
)

// recorded returns "source requests/errors" of all buckets together.
func recorded(t *testing.T, s *store) string {
	t.Helper()
	rows, err := s.db.Query(`SELECT source, sum(requests), sum(errors) FROM xm_fetch_count GROUP BY source ORDER BY source`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []string{}
	for rows.Next() {
		var source string
		var requests, failed int
		if err := rows.Scan(&source, &requests, &failed); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %d/%d", source, requests, failed))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, ", ")
}

func TestFetchesAreRecorded(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "a"))
	if _, _, err := p.sourceStatus(ctx, "1001"); err != nil {
		t.Fatal(err)
	}
	if got := recorded(t, s); got != "fxtwitter 1/0" {
		t.Fatalf("after a success = %q", got)
	}
	if _, _, err := p.sourceStatus(ctx, "1002"); errorClass(err) != "not_found" {
		t.Fatalf("missing post = %v", err)
	}
	if got := recorded(t, s); got != "fxtwitter 2/1" {
		t.Fatalf("after a failure = %q", got)
	}
	if _, _, err := p.sourceStatus(ctx, "1001"); err != nil {
		t.Fatal(err)
	}
	if got := recorded(t, s); got != "fxtwitter 3/1" {
		t.Fatalf("a success after a failure = %q", got)
	}
	list, err := s.FetchErrors(ctx, "", 0, 10)
	if err != nil || len(list) != 1 || list[0].Source != "fxtwitter" || list[0].Kind != "post" || list[0].Target != "1002" || list[0].Class != "not_found" || list[0].Detail == "" {
		t.Fatalf("errors = %+v, %v", list, err)
	}

	// 取得先に聞いていないもの (入力の誤り・枠が無い) と、見ている人がやめたものは数えない。
	if _, _, err := p.sourceStatus(ctx, "x"); err == nil {
		t.Fatal("accepted an invalid ID")
	}
	p.record(ctx, sourceFxTwitter, fetchOp{"post", "1"}, errors.New("database is down"))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	p.record(canceled, sourceFxTwitter, fetchOp{"post", "1"}, &fetchError{class: "network", err: context.Canceled})
	if got := recorded(t, s); got != "fxtwitter 3/1" {
		t.Fatalf("after calls that asked nobody = %q", got)
	}
	// 終わった取得は、その後に画面を閉じても数える。
	p.record(canceled, sourceXAPI, fetchOp{"post", "1"}, nil)
	if got := recorded(t, s); got != "fxtwitter 3/1, xapi 1/0" {
		t.Fatalf("a finished read = %q", got)
	}
	// 取得先の応答が混ざった文でも保存できる。
	p.record(ctx, sourceXAPI, fetchOp{"post", "1"}, &fetchError{class: "schema", err: errors.New("bad\x00\xff" + strings.Repeat("あ", 500))})
	if list, err := s.FetchErrors(ctx, sourceXAPI, 0, 10); err != nil || len(list) != 1 || !strings.HasPrefix(list[0].Detail, "schema: badあ") || len(list[0].Detail) > maxFetchErrorBytes {
		t.Fatalf("a dirty message = %+v, %v", list, err)
	}
}

func TestFetchCountsFillTheBars(t *testing.T) {
	s := newStore(migratedDB(t))
	ctx := context.Background()
	const jst = 9 * time.Hour
	now := time.Date(2026, 12, 20, 16, 32, 0, 0, time.UTC) // 日本時間の12月21日 01:32
	add := func(ago time.Duration, source string, err error) {
		t.Helper()
		if e := s.RecordFetch(ctx, source, fetchOp{"post", "1"}, err, now.Add(-ago)); e != nil {
			t.Fatal(e)
		}
	}
	failure := &fetchError{class: "upstream_5xx", err: errors.New("status 502")}
	add(0, sourceFxTwitter, nil)
	add(time.Minute, sourceFxTwitter, failure) // 同じ5分
	add(3*time.Minute, sourceFxTwitter, nil)   // 1つ前の5分
	add(time.Hour, sourceXAPI, nil)
	add(2*time.Hour, sourceFxTwitter, nil) // 日本時間では前の日
	add(29*24*time.Hour, sourceFxTwitter, nil)

	bars := func(name string) ([]time.Time, map[string]*fetchSeries) {
		t.Helper()
		times, got, err := s.FetchCounts(ctx, fetchRanges[name], jst, now)
		if err != nil {
			t.Fatal(err)
		}
		return times, got
	}
	tail := func(v []int, n int) []int { return v[len(v)-n:] }

	times, got := bars("3h")
	if len(times) != 36 || !times[35].Equal(time.Date(2026, 12, 20, 16, 30, 0, 0, time.UTC)) {
		t.Fatalf("3h times = %v", times)
	}
	if !slices.Equal(tail(got[sourceFxTwitter].Requests, 2), []int{1, 2}) || !slices.Equal(tail(got[sourceFxTwitter].Errors, 2), []int{0, 1}) {
		t.Fatalf("3h = %+v", got[sourceFxTwitter])
	}
	times, got = bars("24h")
	if len(times) != 24 || !slices.Equal(tail(got[sourceFxTwitter].Requests, 3), []int{1, 0, 3}) || !slices.Equal(tail(got[sourceXAPI].Requests, 3), []int{0, 1, 0}) {
		t.Fatalf("24h = %+v", got)
	}
	if times, _ := bars("7d"); len(times) != 168 {
		t.Fatalf("7d has %d bars", len(times))
	}
	// 1日ごとの棒は、日本時間の0時で区切る。
	times, got = bars("30d")
	if len(times) != 30 || !times[29].Equal(time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("30d times = %v", times)
	}
	if v := got[sourceFxTwitter].Requests; v[0] != 1 || !slices.Equal(tail(v, 2), []int{1, 3}) {
		t.Fatalf("30d = %v", v)
	}

	// 古い記録は、回数が30日、エラーが7日で消える。
	add(31*24*time.Hour, sourceFxTwitter, failure)
	add(8*24*time.Hour, sourceFxTwitter, failure)
	if err := s.ExpireFetchRecords(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := recorded(t, s); got != "fxtwitter 6/2, xapi 1/0" {
		t.Fatalf("counts after expiry = %q", got)
	}
	if list, err := s.FetchErrors(ctx, "", 0, 10); err != nil || len(list) != 1 {
		t.Fatalf("errors after expiry = %+v, %v", list, err)
	}
}

func TestAdminFetchRecordRoutes(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	ctx := context.Background()
	for i := range fetchErrorPageSize + 1 {
		source := sourceFxTwitter
		if i == 0 {
			source = sourceXAPI
		}
		if err := e.store.RecordFetch(ctx, source, fetchOp{"feed", "alice"}, &fetchError{class: "network", err: errors.New("timeout")}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	mod := func(body string) plugintest.Request {
		return plugintest.Request{UserID: "mod", Moderator: true, Body: body}
	}
	const counts, history = "POST /admin/fetch-counts", "POST /admin/fetch-errors"
	for _, route := range []string{counts, history} {
		_, err := e.do(t, route, plugintest.Request{UserID: "u1", Body: `{"range":"3h"}`})
		wantStatus(t, err, http.StatusForbidden)
	}
	for _, bad := range []string{`{}`, `{"range":"1y"}`, `{"range":"3h","utcOffsetMinutes":900}`, `{"range":"3h","utcOffsetMinutes":-900}`, `{"range":"3h","extra":1}`} {
		_, err := e.do(t, counts, mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	for _, bad := range []string{`{"source":"other"}`, `{"untilId":-1}`} {
		_, err := e.do(t, history, mod(bad))
		wantStatus(t, err, http.StatusBadRequest)
	}
	got := e.call(t, counts, mod(`{"range":"30d","utcOffsetMinutes":540}`))
	if len(got["times"].([]any)) != 30 || len(got["sources"].(map[string]any)) != 2 {
		t.Fatalf("counts = %v", got)
	}
	first := e.call(t, history, mod(`{}`))["errors"].([]any)
	if len(first) != fetchErrorPageSize {
		t.Fatalf("first page = %d", len(first))
	}
	last, _ := json.Marshal(first[len(first)-1].(map[string]any)["id"])
	rest := e.call(t, history, mod(`{"untilId":`+string(last)+`}`))["errors"].([]any)
	if len(rest) != 1 || rest[0].(map[string]any)["source"] != sourceXAPI {
		t.Fatalf("second page = %v", rest)
	}
	if only := e.call(t, history, mod(`{"source":"xapi"}`))["errors"].([]any); len(only) != 1 {
		t.Fatalf("one source = %v", only)
	}
}

func TestTheRetentionJobExpiresTheRecords(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	ctx := context.Background()
	if err := e.store.RecordFetch(ctx, sourceFxTwitter, fetchOp{"post", "1"}, nil, time.Now().Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := e.h.Jobs(Plugin).Handlers["fetch-retention"](ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := recorded(t, e.store); got != "" {
		t.Fatalf("records after the job = %q", got)
	}
}
