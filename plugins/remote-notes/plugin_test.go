package remotenotes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

const testSchema = "plugin_remote_notes_test"

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	base := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		envOr("TEST_DB_HOST", "localhost"), envOr("TEST_DB_PORT", "5432"),
		envOr("TEST_DB_USER", "mk"), envOr("TEST_DB_PASS", "mk"),
		envOr("TEST_DB_NAME", "misskey_test"))
	admin, err := sql.Open("pgx", base)
	require.NoError(t, err)
	defer admin.Close() //nolint:errcheck // 使い捨て
	if err := admin.Ping(); err != nil {
		if os.Getenv("MK_PLUGIN_TESTS_REQUIRE_DB") != "" {
			t.Fatalf("PostgreSQL に繋がらない: %v", err)
		}
		t.Skipf("PostgreSQL に繋がらない: %v", err)
	}
	for _, q := range []string{`DROP SCHEMA IF EXISTS ` + testSchema + ` CASCADE`, `CREATE SCHEMA ` + testSchema} {
		_, err := admin.Exec(q)
		require.NoError(t, err)
	}
	db, err := sql.Open("pgx", base+" search_path="+testSchema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		if a, err := sql.Open("pgx", base); err == nil {
			_, _ = a.Exec(`DROP SCHEMA IF EXISTS ` + testSchema + ` CASCADE`)
			_ = a.Close()
		}
	})
	return db
}

// fakeHost は本体の代わり。利用者ごとに消せるノートの数を持つ。
type fakeHost struct {
	notes    map[string]int // DB にあるノートの数
	old      map[string]int // そのうち消せるノートの数
	prunes   []plugin.RemoteNotePrune
	listErr  error
	pruneErr error
	// onPrune は消した後に呼ぶ。
	onPrune func()
}

