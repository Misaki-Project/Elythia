package deliverytargets

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func strptr(s string) *string { return &s }

// notesFixture stores two narrowed notes of "author" (n1 include, n2 exclude)
// and returns the routes.
func notesFixture(t *testing.T, api *fakeFollowersAPI) plugintest.Handlers {
	t.Helper()
	db := testDB(t)
	h := plugintest.New(t).WithName(Name).WithDB(db).WithAPI(api)
	reg := h.NoteDelivery(Plugin)
	for _, n := range []struct{ id, option string }{
		{"n1", `{"mode":"include","hosts":["a.example","b.example"]}`},
		{"n2", `{"mode":"exclude","hosts":["c.example"]}`},
	} {
		require.NoError(t, reg.Prepare(context.Background(), plugin.NoteDeliveryPrepareRequest{NoteID: n.id, UserID: "author", Option: json.RawMessage(n.option)}))
	}
	return h.Routes(Plugin)
}

func callNotes(t *testing.T, handlers plugintest.Handlers, req plugintest.Request) (map[string]NoteTargets, error) {
	t.Helper()
	got, err := handlers.Call(t, "POST /notes", req)
	if err != nil {
		return nil, err
	}
	v, ok := got.(map[string]NoteTargets)
	require.True(t, ok, "response is %T", got)
	return v, nil
}

func namedAPI() *fakeFollowersAPI {
	return &fakeFollowersAPI{states: map[string]any{
		"a.example": map[string]any{"name": "Server A"},
		"b.example": map[string]any{"name": "  "},
	}}
}

func TestNotes_AuthorSeesTheTargetsWithNames(t *testing.T) {
	api := namedAPI()
	handlers := notesFixture(t, api)
	// frontend の API クライアントは本文に i (セッションのトークン) を入れる。
	got, err := callNotes(t, handlers, plugintest.Request{UserID: "author", Body: `{"i":"token","noteIds":["n1","n2","plain"]}`})
	require.NoError(t, err)
	assert.Equal(t, map[string]NoteTargets{
		"n1": {Restricted: true, Own: true, Mode: "include", Hosts: []TargetHost{{Host: "a.example", Name: strptr("Server A")}, {Host: "b.example"}}},
		"n2": {Restricted: true, Own: true, Mode: "exclude", Hosts: []TargetHost{{Host: "c.example"}}},
	}, got, "a note without targets is left out; a blank name is no name")
	assert.Equal(t, []string{"author", "author", "author"}, api.asUser, "names are read as the caller")
}

func TestNotes_ModeratorSeesTheTargets(t *testing.T) {
	handlers := notesFixture(t, namedAPI())
	got, err := callNotes(t, handlers, plugintest.Request{UserID: "mod", Moderator: true, Body: `{"noteIds":["n1"]}`})
	require.NoError(t, err)
	assert.Equal(t, "include", got["n1"].Mode)
	assert.Len(t, got["n1"].Hosts, 2)
}

