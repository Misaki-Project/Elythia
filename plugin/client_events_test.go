package plugin_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func TestPublishClientEvent(t *testing.T) {
	h := plugintest.New(t)
	require.NoError(t, plugin.PublishClientEvent(h.Context(), context.Background(), "newPosts", map[string]any{"n": 1}))
	require.NoError(t, plugin.PublishClientEvent(h.Context(), context.Background(), "changed", nil))
	got := h.ClientEvents()
	require.Len(t, got, 2)
	assert.Equal(t, "newPosts", got[0].Type)
	assert.JSONEq(t, `{"n":1}`, string(got[0].Body))
	assert.JSONEq(t, `null`, string(got[1].Body))

	for _, bad := range []struct {
		name, typ string
		body      any
	}{
		{"no type", "", nil},
		{"starts with a digit", "1a", nil},
		{"other characters", "new:posts", nil},
		{"long type", strings.Repeat("a", 65), nil},
		{"not JSON", "a", make(chan int)},
		{"large body", "a", strings.Repeat("a", plugin.MaxClientEventBytes)},
	} {
		require.Error(t, plugin.PublishClientEvent(h.Context(), context.Background(), bad.typ, bad.body), bad.name)
	}
	assert.Len(t, h.ClientEvents(), 2)

	require.ErrorIs(t, plugin.PublishClientEvent(bareContext{}, context.Background(), "a", nil), plugin.ErrClientEventsUnavailable)
}

// bareContext is a host without client events (古い本体)。
type bareContext struct{ plugin.Context }
