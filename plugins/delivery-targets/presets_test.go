package deliverytargets

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func presetRoutes(t *testing.T) (plugintest.Handlers, *sql.DB) {
	t.Helper()
	db := testDB(t)
	return plugintest.New(t).WithName(Name).WithDB(db).Routes(Plugin), db
}

func asUser(userID string, limit any, body string) plugintest.Request {
	return plugintest.Request{UserID: userID, Body: body, CheckedRolePolicies: map[string]any{PresetLimitPolicy: limit}}
}

func callPresets(t *testing.T, handlers plugintest.Handlers, route string, req plugintest.Request) (PresetList, error) {
	t.Helper()
	got, err := handlers.Call(t, "POST /presets/"+route, req)
	if err != nil {
		return PresetList{}, err
	}
	v, ok := got.(PresetList)
	require.True(t, ok, "response is %T", got)
	return v, nil
}

func create(t *testing.T, handlers plugintest.Handlers, userID string, limit any, name string) (PresetList, error) {
	t.Helper()
	return callPresets(t, handlers, "create", asUser(userID, limit, fmt.Sprintf(`{"name":%q,"mode":"include","hosts":["%s.example"]}`, name, strings.ToLower(name))))
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var se *plugin.StatusError
	require.ErrorAs(t, err, &se)
	return se.Status
}

func names(list PresetList) []string {
	out := []string{}
	for _, p := range list.Presets {
		out = append(out, p.Name)
	}
	return out
}

func TestPresets_CreateListAndNormalize(t *testing.T) {
	handlers, _ := presetRoutes(t)
	got, err := callPresets(t, handlers, "create", asUser("u1", 5, `{"i":"token","name":"  Friends ","mode":"exclude","hosts":["A.Example","https://b.example/@x","a.example"]}`))
	require.NoError(t, err)
	require.Len(t, got.Presets, 1)
	p := got.Presets[0]
	assert.Equal(t, "Friends", p.Name)
	assert.Equal(t, "exclude", p.Mode)
	assert.Equal(t, []string{"a.example", "b.example"}, p.Hosts)
	assert.True(t, p.Selectable)
	assert.NotEmpty(t, p.ID)
	assert.Equal(t, 5, got.Limit)

	listed, err := callPresets(t, handlers, "list", asUser("u1", 5, `{}`))
	require.NoError(t, err)
	assert.Equal(t, got, listed)
	other, err := callPresets(t, handlers, "list", asUser("u2", 5, `{}`))
	require.NoError(t, err)
	assert.Empty(t, other.Presets, "presets are per user")
}

func TestPresets_SameNameReplacesWithoutCountingTowardTheLimit(t *testing.T) {
	handlers, _ := presetRoutes(t)
	_, err := create(t, handlers, "u1", 1, "A")
	require.NoError(t, err)
	got, err := callPresets(t, handlers, "create", asUser("u1", 1, `{"name":"A","mode":"exclude","hosts":["z.example"]}`))
	require.NoError(t, err)
	require.Len(t, got.Presets, 1)
	assert.Equal(t, "exclude", got.Presets[0].Mode)
	assert.Equal(t, []string{"z.example"}, got.Presets[0].Hosts)
}

func TestPresets_RefusesBeyondTheLimit(t *testing.T) {
	handlers, _ := presetRoutes(t)
	for _, n := range []string{"A", "B"} {
		_, err := create(t, handlers, "u1", 2, n)
		require.NoError(t, err)
	}
	_, err := create(t, handlers, "u1", 2, "C")
	require.Error(t, err)
	se, code := plugin.ExtractStatusError(err)
	require.NotNil(t, se)
	assert.Equal(t, http.StatusBadRequest, se.Status)
	assert.Equal(t, ErrPresetLimit, code)

	_, err = create(t, handlers, "u1", 0, "Z")
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "0 blocks new presets")
}

func TestPresets_ALoweredLimitKeepsThePresetsAndSelectsTheOldest(t *testing.T) {
	handlers, _ := presetRoutes(t)
	for _, n := range []string{"A", "B", "C"} {
		_, err := create(t, handlers, "u1", 5, n)
		require.NoError(t, err)
	}
	got, err := callPresets(t, handlers, "list", asUser("u1", 2, `{}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B", "C"}, names(got), "nothing is deleted")
	var selectable []bool
	for _, p := range got.Presets {
		selectable = append(selectable, p.Selectable)
	}
	assert.Equal(t, []bool{true, true, false}, selectable, "the oldest ones up to the limit")

	// 選べないものも置き換えはできるが、新しく足すことはできない。
	_, err = create(t, handlers, "u1", 2, "C")
	require.NoError(t, err)
	_, err = create(t, handlers, "u1", 2, "D")
	require.Error(t, err)

	// 古いものを消すと、次に古いものが選べるようになる。
	_, err = handlers.Call(t, "POST /presets/delete", plugintest.Request{UserID: "u1", Body: fmt.Sprintf(`{"presetId":%q}`, got.Presets[0].ID)})
	require.NoError(t, err)
	got, err = callPresets(t, handlers, "list", asUser("u1", 2, `{}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"B", "C"}, names(got))
	assert.True(t, got.Presets[1].Selectable)
}

