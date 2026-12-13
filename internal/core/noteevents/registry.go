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
}

// New returns an empty registry whose calls run in g (the group of the
// server generation, so stopping the generation waits for them).
func New(g *bgwork.Group) *Registry {
	return &Registry{group: g}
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
//
// 作成と削除の知らせは別々に走るので、順序は保証しない。作成の直後に消された
// ノートが記録に残ることはありうるので、プラグインは読むときに確かめる。
func (r *Registry) OnNoteCreated(n *model.Note) {
	if n == nil || n.UserHost != nil {
		return
	}
	ev := plugin.NoteEvent{ID: n.ID, UserID: n.UserID, Visibility: string(n.Visibility), LocalOnly: n.LocalOnly}
	if n.Text != nil {
		ev.Text = *n.Text
	}
	if n.RenoteID != nil {
		ev.RenoteID = *n.RenoteID
	}
	for _, p := range r.snapshot() {
		if created := p.reg.Created; created != nil {
			r.run(p.name, "created", func(ctx context.Context) error { return created(ctx, ev) })
		}
	}
}

// OnNoteDeleted tells the plugins that a local note was deleted
// (note.DeleteService のフック)。
func (r *Registry) OnNoteDeleted(n *model.Note) {
	if n == nil || n.UserHost != nil {
		return
	}
	ids := []string{n.ID}
	for _, p := range r.snapshot() {
		if deleted := p.reg.Deleted; deleted != nil {
			r.run(p.name, "deleted", func(ctx context.Context) error { return deleted(ctx, ids) })
		}
	}
}

// run calls the plugin in the background.
func (r *Registry) run(name, kind string, call func(context.Context) error) {
	if r.running.Add(1) > MaxRunning {
		r.running.Add(-1)
		slog.Warn("note events: too many calls running; dropping this one", "plugin", name, "event", kind, "limit", MaxRunning)
		return
	}
	started := r.group.GoAs("note events "+kind, func(ctx context.Context) {
		defer r.running.Add(-1)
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
	}
}
