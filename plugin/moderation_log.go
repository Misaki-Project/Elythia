package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ModerationLogEntry is one moderator action a plugin records in the host's
// moderation log.
//
// 本体のモデレーションログ (admin/show-moderation-logs) に、種類 `pluginAction` の
// 1 行として残る。info にはプラグインの名前 (本体が Context から入れる) と、
// ここで渡した操作・対象・理由・詳細が入る。
type ModerationLogEntry struct {
	// ModeratorID is the user who did the action (普通は Request.UserID())。
	ModeratorID string
	// Action names the action inside the plugin, like "blockAccount".
	// 英字で始まる英数字 (64 文字まで)。画面の見出しはプラグインの frontend が
	// この名前に付けた表示名を使う。
	Action string
	// Target is what the action was applied to, as shown in the log line
	// (例: "@handle"、ポストの ID)。任意。
	Target string
	// Reason is what the moderator wrote. 任意。
	Reason string
	// Info holds extra details. JSON にできる値だけ。任意。
	Info map[string]any
	// Preview shows what the target post said, when the target is a post. 任意。
	Preview *ModerationLogPreview
}

// ModerationLogPreview is a short look at the post an action was applied to.
//
// 本文は本体が [ModerationLogPreviewRunes] 文字に縮めてから残す。モデレーション
// ログは永久に残るので、削除依頼で消した本文の全体をそこに写さないため。
type ModerationLogPreview struct {
	// Text is the post's text. 長くてよい(縮めるのは本体)。
	Text string
	// MediaCount is how many photos and videos the post has, or
	// [ModerationLogMediaUnknown] when the plugin cannot tell.
	MediaCount int
}

// ModerationLogMediaUnknown is the MediaCount of a preview whose media are not
// known (本文しか残っていないときなど)。0 と書くと「メディアなし」と読まれる。
const ModerationLogMediaUnknown = -1

// ModerationLogPreviewRunes is how many characters of [ModerationLogPreview.Text]
// are kept.
const ModerationLogPreviewRunes = 32

// maxModerationLogMediaCount bounds MediaCount (X のポストは 1 件に 4 枚まで。
// 誤った値で桁の大きい数が残らないよう、余裕を見た上限で止める)。
const maxModerationLogMediaCount = 1000

// Shortened returns the text as kept in the log: 空白と改行を 1 つの空白にまとめ、
// [ModerationLogPreviewRunes] 文字で切る。切ったかどうかも返す。
func (p ModerationLogPreview) Shortened() (string, bool) {
	text := strings.Join(strings.Fields(p.Text), " ")
	if utf8.RuneCountInString(text) <= ModerationLogPreviewRunes {
		return text, false
	}
	// 空白の直後で切れたときは、その空白を落とす (画面で「… 」と間が空かないように)。
	return strings.TrimRight(string([]rune(text)[:ModerationLogPreviewRunes]), " "), true
}

// Limits of a [ModerationLogEntry]. 本体の moderation_log は保持期間を持たず
// 永久に残るので、1 行が際限なく大きくならないようにする。
const (
	MaxModerationLogTarget    = 200
	MaxModerationLogReason    = 1000
	MaxModerationLogInfoBytes = 8 << 10
)

var moderationActionPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

// Validate reports whether the entry can be recorded.
func (e ModerationLogEntry) Validate() error {
	if e.ModeratorID == "" {
		return errors.New("moderation log: ModeratorID is required")
	}
	if !moderationActionPattern.MatchString(e.Action) {
		return fmt.Errorf("moderation log: invalid Action %q", e.Action)
	}
	if !utf8.ValidString(e.Target) || len(e.Target) > MaxModerationLogTarget {
		return errors.New("moderation log: Target is too long or not UTF-8")
	}
	if !utf8.ValidString(e.Reason) || len(e.Reason) > MaxModerationLogReason {
		return errors.New("moderation log: Reason is too long or not UTF-8")
	}
	if e.Preview != nil {
		if !utf8.ValidString(e.Preview.Text) {
			return errors.New("moderation log: Preview.Text is not UTF-8")
		}
		if e.Preview.MediaCount < ModerationLogMediaUnknown || e.Preview.MediaCount > maxModerationLogMediaCount {
			return errors.New("moderation log: Preview.MediaCount is out of range")
		}
	}
	if e.Info != nil {
		raw, err := json.Marshal(e.Info)
		if err != nil {
			return fmt.Errorf("moderation log: Info is not JSON: %w", err)
		}
		if len(raw) > MaxModerationLogInfoBytes {
			return errors.New("moderation log: Info is too large")
		}
	}
	return nil
}

// ModerationLogContext is an optional Context extension for plugins that record
// moderator actions in the host's moderation log.
type ModerationLogContext interface {
	Context
	LogModeration(context.Context, ModerationLogEntry) error
}

// ErrModerationLogUnavailable is returned when the host cannot record
// moderation logs (Context が [ModerationLogContext] を実装していない)。
var ErrModerationLogUnavailable = errors.New("moderation log is unavailable")

// LogModeration records entry in the host's moderation log.
//
// 書き込みは本体が非同期で行う。返る error は、エントリが不正なときと、本体が
// 記録の口を持たないときだけ。操作そのものを止めるかはプラグインが決める
// (記録できないなら操作もしない、という作りにするなら、操作の前に呼ぶ)。
func LogModeration(pctx Context, ctx context.Context, entry ModerationLogEntry) error {
	if err := entry.Validate(); err != nil {
		return err
	}
	logger, ok := pctx.(ModerationLogContext)
	if !ok {
		return ErrModerationLogUnavailable
	}
	return logger.LogModeration(ctx, entry)
}
