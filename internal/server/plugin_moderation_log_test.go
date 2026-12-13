package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/config"
	coremodlog "github.com/elythia-network/elythia/internal/core/moderationlog"
	"github.com/elythia-network/elythia/internal/misc/id"
	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/plugin"
)

type pluginModLogRepo struct {
	mu   sync.Mutex
	logs []*model.ModerationLog
}

func (r *pluginModLogRepo) Create(log *model.ModerationLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, log)
	return nil
}

func (r *pluginModLogRepo) CreateMany(logs []*model.ModerationLog) error {
	for _, l := range logs {
		_ = r.Create(l)
	}
	return nil
}

func (r *pluginModLogRepo) List(model.ModerationLogFilter) ([]*model.ModerationLog, error) {
	return nil, errors.New("not used")
}

func (r *pluginModLogRepo) HasUserTargetedSince(string, string, string, string) (bool, error) {
	return false, errors.New("not used")
}

func (r *pluginModLogRepo) snapshot() []*model.ModerationLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*model.ModerationLog(nil), r.logs...)
}

// **プラグインのモデレーターの操作は pluginAction として残り、プラグインの名前は
// 本体が入れる。** 渡された値から名前を取ると、別のプラグインの操作を騙れる。
func TestPluginContext_LogModerationWritesPluginAction(t *testing.T) {
	repo := &pluginModLogRepo{}
	gen, err := id.NewGenerator("aidx")
	require.NoError(t, err)
	pctx := &pluginContext{name: "x-mirror", modLog: coremodlog.New(repo, gen, nil)}

	err = plugin.LogModeration(pctx, context.Background(), plugin.ModerationLogEntry{
		ModeratorID: "mod1", Action: "blockAccount", Target: "@alice", Reason: "申し立て",
		Info: map[string]any{"purge": true, "plugin": "someone-else"},
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(repo.snapshot()) == 1 }, 2*time.Second, 5*time.Millisecond)

	got := repo.snapshot()[0]
	assert.Equal(t, "mod1", got.UserID)
	assert.Equal(t, "pluginAction", got.Type)
	var info map[string]any
	require.NoError(t, json.Unmarshal(got.Info, &info))
	assert.Equal(t, "x-mirror", info["plugin"])
	assert.Equal(t, "blockAccount", info["action"])
	assert.Equal(t, "@alice", info["target"])
	assert.Equal(t, "申し立て", info["reason"])
	// 詳細に plugin を入れても、最上位の plugin は本体の値のまま。
	assert.Equal(t, map[string]any{"purge": true, "plugin": "someone-else"}, info["details"])

	// 詳細が無くても、details は空のオブジェクトにする (frontend が読むため)。
	require.NoError(t, pctx.LogModeration(context.Background(), plugin.ModerationLogEntry{ModeratorID: "mod1", Action: "unblockAccount"}))
	require.Eventually(t, func() bool { return len(repo.snapshot()) == 2 }, 2*time.Second, 5*time.Millisecond)
	require.NoError(t, json.Unmarshal(repo.snapshot()[1].Info, &info))
	assert.Equal(t, map[string]any{}, info["details"])
	_, hasPreview := info["preview"]
	assert.False(t, hasPreview, "no preview is written when the plugin gives none")

	// 本文の全体を渡されても、残すのは縮めたものだけ。
	long := strings.Repeat("本文", 40)
	require.NoError(t, pctx.LogModeration(context.Background(), plugin.ModerationLogEntry{
		ModeratorID: "mod1", Action: "hidePost", Target: "100",
		Preview: &plugin.ModerationLogPreview{Text: long, MediaCount: 3},
	}))
	require.Eventually(t, func() bool { return len(repo.snapshot()) == 3 }, 2*time.Second, 5*time.Millisecond)
	raw := string(repo.snapshot()[2].Info)
	assert.NotContains(t, raw, long[:len(strings.Repeat("本文", 17))], "the full text must not reach the log")
	info = nil
	require.NoError(t, json.Unmarshal(repo.snapshot()[2].Info, &info))
	assert.Equal(t, map[string]any{"text": strings.Repeat("本文", 16), "truncated": true, "mediaCount": float64(3)}, info["preview"])

	require.NoError(t, pctx.LogModeration(context.Background(), plugin.ModerationLogEntry{
		ModeratorID: "mod1", Action: "deleteCache", Target: "101",
		Preview: &plugin.ModerationLogPreview{Text: "短い本文", MediaCount: plugin.ModerationLogMediaUnknown},
	}))
	require.Eventually(t, func() bool { return len(repo.snapshot()) == 4 }, 2*time.Second, 5*time.Millisecond)
	info = nil
	require.NoError(t, json.Unmarshal(repo.snapshot()[3].Info, &info))
	assert.Equal(t, map[string]any{"text": "短い本文", "truncated": false}, info["preview"], "an unknown media count is left out")

	// 不正なエントリは書かない。プラグインが直接メソッドを呼んでも同じ。
	require.Error(t, pctx.LogModeration(context.Background(), plugin.ModerationLogEntry{ModeratorID: "mod1", Action: "bad action"}))
	time.Sleep(50 * time.Millisecond)
	assert.Len(t, repo.snapshot(), 4)

	// 本体がモデレーションログを持たないときは使えないと返す。
	err = (&pluginContext{name: "x-mirror"}).LogModeration(context.Background(), plugin.ModerationLogEntry{ModeratorID: "mod1", Action: "blockAccount"})
	assert.ErrorIs(t, err, plugin.ErrModerationLogUnavailable)
}

// **setupPlugins がモデレーションログを渡していること。** 渡し忘れると、
// プラグインの LogModeration は「使えない」を返すだけで、記録は黙って抜ける。
func TestSetupPlugins_PassesModerationLog(t *testing.T) {
	repo := &pluginModLogRepo{}
	gen, err := id.NewGenerator("aidx")
	require.NoError(t, err)
	var got plugin.Context
	def := pluginDef("demo", func(ctx plugin.Context, _ plugin.Router) error {
		got = ctx
		return nil
	}, nil)
	e := echo.New()
	s := &Server{
		echo: e, role: config.RoleServer,
		config:       &config.Config{URL: "https://example.com"},
		pluginModLog: coremodlog.New(repo, gen, nil),
	}
	require.NoError(t, s.setupPlugins(e.Group("/api"), []plugin.Definition{def}, noopStorage))
	require.NotNil(t, got)
	require.NoError(t, plugin.LogModeration(got, context.Background(), plugin.ModerationLogEntry{ModeratorID: "mod1", Action: "demoAction"}))
	require.Eventually(t, func() bool { return len(repo.snapshot()) == 1 }, 2*time.Second, 5*time.Millisecond)
	var info map[string]any
	require.NoError(t, json.Unmarshal(repo.snapshot()[0].Info, &info))
	assert.Equal(t, "demo", info["plugin"])
}

// **本番の組み立てでも、setupPlugins より前に入れていること。**
// router.go の setupRoutes は巨大でテストから組めないので、順序を文字列で固定する。
func TestPluginModerationLogIsWiredBeforeSetupPlugins(t *testing.T) {
	src := readFileString(t, "router.go")
	assign := strings.Index(src, "s.pluginModLog = modLogService")
	setup := strings.Index(src, "s.setupPlugins(")
	require.GreaterOrEqual(t, assign, 0, "router.go が pluginModLog を入れていない")
	require.GreaterOrEqual(t, setup, 0, "router.go に setupPlugins の呼び出しが見つからない")
	assert.Less(t, assign, setup, "pluginModLog を setupPlugins より後に入れている")
}
