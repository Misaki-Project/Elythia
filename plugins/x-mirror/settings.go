package xmirror

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// tier is one step of the activity-driven update schedule. 上から順に見て、
// 最初に満たした段の間隔で更新する。どの段も満たさなければ更新しない。
type tier struct {
	MinOnline       int `json:"minOnline"`
	MinActive       int `json:"minActive"`
	IntervalMinutes int `json:"intervalMinutes"`
}

type settings struct {
	Mode                string `json:"mode"`
	MaxAccounts         int    `json:"maxAccounts"`
	OnlineWindowMinutes int    `json:"onlineWindowMinutes"`
	ActiveWindowHours   int    `json:"activeWindowHours"`
	Tiers               []tier `json:"tiers"`
	// FeedPerHour and TreePerHour override the configuration file when set
	// (null なら設定ファイルの feedPerHour / treePerHour)。
	FeedPerHour *int `json:"feedPerHour"`
	TreePerHour *int `json:"treePerHour"`
	// AllTimelineBadges are the badges whose accounts are in the timeline of
	// everyone (#169)。null は4つ全部。
	AllTimelineBadges []badge   `json:"allTimelineBadges"`
	UpdatedAt         time.Time `json:"updatedAt"`
	UpdatedBy         string    `json:"updatedBy,omitempty"`
}

func defaultSettings() settings {
	return settings{
		Mode:                "approval",
		MaxAccounts:         200,
		OnlineWindowMinutes: 10,
		ActiveWindowHours:   24,
		Tiers: []tier{
			{MinOnline: 3, IntervalMinutes: 30},
			{MinOnline: 1, IntervalMinutes: 60},
			{MinActive: 1, IntervalMinutes: 12 * 60},
		},
		AllTimelineBadges: slices.Clone(allBadges),
	}
}

const maxTiers = 8

func (s settings) validate() error {
	if s.Mode != "approval" && s.Mode != "open" {
		return errors.New("mode must be approval or open")
	}
	if s.MaxAccounts < 0 || s.MaxAccounts > 100000 {
		return errors.New("maxAccounts must be between 0 and 100000")
	}
	if s.OnlineWindowMinutes < 1 || s.OnlineWindowMinutes > 1440 {
		return errors.New("onlineWindowMinutes must be between 1 and 1440")
	}
	if s.ActiveWindowHours < 1 || s.ActiveWindowHours > 720 {
		return errors.New("activeWindowHours must be between 1 and 720")
	}
	if s.ActiveWindowHours*60 < s.OnlineWindowMinutes {
		return errors.New("activeWindowHours must cover onlineWindowMinutes")
	}
	if s.FeedPerHour != nil && (*s.FeedPerHour < 1 || *s.FeedPerHour > 10000) {
		return errors.New("feedPerHour must be between 1 and 10000")
	}
	if s.TreePerHour != nil && (*s.TreePerHour < 0 || *s.TreePerHour > 10000) {
		return errors.New("treePerHour must be between 0 and 10000")
	}
	if _, err := normalizeBadges(s.AllTimelineBadges); err != nil {
		return err
	}
	if len(s.Tiers) > maxTiers {
		return fmt.Errorf("at most %d tiers", maxTiers)
	}
	for i, t := range s.Tiers {
		if t.MinOnline < 0 || t.MinActive < 0 || t.MinOnline > 100000 || t.MinActive > 100000 {
			return fmt.Errorf("tier %d has an invalid threshold", i)
		}
		if t.MinOnline == 0 && t.MinActive == 0 {
			// 誰もいなくても更新する段は、「全員オフラインなら止める」を壊す。
			return fmt.Errorf("tier %d must require at least one online or active subscriber", i)
		}
		if t.IntervalMinutes < 5 || t.IntervalMinutes > 7*24*60 {
			return fmt.Errorf("tier %d interval must be between 5 and 10080 minutes", i)
		}
	}
	return nil
}

