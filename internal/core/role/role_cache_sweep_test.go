package role

import (
	"testing"
	"time"
)

func TestPruneExpiredRoles(t *testing.T) {
	now := time.Now()
	s := &Service{userRoleCache: map[string]*roleCacheEntry{
		"old": {expiresAt: now}, "live": {expiresAt: now.Add(time.Second)},
	}}
	s.pruneExpiredRolesLocked(now)
	if s.userRoleCache["old"] != nil || s.userRoleCache["live"] == nil {
		t.Fatalf("期限の切れたものだけを消す: %v", s.userRoleCache)
	}
	// 次の期間までは掃かない。
	s.pruneExpiredRolesLocked(now.Add(2 * time.Second))
	if s.userRoleCache["live"] == nil {
		t.Fatal("掃いた直後にもう一度掃いた")
	}
	s.pruneExpiredRolesLocked(now.Add(roleCacheTTL))
	if len(s.userRoleCache) != 0 {
		t.Fatal("次の期間に掃かなかった")
	}
}
