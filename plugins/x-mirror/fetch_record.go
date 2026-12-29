package xmirror

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

// 取得の記録 (#138)。取得先ごとの回数とエラーを5分ごとに数えて30日残し、エラーは
// 1件ずつ7日残す。いつ・どの取得先で・どんなエラーが増えたかを、管理画面で後から
// 確かめるため。
const (
	fetchBucket         = 5 * time.Minute
	fetchCountRetention = 30 * 24 * time.Hour
	fetchErrorRetention = 7 * 24 * time.Hour
	// fetchRecordTimeout keeps the bookkeeping from holding up a fetch.
	fetchRecordTimeout = 5 * time.Second
	maxFetchErrorBytes = 300
	fetchErrorPageSize = 30
)

// Names of the sources in the records.
const (
	sourceFxTwitter = "fxtwitter"
	sourceXAPI      = "xapi"
)

// fetchOp is what a fetch reads, for the records. Target はポストのID・
// アカウントのID・ハンドルのどれか。
type fetchOp struct{ Kind, Target string }

// recordable reports whether a call really asked the source. 入力の誤りと手元の
// 失敗 (DBなど) は、取得先に聞いていないので数えない。
func recordable(err error) bool {
	if err == nil {
		return true
	}
	switch errorClass(err) {
	case "invalid_id", "invalid_handle", "request", "internal":
		return false
	}
	return true
}

// record counts one read of a source. 記録できなくても取得は失敗にしない。
func (p *poller) record(ctx context.Context, source string, op fetchOp, fetchErr error) {
	// 見ている人が画面を閉じて途中でやめた取得は、取得先のエラーではない。
	if !recordable(fetchErr) || (fetchErr != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchRecordTimeout)
	defer cancel()
	if err := p.store.RecordFetch(ctx, source, op, fetchErr, time.Now()); err != nil {
		p.log.Warn("x-mirror could not record a fetch", "error", err)
	}
}

// RecordFetch adds one read to the current five minutes, and the error if any.
func (s *store) RecordFetch(ctx context.Context, source string, op fetchOp, fetchErr error, now time.Time) error {
	failed := 0
	if fetchErr != nil {
		failed = 1
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_fetch_count (bucket_start, source, requests, errors) VALUES ($1, $2, 1, $3)
		ON CONFLICT (bucket_start, source) DO UPDATE SET
			requests = xm_fetch_count.requests + 1, errors = xm_fetch_count.errors + EXCLUDED.errors
	`, now.UTC().Truncate(fetchBucket), source, failed); err != nil {
		return err
	}
	if fetchErr == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_fetch_error (at, source, kind, target, class, detail) VALUES ($1, $2, $3, $4, $5, $6)
	`, now.UTC(), source, op.Kind, op.Target, errorClass(fetchErr), errorDetail(fetchErr))
	return err
}

// errorDetail is the message kept with an error. 取得先の応答の一部が入ることがある
// ので、PostgreSQL が受け付けない文字を落として短くする。
func errorDetail(err error) string {
	return truncate(strings.ReplaceAll(strings.ToValidUTF8(err.Error(), ""), "\x00", ""), maxFetchErrorBytes)
}

// ExpireFetchRecords drops the records that are past their time.
func (s *store) ExpireFetchRecords(ctx context.Context, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM xm_fetch_count WHERE bucket_start < $1`, now.UTC().Add(-fetchCountRetention)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM xm_fetch_error WHERE at < $1`, now.UTC().Add(-fetchErrorRetention))
	return err
}

// fetchRange is one of the periods the admin page draws.
type fetchRange struct {
	step  time.Duration
	count int
}

var fetchRanges = map[string]fetchRange{
	"3h":  {fetchBucket, 36},
	"24h": {time.Hour, 24},
	"7d":  {time.Hour, 7 * 24},
	"30d": {24 * time.Hour, 30},
}

// start returns the start of the oldest bar. 1日ごとの棒は、見ている人の時間帯の
// 0時で区切る (offset は UTC との差)。今を含む棒を最後に置く。
func (r fetchRange) start(now time.Time, offset time.Duration) time.Time {
	return now.UTC().Add(offset).Truncate(r.step).Add(-offset).Add(-time.Duration(r.count-1) * r.step)
}

