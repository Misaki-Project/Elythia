package server

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/repository"
	"github.com/elythia-network/elythia/internal/testutil"
	"github.com/elythia-network/elythia/plugin"
)

func TestPluginContext_RemoteNotes(t *testing.T) {
	ctx := context.Background()
	prune := plugin.RemoteNotePrune{UserID: "rn_remote", OlderThan: time.Now().Add(-24 * time.Hour), Limit: 1}

	bare := &pluginContext{name: "x"}
	_, err := plugin.RemoteNoteAuthors(bare, ctx, "", 1)
	require.ErrorIs(t, err, plugin.ErrRemoteNotesUnavailable)
	_, err = plugin.PruneRemoteNotes(bare, ctx, prune)
	require.ErrorIs(t, err, plugin.ErrRemoteNotesUnavailable)

	db := testutil.MustOpenTestDB()
	exec := func(sql string) { t.Helper(); require.NoError(t, db.Exec(sql).Error) }
	exec(`DELETE FROM "note" WHERE "userId" = 'rn_remote'`)
	exec(`INSERT INTO "user" (id, username, "usernameLower", host) VALUES ('rn_remote', 'alice', 'alice', 'remote.example') ON CONFLICT DO NOTHING`)
	exec(`INSERT INTO "note" (id, "userId", "userHost", text, visibility) VALUES
		('00000000rn01', 'rn_remote', 'remote.example', 'a', 'public'), ('00000000rn02', 'rn_remote', 'remote.example', 'b', 'public')`)
	t.Cleanup(func() {
		db.Exec(`DELETE FROM "note" WHERE "userId" = 'rn_remote'`)
		db.Exec(`DELETE FROM "user" WHERE id = 'rn_remote'`)
	})
	c := &pluginContext{name: "x", remoteNotes: repository.NewRemoteNotePruneRepository(db)}
	got, err := plugin.RemoteNoteAuthors(c, ctx, "rn_", 1)
	require.NoError(t, err)
	assert.Equal(t, []plugin.RemoteNoteAuthor{{UserID: "rn_remote", Username: "alice", Host: "remote.example", Notes: 2}}, got)

	for i, want := range []plugin.RemoteNotePruned{
		{Deleted: 1, LastID: "00000000rn01"},
		{Deleted: 1, LastID: "00000000rn02"},
		{LastID: "00000000rn02", Done: true},
	} {
		res, err := plugin.PruneRemoteNotes(c, ctx, prune)
		require.NoError(t, err)
		assert.Equal(t, want, res, i)
		prune.AfterID = res.LastID
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = plugin.RemoteNoteAuthors(c, cancelled, "", 1)
	require.Error(t, err)
	_, err = plugin.PruneRemoteNotes(c, cancelled, prune)
	require.Error(t, err)
}

func TestNoteIDsSortByTime(t *testing.T) {
	for method, want := range map[string]bool{
		"": true, "aid": true, "aidx": true, "meid": false, "meidg": false, "ulid": false, "objectid": false,
	} {
		assert.Equal(t, want, noteIDsSortByTime(method), method)
	}
}
