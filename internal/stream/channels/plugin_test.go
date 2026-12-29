package channels

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/internal/stream"
)

var _ stream.PermittedChannel = (*PluginChannel)(nil)

func TestPluginChannel_ForwardsTheEventsOfOnePlugin(t *testing.T) {
	ctx := newCtx(&model.User{ID: "u1"})
	ch := NewPluginFactory(map[string]bool{"x-mirror": true}).New(ctx)
	require.NoError(t, ch.Init(json.RawMessage(`{"name":"x-mirror"}`)))
	assert.Equal(t, []string{"pluginStream:x-mirror"}, ctx.subs)

	ch.OnRedisEvent([]byte(`{"type":"newPosts","body":{"n":1}}`))
	ch.OnRedisEvent([]byte(`{"type":"","body":{}}`))
	ch.OnRedisEvent([]byte(`not json`))
	assert.Equal(t, []string{"newPosts"}, ctx.sentType)
	require.Len(t, ctx.sentBody, 1)
	raw, err := json.Marshal(ctx.sentBody[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"n":1}`, string(raw))

	ch.OnClientMessage("ignored", nil)
	ch.Dispose()
	assert.Equal(t, []string{"pluginStream:x-mirror"}, ctx.unsubs)
}

func TestPluginChannel_RefusesPluginsThatDoNotRun(t *testing.T) {
	enabled := map[string]bool{"x-mirror": true, "off": false}
	for _, tc := range []struct {
		name    string
		enabled map[string]bool
		params  string
	}{
		{"unknown", enabled, `{"name":"other"}`},
		{"disabled", enabled, `{"name":"off"}`},
		{"no name", enabled, `{}`},
		{"wrong type", enabled, `{"name":1}`},
		{"no params", enabled, ``},
		{"unwired", nil, `{"name":"x-mirror"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newCtx(&model.User{ID: "u1"})
			ch := NewPluginFactory(tc.enabled).New(ctx)
			require.ErrorIs(t, ch.Init(json.RawMessage(tc.params)), stream.ErrInvalidParams)
			ch.Dispose()
			assert.Empty(t, ctx.subs)
			assert.Empty(t, ctx.unsubs)
		})
	}
}
