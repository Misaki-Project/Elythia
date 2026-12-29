package deliverytargets

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/plugin"
	"github.com/elythia-network/elythia/plugin/plugintest"
)

func include(hosts ...string) plugin.DeliveryTargets {
	return plugin.DeliveryTargets{Mode: plugin.DeliveryTargetsInclude, Hosts: append([]string{}, hosts...)}
}

func exclude(hosts ...string) plugin.DeliveryTargets {
	return plugin.DeliveryTargets{Mode: plugin.DeliveryTargetsExclude, Hosts: append([]string{}, hosts...)}
}

func TestCombine(t *testing.T) {
	for _, tc := range []struct {
		name       string
		a, b, want plugin.DeliveryTargets
	}{
		{"include and include", include("a", "b"), include("b", "c"), include("b")},
		{"include and exclude", include("a", "b"), exclude("b", "c"), include("a")},
		{"exclude and include", exclude("b", "c"), include("a", "b"), include("a")},
		{"exclude and exclude", exclude("a", "b"), exclude("b", "c"), exclude("a", "b", "c")},
		{"nothing in common", include("a"), include("b"), include()},
		{"everything excluded", include("a"), exclude("a"), include()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := combine(tc.a, tc.b)
			assert.Equal(t, tc.want, got)
			// 組み合わせた条件は、両方が許すサーバーだけを許す。
			for _, h := range []string{"a", "b", "c", "d"} {
				assert.Equal(t, tc.a.Allows(h) && tc.b.Allows(h), got.Allows(h), h)
			}
		})
	}
}

// thread writes notes of a conversation through the registration, the way the
// host does: Prepare (指定があれば) の後に Inherit。
type thread struct {
	t   *testing.T
	reg plugin.NoteDeliveryRegistration
}

func (c thread) note(id, user, option, reply, quote string) {
	c.t.Helper()
	if option != "" {
		require.NoError(c.t, c.reg.Prepare(context.Background(), plugin.NoteDeliveryPrepareRequest{NoteID: id, UserID: user, Option: json.RawMessage(option)}))
	}
	if reply != "" || quote != "" {
		require.NoError(c.t, c.reg.Inherit(context.Background(), plugin.NoteDeliveryInheritRequest{NoteID: id, UserID: user, ReplyID: reply, QuoteID: quote}))
	}
}

func (c thread) targets(ids ...string) map[string]plugin.DeliveryTargets {
	c.t.Helper()
	got, err := c.reg.Targets(context.Background(), ids)
	require.NoError(c.t, err)
	return got
}

func TestInherit_RepliesAndQuotesKeepTheLimit(t *testing.T) {
	reg, db := registration(t)
	c := thread{t, reg}
	c.note("root", "alice", `{"mode":"include","hosts":["a.example","b.example"]}`, "", "")
	c.note("ban", "carol", `{"mode":"exclude","hosts":["b.example","c.example"]}`, "", "")
	c.note("reply", "bob", "", "root", "")
	c.note("deep", "carol", "", "reply", "")
	c.note("quote", "bob", "", "", "ban")
	c.note("narrower", "bob", `{"mode":"exclude","hosts":["a.example"]}`, "root", "")
	c.note("both", "bob", "", "root", "ban")
	c.note("nowhere", "bob", `{"mode":"include","hosts":["z.example"]}`, "root", "")
	c.note("plain", "bob", "", "open", "")
	assert.Equal(t, map[string]plugin.DeliveryTargets{
		"reply": include("a.example", "b.example"),
		// 返信の返信でも外れない。
		"deep":     include("a.example", "b.example"),
		"quote":    exclude("b.example", "c.example"),
		"narrower": include("b.example"),
		"both":     include("a.example"),
		// 重なりが無ければ、どのリモートのサーバーにも届かない (投稿は通す)。
		"nowhere": include(),
	}, c.targets("reply", "deep", "quote", "narrower", "both", "nowhere", "plain"))

	// 親の行が後で消えても、写しは残る。後からの返信も、写しから引き継ぐ。
	_, err := db.Exec(`DELETE FROM note_targets WHERE note_id = 'root'`)
	require.NoError(t, err)
	c.note("later", "dave", "", "reply", "")
	assert.Equal(t, include("a.example", "b.example"), c.targets("later")["later"])
}

