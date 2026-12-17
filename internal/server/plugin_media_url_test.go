package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/labstack/echo/v5"
	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/config"
	"github.com/elythia-network/elythia/internal/core/cache"
	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/plugin"
)

// mediaURLPluginDef registers the routes the media URL tests call (#153)。
func mediaURLPluginDef(name string) plugin.Definition {
	return plugin.Definition{
		Name: name, APIVersion: plugin.APIVersion,
		Routes: func(_ plugin.Context, r plugin.Router) error {
			r.GET("/sign", func(req plugin.Request) (any, error) {
				ttl, _ := time.ParseDuration(req.Query("ttl"))
				u, err := plugin.MediaURL(req, req.Query("path"), ttl)
				if err != nil {
					return nil, plugin.Errorf(http.StatusBadRequest, "%v", err)
				}
				return map[string]any{"url": u}, nil
			})
			r.GET("/video/:id", func(req plugin.Request) (any, error) {
				return map[string]any{"user": req.UserID(), "id": req.Param("id"), "x": req.Query("x")}, nil
			})
			r.POST("/video/:id", func(req plugin.Request) (any, error) {
				return map[string]any{"user": req.UserID()}, nil
			})
			// 署名した URL で来た要求からは、新しい URL を出せない。
			r.GET("/resign", func(req plugin.Request) (any, error) {
				_, err := plugin.MediaURL(req, "/video/1", time.Hour)
				return map[string]any{"user": req.UserID(), "unavailable": errors.Is(err, plugin.ErrMediaURLUnavailable)}, nil
			})
			return nil
		},
	}
}

type mediaURLHarness struct {
	t   *testing.T
	srv *Server
}

func newMediaURLHarness(t *testing.T) *mediaURLHarness {
	t.Helper()
	if serverIntegrationDB == nil {
		t.Skip("PostgreSQL unavailable")
	}
	t.Setenv(config.EnvOnlyServer, "1")
	t.Setenv(config.EnvOnlyQueue, "")
	t.Chdir(t.TempDir())
	mr := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, redisClient.Close()) })
	redisClients := &cache.RedisClients{
		Default: redisClient, Pubsub: redisClient, JobQueue: redisClient,
		Timelines: redisClient, Reactions: redisClient,
	}
	redisPort, err := strconv.Atoi(mr.Port())
	require.NoError(t, err)
	redisOptions := config.RedisOptions{Host: mr.Host(), Port: redisPort}
	cfg := &config.Config{
		URL: "http://example.test", Host: "example.test", Hostname: "example.test",
		Scheme: "http", WsScheme: "ws", ID: "aidx", TestMode: true,
		MediaProxySecret: []byte("test-secret"),
		Redis:            redisOptions, RedisForPubsub: redisOptions, RedisForJobQueue: redisOptions,
		RedisForTimelines: redisOptions, RedisForReactions: redisOptions,
	}
	srv, err := newServer(cfg, serverIntegrationDB, redisClients,
		[]plugin.Definition{mediaURLPluginDef("media-a"), mediaURLPluginDef("media-b")}, noopStorage)
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return &mediaURLHarness{t: t, srv: srv}
}

func (h *mediaURLHarness) get(method, target, token string) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (h *mediaURLHarness) sign(token, path, ttl string) string {
	h.t.Helper()
	rec := h.get(http.MethodGet, "/api/plugin/media-a/sign?path="+url.QueryEscape(path)+"&ttl="+ttl, token)
	require.Equal(h.t, http.StatusOK, rec.Code, rec.Body.String())
	var body struct {
		URL string `json:"url"`
	}
	require.NoError(h.t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body.URL
}

func jsonField(t *testing.T, rec *httptest.ResponseRecorder, key string) any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body[key]
}

