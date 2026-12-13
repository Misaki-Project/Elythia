// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

var pluginNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// lendPriority orders requests from other plugins. プレビュー自身は常に
// これらより上で、予約枠(lendReservePerHour)を他のプラグインに使わせない。
type lendPriority string

const (
	lendInteractive lendPriority = "interactive"
	lendPoll        lendPriority = "poll"
	lendRecheck     lendPriority = "recheck"
)

// lendShare is the share of the lendable budget each priority may consume.
// 低い優先度ほど早く断られるので、枠が減ってきたときに詳細画面の取得が残る。
var lendShare = map[lendPriority]int{
	lendInteractive: 100,
	lendPoll:        80,
	lendRecheck:     50,
}

type lendDecision struct {
	Granted bool       `json:"granted"`
	Reason  string     `json:"reason"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
}

// lendCap is how many global fetches per hour a borrower at priority may push
// the shared counter to.
func lendCap(globalPerHour, reserve int, priority lendPriority) int {
	lendable := globalPerHour - reserve
	if lendable <= 0 {
		return 0
	}
	return lendable * lendShare[priority] / 100
}

// lentScope is the cold_fetch_budget scope that counts what borrower was lent
// in an hour. 上限には使わず、管理画面に出す内訳のためだけに数える。
func lentScope(borrower string) string { return "lent:" + borrower }

// Lend grants one status fetch to another plugin from the shared hourly budget.
func (s *store) Lend(ctx context.Context, borrower string, priority lendPriority, now time.Time) (lendDecision, error) {
	if _, ok := lendShare[priority]; !ok {
		return lendDecision{}, errors.New("invalid lend priority")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return lendDecision{}, err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	if until, paused, err := pausedUntilTx(ctx, tx, now); err != nil {
		return lendDecision{}, err
	} else if paused {
		return lendDecision{Reason: "paused", RetryAt: &until}, nil
	}
	if err := s.ensureRateLimitSettingsTx(ctx, tx); err != nil {
		return lendDecision{}, err
	}
	settings, _, _, err := readRateLimitSettingsTx(ctx, tx)
	if err != nil {
		return lendDecision{}, err
	}
	hourBucket := now.UTC().Truncate(time.Hour)
	limit := lendCap(settings.GlobalPerHour, s.cfg.LendReservePerHour, priority)
	if limit == 0 {
		next := hourBucket.Add(time.Hour)
		return lendDecision{Reason: "budget", RetryAt: &next}, nil
	}
	ok, err := incrementBudget(ctx, tx, "global", hourBucket, limit)
	if err != nil {
		return lendDecision{}, err
	}
	if !ok {
		next := hourBucket.Add(time.Hour)
		return lendDecision{Reason: "budget", RetryAt: &next}, nil
	}
	if _, err := incrementBudget(ctx, tx, lentScope(borrower), hourBucket, math.MaxInt32); err != nil {
		return lendDecision{}, err
	}
	if err := tx.Commit(); err != nil {
		return lendDecision{}, err
	}
	return lendDecision{Granted: true, Reason: "ok"}, nil
}

// Pause stops every Fx fetch, the preview's own included, until until.
// 取りに行く先の制限はサーバーのIP単位なので、どの経路の429でも全体を止める。
// 既に長い停止が入っていれば縮めない。
func (s *store) Pause(ctx context.Context, reporter string, until, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO fetch_pause (singleton, paused_until, reported_by, updated_at)
		VALUES (true, $1, $2, $3)
		ON CONFLICT (singleton) DO UPDATE SET
			paused_until = GREATEST(fetch_pause.paused_until, EXCLUDED.paused_until),
			reported_by = CASE WHEN EXCLUDED.paused_until > fetch_pause.paused_until THEN EXCLUDED.reported_by ELSE fetch_pause.reported_by END,
			updated_at = EXCLUDED.updated_at
	`, until.UTC(), reporter, now.UTC())
	return err
}

// PausedUntil reports the current pause without consuming any budget.
func (s *store) PausedUntil(ctx context.Context, now time.Time) (time.Time, bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return time.Time{}, false, err
	}
	defer tx.Rollback() //nolint:errcheck // 読み取りだけなので確定するものが無い
	return pausedUntilTx(ctx, tx, now)
}

func pausedUntilTx(ctx context.Context, tx *sql.Tx, now time.Time) (time.Time, bool, error) {
	var until time.Time
	err := tx.QueryRowContext(ctx, `SELECT paused_until FROM fetch_pause WHERE singleton`).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return until, until.After(now), nil
}

// fetchUsage is what the admin pages show about the current hour.
type fetchUsage struct {
	HourStart     time.Time      `json:"hourStart"`
	GlobalUsed    int            `json:"globalUsed"`
	GlobalPerHour int            `json:"globalPerHour"`
	Reserve       int            `json:"reservePerHour"`
	Lent          map[string]int `json:"lent"`
	Pause         *fetchPause    `json:"pause,omitempty"`
}

type fetchPause struct {
	Until      time.Time `json:"until"`
	ReportedBy string    `json:"reportedBy"`
}

