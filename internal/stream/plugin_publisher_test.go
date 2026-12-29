package stream

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPluginEventPublisher(t *testing.T) {
	bus := &capturingPubSub{}
	p := NewPluginEventPublisher(bus)
	require.NoError(t, p.Publish(context.Background(), "x-mirror", "newPosts", json.RawMessage(`{"n":1}`)))
	require.Len(t, bus.calls, 1)
	assert.Equal(t, "pluginStream:x-mirror", bus.calls[0].topic)
	typ, body := decodeEnvelope(t, bus.calls[0].payload)
	assert.Equal(t, "newPosts", typ)
	assert.EqualValues(t, 1, body["n"])

	require.Error(t, p.Publish(context.Background(), "x-mirror", "newPosts", json.RawMessage(`{`)), "broken JSON")
	bus.err = errors.New("redis down")
	require.ErrorIs(t, p.Publish(context.Background(), "x-mirror", "newPosts", nil), bus.err)
	require.ErrorIs(t, NewPluginEventPublisher(nil).Publish(context.Background(), "x", "y", nil), ErrNoPubSub)
	var unwired *PluginEventPublisher
	require.ErrorIs(t, unwired.Publish(context.Background(), "x", "y", nil), ErrNoPubSub)
}
