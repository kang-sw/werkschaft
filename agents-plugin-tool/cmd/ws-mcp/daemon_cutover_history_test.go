package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type tenantHistoryLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *tenantHistoryLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *tenantHistoryLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// tenantHistoryHolders is a complete empty holder inventory that records any
// attempt to launch, spawn into, signal, or stop an old holder. Historical
// settled associations must never touch it beyond the normal startup scan.
type tenantHistoryHolders struct {
	mu    sync.Mutex
	scans int
	calls []string
}

func (h *tenantHistoryHolders) note(call string) {
	h.mu.Lock()
	h.calls = append(h.calls, call)
	h.mu.Unlock()
}

func (h *tenantHistoryHolders) snapshot() (int, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.scans, append([]string(nil), h.calls...)
}

func (h *tenantHistoryHolders) AddSink(wsholder.Sink) {}
func (h *tenantHistoryHolders) Scan() {
	h.mu.Lock()
	h.scans++
	h.mu.Unlock()
}
func (h *tenantHistoryHolders) List() wsholder.Listing { return wsholder.Listing{} }
func (h *tenantHistoryHolders) LaunchWith(wsholder.LaunchSpec) (string, error) {
	h.note("LaunchWith")
	return "", errors.New("unexpected holder launch")
}
func (h *tenantHistoryHolders) Spawn(string, wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	h.note("Spawn")
	return wsholder.ChildStatus{}, errors.New("unexpected holder spawn")
}
func (h *tenantHistoryHolders) Input(string, []byte, bool) error {
	h.note("Input")
	return errors.New("unexpected holder input")
}
func (h *tenantHistoryHolders) Status(string) (wsholder.AttachInfo, error) {
	h.note("Status")
	return wsholder.AttachInfo{}, errors.New("unexpected holder status")
}
func (h *tenantHistoryHolders) Stop(string) error {
	h.note("Stop")
	return errors.New("unexpected holder stop")
}

func newTenantHistoryRunner(root string, logw *tenantHistoryLog, holders wsagent.HolderHost) *wsagent.Runner {
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	return wsagent.NewRunner(wsagent.Options{
		Dir:     root,
		Log:     logw,
		Holders: holders,
		Now:     func() time.Time { return at },
	})
}

func startTenantHistoryDaemon(t *testing.T, root, version string, runner *wsagent.Runner, logw *tenantHistoryLog) *wsdashboard.Daemon {
	t.Helper()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: root, Home: t.TempDir(), Port: 0, Version: version,
		LockWait: 200 * time.Millisecond, Agents: runner,
		Harnesses: runner.DashboardHarnesses(), Log: logw,
	})
	if err != nil {
		t.Fatalf("StartDaemon %s: %v", version, err)
	}
	return d
}

func closeTenantHistoryDaemon(t *testing.T, d *wsdashboard.Daemon, phase string) {
	t.Helper()
	d.Close()
	wstestutil.WaitSignal(t, phase+" daemon closed", d.Done())
}

