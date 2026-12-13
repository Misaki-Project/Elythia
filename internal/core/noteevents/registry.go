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

func (r *Registry) startCreating(key string) chan struct{} {
	done := make(chan struct{})
	r.pendingMu.Lock()
	r.creating[key] = done
	r.pendingMu.Unlock()
	return done
}

func (r *Registry) finishCreating(key string, done chan struct{}) {
	r.pendingMu.Lock()
	if r.creating[key] == done {
		delete(r.creating, key)
	}
	r.pendingMu.Unlock()
	close(done)
}

// rememberDeleted records a deleted note, forgetting the old ones.
func (r *Registry) rememberDeleted(id string, now time.Time) {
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
}

func (r *Registry) deletedLately(id string, now time.Time) bool {
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	at, ok := r.deletedAt[id]
	return ok && now.Sub(at) <= DeletedMemory
}

func (r *Registry) creatingFor(key string) chan struct{} {
	r.pendingMu.Lock()
	defer r.pendingMu.Unlock()
	return r.creating[key]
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
	plugins := r.snapshot()
	if len(plugins) == 0 || r.deletedLately(n.ID, time.Now()) {
		return // 知らせる先が無いか、知らせる前に消された
	}
	ev := plugin.NoteEvent{ID: n.ID, UserID: n.UserID, Visibility: string(n.Visibility), LocalOnly: n.LocalOnly}
	if n.Text != nil {
		ev.Text = *n.Text
	}
	if n.RenoteID != nil {
		ev.RenoteID = *n.RenoteID
	}
	for _, p := range plugins {
		if p.reg.Created == nil {
			continue
		}
		created := p.reg.Created
		key := pendingKey(p.name, ev.ID)
		done := r.startCreating(key)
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
	if len(plugins) > 0 {
		r.rememberDeleted(n.ID, time.Now())
	}
	for _, p := range plugins {
		if p.reg.Deleted == nil {
			continue
		}
		deleted := p.reg.Deleted
		creating := r.creatingFor(pendingKey(p.name, n.ID))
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
