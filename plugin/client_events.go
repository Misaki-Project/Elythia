package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// MaxClientEventBytes is the largest body of a client event, as JSON.
const MaxClientEventBytes = 1024

// ErrClientEventsUnavailable means the host cannot send events to the clients
// (ストリーミングを持たない組み立てや、古い本体)。
var ErrClientEventsUnavailable = errors.New("plugin: client events are unavailable")

// ClientEventContext is an optional [Context] extension that sends events to
// the plugin's frontend. Use [PublishClientEvent] rather than asserting it.
type ClientEventContext interface {
	Context
	PublishClientEvent(ctx context.Context, eventType string, body any) error
}

var clientEventTypePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

// EncodeClientEvent checks an event and returns its body as JSON. 本体と
// plugintest が、同じ条件で断るのに使う。
func EncodeClientEvent(eventType string, body any) (json.RawMessage, error) {
	if !clientEventTypePattern.MatchString(eventType) {
		return nil, fmt.Errorf("plugin: client event type %q must be 1 to 64 letters and digits, starting with a letter", eventType)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("plugin: encode client event: %w", err)
	}
	if len(raw) > MaxClientEventBytes {
		return nil, fmt.Errorf("plugin: client event body is %d bytes, more than %d", len(raw), MaxClientEventBytes)
	}
	return raw, nil
}

// PublishClientEvent tells the plugin's frontend that something happened, on
// every screen of a signed-in user that listens to it (`host.events.on`、#167)。
//
// **ログインしている利用者なら誰にでも届く。** ロールや公開範囲では分けないので、
// 見る権限が要る中身 (本文、誰の操作か、非公開のものがあること自体) を入れない。
// 「何かが変わった」ことと、それを探すための少しの値だけを送り、中身は画面が
// プラグインの API で取り直す。権限はその API で確かめる。
//
// 届くことは保証しない。つながっていない画面には後から届かないので、画面は開いた
// ときに自分で読む。Routes からも Jobs からも送れる (送った側と画面のつながって
// いるプロセスが違ってもよい)。
func PublishClientEvent(pctx Context, ctx context.Context, eventType string, body any) error {
	c, ok := pctx.(ClientEventContext)
	if !ok {
		return ErrClientEventsUnavailable
	}
	return c.PublishClientEvent(ctx, eventType, body)
}
