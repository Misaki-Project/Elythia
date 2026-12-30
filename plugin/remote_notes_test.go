package plugin_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

type fakeRemoteNotes struct{ pruned []plugin.RemoteNotePrune }

func (f *fakeRemoteNotes) RemoteNoteAuthors(_ context.Context, after string, limit int) ([]plugin.RemoteNoteAuthor, error) {
	return []plugin.RemoteNoteAuthor{{UserID: after + "x", Notes: limit}}, nil
}

func (f *fakeRemoteNotes) PruneRemoteNotes(_ context.Context, p plugin.RemoteNotePrune) (plugin.RemoteNotePruned, error) {
	f.pruned = append(f.pruned, p)
	return plugin.RemoteNotePruned{Deleted: 1, Done: true}, nil
}

func TestRemoteNotes(t *testing.T) {
	ctx := context.Background()
	fake := &fakeRemoteNotes{}
	pctx := plugintest.New(t).WithRemoteNotes(fake).Context()

	got, err := plugin.RemoteNoteAuthors(pctx, ctx, "u", plugin.MaxRemoteNoteBatch)
	require.NoError(t, err)
	assert.Equal(t, []plugin.RemoteNoteAuthor{{UserID: "ux", Notes: plugin.MaxRemoteNoteBatch}}, got)
	for _, limit := range []int{0, plugin.MaxRemoteNoteBatch + 1} {
		_, err = plugin.RemoteNoteAuthors(pctx, ctx, "", limit)
		require.Error(t, err)
	}

	old := time.Now().Add(-2 * time.Hour)
	ok := plugin.RemoteNotePrune{UserID: "u", OlderThan: old, Limit: 1}
	res, err := plugin.PruneRemoteNotes(pctx, ctx, ok)
	require.NoError(t, err)
	assert.Equal(t, plugin.RemoteNotePruned{Deleted: 1, Done: true}, res)
	for name, change := range map[string]func(*plugin.RemoteNotePrune){
		"no user":       func(p *plugin.RemoteNotePrune) { p.UserID = "" },
		"no limit":      func(p *plugin.RemoteNotePrune) { p.Limit = 0 },
		"large limit":   func(p *plugin.RemoteNotePrune) { p.Limit = plugin.MaxRemoteNoteBatch + 1 },
		"no time":       func(p *plugin.RemoteNotePrune) { p.OlderThan = time.Time{} },
		"too new":       func(p *plugin.RemoteNotePrune) { p.OlderThan = time.Now().Add(-time.Minute) },
		"in the future": func(p *plugin.RemoteNotePrune) { p.OlderThan = time.Now().Add(time.Hour) },
	} {
		p := ok
		change(&p)
		_, err = plugin.PruneRemoteNotes(pctx, ctx, p)
		require.Error(t, err, name)
	}
	assert.Len(t, fake.pruned, 1)

	// 未設定のハーネスと、拡張を持たない本体。
	for _, c := range []plugin.Context{plugintest.New(t).Context(), bareContext{}} {
		_, err = plugin.RemoteNoteAuthors(c, ctx, "", 1)
		require.ErrorIs(t, err, plugin.ErrRemoteNotesUnavailable)
		_, err = plugin.PruneRemoteNotes(c, ctx, ok)
		require.ErrorIs(t, err, plugin.ErrRemoteNotesUnavailable)
	}
}