// 再生用の URL は、出した利用者・パス・クエリに結び付き、ヘッダー無しで
// その利用者として開ける。どこか1つでも変えると 403 になる (#153)。
func TestPluginMediaURL_BoundToUserPathAndQuery_RealDB(t *testing.T) {
	h := newMediaURLHarness(t)
	cleanupPluginAccountUsers(t, serverIntegrationDB, "mu_alice", "mu_bob")
	createLocalUser(t, serverIntegrationDB, "mualice", "mu_alice", "mualicetoken0153", "alice-pass", false)
	createLocalUser(t, serverIntegrationDB, "mubob", "mu_bob", "mubobtokenxx0153", "bob-pass", false)

	// 未認証の要求からは出せない。
	assert.Equal(t, http.StatusBadRequest, h.get(http.MethodGet, "/api/plugin/media-a/sign?path=%2Fvideo%2F1&ttl=1h", "").Code)

	u := h.sign("mualicetoken0153", "/video/1?x=1", "1h")
	require.True(t, strings.HasPrefix(u, "/api/plugin/media-a/video/1?"), u)
	require.Contains(t, u, plugin.MediaURLQueryKey+"=")

	rec := h.get(http.MethodGet, u, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "mualice", jsonField(t, rec, "user"))
	assert.Equal(t, "1", jsonField(t, rec, "x"))
	// 同じ利用者で認証していても通る。
	assert.Equal(t, http.StatusOK, h.get(http.MethodGet, u, "mualicetoken0153").Code)

	forbidden := func(target, token, why string) {
		t.Helper()
		rec := h.get(http.MethodGet, target, token)
		assert.Equal(t, http.StatusForbidden, rec.Code, why)
		assert.Contains(t, rec.Body.String(), "MEDIA_URL_INVALID", why)
	}
	forbidden(strings.Replace(u, "x=1", "x=2", 1), "", "クエリを変えた")
	forbidden(strings.Replace(u, "x=1", "x=1&y=1", 1), "", "クエリを足した")
	forbidden(strings.Replace(u, "/video/1", "/video/2", 1), "", "パスを変えた")
	forbidden(strings.Replace(u, "/media-a/", "/media-b/", 1), "", "別のプラグインのパス")
	forbidden(u, "mubobtokenxx0153", "別の利用者で認証している")
	forbidden(u+"&"+plugin.MediaURLQueryKey+"=x", "", "署名が2つある")
	forbidden("/api/plugin/media-a/video/1?x=1&"+plugin.MediaURLQueryKey+"=mualice.99999999999.AAAA", "", "偽の署名")

	// 読み取りのルート (GET) にだけ使える。
	assert.Equal(t, http.StatusForbidden, h.get(http.MethodPost, u, "").Code)

	// 署名した URL で来た要求からは、新しい URL を出せない。
	re := h.sign("mualicetoken0153", "/resign", "1h")
	rec = h.get(http.MethodGet, re, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "mualice", jsonField(t, rec, "user"))
	assert.Equal(t, true, jsonField(t, rec, "unavailable"))
	// 同じ利用者の Authorization を付けていても出さない。
	rec = h.get(http.MethodGet, re, "mualicetoken0153")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, true, jsonField(t, rec, "unavailable"))

	// 出したあとで凍結した利用者は、期限の前でも通さない。
	require.NoError(t, serverIntegrationDB.Model(&model.User{}).Where("id = ?", "mualice").Update("isSuspended", true).Error)
	h.srv.userCache.Invalidate("mualice")
	forbidden(u, "", "凍結した利用者")
}

