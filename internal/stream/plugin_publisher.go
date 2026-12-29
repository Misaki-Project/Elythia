package stream

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrNoPubSub means the publisher has nothing to publish to.
var ErrNoPubSub = errors.New("stream: no pubsub")

// PluginTopic is the Redis topic that carries the client events of one plugin
// (#167). `plugin` チャンネルが、購読したプラグインの分だけを読む。
func PluginTopic(pluginName string) string { return "pluginStream:" + pluginName }

// PluginEventPublisher sends a plugin's client events to the `plugin` channel.
type PluginEventPublisher struct {
	pub PubSubPublisher
}

// NewPluginEventPublisher constructs a PluginEventPublisher. pub が nil なら、
// Publish は ErrNoPubSub を返す。
func NewPluginEventPublisher(pub PubSubPublisher) *PluginEventPublisher {
	return &PluginEventPublisher{pub: pub}
}

// Publish sends one `{type, body}` envelope. ほかの publisher と違い、失敗を呼び
// 出し側へ返す (記録するかどうかは、送ったプラグインが決める)。
func (p *PluginEventPublisher) Publish(ctx context.Context, pluginName, eventType string, body json.RawMessage) error {
	if p == nil || p.pub == nil {
		return ErrNoPubSub
	}
	raw, err := json.Marshal(BroadcastEnvelope{Type: eventType, Body: body})
	if err != nil {
		return err
	}
	return p.pub.Publish(ctx, PluginTopic(pluginName), json.RawMessage(raw))
}