func TestInherit_ALongExcludeListStopsDelivery(t *testing.T) {
	reg, _ := registration(t)
	c := thread{t, reg}
	parent := ""
	n := maxInheritedHosts/MaxHosts + 1
	for i := range n {
		hosts := make([]string, MaxHosts)
		for j := range hosts {
			hosts[j] = fmt.Sprintf("h%d-%d.example", i, j)
		}
		raw, err := json.Marshal(Option{Mode: "exclude", Hosts: hosts})
		require.NoError(t, err)
		id := fmt.Sprintf("n%d", i)
		c.note(id, "alice", string(raw), parent, "")
		parent = id
	}
	last := c.targets(parent)[parent]
	assert.Equal(t, plugin.DeliveryTargetsExclude, last.Mode)
	assert.Len(t, last.Hosts, n*MaxHosts)
	c.note("over", "alice", "", parent, "")
	assert.Equal(t, include(), c.targets("over")["over"], "never cut the list: a cut list would deliver to an excluded server")
}

func TestInherit_Failures(t *testing.T) {
	reg, db := registration(t)
	require.Error(t, reg.Inherit(context.Background(), plugin.NoteDeliveryInheritRequest{UserID: "u", ReplyID: "x"}), "no note ID")
	_, err := db.Exec(`INSERT INTO note_targets (note_id, user_id, mode, hosts) VALUES ('bad', 'u', 'include', '"x"')`)
	require.NoError(t, err)
	require.Error(t, reg.Inherit(context.Background(), plugin.NoteDeliveryInheritRequest{NoteID: "n", UserID: "u", ReplyID: "bad"}), "an unreadable parent must not lose its limit")
	_, err = db.Exec(`DROP TABLE note_inherited`)
	require.NoError(t, err)
	_, err = reg.Targets(context.Background(), []string{"n"})
	require.Error(t, err, "unreadable inherited conditions must not read as none")
}

// 他人の絞りの中身は、返信の作者にも返さない。
func TestNotes_InheritedConditions(t *testing.T) {
	db := testDB(t)
	h := plugintest.New(t).WithName(Name).WithDB(db).WithAPI(&fakeFollowersAPI{states: map[string]any{}})
	c := thread{t, h.NoteDelivery(Plugin)}
	handlers := h.Routes(Plugin)
	c.note("root", "alice", `{"mode":"include","hosts":["a.example"]}`, "", "")
	c.note("self", "alice", "", "root", "")
	c.note("reply", "bob", `{"mode":"exclude","hosts":["b.example"]}`, "root", "")
	// alice が、bob の返信 (bob の指定を含む) に返信した。
	c.note("back", "alice", "", "reply", "")
	// bob が、他人の絞りを引き継いだ自分の返信に、さらに返信した。
	c.note("chain", "bob", "", "reply", "")
	// alice が、自分のノートへの返信で他人のノートを引用した。
	c.note("mixed", "alice", "", "root", "reply")
	c.note("empty", "alice", `{"mode":"include","hosts":["z.example"]}`, "root", "")
	c.note("under", "alice", "", "empty", "")

	ask := func(user string, moderator bool, id string) NoteTargets {
		t.Helper()
		got, err := callNotes(t, handlers, plugintest.Request{UserID: user, Moderator: moderator, Body: fmt.Sprintf(`{"noteIds":[%q]}`, id)})
		require.NoError(t, err)
		return got[id]
	}
	a, b := []TargetHost{{Host: "a.example"}}, []TargetHost{{Host: "b.example"}}
	assert.Equal(t, NoteTargets{Restricted: true, Own: true, Inherited: &InheritedTargets{Mode: "include", Hosts: a}}, ask("alice", false, "self"), "one's own note hands down what one knows")
	assert.Equal(t, NoteTargets{Restricted: true, Own: true, Mode: "exclude", Hosts: b, Inherited: &InheritedTargets{}}, ask("bob", false, "reply"))
	assert.Equal(t, NoteTargets{Restricted: true, Own: true, Inherited: &InheritedTargets{}}, ask("alice", false, "back"))
	assert.Equal(t, NoteTargets{Restricted: true, Own: true, Inherited: &InheritedTargets{}}, ask("bob", false, "chain"), "through one's own note too")
	assert.Equal(t, NoteTargets{Restricted: true, Own: true, Inherited: &InheritedTargets{}}, ask("alice", false, "mixed"))
	assert.Equal(t, NoteTargets{Restricted: true}, ask("carol", false, "reply"))
	assert.Equal(t, NoteTargets{Restricted: true}, ask("carol", false, "self"))
	assert.Equal(t, NoteTargets{Restricted: true, Mode: "exclude", Hosts: b, Inherited: &InheritedTargets{Mode: "include", Hosts: a}}, ask("mod", true, "reply"))
	assert.Equal(t, NoteTargets{Restricted: true, Own: true, Inherited: &InheritedTargets{Mode: "include", Hosts: []TargetHost{}}}, ask("alice", false, "under"))

	raw, err := json.Marshal(ask("bob", false, "chain"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"restricted":true,"own":true,"inherited":{}}`, string(raw))
}
