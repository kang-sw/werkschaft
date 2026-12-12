package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestInProcessLockImageIdentity(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "original")
	copyPath := filepath.Join(dir, "copy")
	if err := os.WriteFile(original, []byte("same build"), 0700); err != nil {
		t.Fatal(err)
	}
	info, hash, err := hashHolderLockImage(original)
	if err != nil {
		t.Fatal(err)
	}
	s := &holderLockStarter{own: info, hash: hash}
	if !s.matches(original) {
		t.Fatal("same file refused")
	}
	if err := os.WriteFile(copyPath, []byte("same build"), 0700); err != nil {
		t.Fatal(err)
	}
	if !s.matches(copyPath) || !s.matches(copyPath) {
		t.Fatal("same build copy refused")
	}
	// Replacement preserves size and mtime, but changes the OS file identity.
	cached, err := os.Stat(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(dir, "replacement")
	if err := os.WriteFile(replacement, []byte("other bits"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, cached.ModTime(), cached.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(copyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, copyPath); err != nil {
		t.Fatal(err)
	}
	if s.matches(copyPath) {
		t.Fatal("cached match survived identity replacement")
	}
	if s.matches("original") || s.matches(dir) || s.matches(filepath.Join(dir, "missing")) {
		t.Fatal("uncertain identity accepted")
	}
	for i := 0; i < 32; i++ {
		name := filepath.Join(t.TempDir(), "image")
		if err := os.WriteFile(name, []byte("same build"), 0700); err != nil {
			t.Fatal(err)
		}
		if !s.matches(name) {
			t.Fatal("copy refused")
		}
	}
	if len(s.cache) > 16 {
		t.Fatal("unbounded cache")
	}
}

func TestInProcessLockStarterPredicate(t *testing.T) {
	s := newHolderLockStarter()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("native fallback")
	calls := 0
	s.native = wsholdergo.StartFunc(func(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) { calls++; return nil, sentinel })
	for _, spec := range []wsholdergo.SpawnSpec{
		{Mode: "pty", Argv: []string{exe, "lock", "--help"}},
		{Mode: "pipe", Argv: []string{exe, "version"}},
		{Mode: "pipe", Argv: []string{exe}},
		{Mode: "pipe", Argv: []string{filepath.Join(t.TempDir(), "missing"), "lock"}},
	} {
		if _, err := s.Start(context.Background(), spec); !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
	}
	if calls != 4 {
		t.Fatalf("native calls=%d", calls)
	}
	p, err := s.Start(context.Background(), wsholdergo.SpawnSpec{Mode: "pipe", Argv: []string{exe, "lock", "--help"}, Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if p.PID() != os.Getpid() {
		t.Fatal("not hosted")
	}
	var copies sync.WaitGroup
	copies.Add(2)
	go func() { defer copies.Done(); _, _ = io.Copy(io.Discard, p.Stdout()) }()
	go func() { defer copies.Done(); _, _ = io.Copy(io.Discard, p.Stderr()) }()
	done := make(chan struct{})
	var status wsholdergo.ExitStatus
	go func() { status = p.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "hosted help controller exits", done)
	// The CLI treats --help without a payload separator as usage (exit 2).
	if status.Code != 2 || status.Signal != "" {
		t.Fatalf("%+v", status)
	}
	if err := p.SignalTree("KILL"); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	copies.Wait()
}

func TestInProcessLockForceRegistration(t *testing.T) {
	var f lockForce
	calls := 0
	unregister := f.register(func() { calls++ })
	unregister()
	f.kill()
	if calls != 0 {
		t.Fatal("retired resource fenced")
	}
	f.register(func() { calls++ })()
	f.kill()
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}
