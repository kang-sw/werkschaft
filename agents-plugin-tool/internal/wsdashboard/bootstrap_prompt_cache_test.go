package wsdashboard

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBootstrapRepoKeyCacheBoundaries(t *testing.T) {
	now := time.Unix(1000, 0)
	calls := 0
	b := &bootstrapPrompt{
		now: func() time.Time { return now },
		repoKeyFor: func(reg Registration, top string) string {
			calls++
			return fmt.Sprintf("%s:%s:%d", reg.GitCommonDir, top, calls)
		},
	}
	reg := Registration{Project: "/project", GitCommonDir: "/repo/.git"}
	top, badgeAt := "/project", int64(10)
	key := b.repoKey(reg, top, badgeAt, false)
	for i := 0; i < 100; i++ {
		if got := b.repoKey(reg, top, badgeAt, false); got != key {
			t.Fatalf("warm identity = %q, want %q", got, key)
		}
	}
	if calls != 1 {
		t.Fatalf("warm requests resolved repository identity %d times, want 1", calls)
	}
	for _, tc := range []struct {
		name   string
		change func()
		fresh  bool
	}{
		{name: "fresh", fresh: true},
		{name: "badge", change: func() { badgeAt++ }},
		{name: "top", change: func() { top = "/moved" }},
		{name: "common directory", change: func() { reg.GitCommonDir = "/other/.git" }},
		{name: "TTL", change: func() { now = now.Add(bootstrapCacheTTL) }},
		{name: "invalidate", change: func() { b.invalidate(reg.Project) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls
			if tc.change != nil {
				tc.change()
			}
			got := b.repoKey(reg, top, badgeAt, tc.fresh)
			if calls != before+1 || got == key {
				t.Fatalf("refresh: calls %d -> %d; key %q -> %q", before, calls, key, got)
			}
			if again := b.repoKey(reg, top, badgeAt, false); calls != before+1 || again != got {
				t.Fatalf("refreshed identity was not reused: %q, calls %d", again, calls)
			}
			key = got
		})
	}
	other := reg
	other.Project = "/another-project"
	before := calls
	if got := b.repoKey(other, top, badgeAt, false); calls != before+1 || got == key {
		t.Fatalf("roots shared a cached identity: %q, calls %d", got, calls)
	}
}

func TestBootstrapRepoKeyInvalidatedInflight(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var calls atomic.Int32
	b := &bootstrapPrompt{
		repoKeyFor: func(Registration, string) string {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
				return "old"
			}
			return "new"
		},
	}
	reg := Registration{Project: "/project", GitCommonDir: "/repo/.git"}
	var got string
	go func() {
		defer close(done)
		got = b.repoKey(reg, reg.Project, 10, false)
	}()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "identity resolver completion", done)
	})
	wstestutil.WaitSignal(t, "identity resolver entered", entered)
	// invalidate takes the same mutex the resolver's publication uses.
	b.invalidate(reg.Project)
	unblock()
	wstestutil.WaitSignal(t, "invalidated identity returned", done)
	if got != "old" {
		t.Fatalf("in-flight request = %q, want old", got)
	}
	if got := b.repoKey(reg, reg.Project, 10, false); got != "new" || calls.Load() != 2 {
		t.Fatalf("invalidated resolution was reused: %q, calls %d", got, calls.Load())
	}
	for i := 0; i < 100; i++ {
		if b.repoKey(reg, reg.Project, 10, false) != "new" {
			t.Fatal("current identity changed")
		}
	}
	if calls.Load() != 2 {
		t.Fatal("current identity was not cached")
	}
}

func TestBootstrapRepoKeyCachePreservesCanonicalIdentity(t *testing.T) {
	top := t.TempDir()
	reg := Registration{Project: top, GitCommonDir: filepath.Join(top, ".git")}
	b := &bootstrapPrompt{}
	for _, common := range []string{reg.GitCommonDir, ".git", ""} {
		reg.GitCommonDir = common
		want := bootstrapRepoKey(reg, top)
		for _, fresh := range []bool{false, false, true, false} {
			if got := b.repoKey(reg, top, 10, fresh); got != want {
				t.Fatalf("common %q fresh %t = %q, want %q", common, fresh, got, want)
			}
		}
	}
}
