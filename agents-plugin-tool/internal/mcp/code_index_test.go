package mcp

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
)

// codeIndexOpen reports whether m still serves: a disabled search touches no
// store, so it only observes Close.
func codeIndexOpen(t *testing.T, m *wscodeindex.Manager) bool {
	t.Helper()
	_, err := m.Search(context.Background(), wscodeindex.Options{Disabled: true}, wscodeindex.Query{Pattern: "x"})
	if err != nil && !errors.Is(err, wscodeindex.ErrClosed) {
		t.Fatalf("disabled search: %v", err)
	}
	return err == nil
}

func codeIndexOwned(s *Server) bool {
	s.codeIndexMu.Lock()
	defer s.codeIndexMu.Unlock()
	return s.codeIndexOwned
}

func TestCodeIndexInjectedManagerSharedByHostedServers(t *testing.T) {
	m := wscodeindex.NewManager()
	t.Cleanup(func() { _ = m.Close() })
	root := t.TempDir()
	first := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Live: rationaleNoSlotHost{}, CodeIndex: m})
	closeFirst := sync.OnceFunc(first.Close)
	t.Cleanup(closeFirst)
	second := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Live: rationaleNoSlotHost{}, CodeIndex: m})
	t.Cleanup(second.Close)

	if first.codeIndexManager() != m || second.codeIndexManager() != m {
		t.Fatal("hosted servers did not resolve the injected manager")
	}
	if codeIndexOwned(first) || codeIndexOwned(second) {
		t.Fatal("a server claimed ownership of the injected manager")
	}
	closeFirst()
	if !codeIndexOpen(t, m) {
		t.Fatal("a sibling server's Close closed the daemon-owned manager")
	}
	if second.codeIndexManager() != m {
		t.Fatal("sibling Close dropped the injected manager")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if codeIndexOpen(t, m) {
		t.Fatal("owner Close left the manager serving")
	}
}

func TestCodeIndexStandaloneOwnsLazilyAndCloses(t *testing.T) {
	s := NewServer(t.TempDir(), "test")
	closeServer := sync.OnceFunc(s.Close)
	t.Cleanup(closeServer)
	s.codeIndexMu.Lock()
	created := s.codeIndex != nil
	s.codeIndexMu.Unlock()
	if created {
		t.Fatal("standalone server created a code index manager before first use")
	}
	m := s.codeIndexManager()
	if m == nil || !codeIndexOwned(s) || s.codeIndexManager() != m {
		t.Fatalf("first use: manager %v owned %v, want one owned manager", m != nil, codeIndexOwned(s))
	}
	if !codeIndexOpen(t, m) {
		t.Fatal("owned manager does not serve")
	}
	closeServer()
	if codeIndexOpen(t, m) {
		t.Fatal("Server.Close left its owned manager open")
	}
	if s.codeIndexManager() != nil {
		t.Fatal("a closed server created another code index manager")
	}
}

func TestCodeIndexHostedWithoutInjectionUsesNone(t *testing.T) {
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Live: rationaleNoSlotHost{}})
	t.Cleanup(s.Close)
	if s.codeIndexManager() != nil {
		t.Fatal("daemon-hosted server without an injected manager created one")
	}
}
