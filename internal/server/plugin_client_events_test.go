package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/internal/stream"
	"github.com/elythia-network/elythia/internal/stream/channels"
	"github.com/elythia-network/elythia/plugin"
)

type memPubSub struct {
	topic   string
	payload []byte
	err     error
}

func (m *memPubSub) Publish(_ context.Context, topic string, payload any) error {
	if m.err != nil {
		return m.err
	}
	raw, err := json.Marshal(payload)
	m.topic, m.payload = topic, raw
	return err
}

func TestPluginContext_PublishClientEvent(t *testing.T) {
	ctx := context.Background()
	bus := &memPubSub{}
	c := &pluginContext{name: "x-mirror", clientEvents: stream.NewPluginEventPublisher(bus)}
	require.NoError(t, plugin.PublishClientEvent(c, ctx, "newPosts", map[string]any{"n": 1}))
	// 名前は本体が入れるので、別のプラグインの画面へは送れない。
	assert.Equal(t, "pluginStream:x-mirror", bus.topic)
	assert.JSONEq(t, `{"type":"newPosts","body":{"n":1}}`, string(bus.payload))

	require.Error(t, plugin.PublishClientEvent(c, ctx, "bad type", nil))
	bus.err = errors.New("redis down")
	require.ErrorIs(t, plugin.PublishClientEvent(c, ctx, "newPosts", nil), bus.err)
	// ストリーミングを持たない組み立て。
	require.ErrorIs(t, plugin.PublishClientEvent(&pluginContext{name: "x"}, ctx, "newPosts", nil), plugin.ErrClientEventsUnavailable)
}

func TestEnabledPluginNames(t *testing.T) {
	defs := []plugin.Definition{{Name: "on"}, {Name: "off"}, {Name: "default"}}
	got := enabledPluginNames(defs, map[string]map[string]any{"on": {"enabled": true}, "off": {"enabled": false}, "unknown": {"enabled": true}})
	assert.Equal(t, map[string]bool{"on": true, "default": true}, got)
}

type pluginChannelContext struct {
	stream.ChannelContext
	topics []string
	sent   []string
}

func (c *pluginChannelContext) Subscribe(topic string) { c.topics = append(c.topics, topic) }
func (c *pluginChannelContext) Unsubscribe(string)     {}
func (c *pluginChannelContext) User() any              { return &model.User{ID: "u1"} }
func (c *pluginChannelContext) Send(msgType string, _ any) error {
	c.sent = append(c.sent, msgType)
	return nil
}

// バックエンドが送った知らせが、登録されたチャンネルを通って画面へ届く。無効な
// プラグインのチャンネルにはつなげない。
func TestPluginClientEventsReachTheChannel(t *testing.T) {
	bus := &memPubSub{}
	c := &pluginContext{name: "on", clientEvents: stream.NewPluginEventPublisher(bus)}
	require.NoError(t, plugin.PublishClientEvent(c, context.Background(), "changed", nil))

	deps := allStreamChannelDeps()
	deps.plugins = map[string]bool{"on": true}
	r := stream.NewRegistry()
	registerStreamChannels(r, builtinStreamChannels(deps))
	require.True(t, r.RequiresCredential("plugin"), "ログインしていない画面はつなげない")

	viewer := &pluginChannelContext{}
	ch := r.Lookup("plugin")(viewer)
	require.IsType(t, &channels.PluginChannel{}, ch)
	require.NoError(t, ch.Init(json.RawMessage(`{"name":"on"}`)))
	require.Equal(t, []string{bus.topic}, viewer.topics)
	ch.OnRedisEvent(bus.payload)
	assert.Equal(t, []string{"changed"}, viewer.sent)

	require.ErrorIs(t, r.Lookup("plugin")(&pluginChannelContext{}).Init(json.RawMessage(`{"name":"off"}`)), stream.ErrInvalidParams)
}