func TestPresets_DeleteOnlyOwnPresets(t *testing.T) {
	handlers, db := presetRoutes(t)
	got, err := create(t, handlers, "u1", 5, "A")
	require.NoError(t, err)
	id := got.Presets[0].ID

	for _, body := range []string{fmt.Sprintf(`{"presetId":%q}`, id), `{"presetId":"x"}`, `{"presetId":"999999"}`} {
		_, err := handlers.Call(t, "POST /presets/delete", plugintest.Request{UserID: "u2", Body: body})
		assert.Equal(t, http.StatusNotFound, statusOf(t, err), body)
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM presets`).Scan(&count))
	assert.Equal(t, 1, count)

	_, err = handlers.Call(t, "POST /presets/delete", plugintest.Request{UserID: "u1", Body: `{"presetId":1,"extra":true}`})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
	_, err = handlers.Call(t, "POST /presets/delete", plugintest.Request{UserID: "u1", Body: fmt.Sprintf(`{"i":"token","presetId":%q}`, id)})
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM presets`).Scan(&count))
	assert.Equal(t, 0, count)
}

func TestPresets_RejectBadInput(t *testing.T) {
	handlers, _ := presetRoutes(t)
	for _, body := range []string{
		`{"name":"","mode":"include","hosts":["a.example"]}`,
		`{"name":"` + strings.Repeat("あ", MaxPresetNameLength+1) + `","mode":"include","hosts":["a.example"]}`,
		`{"name":"A","mode":"both","hosts":["a.example"]}`,
		`{"name":"A","mode":"include","hosts":[]}`,
		`{"name":"A","mode":"include","hosts":["bad host"]}`,
		`{"name":"A","mode":"include","hosts":["a.example"],"extra":1}`,
	} {
		_, err := callPresets(t, handlers, "create", asUser("u1", 5, body))
		assert.Equal(t, http.StatusBadRequest, statusOf(t, err), body)
	}
	_, err := callPresets(t, handlers, "create", asUser("u1", 5, `{"name":"`+strings.Repeat("あ", MaxPresetNameLength)+`","mode":"include","hosts":["a.example"]}`))
	assert.NoError(t, err, "a name of exactly the maximum length")
}

func TestPresets_RequireSignInAndAReadablePolicy(t *testing.T) {
	handlers, _ := presetRoutes(t)
	for _, route := range []string{"list", "create", "delete"} {
		_, err := handlers.Call(t, "POST /presets/"+route, plugintest.Request{Body: `{}`})
		assert.Equal(t, http.StatusUnauthorized, statusOf(t, err), route)
	}
	for _, req := range []plugintest.Request{
		{UserID: "u1", Body: `{}`, CheckedRolePolicyError: errors.New("down")},
		asUser("u1", "5", `{}`),
		asUser("u1", 1.5, `{}`),
		asUser("u1", -1, `{}`),
		asUser("u1", nil, `{}`),
	} {
		_, err := callPresets(t, handlers, "list", req)
		assert.Equal(t, http.StatusServiceUnavailable, statusOf(t, err))
	}
	got, err := callPresets(t, handlers, "list", asUser("u1", float64(3), `{}`))
	require.NoError(t, err)
	assert.Equal(t, 3, got.Limit)
	got, err = callPresets(t, handlers, "list", asUser("u1", int64(1000), `{}`))
	require.NoError(t, err)
	assert.Equal(t, maxPresetLimit, got.Limit)
}

func TestPresets_ConcurrentCreatesStayWithinTheLimit(t *testing.T) {
	handlers, db := presetRoutes(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			_, _ = create(t, handlers, "u1", 3, fmt.Sprintf("P%d", i))
		})
	}
	wg.Wait()
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM presets WHERE user_id = 'u1'`).Scan(&count))
	assert.Equal(t, 3, count)
}

func TestPolicyInt(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want int
		ok   bool
	}{
		{5, 5, true}, {int64(7), 7, true}, {float64(2), 2, true},
		{1.5, 0, false}, {int64(1) << 40, 0, false}, {float64(1 << 40), 0, false}, {"5", 0, false}, {nil, 0, false},
	} {
		got, ok := policyInt(tc.in)
		assert.Equal(t, tc.ok, ok, "%v", tc.in)
		assert.Equal(t, tc.want, got, "%v", tc.in)
	}
}

func TestRoutes_ReportStorageErrors(t *testing.T) {
	handlers, db := presetRoutes(t)
	_, err := create(t, handlers, "u1", 5, "A")
	require.NoError(t, err)
	// 保存先が読めないときは、黙って空を返さずにエラーにする。
	_, err = db.Exec(`ALTER TABLE presets RENAME TO presets_gone; ALTER TABLE note_targets RENAME TO note_targets_gone`)
	require.NoError(t, err)
	_, err = callPresets(t, handlers, "list", asUser("u1", 5, `{}`))
	assert.Error(t, err)
	_, err = create(t, handlers, "u1", 5, "B")
	assert.Error(t, err)
	_, err = handlers.Call(t, "POST /presets/delete", plugintest.Request{UserID: "u1", Body: `{"presetId":"1"}`})
	assert.Error(t, err)
	_, err = handlers.Call(t, "POST /notes", plugintest.Request{UserID: "u1", Body: `{"noteIds":["n1"]}`})
	assert.Error(t, err)
}

func TestRoutes_ReportBrokenStoredHosts(t *testing.T) {
	handlers, db := presetRoutes(t)
	_, err := db.Exec(`INSERT INTO presets (user_id, name, mode, hosts) VALUES ('u1', 'A', 'include', '{"x":1}');
INSERT INTO note_targets (note_id, user_id, mode, hosts) VALUES ('n1', 'u1', 'include', '{"x":1}')`)
	require.NoError(t, err)
	_, err = callPresets(t, handlers, "list", asUser("u1", 5, `{}`))
	assert.Error(t, err)
	_, err = handlers.Call(t, "POST /notes", plugintest.Request{UserID: "u1", Body: `{"noteIds":["n1"]}`})
	assert.Error(t, err)
}