// budgetLimit is the per-hour limit of one of x-mirror's own budgets ("feed"
// か "tree")。管理画面で決めた値を、無ければ設定ファイルの値を使う。
func (s settings) budgetLimit(cfg config, scope string) int {
	if scope == "feed" {
		if s.FeedPerHour != nil {
			return *s.FeedPerHour
		}
		return cfg.FeedPerHour
	}
	if s.TreePerHour != nil {
		return *s.TreePerHour
	}
	return cfg.TreePerHour
}

// activity counts the subscribers of one account. Active includes Online.
type activity struct {
	Online int
	Active int
}

// pollInterval picks the update interval for an account. ok is false when no
// tier matches, which stops polling until someone comes back.
func pollInterval(tiers []tier, a activity) (time.Duration, bool) {
	for _, t := range tiers {
		if a.Online >= t.MinOnline && a.Active >= t.MinActive {
			return time.Duration(t.IntervalMinutes) * time.Minute, true
		}
	}
	return 0, false
}

func (s *store) Settings(ctx context.Context) (settings, error) {
	var out settings
	var tiers, badges []byte
	var updatedBy sql.NullString
	var feedPerHour, treePerHour sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT mode, max_accounts, online_window_minutes,
		       active_window_hours, tiers, feed_per_hour, tree_per_hour, all_timeline_badges, updated_at, updated_by
		FROM xm_settings WHERE singleton
	`).Scan(&out.Mode, &out.MaxAccounts, &out.OnlineWindowMinutes,
		&out.ActiveWindowHours, &tiers, &feedPerHour, &treePerHour, &badges, &out.UpdatedAt, &updatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultSettings(), nil
	}
	if err != nil {
		return settings{}, err
	}
	if err := json.Unmarshal(tiers, &out.Tiers); err != nil {
		return settings{}, fmt.Errorf("decode tiers: %w", err)
	}
	if err := json.Unmarshal(badges, &out.AllTimelineBadges); err != nil {
		return settings{}, fmt.Errorf("decode badges: %w", err)
	}
	out.UpdatedBy = updatedBy.String
	out.FeedPerHour = nullableInt(feedPerHour)
	out.TreePerHour = nullableInt(treePerHour)
	return out, nil
}

func (s *store) UpdateSettings(ctx context.Context, actor string, value settings, now time.Time) (settings, error) {
	if err := value.validate(); err != nil {
		return settings{}, err
	}
	if value.Tiers == nil {
		value.Tiers = []tier{}
	}
	tiers, err := json.Marshal(value.Tiers)
	if err != nil {
		return settings{}, err
	}
	if value.AllTimelineBadges, err = normalizeBadges(value.AllTimelineBadges); err != nil {
		return settings{}, err
	}
	badges, err := json.Marshal(value.AllTimelineBadges)
	if err != nil {
		return settings{}, err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO xm_settings (singleton, mode, max_accounts,
			online_window_minutes, active_window_hours, tiers, feed_per_hour, tree_per_hour, all_timeline_badges, updated_at, updated_by)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (singleton) DO UPDATE SET
			mode = EXCLUDED.mode,
			max_accounts = EXCLUDED.max_accounts,
			online_window_minutes = EXCLUDED.online_window_minutes,
			active_window_hours = EXCLUDED.active_window_hours,
			tiers = EXCLUDED.tiers,
			feed_per_hour = EXCLUDED.feed_per_hour,
			tree_per_hour = EXCLUDED.tree_per_hour,
			all_timeline_badges = EXCLUDED.all_timeline_badges,
			updated_at = EXCLUDED.updated_at,
			updated_by = EXCLUDED.updated_by
	`, value.Mode, value.MaxAccounts, value.OnlineWindowMinutes,
		value.ActiveWindowHours, tiers, value.FeedPerHour, value.TreePerHour, badges, now.UTC(), actor)
	if err != nil {
		return settings{}, err
	}
	value.UpdatedAt = now.UTC()
	value.UpdatedBy = actor
	return value, nil
}

func nullableInt(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}