func (f *fakeHost) RemoteNoteAuthors(_ context.Context, after string, limit int) ([]plugin.RemoteNoteAuthor, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	ids := make([]string, 0, len(f.notes))
	for id := range f.notes {
		if id > after {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := []plugin.RemoteNoteAuthor{}
	for _, id := range ids[:min(limit, len(ids))] {
		out = append(out, plugin.RemoteNoteAuthor{UserID: id, Username: "n" + id, Host: "remote.example", Notes: f.notes[id]})
	}
	return out, nil
}

func (f *fakeHost) PruneRemoteNotes(_ context.Context, p plugin.RemoteNotePrune) (plugin.RemoteNotePruned, error) {
	if f.pruneErr != nil {
		return plugin.RemoteNotePruned{}, f.pruneErr
	}
	f.prunes = append(f.prunes, p)
	n := min(p.Limit, f.old[p.UserID])
	f.old[p.UserID] -= n
	f.notes[p.UserID] -= n
	if f.onPrune != nil {
		f.onPrune()
	}
	return plugin.RemoteNotePruned{Deleted: n, Renotes: 1, LastID: fmt.Sprintf("%s%d", p.AfterID, len(f.prunes)), Done: n < p.Limit}, nil
}

type fixture struct {
	t     *testing.T
	h     *plugintest.Harness
	db    *sql.DB
	host  *fakeHost
	sweep *sweeper
}

func setup(t *testing.T, days any) *fixture {
	t.Helper()
	db := testDB(t)
	host := &fakeHost{notes: map[string]int{}, old: map[string]int{}}
	h := plugintest.New(t).WithName(Name).WithDB(db).WithRemoteNotes(host).
		WithCheckedUserRolePolicies(map[string]any{RetentionPolicy: days}, nil)
	h.Jobs(Plugin)
	s := newSweeper(h.Context())
	s.pause = 0
	return &fixture{t: t, h: h, db: db, host: host, sweep: s}
}

// run は、積まれたジョブを無くなるまで回す。
func (f *fixture) run() int {
	f.t.Helper()
	steps := 0
	for ; steps < len(f.h.Enqueues()); steps++ {
		job := f.h.Enqueues()[steps]
		assert.Equal(f.t, stepJob, job.Name)
		assert.Equal(f.t, stepAttempts, job.Options.MaxAttempts)
		require.NoError(f.t, f.sweep.step(context.Background(), job.Payload))
	}
	return steps
}

func (f *fixture) start(prune, want bool) {
	f.t.Helper()
	got, err := f.sweep.start(context.Background(), prune)
	require.NoError(f.t, err)
	require.Equal(f.t, want, got)
}

func (f *fixture) counts() map[string]int {
	f.t.Helper()
	list, err := f.sweep.store.ranking(context.Background(), 0, 10000)
	require.NoError(f.t, err)
	out := map[string]int{}
	for _, a := range list {
		out[a.UserID] = a.Notes
	}
	return out
}

func (f *fixture) status() status {
	f.t.Helper()
	st, err := f.sweep.store.status(context.Background())
	require.NoError(f.t, err)
	return st
}

func (f *fixture) payload(i int) json.RawMessage { return f.h.Enqueues()[i].Payload }

func TestDailyRun(t *testing.T) {
	f := setup(t, 30)
	jobs := f.h.Jobs(Plugin)
	require.Equal(t, []plugintest.Schedule{{Cron: "30 4 * * *", Name: startJob}}, jobs.Schedules)
	f.host.notes = map[string]int{"a": 1000, "b": 5, "c": 0, "d": 3}
	f.host.old = map[string]int{"a": 450, "b": 0, "d": 3}
	now := time.Now()
	f.sweep.now = func() time.Time { return now }

	require.NoError(t, jobs.Run(t, startJob, ""))
	require.Len(t, f.h.Enqueues(), 1)
	assert.True(t, f.status().Latest.Running)
	assert.Equal(t, 1, f.run())

	assert.Equal(t, map[string]int{"a": 550, "b": 5}, f.counts()) // d は1件も残っていない
	require.Len(t, f.host.prunes, 5)
	assert.Equal(t, plugin.RemoteNotePrune{UserID: "a", OlderThan: now.Add(-30 * 24 * time.Hour), Limit: noteBatch}, f.host.prunes[0])
	assert.Equal(t, "1", f.host.prunes[1].AfterID)
	assert.Equal(t, plugin.RemoteNotePrune{UserID: "b", OlderThan: now.Add(-30 * 24 * time.Hour), Limit: noteBatch}, f.host.prunes[3]) // 位置は次の人へ持ち越さない

	st := f.status()
	assert.EqualValues(t, 2, st.Users)
	assert.EqualValues(t, 555, st.Notes)
	require.NotNil(t, st.CountedAt)
	require.NotNil(t, st.Prune)
	assert.False(t, st.Prune.Running)
	assert.EqualValues(t, 453, st.Prune.Deleted)
	assert.EqualValues(t, 5, st.Prune.Renotes)
	assert.Zero(t, st.Prune.Skipped)

	// ジョブとして登録した step も動く。終わった実行の続きは何もしない。
	require.NoError(t, jobs.Run(t, stepJob, string(f.payload(0))))
	assert.Len(t, f.host.prunes, 5)
	require.ErrorIs(t, jobs.Run(t, stepJob, `"x"`), plugin.ErrNoRetry)
}

func TestRetentionDays(t *testing.T) {
	for _, tc := range []struct {
		value   any
		pruned  bool
		skipped bool
	}{
		{0, false, false}, {int64(1), true, false}, {float64(3650), true, false},
		{nil, false, true}, {"30", false, true}, {-1, false, true}, {3651, false, true}, {1.5, false, true},
	} {
		t.Run(fmt.Sprint(tc.value), func(t *testing.T) {
			f := setup(t, tc.value)
			f.host.notes, f.host.old = map[string]int{"a": 2}, map[string]int{"a": 1}
			f.start(true, true)
			f.run()
			assert.Equal(t, tc.pruned, len(f.host.prunes) > 0)
			assert.Equal(t, tc.skipped, f.status().Prune.Skipped == 1)
		})
	}

	f := setup(t, 30)
	f.h.WithCheckedUserRolePolicies(map[string]any{RetentionPolicy: 30}, errors.New("db down"))
	f.host.notes, f.host.old = map[string]int{"a": 2}, map[string]int{"a": 1}
	f.start(true, true)
	f.run()
	assert.Empty(t, f.host.prunes)
	assert.EqualValues(t, 1, f.status().Prune.Skipped)

	_, err := (&sweeper{ctx: noPolicies{f.h.Context()}}).retentionDays("a")
	require.Error(t, err)
}

type noPolicies struct{ plugin.Context }

func TestCountOnly(t *testing.T) {
	f := setup(t, 1)
	f.host.notes, f.host.old = map[string]int{"a": 2, "gone": 1}, map[string]int{"a": 1}
	f.start(false, true)
	f.start(false, false) // 進行中
	f.run()
	assert.Empty(t, f.host.prunes)
	assert.Nil(t, f.status().Prune)
	assert.Equal(t, map[string]int{"a": 2, "gone": 1}, f.counts())

	// いなくなった利用者は、次に数え終えたときに外れる。
	delete(f.host.notes, "gone")
	f.host.notes["a"] = 7
	f.start(false, true)
	assert.Equal(t, map[string]int{"a": 2, "gone": 1}, f.counts())
	f.run()
	assert.Equal(t, map[string]int{"a": 7}, f.counts())
}

func TestBegin(t *testing.T) {
	f := setup(t, 1)
	f.host.notes, f.host.old = map[string]int{"a": 2}, map[string]int{"a": 1}
	f.start(false, true)
	f.start(true, true) // 1日1回の整理は、数えるだけの実行を置き換える
	f.start(true, false)
	f.start(false, false)
	// 置き換えられた実行は何もせず、続きも積まない。
	require.NoError(t, f.sweep.step(context.Background(), f.payload(0)))
	assert.Empty(t, f.host.prunes)
	assert.Empty(t, f.counts())
	assert.Len(t, f.h.Enqueues(), 2)
	r, err := f.sweep.store.load(context.Background(), 2)
	require.NoError(t, err)
	assert.True(t, r.Prune)
	r.ID = 1
	require.ErrorIs(t, f.sweep.store.advance(context.Background(), r, progress{}), errSuperseded)
	require.ErrorIs(t, f.sweep.store.finish(context.Background(), 1), errSuperseded)

	// 進まなくなった実行は、次の実行が置き換える。
	_, err = f.db.Exec(`UPDATE runs SET touched_at = now() - interval '61 minutes'`)
	require.NoError(t, err)
	assert.False(t, f.status().Latest.Running)
	f.start(true, true)

	for range keepRuns + 5 {
		_, err = f.db.Exec(`UPDATE runs SET finished_at = now()`)
		require.NoError(t, err)
		f.start(true, true)
	}
	var n int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM runs`).Scan(&n))
	assert.Equal(t, keepRuns, n)
}

func TestStepBudget(t *testing.T) {
	f := setup(t, 1)
	for i := range authorBatch + 30 {
		f.host.notes[fmt.Sprintf("u%03d", i)] = 1
	}
	f.host.notes["u005"], f.host.old["u005"] = 1000, 900
	now := time.Now()
	f.sweep.now = func() time.Time { return now }
	f.host.onPrune = func() {
		if f.host.prunes[len(f.host.prunes)-1].UserID == "u005" {
			now = now.Add(f.sweep.stepBudget)
		}
	}
	f.start(true, true)
	// u005 は1回消すごとに時間切れになる (4回)。5回目で最後まで進み、100人目で
	// もう一度区切る。
	assert.Equal(t, 6, f.run())
	got := f.counts()
	assert.Len(t, got, authorBatch+30)
	assert.Equal(t, 100, got["u005"])
	st := f.status()
	assert.NotNil(t, st.Prune.FinishedAt)
	assert.EqualValues(t, 900, st.Prune.Deleted)
	seen := map[string]int{}
	for _, p := range f.host.prunes {
		seen[p.UserID]++
	}
	assert.Equal(t, 5, seen["u005"])
	assert.Equal(t, 1, seen["u004"]) // 続きは同じ人から始め、前の人へは戻らない
	assert.Equal(t, 1, seen["u129"])
}

func TestStepFailure(t *testing.T) {
	ctx := context.Background()
	f := setup(t, 1)
	f.host.notes, f.host.old = map[string]int{"a": 5, "b": 2}, map[string]int{"a": 1}
	f.start(true, true)
	boom := errors.New("boom")
	f.host.onPrune = func() { f.host.pruneErr = boom }
	err := f.sweep.step(ctx, f.payload(0))
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, plugin.ErrNoRetry)
	st := f.status()
	assert.Contains(t, st.Latest.Error, "boom")
	assert.True(t, st.Latest.Running)
	assert.EqualValues(t, 1, st.Latest.Deleted) // 失敗する前に消した数は残る

	// 再試行は b から続け、終わればエラーを消す。a も集計に残る。
	f.host.pruneErr, f.host.onPrune, f.host.prunes = nil, nil, nil
	require.NoError(t, f.sweep.step(ctx, f.payload(0)))
	require.Len(t, f.host.prunes, 1)
	assert.Equal(t, "b", f.host.prunes[0].UserID)
	assert.Empty(t, f.status().Latest.Error)
	assert.Equal(t, map[string]int{"a": 4, "b": 2}, f.counts())

	f.start(true, true)
	f.host.listErr = plugin.ErrRemoteNotesUnavailable
	err = f.sweep.step(ctx, f.payload(1))
	require.ErrorIs(t, err, plugin.ErrNoRetry)
	assert.NotEmpty(t, f.status().Latest.Error)

	// 消している途中でジョブが止められたら、そこで終わる。
	f.host.listErr = nil
	f.host.old["a"], f.host.notes["a"] = 900, 1000
	f.sweep.pause = time.Hour
	stopped, cancel := context.WithCancel(ctx)
	f.host.onPrune = cancel
	require.ErrorIs(t, f.sweep.step(stopped, f.payload(1)), context.Canceled)
}

type noQueue struct{ plugin.Context }

func (noQueue) Queue() plugin.Queue { return failingQueue{} }

type failingQueue struct{}

func (failingQueue) Enqueue(context.Context, string, any, ...plugin.EnqueueOption) error {
	return errors.New("queue down")
}

func TestStart_QueueDown(t *testing.T) {
	f := setup(t, 1)
	f.host.notes = map[string]int{"a": 1}
	f.start(false, true)
	f.run()
	broken := newSweeper(noQueue{f.h.Context()})
	_, err := broken.start(context.Background(), true)
	require.Error(t, err)
	// 始められなかった実行は残らず、前の集計もそのまま。
	assert.Nil(t, f.status().Prune)
	assert.Equal(t, map[string]int{"a": 1}, f.counts())
	f.start(true, true)
}

func TestRoutes(t *testing.T) {
	f := setup(t, 1)
	routes := f.h.Routes(Plugin)
	for _, key := range []string{"POST /admin/status", "POST /admin/ranking", "POST /admin/count"} {
		_, err := routes.Call(t, key, plugintest.Request{UserID: "u", Body: `{}`})
		var se *plugin.StatusError
		require.ErrorAs(t, err, &se, key)
		assert.Equal(t, http.StatusForbidden, se.Status)
	}
	call := func(key, body string) string {
		t.Helper()
		got, err := routes.Call(t, key, plugintest.Request{UserID: "m", Moderator: true, Body: body})
		require.NoError(t, err)
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		return string(raw)
	}
	assert.JSONEq(t, `{"countedAt":null,"users":0,"notes":0,"latest":null,"prune":null}`, call("POST /admin/status", `{}`))
	assert.JSONEq(t, `{"authors":[]}`, call("POST /admin/ranking", `{}`))
	for i := range pageSize + 2 {
		f.host.notes[fmt.Sprintf("u%02d", i)] = 10 + i/2
	}
	assert.JSONEq(t, `{"started":true}`, call("POST /admin/count", `{}`))
	assert.JSONEq(t, `{"started":false}`, call("POST /admin/count", `{}`))
	f.run()
	var page struct{ Authors []author }
	require.NoError(t, json.Unmarshal([]byte(call("POST /admin/ranking", `{}`)), &page))
	require.Len(t, page.Authors, pageSize)
	assert.Equal(t, author{UserID: "u50", Username: "nu50", Host: "remote.example", Notes: 35}, page.Authors[0])
	assert.Equal(t, "u51", page.Authors[1].UserID) // 同数は ID の順
	assert.JSONEq(t, `{"authors":[{"userId":"u00","username":"nu00","host":"remote.example","notes":10},{"userId":"u01","username":"nu01","host":"remote.example","notes":10}]}`,
		call("POST /admin/ranking", `{"offset":50}`))
	for _, body := range []string{`{"offset":-1}`, `{"offset":"x"}`} {
		_, err := routes.Call(t, "POST /admin/ranking", plugintest.Request{UserID: "m", Moderator: true, Body: body})
		require.Error(t, err)
	}
}