// 期限・ttl の範囲・パスの形は、鍵だけで確かめられる (#153)。
func TestPluginMediaURLSigner_DeadlineAndPathRules(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newPluginMediaURLSigner([]byte("k"), nil)
	s.now = func() time.Time { return now }

	u, err := s.sign("p", "u1", "/v/1?b=2&a=1", time.Minute)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, u, nil)

	// 期限の前は署名が通り、利用者を確かめる段に進む (ここでは未配線)。
	_, err = s.verify("p", req)
	assert.ErrorIs(t, err, plugin.ErrMediaURLUnavailable)
	// 期限を1秒でも過ぎたら通さない。
	s.now = func() time.Time { return now.Add(time.Minute + time.Second) }
	_, err = s.verify("p", req)
	assert.ErrorIs(t, err, errPluginMediaURLInvalid)
	s.now = func() time.Time { return now }
	// クエリの順番が変わっても同じ署名になる。
	reordered := strings.Replace(u, "a=1&b=2", "b=2&a=1", 1)
	require.NotEqual(t, u, reordered)
	_, err = s.verify("p", httptest.NewRequest(http.MethodGet, reordered, nil))
	assert.ErrorIs(t, err, plugin.ErrMediaURLUnavailable)

	for _, ttl := range []time.Duration{0, -time.Second, plugin.MaxMediaURLTTL + time.Second} {
		_, err := s.sign("p", "u1", "/v", ttl)
		assert.Error(t, err, "ttl %v", ttl)
	}
	_, err = s.sign("p", "u1", "/v", plugin.MaxMediaURLTTL)
	assert.NoError(t, err)
	for _, path := range []string{"", "v", "//evil.example/v", "/_peer", "/a/../b", "/a/./b", "/a%2Fb", "/v#x", "/v?" + plugin.MediaURLQueryKey + "=1", "https://evil.example/v"} {
		_, err := s.sign("p", "u1", path, time.Minute)
		assert.Error(t, err, "path %q", path)
	}
	for _, userID := range []string{"", "a.b"} {
		_, err := s.sign("p", userID, "/v", time.Minute)
		assert.Error(t, err, "user %q", userID)
	}
	// 鍵が無いときは出さず、通さない。
	keyless := newPluginMediaURLSigner(nil, nil)
	_, err = keyless.sign("p", "u1", "/v", time.Minute)
	assert.ErrorIs(t, err, plugin.ErrMediaURLUnavailable)
	_, err = keyless.verify("p", req)
	assert.ErrorIs(t, err, plugin.ErrMediaURLUnavailable)
}

// ContentRange を付けた Blob は 206 と Content-Range で返る。範囲が全体から
// はみ出すときは 500 にする (#153)。
func TestWritePluginBlob_ContentRange(t *testing.T) {
	serve := func(b plugin.Blob) *httptest.ResponseRecorder {
		t.Helper()
		e := echo.New()
		e.GET("/b", wrapPluginHandler(func(plugin.Request) (any, error) { return b, nil }, nil))
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/b", nil))
		return rec
	}
	rec := serve(plugin.Blob{ContentType: "video/mp4", Body: []byte("abcd"), ContentRange: &plugin.ContentRange{Start: 10, Total: 100}})
	assert.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, "bytes 10-13/100", rec.Header().Get("Content-Range"))
	assert.Equal(t, "bytes", rec.Header().Get("Accept-Ranges"))
	assert.Equal(t, "abcd", rec.Body.String())
	// 末尾までちょうど。
	rec = serve(plugin.Blob{ContentType: "video/mp4", Body: []byte("abcd"), ContentRange: &plugin.ContentRange{Start: 96, Total: 100}})
	assert.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, "bytes 96-99/100", rec.Header().Get("Content-Range"))

	for name, r := range map[string]plugin.ContentRange{
		"はみ出す": {Start: 97, Total: 100}, "負の開始": {Start: -1, Total: 100}, "全体が0": {Start: 0, Total: 0},
	} {
		rec := serve(plugin.Blob{ContentType: "video/mp4", Body: []byte("abcd"), ContentRange: &r})
		assert.Equal(t, http.StatusInternalServerError, rec.Code, name)
		assert.Empty(t, rec.Header().Get("Content-Range"), name)
	}
	rec = serve(plugin.Blob{ContentType: "video/mp4", ContentRange: &plugin.ContentRange{Start: 0, Total: 100}})
	assert.Equal(t, http.StatusInternalServerError, rec.Code, "空の本文")
	// 付けなければ今までどおり 200。
	rec = serve(plugin.Blob{ContentType: "video/mp4", Body: []byte("abcd")})
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Header().Get("Content-Range"))
}
