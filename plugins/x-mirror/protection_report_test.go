package xmirror

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestProtectionIsReportedToThePreview(t *testing.T) {
	api := &fakeAPI{grants: -1}
	p, s := newTestPoller(t, newFakeX(), api)
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	save := func(handle string, protected bool) {
		t.Helper()
		if err := p.saveFetchedProfile(ctx, profile{ID: xid(handle), ScreenName: handle, Name: handle, Protected: protected}, now); err != nil {
			t.Fatal(err)
		}
	}
	// told returns what was reported since the last call.
	told := func() string {
		out := ""
		for _, a := range api.protection {
			out += fmt.Sprintf("%v=%v ", a["xUserId"], a["protected"])
		}
		api.protection = nil
		return out
	}
	save("alice", true)
	if got := told(); got != xid("alice")+"=true " {
		t.Fatalf("protected = %q", got)
	}
	// 変わらなければ知らせない。
	save("alice", true)
	if got := told(); got != "" {
		t.Fatalf("unchanged = %q", got)
	}
	// 届かなければ保存は続け、次に送り直す。
	api.lendErr = errors.New("preview disabled")
	save("alice", false)
	save("bob", true)
	if got := told(); got != "" {
		t.Fatalf("unreachable = %q", got)
	}
	if stored, err := s.Profile(ctx, xid("bob")); err != nil || stored == nil || !stored.Protected {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	api.lendErr = nil
	p.reportProtection(ctx)
	if got := told(); got != xid("bob")+"=true "+xid("alice")+"=false " {
		t.Fatalf("sent again = %q", got)
	}
	p.reportProtection(ctx)
	if got := told(); got != "" {
		t.Fatalf("sent twice = %q", got)
	}
	// 知らせているあいだに変わった分は、知らせた値だけを覚えるので、次に送る。
	if err := s.MarkProtectionReported(ctx, []accountProtection{{XUserID: xid("alice"), Protected: true}}); err != nil {
		t.Fatal(err)
	}
	p.reportProtection(ctx)
	if got := told(); got != xid("alice")+"=false " {
		t.Fatalf("after a race = %q", got)
	}
}

func TestThePollJobReportsWhatWasMissedEvenWithoutFetching(t *testing.T) {
	e := newRouteEnv(t, map[string]any{})
	locked := &profile{ID: xid("alice"), ScreenName: "alice", Name: "alice", Protected: true}
	if err := e.store.SaveProfile(context.Background(), xid("alice"), "alice", locked, "ok", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.h.Jobs(Plugin).Handlers["poll"](context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(e.api.protection) != 1 || e.api.protection[0]["protected"] != true {
		t.Fatalf("reported = %v", e.api.protection)
	}
}
