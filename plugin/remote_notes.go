package plugin

import (
	"context"
	"errors"
	"time"
)

// ErrRemoteNotesUnavailable means the host does not offer the remote notes to
// plugins (配線の無い組み立てや、古い本体、ID の形式から投稿の時刻を求められない設定)。
var ErrRemoteNotesUnavailable = errors.New("plugin: remote notes are unavailable")

const (
	// MaxRemoteNoteBatch bounds Limit of the calls in this file.
	MaxRemoteNoteBatch = 1000
	// MinRemoteNoteAge is the youngest a note may be to be pruned.
	MinRemoteNoteAge = time.Hour
)

// RemoteNoteAuthor is a remote user with the notes stored on this server.
type RemoteNoteAuthor struct {
	UserID   string
	Username string
	Host     string
	// Notes is how many of the user's notes are in the database. 相手のサーバーでの
	// 投稿数 (プロフィールに出る数) ではなく、DB にある行の数。
	Notes int
}

// RemoteNotePrune selects the old notes of one remote user.
type RemoteNotePrune struct {
	UserID string
	// OlderThan is compared with the time the note was posted. 今から
	// MinRemoteNoteAge より新しい時刻は受け付けない。
	OlderThan time.Time
	// AfterID continues from RemoteNotePruned.LastID. 空なら先頭から。
	AfterID string
	// Limit is how many notes to look at (消す数ではない)。
	Limit int
}

// RemoteNotePruned is the result of one call.
type RemoteNotePruned struct {
	// Deleted counts the notes of the user that were deleted.
	Deleted int
	// Renotes counts the remote renotes deleted along with them.
	Renotes int
	// LastID is the last note looked at, for AfterID.
	LastID string
	// Done reports that no older note is left to look at.
	Done bool
}

// RemoteNotesContext is an optional [Context] extension that counts and prunes
// the notes of remote users stored on this server. Use [RemoteNoteAuthors] and
// [PruneRemoteNotes] rather than asserting it.
type RemoteNotesContext interface {
	Context
	RemoteNoteAuthors(ctx context.Context, afterUserID string, limit int) ([]RemoteNoteAuthor, error)
	PruneRemoteNotes(ctx context.Context, p RemoteNotePrune) (RemoteNotePruned, error)
}

// RemoteNoteAuthors lists the remote users in the order of their IDs, with how
// many of their notes are stored. afterUserID が空なら先頭から。limit より少なく
// 返ったら終わり。ノートが1件も無い人も返る。
func RemoteNoteAuthors(pctx Context, ctx context.Context, afterUserID string, limit int) ([]RemoteNoteAuthor, error) {
	c, ok := pctx.(RemoteNotesContext)
	if !ok {
		return nil, ErrRemoteNotesUnavailable
	}
	if limit < 1 || limit > MaxRemoteNoteBatch {
		return nil, errors.New("plugin: limit is out of range")
	}
	return c.RemoteNoteAuthors(ctx, afterUserID, limit)
}

// PruneRemoteNotes deletes old notes of a remote user from this server only
// (連合先へは何も送らない)。**元に戻せない。**
//
// 何を消してよいかは本体が決め、プラグインからは緩められない。消すのは、返信でも
// リノートでも引用でもないノートのうち、次のどれにも当たらないもの。
//
//   - ローカルの利用者がリアクション・リノート・引用・返信・お気に入り・クリップ・
//     投票した、ページに載せた
//   - ローカルの利用者へのメンションか、宛先を指定したノート
//   - 作者がピン留めしている
//   - リモートの誰かの返信か引用が付いている
//
// リモートの利用者が、ひとことを添えずにリノートしただけのものは守らず、元の
// ノートと一緒にそのリノートも消す。
func PruneRemoteNotes(pctx Context, ctx context.Context, p RemoteNotePrune) (RemoteNotePruned, error) {
	c, ok := pctx.(RemoteNotesContext)
	if !ok {
		return RemoteNotePruned{}, ErrRemoteNotesUnavailable
	}
	switch {
	case p.UserID == "":
		return RemoteNotePruned{}, errors.New("plugin: user ID is required")
	case p.Limit < 1 || p.Limit > MaxRemoteNoteBatch:
		return RemoteNotePruned{}, errors.New("plugin: limit is out of range")
	case p.OlderThan.IsZero() || time.Since(p.OlderThan) < MinRemoteNoteAge:
		return RemoteNotePruned{}, errors.New("plugin: notes this new cannot be pruned")
	}
	return c.PruneRemoteNotes(ctx, p)
}
