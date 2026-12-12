package wsstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCloneRootIndependentKeys(t *testing.T) {
	key := t.TempDir()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "resolver joined", done) })
	go func() {
		defer close(done)
		cloneRootID(key, func() (string, error) { close(entered); <-release; return "a", nil })
	}()
	wstestutil.WaitSignal(t, "first key entered", entered)
	other := make(chan struct{})
	go func() { defer close(other); cloneRootID(key+"-other", func() (string, error) { return "b", nil }) }()
	wstestutil.WaitSignal(t, "different key completed while first blocked", other)
	// A warm hit must also complete while the unrelated miss remains blocked.
	if got, err := cloneRootID(key+"-other", func() (string, error) { t.Error("warm resolver called"); return "", nil }); got != "b" || err != nil {
		t.Fatalf("warm = %q, %v", got, err)
	}
}

func TestCloneRootCoalescesAndRetries(t *testing.T) {
	for _, mode := range []string{"success", "error", "panic"} {
		t.Run(mode, func(t *testing.T) {
			key := t.TempDir()
			entered, release, ownerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "owner joined", ownerDone) })
			wantErr := errors.New("fixture failure")
			go func() {
				defer close(ownerDone)
				defer func() {
					if r := recover(); r != nil && mode != "panic" {
						panic(r)
					}
				}()
				cloneRootID(key, func() (string, error) {
					close(entered)
					<-release
					if mode == "panic" {
						panic("fixture")
					}
					if mode == "error" {
						return "", wantErr
					}
					return "identity", nil
				})
			}()
			wstestutil.WaitSignal(t, "owner entered", entered)
			const n = 8
			var wg sync.WaitGroup
			wg.Add(n)
			for i := 0; i < n; i++ {
				go func() {
					defer wg.Done()
					id, err := cloneRootID(key, func() (string, error) { t.Error("duplicate resolution"); return "", nil })
					if mode == "success" && (id != "identity" || err != nil) {
						t.Errorf("result = %q, %v", id, err)
					}
					if mode != "success" && err == nil {
						t.Error("missing failure")
					}
				}()
			}
			joined := make(chan struct{})
			go func() { wg.Wait(); close(joined) }()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "waiters joined", joined) })
			wstestutil.Wait(t, "all callers waiting on same flight", func() (bool, string) {
				cloneRoots.Lock()
				defer cloneRoots.Unlock()
				f := cloneRoots.inflight[key]
				return f != nil && f.waiters == n, "waiting for flight enrollment"
			})
			unblock()
			wstestutil.WaitSignal(t, "waiters completed", joined)
			wstestutil.WaitSignal(t, "owner completed", ownerDone)
			got, err := cloneRootID(key, func() (string, error) { return "retry", nil })
			want := "retry"
			if mode == "success" {
				want = "identity"
			}
			if got != want || err != nil {
				t.Fatalf("retry = %q, %v", got, err)
			}
		})
	}
}

func TestGitCommandDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX blocking git fixture")
	}
	bin := t.TempDir()
	// This child deliberately stays alive until CommandContext kills it.
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec /bin/sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	old := gitCommandTimeout
	gitCommandTimeout = 100 * time.Millisecond
	t.Cleanup(func() { gitCommandTimeout = old })
	done := make(chan struct{})
	var err error
	go func() { defer close(done); _, err = git([]string{"PATH=" + bin}, bin, "fixture") }()
	wstestutil.WaitSignal(t, "git deadline cancellation and reaping", done)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("git error = %v", err)
	}
}