func readTenantHistoryFloor(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, wsdashboard.MinorFloorFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// assertTenantHistoryRaw verifies exact frozen record JSON, including raw
// unknown members and credential markers, without opening metadata writable.
func assertTenantHistoryRaw(t *testing.T, root string, baseline tenantHistoryBaseline, source map[string]json.RawMessage) {
	t.Helper()
	got := tenantHistoryRawRecords(t, root)
	settled := tenantHistorySettledCases(baseline)
	if len(got) != len(settled) {
		t.Fatalf("projected metadata records = %d, want %d settled", len(got), len(settled))
	}
	for _, s := range settled {
		raw, ok := got[s.replyID]
		if !ok {
			t.Fatalf("projected record %s missing", s.replyID)
		}
		if !bytes.Equal(raw, source[s.replyID]) {
			t.Fatalf("projected raw record %s changed:\ngot:  %s\nwant: %s", s.replyID, raw, source[s.replyID])
		}
		var fields map[string]json.RawMessage
		tenantHistoryCheck(t, json.Unmarshal(raw, &fields))
		wantUnknown := fmt.Sprintf(`{"marker":"retain-%s-%s","ordinal":%d}`, baseline.name, s.c.name, s.ordinal)
		if string(fields["fixture_future_member"]) != wantUnknown {
			t.Fatalf("record %s raw unknown member = %s, want %s", s.replyID, fields["fixture_future_member"], wantUnknown)
		}
		marker := "fixture-nonsecret-" + baseline.name + "-" + s.c.name
		for _, key := range []string{"ws_session_key", "capability_secret", "mcp_token_secret"} {
			var gotMarker string
			tenantHistoryCheck(t, json.Unmarshal(fields[key], &gotMarker))
			if gotMarker != marker {
				t.Fatalf("record %s %s = %q, want %q", s.replyID, key, gotMarker, marker)
			}
		}
		var holderID, mcpHolderID string
		var holderSeq uint64
		tenantHistoryCheck(t, json.Unmarshal(fields["holder_id"], &holderID))
		tenantHistoryCheck(t, json.Unmarshal(fields["mcp_holder_id"], &mcpHolderID))
		tenantHistoryCheck(t, json.Unmarshal(fields["holder_seq"], &holderSeq))
		if holderID != s.c.holderID || mcpHolderID != s.c.holderID || holderSeq != s.c.seq {
			t.Fatalf("record %s holder identity/position changed: holder=%q mcp=%q seq=%d", s.replyID, holderID, mcpHolderID, holderSeq)
		}
		if _, closed := fields["closed_at"]; closed {
			t.Fatalf("record %s inferred closed_at=%s", s.replyID, fields["closed_at"])
		}
		if turnOpen, ok := fields["turn_open"]; ok && string(turnOpen) != "false" {
			t.Fatalf("record %s settled conversation turn_open=%s", s.replyID, turnOpen)
		}
	}
}

func assertTenantHistoryRunner(t *testing.T, phase string, runner *wsagent.Runner, holders *tenantHistoryHolders, logw *tenantHistoryLog, baseline tenantHistoryBaseline) {
	t.Helper()
	scans, calls := holders.snapshot()
	if scans == 0 {
		t.Fatalf("%s: holder startup scan did not run", phase)
	}
	if len(calls) != 0 {
		t.Fatalf("%s: historical recovery touched old holders: %v", phase, calls)
	}
	logs := logw.String()
	if strings.Contains(logs, "Worker recovery failed") || strings.Contains(logs, "recoveryFailed") {
		t.Fatalf("%s: recovery failure logged:\n%s", phase, logs)
	}
	for _, s := range tenantHistorySettledCases(baseline) {
		st, err := runner.Get(s.replyID)
		if err != nil {
			t.Fatalf("%s: %s Get: %v", phase, s.replyID, err)
		}
		wantStatus := wsagent.StatusIdle
		if s.c.backend == "pi" {
			wantStatus = wsagent.StatusClosed
		}
		if st.Status != wantStatus || st.Process || st.Error != "" || st.ClosedAt != "" || st.HandedOffAt != "" {
			t.Fatalf("%s: %s state = %+v, want status %s processless historical with no error/closure", phase, s.replyID, st, wantStatus)
		}
		rec, ok := runner.RecordByReplyID(s.replyID)
		if !ok {
			t.Fatalf("%s: %s record missing from runner", phase, s.replyID)
		}
		marker := "fixture-nonsecret-" + baseline.name + "-" + s.c.name
		sessionID := fmt.Sprintf("05511000-0000-4000-8000-%012d", s.ordinal)
		if rec.SchemaVersion != 1 || rec.ReplyID != s.replyID || rec.Backend != s.c.backend ||
			rec.SessionID != sessionID || rec.Root != "/fixture/project" || rec.Cwd != "/fixture/project" ||
			rec.Profile != "fixture" || rec.Label != s.c.name || !rec.Listed || rec.CreatedAt != "2026-12-01T12:00:00Z" ||
			rec.HolderID != s.c.holderID || rec.HolderSeq != s.c.seq || rec.MCPHolder != s.c.holderID ||
			rec.WSKey != marker || rec.Capability != marker || rec.MCPToken != marker ||
			rec.Lead != s.c.lead || rec.TurnOpen || rec.ClosedAt != "" || rec.HandedOffAt != "" {
			t.Fatalf("%s: %s runner record lost identity, credentials, position or open history: %+v", phase, s.replyID, rec)
		}
	}
}

func verifyTenantHistoryStored(t *testing.T, root string, baseline tenantHistoryBaseline, source map[string]json.RawMessage, fixture tenantHistoryFixture) {
	t.Helper()
	assertTenantHistoryRaw(t, root, baseline, source)
	verifyProjectedTenantHistorySessions(t, root, baseline, fixture)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	store, err := wsmeta.Open(root, wsmeta.Options{CheckpointIdle: -1})
	tenantHistoryCheck(t, err)
	for _, s := range tenantHistorySettledCases(baseline) {
		tenantHistoryRecord(t, ctx, store, baseline.name, s.replyID, s.c, s.ordinal)
	}
	all, err := store.Records(ctx)
	tenantHistoryCheck(t, err)
	if len(all) != len(tenantHistorySettledCases(baseline)) {
		t.Fatalf("stored records = %d, want %d settled", len(all), len(tenantHistorySettledCases(baseline)))
	}
	tenantHistoryCheck(t, store.Close())
	assertTenantHistoryRaw(t, root, baseline, source)
	verifyProjectedTenantHistorySessions(t, root, baseline, fixture)
}

func replayTenantHistory(t *testing.T, root string, baseline tenantHistoryBaseline, indexBase string, pass int) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for _, s := range tenantHistorySettledCases(baseline) {
		tenantHistorySnapshotAndExit(t, root, baseline.name, s.replyID, s.c)
		session := wsdashboard.SessionDir(root, s.replyID)
		records := tenantHistoryTranscript(t, session, baseline.name, s.c, s.ordinal)
		// tenantHistoryConsume asserts the per-session index stats, so each
		// session keeps its own derived index root across both passes.
		tenantHistoryConsume(t, ctx, filepath.Join(indexBase, s.replyID), session, s.replyID, records, pass)
	}
}

