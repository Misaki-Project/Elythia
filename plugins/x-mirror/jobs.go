package xmirror

import (
	"context"
	"encoding/json"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

func jobs(ctx plugin.Context, j plugin.Jobs) error {
	cfg, err := loadConfig(ctx)
	if err != nil {
		return err
	}
	s := newStore(ctx.Storage().DB())
	p := &poller{store: s, client: newFxClient(ctx.HTTP(), cfg), x: newXAPIClient(ctx.HTTP(), cfg, s), lender: lender{api: ctx.API(), name: cfg.Lender}, cfg: cfg, log: ctx.Logger(),
		notify: func(notifyCtx context.Context) error {
			return plugin.PublishClientEvent(ctx, notifyCtx, timelineEvent, nil)
		}}
	j.Handle("poll", func(jobCtx context.Context, _ json.RawMessage) error {
		// 前に届かなかった分を送り直す。取得を止めている設定でも送る。
		p.reportProtection(jobCtx)
		return p.RunDue(jobCtx, time.Now())
	})
	j.Handle("fetch-retention", func(jobCtx context.Context, _ json.RawMessage) error {
		return s.ExpireFetchRecords(jobCtx, time.Now())
	})
	j.Schedule("23 * * * *", "fetch-retention", nil)
	// Xで消えたポストを見つけて隠し、期限が来たら中身を消す (#74)。
	j.Handle("deletion-check", func(jobCtx context.Context, _ json.RawMessage) error {
		return p.CheckDeletions(jobCtx, time.Now())
	})
	j.Schedule("*/5 * * * *", "deletion-check", nil)
	// 毎分見に行くが、実際に取得するのは段の間隔が来たアカウントだけ。
	j.Schedule("* * * * *", "poll", nil)
	return nil
}