// fetchSeries is the counts of one source, 棒の順。
type fetchSeries struct {
	Requests []int `json:"requests"`
	Errors   []int `json:"errors"`
}

// FetchCounts sums the records into the bars of a period, by source.
func (s *store) FetchCounts(ctx context.Context, r fetchRange, offset time.Duration, now time.Time) ([]time.Time, map[string]*fetchSeries, error) {
	start := r.start(now, offset)
	times := make([]time.Time, r.count)
	for i := range times {
		times[i] = start.Add(time.Duration(i) * r.step)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT source, floor(extract(epoch FROM bucket_start - $1::timestamptz) / $2)::int AS bar, sum(requests)::int, sum(errors)::int
		FROM xm_fetch_count WHERE bucket_start >= $1 GROUP BY 1, 2
	`, start, r.step.Seconds())
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := map[string]*fetchSeries{}
	for rows.Next() {
		var source string
		var bar, requests, failed int
		if err := rows.Scan(&source, &bar, &requests, &failed); err != nil {
			return nil, nil, err
		}
		if bar >= r.count {
			continue // 時計が戻ったときなど、今より後の記録
		}
		series := out[source]
		if series == nil {
			series = &fetchSeries{Requests: make([]int, r.count), Errors: make([]int, r.count)}
			out[source] = series
		}
		series.Requests[bar], series.Errors[bar] = requests, failed
	}
	return times, out, rows.Err()
}

// fetchErrorEntry is one line of the history of errors.
type fetchErrorEntry struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Source string    `json:"source"`
	Kind   string    `json:"kind"`
	Target string    `json:"target"`
	Class  string    `json:"class"`
	Detail string    `json:"detail"`
}

// FetchErrors lists the errors, newest first. source が空なら全部、untilID が
// 0 なら先頭から。
func (s *store) FetchErrors(ctx context.Context, source string, untilID int64, limit int) ([]fetchErrorEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, at, source, kind, target, class, detail FROM xm_fetch_error
		WHERE ($1 = '' OR source = $1) AND ($2 = 0 OR id < $2)
		ORDER BY id DESC LIMIT $3
	`, source, untilID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := []fetchErrorEntry{}
	for rows.Next() {
		var e fetchErrorEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Source, &e.Kind, &e.Target, &e.Class, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// adminFetchCounts is the data of the charts.
func (srv *server) adminFetchCounts(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		Range string `json:"range"`
		// UTCOffsetMinutes is the viewer's time zone (日本なら540)。
		UTCOffsetMinutes int `json:"utcOffsetMinutes"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || body.UTCOffsetMinutes < -14*60 || body.UTCOffsetMinutes > 14*60 {
		return nil, badRequest("invalid range")
	}
	r, ok := fetchRanges[body.Range]
	if !ok {
		return nil, badRequest("range must be 3h, 24h, 7d or 30d")
	}
	times, sources, err := srv.store.FetchCounts(req.Context(), r, time.Duration(body.UTCOffsetMinutes)*time.Minute, time.Now())
	if err != nil {
		return nil, err
	}
	return map[string]any{"times": times, "sources": sources}, nil
}

// adminFetchErrors is the history of errors.
func (srv *server) adminFetchErrors(req plugin.Request) (any, error) {
	if err := requireModerator(req); err != nil {
		return nil, err
	}
	var body struct {
		Source  string `json:"source"`
		UntilID int64  `json:"untilId"`
	}
	if err := plugin.BindStrict(req, &body); err != nil || body.UntilID < 0 || (body.Source != "" && body.Source != sourceFxTwitter && body.Source != sourceXAPI) {
		return nil, badRequest("invalid request")
	}
	entries, err := srv.store.FetchErrors(req.Context(), body.Source, body.UntilID, fetchErrorPageSize)
	if err != nil {
		return nil, err
	}
	return map[string]any{"errors": entries}, nil
}
