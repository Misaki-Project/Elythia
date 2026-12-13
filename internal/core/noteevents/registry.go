// Package noteevents tells plugins about local notes being created and
// deleted (plugin.NoteEventsRegistration, #93).
package noteevents

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elythia-network/elythia/internal/bgwork"
	"github.com/elythia-network/elythia/internal/model"
	"github.com/elythia-network/elythia/plugin"
)

// MaxRunning bounds the calls running in the background at once. 超えた分は
// 走らせずに捨てる。止まっているプラグインのために、goroutine が積み上がらない
// ようにするため (知らせが届かないことはありうる、が契約)。
const MaxRunning = 64

// CallTimeout bounds one call to a plugin.
const CallTimeout = 30 * time.Second

type entry struct {
	name string
	reg  plugin.NoteEventsRegistration
}

// Registry holds the plugins that asked for note events.
type Registry struct {
	mu      sync.RWMutex
	plugins []entry
	group   *bgwork.Group
	running atomic.Int64

	// creating holds the Created calls still running, by plugin and note.
	// 同じノートの Deleted は、その Created が終わってから呼ぶ。別々の goroutine で
	// 走るので、待たないと作成の記録が削除の後に入り、消えたノートが残る。
	pendingMu sync.Mutex
	creating  map[string]chan struct{}
	// deletedAt holds the notes deleted lately. ノートを保存してから作成の知らせを
	// 出すまでの間に消されると、削除の知らせが先に済んでしまう。遅れて来た作成の
	// 知らせは、ここで捨てる。ノートの ID は使い回されないので、取り違えない。
	deletedAt map[string]time.Time
}

// DeletedMemory is how long a deleted note is remembered to drop its late
// Created event. MaxDeletedRemembered bounds how many are remembered.
const (
	DeletedMemory        = 10 * time.Minute
	MaxDeletedRemembered = 10000
)

// New returns an empty registry whose calls run in g (the group of the
// server generation, so stopping the generation waits for them).
func New(g *bgwork.Group) *Registry {
	return &Registry{group: g, creating: map[string]chan struct{}{}, deletedAt: map[string]time.Time{}}
}

func pendingKey(plugin, noteID string) string { return plugin + "\x00" + noteID }

// beginCreating registers the Created calls of a note, unless the note was
// deleted lately. 削除の確かめと登録を同じロックの中で行う。間に削除が入ると、
// 削除の知らせが待たずに済んでしまうため。
func (r *Registry) beginCreating(id string, plugins []string, now time.Time) (map[string]chan struct{}, bool) {
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	if at, ok := r.deletedAt[id]; ok && now.Sub(at) <= DeletedMemory {
		return nil, false
	}
	dones := make(map[string]chan struct{}, len(plugins))
	for _, name := range plugins {
		done := make(chan struct{})
		r.creating[pendingKey(name, id)] = done
		dones[name] = done
	}
	return dones, true
}

func (r *Registry) finishCreating(key string, done chan struct{}) {
	r.pendingMu.Lock()
	if r.creating[key] == done {
		delete(r.creating, key)
	}
	r.pendingMu.Unlock()
	close(done)
}

// beginDeleting records a deleted note and returns the Created calls of it
// still running, by plugin. 記録と取り出しを同じロックの中で行う。
func (r *Registry) beginDeleting(id string, plugins []string, now time.Time) map[string]chan struct{} {
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	if len(r.deletedAt) >= MaxDeletedRemembered {
		for k, at := range r.deletedAt {
			if now.Sub(at) > DeletedMemory {
				delete(r.deletedAt, k)
			}
		}
		// それでも多ければ、どれかを忘れる (遅れた作成の知らせを捨てられないだけ)。
		for k := range r.deletedAt {
			if len(r.deletedAt) < MaxDeletedRemembered {
				break
			}
			delete(r.deletedAt, k)
		}
	}
	r.deletedAt[id] = now
	waits := map[string]chan struct{}{}
	for _, name := range plugins {
		if done, ok := r.creating[pendingKey(name, id)]; ok {
			waits[name] = done
		}
	}
	return waits
}

// Add registers a plugin. 同じ名前を2度は登録しない。
func (r *Registry) Add(name string, reg plugin.NoteEventsRegistration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.plugins {
		if p.name == name {
			return fmt.Errorf("note events: plugin %q is already registered", name)
		}
	}
	r.plugins = append(r.plugins, entry{name: name, reg: reg})
	return nil
}

func (r *Registry) snapshot() []entry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]entry(nil), r.plugins...)
}

// OnNoteCreated tells the plugins about a local note (note.CreateService の
// フック)。リモートのノートは知らせない。
func (r *Registry) OnNoteCreated(n *model.Note) {
	if n == nil || n.UserHost != nil {
		return
	}
	var names []string
	var calls []entry
	for _, p := range r.snapshot() {
		if p.reg.Created != nil {
			names = append(names, p.name)
			calls = append(calls, p)
		}
	}
	if len(calls) == 0 {
		return
	}
	dones, ok := r.beginCreating(n.ID, names, time.Now())
	if !ok {
		return // 知らせる前に消された
	}
	ev := plugin.NoteEvent{ID: n.ID, UserID: n.UserID, Visibility: string(n.Visibility), LocalOnly: n.LocalOnly}
	if n.Text != nil {
		ev.Text = *n.Text
	}
	if n.RenoteID != nil {
		ev.RenoteID = *n.RenoteID
	}
	for _, p := range calls {
		created := p.reg.Created
		key, done := pendingKey(p.name, ev.ID), dones[p.name]
		r.run(p.name, "created", func(ctx context.Context) error { return created(ctx, ev) }, func() { r.finishCreating(key, done) })
	}
}

// OnNoteDeleted tells the plugins that a local note was deleted
// (note.DeleteService のフック)。
func (r *Registry) OnNoteDeleted(n *model.Note) {
	if n == nil || n.UserHost != nil {
		return
	}
	ids := []string{n.ID}
	plugins := r.snapshot()
	if len(plugins) == 0 {
		return
	}
	names := make([]string, 0, len(plugins))
	for _, p := range plugins {
		names = append(names, p.name)
	}
	waits := r.beginDeleting(n.ID, names, time.Now())
	for _, p := range plugins {
		if p.reg.Deleted == nil {
			continue
		}
		deleted := p.reg.Deleted
		creating := waits[p.name]
		r.run(p.name, "deleted", func(ctx context.Context) error {
			if creating != nil {
				select {
				case <-creating:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return deleted(ctx, ids)
		}, nil)
	}
}

// run calls the plugin in the background. after は呼び終えたとき (走らせずに
// 捨てたときも) に呼ぶ。
func (r *Registry) run(name, kind string, call func(context.Context) error, after func()) {
	if after == nil {
		after = func() {}
	}
	if r.running.Add(1) > MaxRunning {
		r.running.Add(-1)
		after()
		slog.Warn("note events: too many calls running; dropping this one", "plugin", name, "event", kind, "limit", MaxRunning)
		return
	}
	started := r.group.GoAs("note events "+kind, func(ctx context.Context) {
		defer r.running.Add(-1)
		defer after()
		ctx, cancel := context.WithTimeout(ctx, CallTimeout)
		defer cancel()
		defer func() {
			if v := recover(); v != nil {
				slog.Error("note events: plugin panicked", "plugin", name, "event", kind, "panic", v)
			}
		}()
		if err := call(ctx); err != nil {
			slog.Warn("note events: plugin failed", "plugin", name, "event", kind, "error", err)
		}
	})
	if !started {
		r.running.Add(-1)
		after()
	}
}
