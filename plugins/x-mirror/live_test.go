package xmirror

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

func TestPollingTellsTheScreensOnlyAboutNewEntries(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	notified := 0
	p.notify = func(context.Context) error { notified++; return nil }
	approvedAccount(t, s, "alice", nil, "u1")
	lastActive(t, s, "u1", now)
	run := func(at time.Time) {
		t.Helper()
		lastActive(t, s, "u1", at)
		if err := p.RunDue(ctx, at); err != nil {
			t.Fatal(err)
		}
	}

	x.feeds["alice"] = []string{"1001", "1002"}
	x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "a"))
	x.statuses["1002"] = statusJSON(t, statusMap("alice", "1002", "b"))
	run(now)
	if n, err := s.ShownEntries(ctx, xid("alice"), []string{"1001", "1002", "9999"}); err != nil || n != 2 {
		t.Fatalf("size = %d, %v", n, err)
	}
	// 1回の巡回で何件増えても、知らせは1回。
	if notified != 1 {
		t.Fatalf("notified %d times", notified)
	}
	// 増えなければ知らせない。
	run(now.Add(2 * time.Hour))
	if notified != 1 {
		t.Fatalf("notified without anything new: %d", notified)
	}
	// ほかの人のポストのリポストも、新しい項目。
	x.feeds["alice"] = []string{"1003", "1002", "1001"}
	x.statuses["1003"] = statusJSON(t, statusMap("bob", "1003", "c"))
	run(now.Add(4 * time.Hour))
	if notified != 2 {
		t.Fatalf("a repost: notified %d times", notified)
	}
	// フィードに「RT @…」の形で載ったリポストも、新しい項目。次の回は増えない。
	// 前の項目がフィードから押し出されて減った分とは相殺しない。
	const original, rtID = "2131000000000000000", "2131396244924948609"
	x.feeds["alice"] = []string{rtID, "1003"}
	x.statuses[rtID] = statusJSON(t, statusMap("bob", original, "d"))
	run(now.Add(5 * time.Hour))
	run(now.Add(5*time.Hour + 90*time.Minute))
	if notified != 3 {
		t.Fatalf("a repost by its own ID: notified %d times", notified)
	}
	notified = 2
	// 知らせられなくても、巡回は失敗にしない。
	p.notify = func(context.Context) error { notified++; return errors.New("redis is down") }
	x.feeds["alice"] = []string{"1004", "1003", "1002", "1001"}
	x.statuses["1004"] = statusJSON(t, statusMap("alice", "1004", "d"))
	run(now.Add(7*time.Hour + 50*time.Minute))
	if notified != 3 {
		t.Fatalf("notified %d times", notified)
	}

	// 鍵アカウントになったと分かっている人のポストは、保存しても知らせない。
	p.notify = func(context.Context) error { notified++; return nil }
	locked := &profile{ID: xid("alice"), ScreenName: "alice", Name: "alice"}
	locked.Protected = true
	if err := s.SaveProfile(ctx, xid("alice"), "alice", locked, "ok", "", now.Add(7*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkIdentityChecked(ctx, xid("alice"), now.Add(8*time.Hour)); err != nil {
		t.Fatal(err)
	}
	x.feeds["alice"] = []string{"1006", "1005", "1004"}
	x.statuses["1005"] = statusJSON(t, statusMap("alice", "1005", "e"))
	x.statuses["1006"] = statusJSON(t, statusMap("bob", "1006", "f"))
	run(now.Add(9 * time.Hour))
	if heads, err := s.PostHeads(ctx, []string{"1005", "1006"}); err != nil || len(heads) != 2 {
		t.Fatalf("the posts of a protected account were not stored: %v, %v", heads, err)
	}
	if notified != 3 {
		t.Fatalf("told the screens about a protected account: %d", notified)
	}
}

func TestPollingTellsWhatWasSavedBeforeAFailure(t *testing.T) {
	x := newFakeX()
	p, s := newTestPoller(t, x, &fakeAPI{grants: -1})
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	notified := 0
	p.notify = func(context.Context) error { notified++; return nil }
	approvedAccount(t, s, "alice", nil, "u1")
	x.feeds["alice"] = []string{"1002", "1001"}
	x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "a"))
	x.statuses["1002"] = statusJSON(t, statusMap("bob", "1002", "b"))
	// ポストを保存した後の、リポストの記録で失敗させる。
	if _, err := s.db.Exec(`ALTER TABLE xm_repost ADD CONSTRAINT always_fails CHECK (false)`); err != nil {
		t.Fatal(err)
	}
	if err := p.pollAccount(context.Background(), dueFor("alice"), now); err == nil {
		t.Fatal("the poll did not fail")
	}
	if notified != 1 {
		t.Fatalf("notified %d times", notified)
	}
}

func TestThePollJobPublishesTheTimelineEvent(t *testing.T) {
	e := newRouteEnv(t, map[string]any{"externalFetchEnabled": true})
	approvedAccount(t, e.store, "alice", nil, "u1")
	lastActive(t, e.store, "u1", time.Now())
	e.x.feeds["alice"] = []string{"1001"}
	e.x.statuses["1001"] = statusJSON(t, statusMap("alice", "1001", "a"))
	if err := e.h.Jobs(Plugin).Handlers["poll"](context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	events := e.h.ClientEvents()
	if len(events) != 1 || events[0].Type != timelineEvent || string(events[0].Body) != "null" {
		t.Fatalf("events = %+v", events)
	}
}

func TestTheTimelineEventCarriesNothing(t *testing.T) {
	raw, err := plugin.EncodeClientEvent(timelineEvent, nil)
	if err != nil || string(raw) != "null" {
		t.Fatalf("event = %s, %v", raw, err)
	}
}
