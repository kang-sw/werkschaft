package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// testRecordReader is an in-memory AgentRecordReader for unit tests that build
// a Server without a live dashboard daemon.
type testRecordReader struct {
	mu      sync.RWMutex
	records map[string]wsagent.Record
}

func newTestRecordReader(recs ...wsagent.Record) *testRecordReader {
	r := &testRecordReader{records: make(map[string]wsagent.Record, len(recs))}
	for _, rec := range recs {
		r.records[rec.ReplyID] = rec
	}
	return r
}

func (r *testRecordReader) Set(rec wsagent.Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[rec.ReplyID] = rec
}

func (r *testRecordReader) Delete(replyID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.records, replyID)
}

func (r *testRecordReader) RecordByReplyID(replyID string) (wsagent.Record, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, ok := r.records[replyID]
	return rec, ok
}

func TestMetaClientFailsWhenDaemonUnavailable(t *testing.T) {
	cache := t.TempDir()
	cfg := t.TempDir()
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", cfg)
	initGit(t, root)

	s := NewServerWithOptions(ServerOptions{
		Root:    root,
		Version: "test",
	})
	defer s.Close()

	key, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.lookupAgentRecord(key)
	if err == nil {
		t.Fatal("expected daemon-unavailable error")
	}
	if !errors.Is(err, wsdashboard.ErrDaemonUnavailable) {
		t.Fatalf("expected ErrDaemonUnavailable, got %v", err)
	}
	msg := err.Error()
	wantCache := wstestutil.CanonicalPath(cache)
	for _, want := range []string{"dashboard daemon is unavailable", "ws-mcp daemon-start", wantCache, cfg} {
		if !strings.Contains(msg, want) {
			t.Errorf("unavailable error %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "recoverable") {
		t.Errorf("unavailable error %q should not carry legacy directStdio wording", msg)
	}
}

func TestMetaClientRecoversAfterExternalDaemonStarts(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := dashboardGitRoot(t)
	key, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	rec := wsagent.Record{
		ReplyID:   wsmailbox.ReplyID(key),
		WSKey:     key,
		Profile:   wsagent.SupportProfileClaude,
		Backend:   wsagent.BackendClaude,
		Root:      root,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := wsagent.WriteRecordForTest(dir, rec); err != nil {
		t.Fatal(err)
	}

	s := NewServerWithOptions(ServerOptions{
		Root:    root,
		Version: "test",
	})
	var daemon *wsdashboard.Daemon
	var runner *wsagent.Runner
	defer func() {
		s.Close()
		if daemon != nil {
			daemon.Close()
		}
		if runner != nil {
			runner.Close()
		}
	}()

	_, _, err = s.lookupAgentRecord(key)
	if err == nil {
		t.Fatal("expected daemon-unavailable error before external daemon starts")
	}
	if !errors.Is(err, wsdashboard.ErrDaemonUnavailable) {
		t.Fatalf("expected ErrDaemonUnavailable before start, got %v", err)
	}

	runner = wsagent.NewRunner(wsagent.Options{Dir: dir, Log: io.Discard})
	daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:    dir,
		Home:   root,
		Agents: runner,
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}

	got, ok, err := s.lookupAgentRecord(key)
	if err != nil || !ok {
		t.Fatalf("lookupAgentRecord after daemon start = %+v, %v, %v", got, ok, err)
	}
	if got.Profile != rec.Profile || got.Backend != rec.Backend || got.WSKey != key {
		t.Fatalf("got record = %+v, want profile=%s backend=%s", got, rec.Profile, rec.Backend)
	}
}

func TestMetaClientWithDaemonMetaErrors(t *testing.T) {
	t.Parallel()
	cache := wstestutil.CanonicalTempDir(t)
	cfg := wstestutil.CanonicalTempDir(t)
	root := t.TempDir()
	initGit(t, root)

	s := NewServerWithOptions(ServerOptions{
		Root:    root,
		Env:     []string{"WS_CACHE_HOME=" + cache, "WS_CONFIG_HOME=" + cfg},
		Version: "test",
	})
	defer s.Close()

	dir, err := wsdashboard.Dir(cache)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("preserves non-unavailable errors", func(t *testing.T) {
		sentinel := errors.New("daemon metadata /meta/agent-record: status 500")
		got := s.withDaemonMeta(dir, func() error {
			return sentinel
		})
		if !errors.Is(got, sentinel) {
			t.Fatalf("got %v, want %v", got, sentinel)
		}
		if errors.Is(got, wsdashboard.ErrDaemonUnavailable) {
			t.Fatalf("non-unavailable error %v unexpectedly matched ErrDaemonUnavailable", got)
		}
		if strings.Contains(got.Error(), "ws-mcp daemon-start") {
			t.Fatalf("non-unavailable error %q should not be wrapped as unavailable", got.Error())
		}
	})

	t.Run("formats ErrDaemonUnavailable with roots and cause", func(t *testing.T) {
		cause := fmt.Errorf("%w: missing endpoint", wsdashboard.ErrDaemonUnavailable)
		got := s.withDaemonMeta(dir, func() error {
			return cause
		})
		if !errors.Is(got, wsdashboard.ErrDaemonUnavailable) {
			t.Fatalf("expected ErrDaemonUnavailable, got %v", got)
		}
		wantCache := wstestutil.CanonicalPath(cache)
		for _, want := range []string{"dashboard daemon is unavailable", "ws-mcp daemon-start", wantCache, cfg, "missing endpoint"} {
			if !strings.Contains(got.Error(), want) {
				t.Errorf("unavailable error %q missing %q", got.Error(), want)
			}
		}
	})
}

func TestMetaClientHTTPRoundTripsOverVerifiedDaemon(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := dashboardGitRoot(t)

	leadKey, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	childKey, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	grandKey, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	peerKey, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, rec := range []wsagent.Record{
		{ReplyID: wsmailbox.ReplyID(leadKey), WSKey: leadKey, Root: root, CreatedAt: now, Backend: wsagent.BackendClaude, Profile: wsagent.LeadProfileClaude, Lead: true},
		{ReplyID: wsmailbox.ReplyID(childKey), WSKey: childKey, Root: root, CreatedAt: now, Backend: wsagent.BackendClaude, Profile: wsagent.AgentWorkerProfile(wsagent.BackendClaude),
			ResolvedDefinition: &wsagent.Profile{Backend: wsagent.BackendClaude, WSTools: []string{"tracker.query"}},
			Parent:             &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(leadKey)}},
		{ReplyID: wsmailbox.ReplyID(grandKey), WSKey: grandKey, Root: root, CreatedAt: now, Backend: wsagent.BackendClaude, Profile: wsagent.AgentWorkerProfile(wsagent.BackendClaude),
			Parent: &wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: wsmailbox.ReplyID(childKey)}},
		{ReplyID: wsmailbox.ReplyID(peerKey), WSKey: peerKey, Root: root, CreatedAt: now, Backend: wsagent.BackendClaude, Profile: wsagent.LeadProfileClaude, Lead: true},
	} {
		if err := wsagent.WriteRecordForTest(dir, rec); err != nil {
			t.Fatal(err)
		}
	}

	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Log: io.Discard})
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:    dir,
		Home:   root,
		Agents: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		daemon.Close()
		runner.Close()
	}()

	// Out-of-daemon server (no in-process agents or recordReader) talks to the
	// daemon over loopback /meta/* endpoints.
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
	defer s.Close()

	rec, ok, err := s.lookupAgentRecord(childKey)
	if err != nil || !ok {
		t.Fatalf("lookupAgentRecord(child) = %+v, %v, %v", rec, ok, err)
	}
	if rec.ResolvedDefinition == nil || len(rec.ResolvedDefinition.WSTools) != 1 || rec.ResolvedDefinition.WSTools[0] != "tracker.query" {
		t.Fatalf("ResolvedDefinition did not round-trip: %+v", rec.ResolvedDefinition)
	}
	if rec.Parent == nil || rec.Parent.ReplyID != wsmailbox.ReplyID(leadKey) {
		t.Fatalf("Parent did not round-trip: %+v", rec.Parent)
	}

	desc, err := s.lookupHostedDescendant(leadKey, grandKey)
	if err != nil || !desc {
		t.Fatalf("lookupHostedDescendant(lead, grand) = %v, %v; want true", desc, err)
	}
	desc, err = s.lookupHostedDescendant(leadKey, peerKey)
	if err != nil || desc {
		t.Fatalf("lookupHostedDescendant(lead, peer) = %v, %v; want false", desc, err)
	}

	has, err := s.lookupHasAgentRecord(dir, wsmailbox.ReplyID(leadKey))
	if err != nil || !has {
		t.Fatalf("lookupHasAgentRecord(lead) = %v, %v; want true", has, err)
	}
	has, err = s.lookupHasAgentRecord(dir, "absent99")
	if err != nil || has {
		t.Fatalf("lookupHasAgentRecord(absent) = %v, %v; want false", has, err)
	}

	if _, err := wsdashboard.RequestPruneRegistrations(context.Background(), nil, dir, wsdashboard.RegistryRetention); err != nil {
		t.Fatalf("RequestPruneRegistrations: %v", err)
	}
}

