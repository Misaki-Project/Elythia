package channels

import (
	"encoding/json"

	"github.com/elythia-network/elythia/internal/stream"
)

// PluginFactory carries which plugins run, for the `plugin` channel.
type PluginFactory struct {
	enabled map[string]bool
}

// NewPluginFactory constructs a PluginFactory for the plugins that run. A nil
// map fails closed (every subscription rejected).
func NewPluginFactory(enabled map[string]bool) *PluginFactory {
	return &PluginFactory{enabled: enabled}
}

// New builds a new PluginChannel. Usable as a stream.ChannelFactory.
func (f *PluginFactory) New(ctx stream.ChannelContext) stream.Channel {
	return &PluginChannel{ctx: ctx, enabled: f.enabled}
}

// PluginChannel forwards the client events of one plugin (`name` を渡す) to its
// frontend (#167). ログインしている人だけがつなげる (登録で credentialed にする)。
//
// 誰に見せてよいかはプラグインごとに違い、ここでは分からない。なので、見る権限が
// 要る中身は送らない約束にしてある (plugin.PublishClientEvent)。
type PluginChannel struct {
	ctx     stream.ChannelContext
	enabled map[string]bool
	topic   string
}

// Init subscribes to the plugin's topic. 動いていないプラグインは断る。
func (c *PluginChannel) Init(params json.RawMessage) error {
	var p struct {
		Name string `json:"name"`
	}
	if len(params) == 0 || json.Unmarshal(params, &p) != nil || !c.enabled[p.Name] {
		return stream.ErrInvalidParams
	}
	c.topic = stream.PluginTopic(p.Name)
	c.ctx.Subscribe(c.topic)
	return nil
}

// RequiredPermission implements stream.PermittedChannel.
func (c *PluginChannel) RequiredPermission() string { return "read:account" }

// OnRedisEvent forwards the event as it is.
func (c *PluginChannel) OnRedisEvent(payload []byte) {
	var env stream.BroadcastEnvelope
	if json.Unmarshal(payload, &env) != nil || env.Type == "" {
		return
	}
	_ = c.ctx.Send(env.Type, env.Body)
}

// OnClientMessage ignores client messages; the channel only receives.
func (c *PluginChannel) OnClientMessage(string, json.RawMessage) {}

// Dispose unsubscribes from the plugin's topic.
func (c *PluginChannel) Dispose() {
	if c.topic != "" {
		c.ctx.Unsubscribe(c.topic)
	}
}
