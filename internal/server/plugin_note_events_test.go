package server

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/bgwork"
	"github.com/elythia-network/elythia/internal/config"
	"github.com/elythia-network/elythia/internal/core/noteevents"
	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/plugin"
)

func noteEventsDef(name string, fn func(plugin.Context) (plugin.NoteEventsRegistration, error)) plugin.Definition {
	return plugin.Definition{Name: name, Version: "1", APIVersion: plugin.APIVersion, NoteEvents: fn}
}

// ノートの削除はキューのプロセスからも走るので、どのロールでも登録する (#93)。
func TestSetupPlugins_NoteEventsRegisteredInEveryRole(t *testing.T) {
	for _, role := range []config.ProcessRole{config.RoleBoth, config.RoleServer, config.RoleQueue} {
		t.Run(string(role), func(t *testing.T) {
			s, api := newPluginTestServer(role)
			g := bgwork.New()
			s.noteEvents = noteevents.New(g)
			got := make(chan string, 1)
			def := noteEventsDef("events", func(plugin.Context) (plugin.NoteEventsRegistration, error) {
				return plugin.NoteEventsRegistration{Created: func(_ context.Context, n plugin.NoteEvent) error { got <- n.ID; return nil }}, nil
			})
			require.NoError(t, s.setupPlugins(api, []plugin.Definition{def}, noopStorage))
			s.noteEvents.OnNoteCreated(&model.Note{ID: "n1"})
			assert.Equal(t, "n1", <-got)
			g.Stop(context.Background())
		})
	}
}

func TestSetupPlugins_NoteEventsFailureStopsStartup(t *testing.T) {
	for name, fn := range map[string]func(plugin.Context) (plugin.NoteEventsRegistration, error){
		"error": func(plugin.Context) (plugin.NoteEventsRegistration, error) {
			return plugin.NoteEventsRegistration{}, errors.New("broken")
		},
		"panic": func(plugin.Context) (plugin.NoteEventsRegistration, error) { panic("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			s, api := newPluginTestServer(config.RoleBoth)
			s.noteEvents = noteevents.New(bgwork.New())
			err := s.setupPlugins(api, []plugin.Definition{noteEventsDef("events", fn)}, noopStorage)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "ノートの知らせの登録に失敗")
		})
	}
}

func TestRegisterPluginNoteEventsWithoutRegistry(t *testing.T) {
	s, _ := newPluginTestServer(config.RoleBoth)
	s.noteEvents = nil
	err := s.registerPluginNoteEvents(noteEventsDef("events", func(plugin.Context) (plugin.NoteEventsRegistration, error) {
		return plugin.NoteEventsRegistration{}, nil
	}), nil)
	require.Error(t, err)
}