func assertNoTenantHistoryHolderArtifacts(t *testing.T, root string) {
	t.Helper()
	for _, name := range []string{"holders", "holders-go", "holders-go/pty", "holders-pty", "live"} {
		dir := filepath.Join(root, filepath.FromSlash(name))
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				t.Fatalf("historical recovery created holder artifact %s", file)
			}
			return nil
		})
		tenantHistoryCheck(t, err)
	}
}

func TestDaemonCutoverTenantHistorySettledForwardHistory(t *testing.T) {
	wantNames := map[string][]string{
		"release":     {"corelead", "coreworker", "ptyterminal", "agydisabled", "agyenabled"},
		"development": {"corelead", "coreworker", "ptyterminal", "agydisabled", "agyenabled", "codexenabled", "framedenabled"},
	}
	for _, baseline := range tenantHistoryBaselines {
		t.Run(baseline.name, func(t *testing.T) {
			// The first 0.56 start below crosses the seeded 0.55
			// floor, so StartDaemon's locked ladder censuses
			// processes. In this .test binary that must be the
			// synthetic empty backend (zero survivors over an
			// empty table): never the guard's refusal, and never
			// the real host process table.
			restore := wsproctree.InstallCutoverBackend(emptyCutoverBackend{})
			defer restore()
			fixture := readTenantHistoryFixture(t, baseline)
			sourceRoot := extractTenantHistory(t, baseline, fixture)
			root, sourceRaw := projectSettledTenantHistory(t, baseline, fixture, sourceRoot)
			verifyTenantHistoryFiles(t, sourceRoot, fixture)
			settled := tenantHistorySettledCases(baseline)
			if len(settled) != len(wantNames[baseline.name]) {
				t.Fatalf("settled cases = %d, want %d", len(settled), len(wantNames[baseline.name]))
			}
			for i, want := range wantNames[baseline.name] {
				if settled[i].c.name != want {
					t.Fatalf("settled case %d = %s, want %s", i, settled[i].c.name, want)
				}
			}
			unresolvedID := baseline.replyIDs[5]
			if _, ok := sourceRaw[unresolvedID]; !ok {
				t.Fatalf("frozen source lost unresolved record %s", unresolvedID)
			}
			if _, err := os.Stat(filepath.Join(sourceRoot, "sessions", unresolvedID)); err != nil {
				t.Fatalf("frozen source lost unresolved session %s: %v", unresolvedID, err)
			}
			verifyProjectedTenantHistorySessions(t, root, baseline, fixture)
			assertTenantHistoryRaw(t, root, baseline, sourceRaw)

			floorPath := filepath.Join(root, wsdashboard.MinorFloorFile)
			tenantHistoryCheck(t, os.WriteFile(floorPath, []byte("0.55\n"), 0o600))

			log1, holders1 := &tenantHistoryLog{}, &tenantHistoryHolders{}
			runner1 := newTenantHistoryRunner(root, log1, holders1)
			d1 := startTenantHistoryDaemon(t, root, "0.56.0", runner1, log1)
			if got := readTenantHistoryFloor(t, root); got != "0.56\n" {
				t.Fatalf("floor after 0.55->0.56 cutover = %q, want 0.56\\n", got)
			}
			if _, err := wsdashboard.ReadEndpoint(root); err != nil {
				t.Fatalf("cutover published no endpoint: %v", err)
			}
			assertTenantHistoryRunner(t, "cutover", runner1, holders1, log1, baseline)
			assertTenantHistoryRaw(t, root, baseline, sourceRaw)
			verifyProjectedTenantHistorySessions(t, root, baseline, fixture)
			closeTenantHistoryDaemon(t, d1, "cutover")
			if _, err := os.Stat(filepath.Join(root, "endpoint.json")); !os.IsNotExist(err) {
				t.Fatalf("cutover daemon left endpoint: %v", err)
			}
			assertNoTenantHistoryHolderArtifacts(t, root)
			verifyTenantHistoryStored(t, root, baseline, sourceRaw, fixture)

			indexRoot := t.TempDir()
			replayTenantHistory(t, root, baseline, indexRoot, 0)
			verifyTenantHistoryStored(t, root, baseline, sourceRaw, fixture)

			log2, holders2 := &tenantHistoryLog{}, &tenantHistoryHolders{}
			runner2 := newTenantHistoryRunner(root, log2, holders2)
			d2 := startTenantHistoryDaemon(t, root, "0.56.0", runner2, log2)
			if got := readTenantHistoryFloor(t, root); got != "0.56\n" {
				t.Fatalf("floor after committed restart = %q, want 0.56\\n", got)
			}
			assertTenantHistoryRunner(t, "committed restart", runner2, holders2, log2, baseline)
			closeTenantHistoryDaemon(t, d2, "committed restart")
			assertNoTenantHistoryHolderArtifacts(t, root)
			verifyTenantHistoryStored(t, root, baseline, sourceRaw, fixture)
			replayTenantHistory(t, root, baseline, indexRoot, 1)
			verifyTenantHistoryStored(t, root, baseline, sourceRaw, fixture)

			before := daemonCutoverSnapshot(t, root)
			oldLog := &tenantHistoryLog{}
			oldRunner := newTenantHistoryRunner(root, oldLog, &tenantHistoryHolders{})
			old, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: root, Home: t.TempDir(), Port: 0, Version: "0.55.11",
				LockWait: 200 * time.Millisecond, Agents: oldRunner,
				Harnesses: oldRunner.DashboardHarnesses(), Log: oldLog,
			})
			if old != nil {
				old.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "requires minor 0.56") {
				t.Fatalf("direct 0.55.11 start after committed floor = %v, want 0.56 minor-floor refusal", err)
			}
			if got := readTenantHistoryFloor(t, root); got != "0.56\n" {
				t.Fatalf("old refusal changed floor to %q, want 0.56\\n", got)
			}
			if after := daemonCutoverSnapshot(t, root); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("old refusal changed committed history:\nbefore %v\nafter  %v", before, after)
			}
			verifyTenantHistoryFiles(t, sourceRoot, fixture)
		})
	}
}
