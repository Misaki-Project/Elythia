package plugin

import "errors"

// MaxRawBodyBytes is the largest body [RawRequest.RawBody] reads. Webhook の
// 1回分の通知を想定した上限で、超えたら [ErrRawBodyTooLarge] を返す。
const MaxRawBodyBytes = 1 << 20

// ErrRawBodyTooLarge means the request body is larger than [MaxRawBodyBytes].
var ErrRawBodyTooLarge = errors.New("plugin: request body too large")

// RawRequest is an optional [Request] extension for routes that must check
// the request itself, such as a webhook verifying the signature of its body
// (外部のサービスが送ってくる Webhook の署名の検証など)。
//
// 本文は1回しか読めない。RawBody を呼んだら Bind / BindStrict は使わず、
// 返った bytes を自分で decode すること。
type RawRequest interface {
	Request
	// Header returns the first value of a request header ("" if absent).
	// 名前の大文字と小文字は区別しない。
	Header(name string) string
	// RawBody reads the whole request body as sent. [MaxRawBodyBytes] を
	// 超えたら [ErrRawBodyTooLarge] を返す。Content-Type が JSON の本文は、
	// 本体の JSON の検査で先頭の BOM を外したものになる。
	RawBody() ([]byte, error)
}