// Usage reads the current hour's fetch counts and the pause.
//
// GlobalUsed はプレビュー自身の取得と貸し出しの合計。Lent はそのうち借り手ごとに
// 貸した数。停止は、まだ明けていないときだけ返す。
func (s *store) Usage(ctx context.Context, now time.Time) (fetchUsage, error) {
	settings, err := s.ReadRateLimitSettings(ctx)
	if err != nil {
		return fetchUsage{}, err
	}
	bucket := now.UTC().Truncate(time.Hour)
	out := fetchUsage{HourStart: bucket, GlobalPerHour: settings.GlobalPerHour, Reserve: s.cfg.LendReservePerHour, Lent: map[string]int{}}
	rows, err := s.db.QueryContext(ctx, `
		SELECT scope, count FROM cold_fetch_budget
		WHERE bucket_start = $1 AND (scope = 'global' OR scope LIKE 'lent:%')
	`, bucket)
	if err != nil {
		return fetchUsage{}, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	for rows.Next() {
		var scope string
		var count int
		if err := rows.Scan(&scope, &count); err != nil {
			return fetchUsage{}, err
		}
		if scope == "global" {
			out.GlobalUsed = count
		} else {
			out.Lent[strings.TrimPrefix(scope, "lent:")] = count
		}
	}
	if err := rows.Err(); err != nil {
		return fetchUsage{}, err
	}
	var p fetchPause
	err = s.db.QueryRowContext(ctx, `SELECT paused_until, reported_by FROM fetch_pause WHERE singleton AND paused_until > $1`, now.UTC()).Scan(&p.Until, &p.ReportedBy)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return fetchUsage{}, err
	default:
		out.Pause = &p
	}
	return out, nil
}

func (c config) lendsTo(name string) bool {
	return slices.Contains(c.LendBorrowers, name)
}

// registerLendRoutes exposes the shared budget to plugins named in
// lendBorrowers. ブラウザからは呼べない(呼び出し元のプラグイン名は、本体が
// プロセス内の呼び出しにだけ載せる)。
func registerLendRoutes(r plugin.Router, s *store, cfg config) {
	borrower := func(req plugin.Request) (string, error) {
		name, ok := plugin.InternalCaller(req)
		if !ok || !cfg.lendsTo(name) {
			return "", plugin.NewCodedStatusError(http.StatusForbidden, "internal route", "FORBIDDEN")
		}
		return name, nil
	}

	r.POST("/internal/lend", func(req plugin.Request) (any, error) {
		if _, err := borrower(req); err != nil {
			return nil, err
		}
		var body struct {
			Priority lendPriority `json:"priority"`
		}
		if err := plugin.BindStrict(req, &body); err != nil {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid priority", "INVALID_REQUEST")
		}
		if _, ok := lendShare[body.Priority]; !ok {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid priority", "INVALID_REQUEST")
		}
		if !cfg.ExternalFetchEnabled {
			return lendDecision{Reason: "disabled"}, nil
		}
		name, _ := plugin.InternalCaller(req)
		return s.Lend(req.Context(), name, body.Priority, time.Now())
	})

	// 停止中かだけを返す。枠を消費しないので、x-mirrorがフィードを取りに行く
	// 前の確認に使う(フィードはx-mirror自身の枠で数える)。
	r.POST("/internal/pause", func(req plugin.Request) (any, error) {
		if _, err := borrower(req); err != nil {
			return nil, err
		}
		until, paused, err := s.PausedUntil(req.Context(), time.Now())
		if err != nil {
			return nil, err
		}
		if !paused {
			return map[string]any{"paused": false}, nil
		}
		return map[string]any{"paused": true, "pausedUntil": until.UTC()}, nil
	})

	// 動画の再生方式 (videoPlaybackMode) を借り手に教える (#95)。x-mirror も同じ方式で
	// 動画を出す。外部取得が止まっていれば linkOnly と同じに扱う。
	r.POST("/internal/video-mode", func(req plugin.Request) (any, error) {
		if _, err := borrower(req); err != nil {
			return nil, err
		}
		mode := cfg.VideoPlaybackMode
		if !cfg.ExternalFetchEnabled {
			mode = "linkOnly"
		}
		return map[string]any{"videoPlaybackMode": mode}, nil
	})

	// 借り手の管理画面に出すための、今の1時間に自分が借りた数と停止。枠は消費しない。
	r.POST("/internal/usage", func(req plugin.Request) (any, error) {
		name, err := borrower(req)
		if err != nil {
			return nil, err
		}
		usage, err := s.Usage(req.Context(), time.Now())
		if err != nil {
			return nil, err
		}
		out := map[string]any{"hourStart": usage.HourStart, "borrowed": usage.Lent[name]}
		if usage.Pause != nil {
			out["pause"] = usage.Pause
		}
		return out, nil
	})

	r.POST("/internal/report-429", func(req plugin.Request) (any, error) {
		name, err := borrower(req)
		if err != nil {
			return nil, err
		}
		var body struct {
			RetryAfterSeconds int `json:"retryAfterSeconds"`
		}
		if err := plugin.BindStrict(req, &body); err != nil || body.RetryAfterSeconds < 0 || body.RetryAfterSeconds > 24*60*60 {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid retryAfterSeconds", "INVALID_REQUEST")
		}
		now := time.Now()
		pause := cfg.PauseAfter429
		if wanted := time.Duration(body.RetryAfterSeconds) * time.Second; wanted > pause {
			pause = wanted
		}
		until := now.Add(pause)
		if err := s.Pause(req.Context(), name, until, now); err != nil {
			return nil, err
		}
		return map[string]any{"pausedUntil": until.UTC()}, nil
	})
}
