package plugin

import (
	"errors"
	"time"
)

// MediaURLQueryKey is the query parameter that carries the signature of a
// media URL. 本体の予約で、プラグインが自分のクエリに使うことはできない。
const MediaURLQueryKey = "_mu"

// MaxMediaURLTTL is the longest lifetime of a media URL.
//
// 動画は再生の途中で一時停止しても、再開したときに同じ URL で続きを取りに来る。
// 長い動画を見終わるまで使えて、漏れても長く残らない長さにする。
const MaxMediaURLTTL = 6 * time.Hour

// ErrMediaURLUnavailable means the host cannot issue media URLs for this
// request (未認証の要求、署名した URL で来た要求、本体が対応していないとき)。
var ErrMediaURLUnavailable = errors.New("plugin: media URL unavailable")

// MediaURLRequest is an optional [Request] extension that issues media URLs.
// Use [MediaURL] rather than asserting it directly.
type MediaURLRequest interface {
	Request
	// MediaURL returns a URL of the plugin's own GET route that works without
	// the Authorization header until ttl passes.
	MediaURL(path string, ttl time.Duration) (string, error)
}

// MediaURL returns a URL of one of the plugin's own GET routes that the
// requesting user can open without the Authorization header, such as the
// src of a <video> (#153)。
//
// `<video>` や `<audio>` は要求にヘッダーを付けられないので、プラグインの
// ルートの認証 (Authorization) を通れない。この URL は、ログイン中の利用者の
// 要求からだけ出せて、その利用者・このパス・このクエリに結び付く。期限
// (ttl、最大 [MaxMediaURLTTL]) が切れたあと、パスやクエリを変えたとき、
// その利用者が凍結・削除されたときは 403 になる。この URL で来た要求では
// [Request.UserID] がその利用者になり、ほかの認可 (IsModerator など) も
// その利用者で判定される。
//
// path はプラグインの名前空間の中のパスで、"/" で始まり、クエリを含んでよい
// (例: "/media/video/123?noteId=abc")。返る URL は同じオリジンの絶対パス
// ("/api/plugin/<名前>/...") になる。この URL で来た要求からは、新しい
// URL を出せない (期限を延ばし続けられないようにするため)。
//
// URL を知っていれば誰でも開けるので、ノートなどに貼らず、その場で再生に
// 使うだけにすること。ルートが読み取りだけのとき (GET) にだけ使える。
func MediaURL(req Request, path string, ttl time.Duration) (string, error) {
	r, ok := req.(MediaURLRequest)
	if !ok {
		return "", ErrMediaURLUnavailable
	}
	return r.MediaURL(path, ttl)
}
