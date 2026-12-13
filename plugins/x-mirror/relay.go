package xmirror

import (
	"sync"
	"time"
)

// relayGate bounds a relay: how many run at once, and how many one user starts
// per minute (#95)。
type relayGate struct {
	mu        sync.Mutex
	running   int
	maxActive int
	perMinute int
	started   map[string][]time.Time
}

func newRelayGate(maxActive, perMinute int) *relayGate {
	return &relayGate{maxActive: maxActive, perMinute: perMinute, started: map[string][]time.Time{}}
}

// acquire admits one relay for the user, or refuses it. 許したときは、終わったら
// release を呼ぶ。
func (g *relayGate) acquire(user string, now time.Time) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recent := g.started[user][:0]
	for _, at := range g.started[user] {
		if now.Sub(at) < time.Minute {
			recent = append(recent, at)
		}
	}
	if len(recent) == 0 {
		delete(g.started, user)
	} else {
		g.started[user] = recent
	}
	if g.running >= g.maxActive || len(recent) >= g.perMinute {
		return nil, false
	}
	g.running++
	g.started[user] = append(recent, now)
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			g.running--
			g.mu.Unlock()
		})
	}, true
}
