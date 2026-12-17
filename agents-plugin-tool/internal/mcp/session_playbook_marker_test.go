package mcp

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newMarkerTestServer(t *testing.T, projectRoot string, caches *SessionRecordCaches) *Server {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{Root: projectRoot, Version: "test", SessionRecords: caches})
	s.observeHarness("test", "claude")
	t.Cleanup(s.Close)
	return s
}

func TestPlaybookMarkerRenderAndResolution(t *testing.T) {
	root := buildTestRsrcTree(t, map[string]string{
		"worker-pb/worker-pb.md":   workerPlaybookContent,
		"sublead-pb/sublead-pb.md": subleadPlaybookContent,
	})

	for _, shared := range []bool{false, true} {
		mode := "unshared"
		if shared {
			mode = "shared"
		}
		t.Run(mode, func(t *testing.T) {
			cacheRoot := wstestutil.CanonicalTempDir(t)
			projectRoot := wstestutil.CanonicalTempDir(t)
			t.Setenv("WS_CACHE_HOME", cacheRoot)

			var caches *SessionRecordCaches
			if shared {
				caches = NewSessionRecordCaches()
				wstestutil.CloseBeforeTempDir(t, caches.Close)
				if err := caches.BindSessions(cacheRoot); err != nil {
					t.Fatalf("BindSessions: %v", err)
				}
			}
			s := newMarkerTestServer(t, projectRoot, caches)
			peer := newMarkerTestServer(t, projectRoot, caches)

			parent, err := s.sessions.mint("/work/tree-a", roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := s.callerPlaybookStem(parent, wsagent.Record{}, false); got != "" {
				t.Fatalf("unmarked parent stem = %q, want empty", got)
			}
			if got := peer.callerPlaybookStem(parent, wsagent.Record{}, false); got != "" {
				t.Fatalf("peer unmarked parent stem = %q, want empty", got)
			}
			if row := sessionTestRow(t, s.sessions, parent); row.playbook.Valid || row.sublead.Valid {
				t.Fatalf("unmarked parent markers = (playbook=%v, sublead=%v), want NULL", row.playbook, row.sublead)
			}

			subBody, _, err := renderPlaybookBody(s, os.DirFS(root), "sublead-pb", nil, wsconfig.Options{}, "/work/tree-a", parent, "", nil, "")
			if err != nil {
				t.Fatal(err)
			}
			subKey := extractSplicedKey(t, subBody)
			if row := sessionTestRow(t, s.sessions, subKey); row.playbook.Valid || !row.sublead.Valid {
				t.Fatalf("sublead render columns = (playbook=%v, sublead=%v)", row.playbook, row.sublead)
			}
			if got := peer.callerPlaybookStem(subKey, wsagent.Record{}, false); got != "sublead-pb" {
				t.Fatalf("peer sublead stem = %q, want sublead-pb", got)
			}

			workerBody, _, err := renderPlaybookBody(s, os.DirFS(root), "worker-pb", nil, wsconfig.Options{}, "/work/tree-a", parent, "", nil, "")
			if err != nil {
				t.Fatal(err)
			}
			workerKey := extractSplicedKey(t, workerBody)
			if row := sessionTestRow(t, s.sessions, workerKey); !row.playbook.Valid || row.sublead.Valid {
				t.Fatalf("worker render columns = (playbook=%v, sublead=%v)", row.playbook, row.sublead)
			}
			if err := s.sessions.mutateRecordParts(workerKey, partAll, partKey, func(rec *sessionRecord) error {
				rec.Harness = "codex"
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			beforeIO := wsstate.FileIOCounters()
			if got := peer.callerPlaybookStem(workerKey, wsagent.Record{}, false); got != "worker-pb" {
				t.Fatalf("peer worker stem after partKey rewrite = %q, want worker-pb", got)
			}
			if shared {
				if delta := recordIODelta(beforeIO, ""); delta != 0 {
					t.Fatalf("shared callerPlaybookStem touched filesystem: I/O=%d", delta)
				}
			}

			// Precedence: runner record > SQL playbook > SQL sublead > empty,
			// with no retired RAM memoization hiding SQL updates.
			if err := s.sessions.writeSubleadMarker(workerKey, "fallback"); err != nil {
				t.Fatal(err)
			}
			if got := peer.callerPlaybookStem(workerKey, wsagent.Record{}, false); got != "worker-pb" {
				t.Fatalf("playbook precedence = %q, want worker-pb", got)
			}
			if got := peer.callerPlaybookStem(workerKey, wsagent.Record{Playbook: "record"}, true); got != "record" {
				t.Fatalf("record override = %q, want record", got)
			}
			sessionTestExec(t, s.sessions, workerKey, `UPDATE sessions SET playbook = NULL WHERE key = ?`, workerKey)
			if _, ok := s.sessions.playbookMarkerOf(workerKey); ok {
				t.Fatal("cleared playbookMarkerOf unexpectedly succeeded on owner")
			}
			if _, ok := peer.sessions.playbookMarkerOf(workerKey); ok {
				t.Fatal("cleared playbookMarkerOf unexpectedly succeeded on peer")
			}
			if got := s.callerPlaybookStem(workerKey, wsagent.Record{}, false); got != "fallback" {
				t.Fatalf("after SQL playbook clear = %q, want fallback", got)
			}
			if got := peer.callerPlaybookStem(workerKey, wsagent.Record{}, false); got != "fallback" {
				t.Fatalf("peer after SQL playbook clear = %q, want fallback", got)
			}
			sessionTestExec(t, s.sessions, workerKey, `UPDATE sessions SET sublead = NULL WHERE key = ?`, workerKey)
			if got := s.callerPlaybookStem(workerKey, wsagent.Record{}, false); got != "" {
				t.Fatalf("after both markers cleared = %q, want empty", got)
			}
			if got := peer.callerPlaybookStem(workerKey, wsagent.Record{}, false); got != "" {
				t.Fatalf("peer after both markers cleared = %q, want empty", got)
			}
			assertNoLegacySessionDirs(t, s.sessions)
		})
	}

	t.Run("legacy_read_through_and_fail_closed", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		t.Setenv("WS_CACHE_HOME", d.cacheRoot())
		projectRoot := wstestutil.CanonicalTempDir(t)

		// Genuine legacy import fixture seeded on disk before opening sessions.db.
		legacyKey := "legacy-pb-marker-00"
		writeSplitFixtureFile(t, d, legacyKey, partKey.fileName(), []byte(`{"schema_version":2,"root":"/w","scope":"worker"}`), time.Now())
		pbPath := writeSplitFixtureFile(t, d, legacyKey, playbookMarkerName, []byte(`{"playbook":"legacy-pb"}`), time.Now())

		s := newMarkerTestServer(t, projectRoot, nil)
		if got := s.callerPlaybookStem(legacyKey, wsagent.Record{}, false); got != "legacy-pb" {
			t.Fatalf("legacy read-through stem = %q, want legacy-pb", got)
		}
		if row := sessionTestRow(t, s.sessions, legacyKey); !row.playbook.Valid || row.playbook.String != `{"playbook":"legacy-pb"}` {
			t.Fatalf("imported playbook column = %+v", row.playbook)
		}
		if raw, err := os.ReadFile(pbPath); err != nil || string(raw) != `{"playbook":"legacy-pb"}` {
			t.Fatalf("legacy playbook.json modified or removed: (%q, %v)", raw, err)
		}

		// Missing keys and closed DB registries fail closed.
		if _, ok := s.sessions.playbookMarkerOf("missing-marker-00"); ok {
			t.Fatal("missing key reported playbook marker")
		}
		if err := s.sessions.writePlaybookMarker("missing-marker-00", "x"); !errors.Is(err, errSessionNotFound) {
			t.Fatalf("writePlaybookMarker(missing) = %v, want errSessionNotFound", err)
		}

		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, caches.Close)
		if err := caches.BindSessions(d.cacheRoot()); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		sShared := newMarkerTestServer(t, projectRoot, caches)
		if got, ok := sShared.sessions.playbookMarkerOf(legacyKey); !ok || got != "legacy-pb" {
			t.Fatalf("bound playbookMarkerOf = (%q, %v), want (legacy-pb, true)", got, ok)
		}
		if err := caches.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got, ok := sShared.sessions.playbookMarkerOf(legacyKey); ok || got != "" {
			t.Fatalf("closed playbookMarkerOf = (%q, %v), want empty/false", got, ok)
		}
		if err := sShared.sessions.writePlaybookMarker(legacyKey, "other"); !errors.Is(err, errSessionDBClosed) {
			t.Fatalf("closed writePlaybookMarker = %v, want errSessionDBClosed", err)
		}
	})
}

func TestAgentRecordSnapshotProvenance(t *testing.T) {
	t.Parallel()

	rec := recordFromSnapshot(wsdashboard.AgentRecordSnapshot{Provider: "provider", Playbook: "book", Role: "worker"}, "key")
	if rec.Provider != "provider" || rec.Playbook != "book" || rec.Role != "worker" {
		t.Fatalf("record=%+v", rec)
	}
}