func TestServerMetaHTTPClientReusesTransportAndClosesIdle(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := dashboardGitRoot(t)

	// Closing a server that never called metaHTTPClient must be safe.
	unused := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
	unused.Close()

	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:  dir,
		Home: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
	c1 := s.metaHTTPClient()
	c2 := s.metaHTTPClient()
	if c1 != c2 {
		s.Close()
		t.Fatal("Server.metaHTTPClient did not reuse *http.Client across calls")
	}
	tr, ok := c1.Transport.(*http.Transport)
	if !ok || tr == nil {
		s.Close()
		t.Fatalf("expected *http.Transport, got %T", c1.Transport)
	}
	if tr != s.metaTransport {
		s.Close()
		t.Fatal("Server.metaHTTPClient transport does not match Server.metaTransport")
	}
	if tr.Proxy != nil {
		s.Close()
		t.Fatal("Server.metaHTTPClient transport must set Proxy: nil")
	}
	if tr.IdleConnTimeout <= 0 || tr.MaxIdleConnsPerHost <= 0 {
		s.Close()
		t.Fatalf("expected bounded idle pool on Server.metaTransport, got IdleConnTimeout=%v MaxIdleConnsPerHost=%d", tr.IdleConnTimeout, tr.MaxIdleConnsPerHost)
	}

	for i := 0; i < 3; i++ {
		has, err := s.lookupHasAgentRecord(dir, "absent99")
		if err != nil || has {
			s.Close()
			t.Fatalf("call %d lookupHasAgentRecord = %v, %v; want false, nil", i, has, err)
		}
		if s.metaHTTPClient().Transport != tr {
			s.Close()
			t.Fatalf("call %d replaced metaHTTPClient transport", i)
		}
	}
	s.Close()
}
