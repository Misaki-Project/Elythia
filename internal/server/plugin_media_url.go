package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/elythia-network/elythia/internal/repository"
	"github.com/elythia-network/elythia/internal/server/middleware"
	"github.com/elythia-network/elythia/plugin"
)

// pluginMediaURLTag namespaces the media URL signature (#153)。
// NUL を挟むのは、タグとその後の値の境界を値の側で作れないようにするため。
var pluginMediaURLTag = []byte("elythia/plugin-media-url\x00")

var errPluginMediaURLInvalid = errors.New("plugin media URL is invalid")

// pluginMediaURLSigner signs and verifies plugin media URLs (#153)。
//
// 鍵は instance_secret の値で、世代を組み立てるときに1回だけ読む
// (mediaProxySecret と同じ。設定の項目を増やさず、再起動とプロセスをまたいで
// 同じ鍵になる)。作ったあとは変わらない。鍵が無いときは発行も検証も失敗させる
// (弱い鍵に倒すと署名が意味を失う)。
type pluginMediaURLSigner struct {
	secret []byte
	users  repository.UserRepository
	now    func() time.Time
}

func newPluginMediaURLSigner(secret []byte, users repository.UserRepository) *pluginMediaURLSigner {
	return &pluginMediaURLSigner{secret: secret, users: users, now: time.Now}
}

func (s *pluginMediaURLSigner) key() ([]byte, error) {
	if s == nil || len(s.secret) == 0 {
		return nil, plugin.ErrMediaURLUnavailable
	}
	return s.secret, nil
}

// digest is HMAC-SHA256 over the plugin, user, deadline, path and query.
//
// 値の間に改行を挟む。どの値にも改行は入らない (利用者の ID は英数字、期限は
// 数字、パスとクエリはエスケープ済み)。
func pluginMediaURLDigest(secret []byte, pluginName, userID, exp, escapedPath, query string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write(pluginMediaURLTag)
	for i, v := range []string{pluginName, userID, exp, escapedPath, query} {
		if i > 0 {
			mac.Write([]byte("\n"))
		}
		mac.Write([]byte(v))
	}
	return mac.Sum(nil)
}

// pluginMediaURLQuery returns the query to sign: everything but the signature,
// in a fixed order. ok is false when the signature appears more than once.
func pluginMediaURLQuery(values url.Values) (string, bool) {
	if len(values[plugin.MediaURLQueryKey]) > 1 {
		return "", false
	}
	rest := make(url.Values, len(values))
	for k, v := range values {
		if k != plugin.MediaURLQueryKey {
			rest[k] = v
		}
	}
	return rest.Encode(), true
}

// sign returns the media URL of path for userID, valid for ttl.
func (s *pluginMediaURLSigner) sign(pluginName, userID, path string, ttl time.Duration) (string, error) {
	if userID == "" || strings.ContainsAny(userID, ".\n") {
		return "", plugin.ErrMediaURLUnavailable
	}
	if ttl <= 0 || ttl > plugin.MaxMediaURLTTL {
		return "", errors.New("plugin: media URL ttl must be positive and at most MaxMediaURLTTL")
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.HasPrefix(path, "/_") || strings.ContainsAny(path, "#\\\n") {
		return "", errors.New("plugin: media URL path must be a path of the plugin's own routes")
	}
	// パスのエスケープは受けない。"%2F" のような書き方を許すと、署名した
	// パスとルートが受けるパスがずれうる。
	if pathPart, _, _ := strings.Cut(path, "?"); strings.Contains(pathPart, "%") {
		return "", errors.New("plugin: media URL path must not be escaped")
	}
	u, err := url.Parse(path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "", errors.New("plugin: media URL path must be a path of the plugin's own routes")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", errors.New("plugin: media URL path must not contain dot segments")
		}
	}
	values := u.Query()
	if values.Has(plugin.MediaURLQueryKey) {
		return "", errors.New("plugin: media URL path must not use the reserved query key")
	}
	secret, err := s.key()
	if err != nil {
		return "", err
	}
	full := &url.URL{Path: "/api" + pluginRoutePrefix + pluginName + u.Path}
	escapedPath := full.EscapedPath()
	query := values.Encode()
	exp := strconv.FormatInt(s.now().Add(ttl).Unix(), 10)
	digest := pluginMediaURLDigest(secret, pluginName, userID, exp, escapedPath, query)
	token := userID + "." + exp + "." + base64.RawURLEncoding.EncodeToString(digest)
	if query != "" {
		query += "&"
	}
	return escapedPath + "?" + query + plugin.MediaURLQueryKey + "=" + url.QueryEscape(token), nil
}

// verify returns the user a signed request acts as.
//
// 先に署名を見て、そのあとで期限を見る。期限から先に見ると、署名が正しいか
// どうかと無関係に「期限切れか」が分かってしまう。
func (s *pluginMediaURLSigner) verify(pluginName string, r *http.Request) (string, error) {
	values := r.URL.Query()
	token := values.Get(plugin.MediaURLQueryKey)
	query, ok := pluginMediaURLQuery(values)
	if !ok || token == "" {
		return "", errPluginMediaURLInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" {
		return "", errPluginMediaURLInvalid
	}
	userID, exp, sig := parts[0], parts[1], parts[2]
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return "", errPluginMediaURLInvalid
	}
	secret, err := s.key()
	if err != nil {
		return "", err
	}
	want := pluginMediaURLDigest(secret, pluginName, userID, exp, r.URL.EscapedPath(), query)
	if !hmac.Equal(want, got) {
		return "", errPluginMediaURLInvalid
	}
	deadline, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || s.now().Unix() > deadline {
		return "", errPluginMediaURLInvalid
	}
	if s.users == nil {
		return "", plugin.ErrMediaURLUnavailable
	}
	// 出したあとで凍結・削除された利用者は、期限の前でも通さない。
	u, err := s.users.FindByID(userID)
	if err != nil || u == nil || u.IsSuspended || u.IsDeleted {
		return "", errPluginMediaURLInvalid
	}
	return userID, nil
}

// pluginMediaURLs ties the signer to one plugin's routes.
type pluginMediaURLs struct {
	name   string
	signer *pluginMediaURLSigner
}

// authenticate resolves the user of a request that carries a media URL
// signature. ok is false when the request has none.
//
// 署名があるときは、Authorization で認証した利用者より署名を優先しない。
// 両方あって別の利用者なら拒む。GET 以外の要求に署名が付いていても拒む
// (読み取りのルートにだけ使う約束)。
func (m *pluginMediaURLs) authenticate(c *echo.Context) (userID string, ok bool, err error) {
	if !c.Request().URL.Query().Has(plugin.MediaURLQueryKey) {
		return "", false, nil
	}
	if m == nil || m.signer == nil || c.Request().Method != http.MethodGet {
		return "", true, errPluginMediaURLInvalid
	}
	userID, err = m.signer.verify(m.name, c.Request())
	if err != nil {
		return "", true, err
	}
	if u := middleware.GetUser(c); u != nil && u.ID != userID {
		return "", true, errPluginMediaURLInvalid
	}
	return userID, true, nil
}
