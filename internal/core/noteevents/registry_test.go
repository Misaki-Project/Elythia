package noteevents

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/bgwork"
	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/plugin"
)

type recorder struct {
	mu      sync.Mutex
	created []plugin.NoteEvent
	deleted [][]string
}

func (r *recorder) reg() plugin.NoteEventsRegistration {
	return plugin.NoteEventsRegistration{
		Created: func(_ context.Context, n plugin.NoteEvent) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.created = append(r.created, n)
			return nil
		},
		Deleted: func(_ context.Context, ids []string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.deleted = append(r.deleted, ids)
			return nil
		},
	}
}

func strPtr(s string) *string { return &s }

func wait(t *testing.T, g *bgwork.Group) {
	t.Helper()
	require.Zero(t, g.Stop(context.Background()))
}

func TestRegistryTellsPluginsAboutLocalNotes(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	var rec recorder
	require.NoError(t, r.Add("x-mirror", rec.reg()))

	r.OnNoteCreated(&model.Note{ID: "n1", UserID: "u1", Text: strPtr("見て https://x.com/a/status/1"), Visibility: model.NoteVisibilityHome, LocalOnly: true, RenoteID: strPtr("n0")})
	r.OnNoteDeleted(&model.Note{ID: "n1", UserID: "u1"})
	wait(t, g)

	require.Len(t, rec.created, 1)
	assert.Equal(t, plugin.NoteEvent{ID: "n1", UserID: "u1", Text: "見て https://x.com/a/status/1", Visibility: "home", LocalOnly: true, RenoteID: "n0"}, rec.created[0])
	assert.Equal(t, [][]string{{"n1"}}, rec.deleted)
}

// リモートのノートは知らせない。本文の無いノートは空の本文で知らせる。
func TestRegistrySkipsRemoteNotes(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	var rec recorder
	require.NoError(t, r.Add("p", rec.reg()))

	r.OnNoteCreated(&model.Note{ID: "r1", UserHost: strPtr("remote.example")})
	r.OnNoteDeleted(&model.Note{ID: "r1", UserHost: strPtr("remote.example")})
	r.OnNoteCreated(&model.Note{ID: "n2", UserID: "u1", Visibility: model.NoteVisibilityPublic})
	r.OnNoteCreated(nil)
	r.OnNoteDeleted(nil)
	wait(t, g)

	require.Len(t, rec.created, 1)
	assert.Equal(t, "n2", rec.created[0].ID)
	assert.Empty(t, rec.created[0].Text)
	assert.Empty(t, rec.deleted)
}

func TestRegistryRejectsDuplicatePluginsAndSkipsNilCallbacks(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	require.NoError(t, r.Add("p", plugin.NoteEventsRegistration{}))
	require.Error(t, r.Add("p", plugin.NoteEventsRegistration{}))
	r.OnNoteCreated(&model.Note{ID: "n1"})
	r.OnNoteDeleted(&model.Note{ID: "n1"})
	wait(t, g)
	assert.Zero(t, g.Running())
}

// 失敗も panic も、他のプラグインへの知らせを止めない。
func TestRegistryIsolatesFailingPlugins(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	require.NoError(t, r.Add("a-panics", plugin.NoteEventsRegistration{Created: func(context.Context, plugin.NoteEvent) error { panic("boom") }}))
	require.NoError(t, r.Add("b-fails", plugin.NoteEventsRegistration{Created: func(context.Context, plugin.NoteEvent) error { return errors.New("no") }}))
	var rec recorder
	require.NoError(t, r.Add("c-ok", rec.reg()))
	r.OnNoteCreated(&model.Note{ID: "n1"})
	wait(t, g)
	assert.Len(t, rec.created, 1)
	assert.Zero(t, r.running.Load())
}

// 止まっているプラグインのために goroutine を積み上げない。上限を超えた分は捨てる。
func TestRegistryDropsCallsBeyondTheLimit(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	require.NoError(t, r.Add("stuck", plugin.NoteEventsRegistration{Created: func(ctx context.Context, _ plugin.NoteEvent) error {
		mu.Lock()
		calls++
		mu.Unlock()
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}}))
	for range MaxRunning + 5 {
		r.OnNoteCreated(&model.Note{ID: "n"})
	}
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return calls == MaxRunning }, 5*time.Second, 10*time.Millisecond)
	assert.EqualValues(t, MaxRunning, r.running.Load())
	close(release)
	wait(t, g)
	assert.Equal(t, MaxRunning, calls)
	assert.Zero(t, r.running.Load())
}

