package server

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
)

// A plugin checking a webhook signature reads the headers and the body exactly
// as sent (plugin.RawRequest)。
func TestPluginRequest_RawRequest(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"a": 1 }`))
	r.Header.Set("X-Twitter-Webhooks-Signature", "sha256=abc")
	var req plugin.Request = &pluginRequest{c: echo.New().NewContext(r, httptest.NewRecorder())}
	raw, ok := req.(plugin.RawRequest)
	require.True(t, ok)
	assert.Equal(t, "sha256=abc", raw.Header("x-twitter-webhooks-signature"))
	assert.Equal(t, "", raw.Header("X-Missing"))
	body, err := raw.RawBody()
	require.NoError(t, err)
	assert.Equal(t, `{"a": 1 }`, string(body))

	// 上限ちょうどは読み、1バイトでも超えたら断る。
	exact := strings.Repeat("a", plugin.MaxRawBodyBytes)
	c := echo.New().NewContext(httptest.NewRequest("POST", "/", strings.NewReader(exact)), httptest.NewRecorder())
	body, err = (&pluginRequest{c: c}).RawBody()
	require.NoError(t, err)
	assert.Len(t, body, plugin.MaxRawBodyBytes)
	c = echo.New().NewContext(httptest.NewRequest("POST", "/", strings.NewReader(exact+"a")), httptest.NewRecorder())
	_, err = (&pluginRequest{c: c}).RawBody()
	assert.True(t, errors.Is(err, plugin.ErrRawBodyTooLarge), "err = %v", err)
}
