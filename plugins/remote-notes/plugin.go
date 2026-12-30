// Package remotenotes prunes the old notes of remote users once a day and ranks
// remote users by how many of their notes are stored on this server.
//
// 何日で消すかはロールポリシー remoteNoteRetentionDays で利用者ごとに決まり、既定の
// 0 では何も消さない。どのノートを消してよいか (ローカルの利用者が関わったものを
// 残すなど) は本体の plugin.PruneRemoteNotes が決める。
package remotenotes

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/elythia-network/elythia/plugin"
)

// Name is the plugin's name.
const Name = "remote-notes"

// RetentionPolicy is the role policy with the days a remote user's notes are
// kept. 0 は消さない。
const RetentionPolicy = "remoteNoteRetentionDays"

// dailyCron は毎日 04:30。利用者の少ない時間に流す。本体はプロセスの時間帯 (環境変数
// TZ。同梱の compose では Asia/Tokyo) で解釈する。
const dailyCron = "30 4 * * *"

const (
	startJob = "daily"
	stepJob  = "step"
)

// Plugin is the plugin definition the build-time generator registers.
var Plugin = plugin.Definition{
	Name:       Name,
	Version:    "1.0.0",
	APIVersion: plugin.APIVersion,
	Migrations: []plugin.Migration{{Version: 1, SQL: migrationSQL}},
	Jobs:       jobs,
	Routes:     routes,
}

func jobs(ctx plugin.Context, j plugin.Jobs) error {
	s := newSweeper(ctx)
	j.Handle(startJob, func(ctx context.Context, _ json.RawMessage) error {
		_, err := s.start(ctx, true)
		return err
	})
	j.Handle(stepJob, s.step)
	j.Schedule(dailyCron, startJob, nil)
	return nil
}

const pageSize = 50

func routes(ctx plugin.Context, r plugin.Router) error {
	s := newSweeper(ctx)
	r.POST("/admin/status", moderatorOnly(func(req plugin.Request) (any, error) {
		return s.store.status(req.Context())
	}))
	r.POST("/admin/ranking", moderatorOnly(func(req plugin.Request) (any, error) {
		var body struct {
			Offset int `json:"offset"`
		}
		if err := req.Bind(&body); err != nil || body.Offset < 0 {
			return nil, plugin.NewCodedStatusError(http.StatusBadRequest, "invalid offset", "INVALID_PARAM")
		}
		authors, err := s.store.ranking(req.Context(), body.Offset, pageSize)
		if err != nil {
			return nil, err
		}
		return map[string]any{"authors": authors}, nil
	}))
	// 数え直すだけで、ノートは消さない。
	r.POST("/admin/count", moderatorOnly(func(req plugin.Request) (any, error) {
		started, err := s.start(req.Context(), false)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"started": started}, nil
	}))
	return nil
}

func moderatorOnly(h plugin.Handler) plugin.Handler {
	return func(req plugin.Request) (any, error) {
		if !req.IsModerator() {
			return nil, plugin.NewCodedStatusError(http.StatusForbidden, "moderator only", "FORBIDDEN")
		}
		return h(req)
	}
}