// 止まった世代のグループでは走らせない(数も残さない)。
func TestRegistryAfterStop(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	var rec recorder
	require.NoError(t, r.Add("p", rec.reg()))
	wait(t, g)
	r.OnNoteCreated(&model.Note{ID: "n1"})
	assert.Empty(t, rec.created)
	assert.Zero(t, r.running.Load())
}

// 同じノートの Deleted は、まだ走っている Created が終わってから呼ぶ。別の
// goroutine で走るので、待たないと作成の記録が削除の後に入って残る。
func TestRegistryDeletesAfterTheCreationFinished(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	release := make(chan struct{})
	var mu sync.Mutex
	var order []string
	note := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, s)
	}
	require.NoError(t, r.Add("p", plugin.NoteEventsRegistration{
		Created: func(_ context.Context, n plugin.NoteEvent) error {
			if n.ID == "slow" {
				<-release
			}
			note("created " + n.ID)
			return nil
		},
		Deleted: func(_ context.Context, ids []string) error {
			note("deleted " + ids[0])
			return nil
		},
	}))
	r.OnNoteCreated(&model.Note{ID: "slow"})
	r.OnNoteDeleted(&model.Note{ID: "slow"})
	// ほかのノートの削除は待たない。
	r.OnNoteDeleted(&model.Note{ID: "other"})
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(order) == 1 }, 5*time.Second, 10*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	assert.Equal(t, []string{"deleted other"}, order)
	mu.Unlock()
	close(release)
	wait(t, g)
	assert.Equal(t, []string{"deleted other", "created slow", "deleted slow"}, order)
	assert.Empty(t, r.creating)
}

// 待っている間に止められたら、削除は呼ばずに終わる。
func TestRegistryDeleteWaitingForCreationStopsWithTheGeneration(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	var deleted atomic.Int64
	require.NoError(t, r.Add("p", plugin.NoteEventsRegistration{
		Created: func(ctx context.Context, _ plugin.NoteEvent) error {
			<-ctx.Done()
			return ctx.Err()
		},
		Deleted: func(context.Context, []string) error {
			deleted.Add(1)
			return nil
		},
	}))
	r.OnNoteCreated(&model.Note{ID: "n1"})
	r.OnNoteDeleted(&model.Note{ID: "n1"})
	wait(t, g)
	// Created が止められて終われば、そのあと Deleted が呼ばれうる。どちらでも、残らずに終わる。
	assert.LessOrEqual(t, deleted.Load(), int64(1))
	assert.Zero(t, r.running.Load())
	assert.Empty(t, r.creating)
}

// 保存してから作成の知らせを出すまでの間に消されたノートは、遅れて来た作成の
// 知らせを捨てる (削除の知らせが先に済んでいるので、記録が残ってしまう)。
func TestRegistryDropsCreationOfANoteAlreadyDeleted(t *testing.T) {
	g := bgwork.New()
	r := New(g)
	var rec recorder
	require.NoError(t, r.Add("p", rec.reg()))
	r.OnNoteDeleted(&model.Note{ID: "n1"})
	r.OnNoteCreated(&model.Note{ID: "n1"})
	r.OnNoteCreated(&model.Note{ID: "n2"})
	wait(t, g)
	require.Len(t, rec.created, 1)
	assert.Equal(t, "n2", rec.created[0].ID)
	assert.Equal(t, [][]string{{"n1"}}, rec.deleted)

	// 覚えておくのは一定の時間と数まで。
	now := time.Now()
	r.deletedAt["old"] = now.Add(-DeletedMemory - time.Second)
	_, ok := r.beginCreating("old", nil, now)
	assert.True(t, ok, "a note deleted long ago is forgotten")
	_, ok = r.beginCreating("n1", nil, now)
	assert.False(t, ok)
	for i := range MaxDeletedRemembered + 5 {
		r.beginDeleting(fmt.Sprintf("m%d", i), nil, now)
	}
	assert.LessOrEqual(t, len(r.deletedAt), MaxDeletedRemembered)
	_, ok = r.beginCreating(fmt.Sprintf("m%d", MaxDeletedRemembered+4), nil, now)
	assert.False(t, ok)
}

func TestNilRegistry(t *testing.T) {
	var r *Registry
	r.OnNoteCreated(&model.Note{ID: "n1"})
	r.OnNoteDeleted(&model.Note{ID: "n1"})
}
