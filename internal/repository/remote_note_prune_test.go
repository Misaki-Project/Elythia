package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"

	"github.com/elythia-network/elythia/internal/model"
)

type pruneFixture struct {
	t    *testing.T
	repo *RemoteNotePruneRepository
}

func (f *pruneFixture) user(id string, host *string) {
	f.t.Helper()
	require.NoError(f.t, testDB.Create(&model.User{
		ID: id, Username: id, UsernameLower: id, Host: host, AvatarDecorations: datatypes.JSON("[]"),
	}).Error)
	f.t.Cleanup(func() { cleanupUser(f.t, id) })
}

// note は 2000 年の ID (先頭が 0) でノートを作る。
func (f *pruneFixture) note(id, userID string, host *string, change func(*model.Note)) string {
	f.t.Helper()
	text := "text"
	n := &model.Note{ID: id, UserID: userID, UserHost: host, Text: &text, Visibility: "public"}
	if change != nil {
		change(n)
	}
	require.NoError(f.t, testDB.Create(n).Error)
	return id
}

func (f *pruneFixture) exists(id string) bool {
	f.t.Helper()
	var n int64
	require.NoError(f.t, testDB.Raw(`SELECT count(*) FROM "note" WHERE id = ?`, id).Scan(&n).Error)
	return n == 1
}

func (f *pruneFixture) exec(sql string, args ...any) {
	f.t.Helper()
	require.NoError(f.t, testDB.Exec(sql, args...).Error)
}