func TestNotes_OthersOnlyLearnThatTheNoteIsRestricted(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  plugintest.Request
	}{
		{"another user", plugintest.Request{UserID: "someone", Body: `{"noteIds":["n1","n2"]}`}},
		{"signed out", plugintest.Request{Body: `{"noteIds":["n1","n2"]}`}},
		// 未ログインでモデレーターの印が付いていても、中身は出さない。
		{"signed out with a moderator flag", plugintest.Request{Moderator: true, Body: `{"noteIds":["n1","n2"]}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := namedAPI()
			handlers := notesFixture(t, api)
			got, err := callNotes(t, handlers, tc.req)
			require.NoError(t, err)
			assert.Equal(t, map[string]NoteTargets{"n1": {Restricted: true}, "n2": {Restricted: true}}, got)
			raw, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(t, `{"n1":{"restricted":true},"n2":{"restricted":true}}`, string(raw), "no mode or hosts on the wire")
			assert.Empty(t, api.calls["federation/show-instance"])
		})
	}
}

func TestNotes_ValidatesTheBody(t *testing.T) {
	handlers := notesFixture(t, namedAPI())
	ids := make([]string, MaxNoteIDs+1)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	raw, err := json.Marshal(map[string]any{"noteIds": ids})
	require.NoError(t, err)
	for _, body := range []string{string(raw), `{"noteIds":"n1"}`, `{"noteIds":[],"extra":1}`} {
		_, err := callNotes(t, handlers, plugintest.Request{UserID: "author", Body: body})
		var se *plugin.StatusError
		require.ErrorAs(t, err, &se, body)
		assert.Equal(t, http.StatusBadRequest, se.Status)
	}
	got, err := callNotes(t, handlers, plugintest.Request{UserID: "author", Body: `{"noteIds":[]}`})
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestNotes_ReusesNamesAndCapsTheLookups(t *testing.T) {
	db := testDB(t)
	api := &fakeFollowersAPI{states: map[string]any{}}
	h := plugintest.New(t).WithName(Name).WithDB(db).WithAPI(api)
	reg := h.NoteDelivery(Plugin)
	hosts := make([]string, maxNameLookups+10)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("h%d.example", i)
		api.states[hosts[i]] = map[string]any{"name": "N" + strconv.Itoa(i)}
	}
	opt, err := json.Marshal(Option{Mode: "include", Hosts: hosts})
	require.NoError(t, err)
	require.NoError(t, reg.Prepare(context.Background(), plugin.NoteDeliveryPrepareRequest{NoteID: "n1", UserID: "author", Option: opt}))
	handlers := h.Routes(Plugin)

	got, err := callNotes(t, handlers, plugintest.Request{UserID: "author", Body: `{"noteIds":["n1"]}`})
	require.NoError(t, err)
	assert.Equal(t, maxNameLookups, api.calls["federation/show-instance"])
	assert.Equal(t, strptr("N0"), got["n1"].Hosts[0].Name)
	assert.Nil(t, got["n1"].Hosts[maxNameLookups].Name, "beyond the cap the name is left out")

	got, err = callNotes(t, handlers, plugintest.Request{UserID: "author", Body: `{"noteIds":["n1"]}`})
	require.NoError(t, err)
	assert.Equal(t, maxNameLookups+10, api.calls["federation/show-instance"], "the second call reads only the names it did not have")
	assert.Equal(t, strptr(fmt.Sprintf("N%d", maxNameLookups+9)), got["n1"].Hosts[maxNameLookups+9].Name)
}

func TestNotes_KeepsTheHostWhenTheNameCannotBeRead(t *testing.T) {
	api := namedAPI()
	api.stateErr = map[string]bool{"c.example": true}
	handlers := notesFixture(t, api)
	got, err := callNotes(t, handlers, plugintest.Request{UserID: "author", Body: `{"noteIds":["n2"]}`})
	require.NoError(t, err)
	assert.Equal(t, []TargetHost{{Host: "c.example"}}, got["n2"].Hosts)
}

func TestInstanceNames_ExpiresAndStaysBounded(t *testing.T) {
	c := newInstanceNames()
	now := time.Unix(0, 0)
	c.now = func() time.Time { return now }
	c.put("a.example", strptr("A"))
	name, ok := c.get("a.example")
	require.True(t, ok)
	assert.Equal(t, "A", *name)
	now = now.Add(instanceNameTTL)
	_, ok = c.get("a.example")
	assert.False(t, ok, "expired")

	for i := range maxCachedNames {
		c.put(strconv.Itoa(i), nil)
	}
	c.put("new.example", nil)
	assert.LessOrEqual(t, len(c.entries), maxCachedNames)
	_, ok = c.get("new.example")
	assert.True(t, ok)
}

func TestInstanceName_HandlesUnknownAndBrokenBodies(t *testing.T) {
	for _, tc := range []struct {
		body string
		want *string
		err  bool
	}{
		{body: "", want: nil},
		{body: "null", want: nil},
		{body: `{"name":"X"}`, want: strptr("X")},
		{body: `[`, err: true},
	} {
		got, err := instanceName(context.Background(), rawCaller(tc.body), "x.example")
		if tc.err {
			assert.Error(t, err, tc.body)
			continue
		}
		require.NoError(t, err, tc.body)
		assert.Equal(t, tc.want, got, tc.body)
	}
}

func TestNotes_SaysNothingAboutNotesTheCallerCannotSee(t *testing.T) {
	for _, tc := range []struct {
		name   string
		req    plugintest.Request
		showAs string
	}{
		{"another user", plugintest.Request{UserID: "someone", Body: `{"noteIds":["n1","n2"]}`}, "someone"},
		{"signed out", plugintest.Request{Body: `{"noteIds":["n1","n2"]}`}, ""},
		{"moderator", plugintest.Request{UserID: "mod", Moderator: true, Body: `{"noteIds":["n1","n2"]}`}, "mod"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := namedAPI()
			api.hidden = map[string]bool{"n1": true}
			handlers := notesFixture(t, api)
			got, err := callNotes(t, handlers, tc.req)
			require.NoError(t, err)
			assert.NotContains(t, got, "n1", "a hidden note is not answered")
			assert.Contains(t, got, "n2")
			assert.Equal(t, []string{tc.showAs, tc.showAs}, api.showAs, "visibility is asked as the caller")
		})
	}
}

func TestNotes_TheAuthorIsNotAskedForVisibility(t *testing.T) {
	api := namedAPI()
	api.hidden = map[string]bool{"n1": true}
	handlers := notesFixture(t, api)
	got, err := callNotes(t, handlers, plugintest.Request{UserID: "author", Body: `{"noteIds":["n1"]}`})
	require.NoError(t, err)
	assert.Equal(t, "include", got["n1"].Mode)
	assert.Empty(t, api.showAs)
}
