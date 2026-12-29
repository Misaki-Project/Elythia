package xmirror

import (
	"sync"
	"time"
)

// relayGate bounds a relay: how many run at once in total and per user, and how
// many one user starts per minute (#95, #155)。
type relayGate struct {
	mu        sync.Mutex
	running   int
	maxActive int
	// perUser keeps one user from taking every place (1人の先読みで、ほかの人の
	// 再生を止めない)。
	perUser   int
	perMinute int
	active    map[string]int
	started   map[string][]time.Time
	swept     time.Time
}

func newRelayGate(maxActive, perUser, perMinute int) *relayGate {
	return &relayGate{maxActive: maxActive, perUser: perUser, perMinute: perMinute, active: map[string]int{}, started: map[string][]time.Time{}}
}

// sweep forgets the users who started nothing for a minute, so that the map
// does not grow with everyone who ever played a video.
func (g *relayGate) sweep(now time.Time) {
	if now.Sub(g.swept) < time.Minute {
		return
	}
	g.swept = now
	for user, at := range g.started {
		if now.Sub(at[len(at)-1]) >= time.Minute {
			delete(g.started, user)
		}
	}
}

// acquire admits one relay for the user, or refuses it. 許したときは、終わったら
// release を呼ぶ。
func (g *relayGate) acquire(user string, now time.Time) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sweep(now)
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
	if g.running >= g.maxActive || g.active[user] >= g.perUser || len(recent) >= g.perMinute {
		return nil, false
	}
	g.running++
	g.active[user]++
	g.started[user] = append(recent, now)
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.running--
			if g.active[user]--; g.active[user] <= 0 {
				delete(g.active, user)
			}
		})
	}, true
}