func TestRemoteNotePrune(t *testing.T) {
	ctx := context.Background()
	f := &pruneFixture{t: t, repo: NewRemoteNotePruneRepository(testDB)}
	host, other := "prune.example", "other.example"
	f.user("pr_author", &host)
	f.user("pr_other", &other)
	f.user("pr_local", nil)
	cutoff := time.Now().Add(-24 * time.Hour)
	recent := aidxCutoffID(time.Now().Add(-time.Hour))

	renoteOf := func(id string) func(*model.Note) {
		return func(n *model.Note) { n.RenoteID, n.Text = &id, nil }
	}
	replyTo := func(id string) func(*model.Note) { return func(n *model.Note) { n.ReplyID = &id } }
	react := func(note, user string) {
		f.exec(`INSERT INTO "note_reaction" (id, "noteId", "userId", reaction) VALUES (?, ?, ?, '👍')`, "r"+note, note, user)
	}

	removed := map[string]func(id string){
		"plain":               func(string) {},
		"remote reaction":     func(id string) { react(id, "pr_other") },
		"mention of a remote": func(id string) { f.exec(`UPDATE "note" SET mentions = '{pr_other}' WHERE id = ?`, id) },
		"remote vote": func(id string) {
			f.exec(`INSERT INTO "poll_vote" (id, "noteId", "userId", choice) VALUES (?, ?, 'pr_other', 0)`, "v"+id, id)
		},
		"plain remote renote": func(id string) { f.note(id+"a", "pr_other", &other, renoteOf(id)) },
		"recent plain renote": func(id string) { f.note(recent[:13]+id[len(id)-3:], "pr_other", &other, renoteOf(id)) },
	}
	kept := map[string]func(id string){
		"reply":          func(id string) { f.exec(`UPDATE "note" SET "replyId" = 'gone' WHERE id = ?`, id) },
		"renote":         func(id string) { f.exec(`UPDATE "note" SET "renoteId" = 'gone', text = NULL WHERE id = ?`, id) },
		"local reaction": func(id string) { react(id, "pr_local") },
		"local renote":   func(id string) { f.note(id+"a", "pr_local", nil, renoteOf(id)) },
		"local reply":    func(id string) { f.note(id+"a", "pr_local", nil, replyTo(id)) },
		"remote reply":   func(id string) { f.note(id+"a", "pr_other", &other, replyTo(id)) },
		"favorite": func(id string) {
			f.exec(`INSERT INTO "note_favorite" (id, "userId", "noteId") VALUES (?, 'pr_local', ?)`, "f"+id, id)
		},
		"pinned": func(id string) {
			f.exec(`INSERT INTO "user_note_pining" (id, "userId", "noteId") VALUES (?, 'pr_author', ?)`, "p"+id, id)
		},
		"clip": func(id string) { f.exec(`UPDATE "note" SET "clippedCount" = 1 WHERE id = ?`, id) },
		"page": func(id string) { f.exec(`UPDATE "note" SET "pageCount" = 1 WHERE id = ?`, id) },
		"local vote": func(id string) {
			f.exec(`INSERT INTO "poll_vote" (id, "noteId", "userId", choice) VALUES (?, ?, 'pr_local', 0)`, "v"+id, id)
		},
		"mention of a local": func(id string) { f.exec(`UPDATE "note" SET mentions = '{pr_other,pr_local}' WHERE id = ?`, id) },
		"addressed to local": func(id string) { f.exec(`UPDATE "note" SET "visibleUserIds" = '{pr_local}' WHERE id = ?`, id) },
		"quote": func(id string) {
			f.note(id+"a", "pr_other", &other, func(n *model.Note) { n.RenoteID = &id })
		},
		"renote with a warning": func(id string) {
			cw := "cw"
			f.note(id+"a", "pr_other", &other, func(n *model.Note) { n.RenoteID, n.Text, n.CW = &id, nil, &cw })
		},
		"renote with a file": func(id string) {
			f.note(id+"a", "pr_other", &other, func(n *model.Note) { n.RenoteID, n.Text, n.FileIDs = &id, nil, model.StringArray{"file"} })
		},
		"renote with a poll": func(id string) {
			f.note(id+"a", "pr_other", &other, func(n *model.Note) { n.RenoteID, n.Text, n.HasPoll = &id, nil, true })
		},
		"renote that replies": func(id string) {
			gone := "gone"
			f.note(id+"a", "pr_other", &other, func(n *model.Note) { n.RenoteID, n.Text, n.ReplyID = &id, nil, &gone })
		},
		"renote addressed to a local": func(id string) {
			f.note(id+"a", "pr_other", &other, func(n *model.Note) { n.RenoteID, n.Text, n.VisibleUserIDs = &id, nil, model.StringArray{"pr_local"} })
		},
		"renote a local reacted to": func(id string) {
			react(f.note(id+"a", "pr_other", &other, renoteOf(id)), "pr_local")
		},
		"renote with a reply": func(id string) {
			child := f.note(id+"a", "pr_other", &other, renoteOf(id))
			f.note(id+"b", "pr_other", &other, replyTo(child))
		},
		"renote with a renote": func(id string) {
			child := f.note(id+"a", "pr_other", &other, renoteOf(id))
			f.note(id+"b", "pr_local", nil, renoteOf(child))
		},
	}

	type made struct{ name, id string }
	var gone, left []made
	seq := 0
	next := func() string { seq++; return "00000000pr0" + string(rune('a'+seq/26)) + string(rune('a'+seq%26)) }
	for name, prepare := range removed {
		id := f.note(next(), "pr_author", &host, nil)
		prepare(id)
		gone = append(gone, made{name, id})
	}
	for name, prepare := range kept {
		id := f.note(next(), "pr_author", &host, nil)
		prepare(id)
		left = append(left, made{name, id})
	}
	left = append(left,
		made{"new note", f.note(recent, "pr_author", &host, nil)},
		made{"another user", f.note(next(), "pr_other", &other, nil)},
		made{"local user", f.note(next(), "pr_local", nil, nil)},
	)

	authors, err := f.repo.ListAuthors(ctx, "pr_", 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(authors), 2)
	assert.Equal(t, RemoteNoteAuthorCount{ID: "pr_author", Username: "pr_author", Host: host, Notes: len(removed) + len(kept) + 1}, authors[0])
	assert.Equal(t, "pr_other", authors[1].ID) // ローカルの pr_local は出ない
	page, err := f.repo.ListAuthors(ctx, "pr_author", 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "pr_other", page[0].ID)

	// 数件ずつ進めて、残すノートで止まらずに最後まで見る。
	var deleted, renotes, scanned int
	after := ""
	for range 100 {
		res, err := f.repo.PruneUser(ctx, "pr_author", cutoff, after, 4)
		require.NoError(t, err)
		deleted, renotes, scanned = deleted+res.Deleted, renotes+res.Renotes, scanned+res.Scanned
		if res.Scanned < 4 {
			break
		}
		after = *res.LastID
	}
	assert.Equal(t, len(removed), deleted)
	assert.Equal(t, 2, renotes)
	assert.Equal(t, len(removed)+len(kept), scanned)
	for _, m := range gone {
		assert.False(t, f.exists(m.id), "%s should be deleted", m.name)
	}
	for _, m := range left {
		assert.True(t, f.exists(m.id), "%s should be kept", m.name)
	}
	var orphans int64
	require.NoError(t, testDB.Raw(`SELECT count(*) FROM "note" c WHERE c."userId" LIKE 'pr\_%' AND c."renoteId" LIKE '00000000pr0%'
		AND NOT EXISTS (SELECT 1 FROM "note" p WHERE p.id = c."renoteId")`).Scan(&orphans).Error)
	assert.Zero(t, orphans)

	// ローカルの利用者を指定しても消さない。
	res, err := f.repo.PruneUser(ctx, "pr_local", cutoff, "", 100)
	require.NoError(t, err)
	assert.Zero(t, res.Deleted)
	assert.Positive(t, res.Scanned)

	res, err = f.repo.PruneUser(ctx, "pr_nobody", cutoff, "", 100)
	require.NoError(t, err)
	assert.Equal(t, RemoteNotePruneResult{}, res)
}
