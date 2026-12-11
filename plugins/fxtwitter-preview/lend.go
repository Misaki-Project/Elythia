// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"slices"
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

// Lend grants one status fetch to another plugin from the shared hourly budget.
func (s *store) Lend(ctx context.Context, priority lendPriority, now time.Time) (lendDecision, error) {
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
		return s.Lend(req.Context(), body.Priority, time.Now())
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
