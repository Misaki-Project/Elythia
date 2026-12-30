package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// RemoteNoteAuthorCount is a remote user with the number of their stored notes.
type RemoteNoteAuthorCount struct {
	ID       string
	Username string
	Host     string
	Notes    int
}

// RemoteNotePruneResult is the outcome of one PruneUser call.
type RemoteNotePruneResult struct {
	Deleted int
	Renotes int
	Scanned int
	LastID  *string
}

// RemoteNotePruneRepository counts and prunes the notes of remote users for
// plugins (plugin.RemoteNotesContext)。
type RemoteNotePruneRepository struct{ db *gorm.DB }

// NewRemoteNotePruneRepository creates a RemoteNotePruneRepository.
func NewRemoteNotePruneRepository(db *gorm.DB) *RemoteNotePruneRepository {
	return &RemoteNotePruneRepository{db: db}
}

// ListAuthors lists remote users by ID with the number of their stored notes.
//
// 数は利用者ごとに note ("userId", id) の索引で数える。note を先に集計すると、
// リモートかどうかを見るために全行の本体を読むことになる。
func (r *RemoteNotePruneRepository) ListAuthors(ctx context.Context, afterUserID string, limit int) ([]RemoteNoteAuthorCount, error) {
	var out []RemoteNoteAuthorCount
	err := r.db.WithContext(ctx).Raw(`
		SELECT u.id, u.username, u.host, (SELECT count(*) FROM "note" n WHERE n."userId" = u.id) AS notes
		FROM "user" u WHERE u.host IS NOT NULL AND u.id > ? ORDER BY u.id LIMIT ?
	`, afterUserID, limit).Scan(&out).Error
	return out, err
}

// remoteNoteUntouchedExpr is what the note n must meet besides
// noteRemovableExpr: ローカルの利用者に宛てておらず、投票もされていない。
const remoteNoteUntouchedExpr = `
			NOT EXISTS (
				SELECT 1 FROM "user" u
				WHERE u.host IS NULL AND u.id = ANY(n."mentions" || n."visibleUserIds"))
			AND NOT EXISTS (
				SELECT 1 FROM "poll_vote" v
				INNER JOIN "user" u ON u.id = v."userId"
				WHERE v."noteId" = n.id AND u.host IS NULL)`

// noCutoffID is larger than every aid / aidx note ID, so that noteRemovableExpr
// does not look at the age. 記号は使わない (照合順序によっては英数字より前に並ぶ)。
const noCutoffID = "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"

// PruneUser deletes the notes of one remote user older than cutoff that nobody
// on this server has touched, looking at up to limit notes after afterID.
// 消す条件は plugin.PruneRemoteNotes の GoDoc に書く。
//
// 本体の掃除 (DeleteExpiredRemoteNotesAfter) と違い、ツリーは消さない。返信か
// 引用が付いたノートは残し、リモートのただのリノートだけを一緒に消す。
// noteRemovableExpr は同じものを使い、本体が守るノートはここでも守る。
//
// 見る行を先に limit 件へ絞る。消せないノートが多い人でも、1回の重さが変わらない。
func (r *RemoteNotePruneRepository) PruneUser(ctx context.Context, userID string, cutoff time.Time, afterID string, limit int) (RemoteNotePruneResult, error) {
	cutoffID := aidxCutoffID(cutoff)
	var out RemoteNotePruneResult
	err := r.db.WithContext(ctx).Raw(`
		WITH scanned AS MATERIALIZED (
			SELECT id FROM "note" WHERE "userId" = ? AND id > ? AND id < ? ORDER BY id LIMIT ?
		),
		targets AS MATERIALIZED (
			SELECT n.id FROM "note" n
			WHERE n.id IN (SELECT id FROM scanned)
			  AND n."replyId" IS NULL AND n."renoteId" IS NULL
			  AND (`+noteRemovableExpr+`)
			  AND (`+remoteNoteUntouchedExpr+`)
			  AND NOT EXISTS (
				SELECT 1 FROM "note" c
				WHERE (c."replyId" = n.id OR c."renoteId" = n.id)
				  AND NOT EXISTS (
					SELECT 1 FROM "note" n
					WHERE n.id = c.id
					  AND n."replyId" IS NULL AND n."text" IS NULL AND n."cw" IS NULL
					  AND n."fileIds" = '{}' AND NOT n."hasPoll"
					  AND (`+noteRemovableExpr+`)
					  AND (`+remoteNoteUntouchedExpr+`)
					  AND NOT EXISTS (SELECT 1 FROM "note" d WHERE d."replyId" = n.id OR d."renoteId" = n.id)))
		),
		renotes AS MATERIALIZED (
			SELECT c.id FROM "note" c WHERE c."renoteId" IN (SELECT id FROM targets)
		),
		deleted AS (
			DELETE FROM "note"
			WHERE id IN (SELECT id FROM targets UNION SELECT id FROM renotes)
		)
		SELECT (SELECT count(*) FROM targets) AS deleted,
		       (SELECT count(*) FROM renotes) AS renotes,
		       (SELECT count(*) FROM scanned) AS scanned,
		       (SELECT max(id) FROM scanned) AS last_id
	`, userID, afterID, cutoffID, limit, cutoffID, noCutoffID).Scan(&out).Error
	return out, err
}
