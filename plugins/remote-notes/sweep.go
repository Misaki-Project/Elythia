package remotenotes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

const (
	// authorBatch is how many users one query lists.
	authorBatch = 100
	// noteBatch is how many notes one query looks at.
	noteBatch = 200
	// stepAttempts は1区切りの試行回数。途中の位置を保存するので、続きから試せる。
	stepAttempts = 5
)

// sweeper walks the remote users: counts their notes and, in a daily run,
// deletes the old ones.
//
// 1回のジョブで最後まで回さず、stepBudget ごとに続きのジョブを積む。本体は1つの
// ジョブに実行時間の上限を持ち、利用者とノートの数によってはそれを超えるため。
type sweeper struct {
	ctx   plugin.Context
	store *store
	now   func() time.Time
	// stepBudget is how long one job runs before it hands over to the next.
	stepBudget time.Duration
	// pause is the rest between two deletions, for the sake of the database.
	pause time.Duration
}

func newSweeper(ctx plugin.Context) *sweeper {
	return &sweeper{
		ctx: ctx, store: &store{db: ctx.Storage().DB()}, now: time.Now,
		stepBudget: 5 * time.Minute, pause: 100 * time.Millisecond,
	}
}

type stepPayload struct {
	Run int64 `json:"run"`
}

// start begins a run unless one is in progress, and reports whether it did.
func (s *sweeper) start(ctx context.Context, prune bool) (bool, error) {
	id, err := s.store.begin(ctx, prune)
	if err != nil || id == 0 {
		return false, err
	}
	if err := s.enqueue(ctx, id); err != nil {
		// 積めなかった実行を「進行中」のまま残すと、しばらく次を始められない。
		return false, errors.Join(err, s.store.cancel(context.WithoutCancel(ctx), id))
	}
	return true, nil
}

func (s *sweeper) enqueue(ctx context.Context, id int64) error {
	return s.ctx.Queue().Enqueue(ctx, stepJob, stepPayload{Run: id}, plugin.WithMaxAttempts(stepAttempts))
}

// step is the job that carries a run forward.
func (s *sweeper) step(ctx context.Context, payload json.RawMessage) error {
	var p stepPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return plugin.NoRetry(fmt.Errorf("remote-notes: payload: %w", err))
	}
	done, err := s.advance(ctx, p.Run)
	if err == nil && !done {
		err = s.enqueue(ctx, p.Run)
	}
	if errors.Is(err, errSuperseded) {
		return nil
	}
	if err != nil {
		if ferr := s.store.fail(context.WithoutCancel(ctx), p.Run, err); ferr != nil {
			s.ctx.Logger().Warn("失敗を記録できませんでした", "error", ferr)
		}
		if errors.Is(err, plugin.ErrRemoteNotesUnavailable) {
			return plugin.NoRetry(err)
		}
	}
	return err
}

// advance works on the run for up to stepBudget and reports whether it is done.
func (s *sweeper) advance(ctx context.Context, id int64) (bool, error) {
	r, err := s.store.load(ctx, id)
	if err != nil {
		return false, err
	}
	deadline := s.now().Add(s.stepBudget)
	for {
		authors, err := plugin.RemoteNoteAuthors(s.ctx, ctx, r.CursorUser, authorBatch)
		if err != nil {
			return false, err
		}
		// 位置は1人ずつ進むので、その前に全員を保存する。後にすると、途中で落ちて
		// 続きから始めたときに、通り過ぎた人が今回の集計から抜ける。
		if err := s.store.saveAuthors(ctx, r.ID, authors); err != nil {
			return false, err
		}
		var add progress
		for _, a := range authors {
			// ノートの無い人はロールを引かない。
			if r.Prune && a.Notes > 0 {
				finished, err := s.prune(ctx, &r, a, &add, deadline)
				if err != nil {
					// ここまでに消した数を残す。失敗しても、消したことは変わらない。
					return false, errors.Join(err, s.store.advance(context.WithoutCancel(ctx), r, add))
				}
				if !finished {
					return false, nil
				}
			}
			r.CursorUser, r.CursorNote = a.UserID, ""
		}
		if err := s.store.advance(ctx, r, add); err != nil {
			return false, err
		}
		if len(authors) < authorBatch {
			return true, s.store.finish(ctx, r.ID)
		}
		if !s.now().Before(deadline) {
			return false, nil
		}
	}
}

// prune deletes the old notes of a, and reports whether it got to the end.
// 位置は1回消すたびに保存する。時間が来て途中で返したら、続きは同じ人から始まる。
func (s *sweeper) prune(ctx context.Context, r *run, a plugin.RemoteNoteAuthor, add *progress, deadline time.Time) (bool, error) {
	days, err := s.retentionDays(a.UserID)
	if err != nil {
		// ロールを確かめられない人のノートは消さない。
		s.ctx.Logger().Warn("ロールポリシーを確かめられないため、ノートを整理しませんでした", "userId", a.UserID, "error", err)
		add.Skipped++
		return true, nil
	}
	if days == 0 {
		return true, nil
	}
	olderThan := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	for {
		res, err := plugin.PruneRemoteNotes(s.ctx, ctx, plugin.RemoteNotePrune{
			UserID: a.UserID, OlderThan: olderThan, AfterID: r.CursorNote, Limit: noteBatch,
		})
		if err != nil {
			return false, err
		}
		add.Deleted += res.Deleted
		add.Renotes += res.Renotes
		if a.Notes -= res.Deleted; res.Deleted > 0 {
			if err := s.store.setNotes(ctx, a.UserID, a.Notes); err != nil {
				return false, err
			}
		}
		if res.Done {
			return true, nil
		}
		r.CursorNote = res.LastID
		if err := s.store.advance(ctx, *r, *add); err != nil {
			return false, err
		}
		*add = progress{}
		if !s.now().Before(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(s.pause):
		}
	}
}

// retentionDays reads the user's policy. 値がおかしければエラーにして、消さない側に
// 倒す。
func (s *sweeper) retentionDays(userID string) (int, error) {
	pctx, ok := s.ctx.(plugin.CheckedUserRolePolicyContext)
	if !ok {
		return 0, errors.New("role policies are unavailable")
	}
	policies, err := pctx.CheckedUserRolePolicies(userID, RetentionPolicy)
	if err != nil {
		return 0, err
	}
	var days float64
	switch v := policies[RetentionPolicy].(type) {
	case int:
		days = float64(v)
	case int64:
		days = float64(v)
	case float64:
		days = v
	default:
		return 0, fmt.Errorf("%s is %T", RetentionPolicy, v)
	}
	if !(days >= 0 && days <= 3650) || days != math.Trunc(days) {
		return 0, fmt.Errorf("%s is out of range: %v", RetentionPolicy, days)
	}
	return int(days), nil
}
