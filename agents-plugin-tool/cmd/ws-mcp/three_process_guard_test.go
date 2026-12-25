package main

// Phase 2 runtime guard for the three-process budget and the 0.56 Core-only
// shard cutover. The guard roots an OS process census at the isolated daemon
// process and every discovered holder record, classifies each physical
// process by role, and fails on standalone holder selection even when the
// total resident identity count stays at or below three.
//
// The fixture uses the production dashboard constructor, production Core/PTY
// holders, and the real framed Pi adapter with its fake host fixture. It keeps
// several virtual sessions across distinct tenant keys and exercises the
// same-minor successor path while those sessions remain live.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type threeProcessSession struct {
	ID      string
	Name    string
	Profile string
	PID     int
}

type threeProcessTenant struct {
	profile  string
	peerID   string
	peerName string
	nonPeers []threeProcessSession
	opened   bool
}

type threeProcessStack struct {
	t           *testing.T
	dir, cache  string
	home, home2 string
	slot        string
	exe         string
	identity    core.ExecutableIdentity
	sink        *routingSink
	daemon      *wsdashboard.Daemon
	hub         *holderhub.Hub
	managers    []*core.Manager
	tenants     []*threeProcessTenant
	sessions    []threeProcessSession
	trackedPIDs map[int]string
	tornDown    bool
}

func newThreeProcessStack(t *testing.T) *threeProcessStack {
	t.Helper()
	dir := wstestutil.CanonicalTempDir(t)
	home := t.TempDir()
	home2 := t.TempDir()
	cache := filepath.Join(dir, "live")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := core.HashExecutable(sharedWsMCPTestBin(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &threeProcessStack{
		t: t, dir: dir, cache: cache, home: home, home2: home2,
		slot: filepath.Join(cache, "slot"), exe: exe, identity: identity,
		sink: newRoutingSink(), trackedPIDs: map[int]string{},
	}
	t.Cleanup(func() {
		if !s.tornDown {
			s.teardown(false)
		}
	})
	return s
}

func (s *threeProcessStack) trackPID(pid int) {
	if pid <= 0 {
		return
	}
	if _, ok := s.trackedPIDs[pid]; ok {
		return
	}
	// Record the PID before capturing its identity so cleanup always knows the
	// child exists. A missing initial identity is never filled in later.
	s.trackedPIDs[pid] = ""
	var stamp string
	wstestutil.Wait(s.t, fmt.Sprintf("initial kernel identity for tracked child pid=%d", pid), func() (bool, string) {
		if !wsstate.ProcessAlive(pid) {
			return true, ""
		}
		got, err := dashboardProcessIdentity(pid)
		if err != nil {
			return false, err.Error()
		}
		if got == "" {
			return true, ""
		}
		stamp = got
		return true, ""
	})
	s.trackedPIDs[pid] = stamp
}

func (s *threeProcessStack) openHub() *holderhub.Hub {
	s.t.Helper()
	link := &hostedExecLink{}
	link.unavailable.Store(true)
	hub := newDashboardHoldersWithCore(s.dir, io.Discard, link, core.EnsureOptions{CacheDir: s.cache, Executable: s.identity})
	hub.AddSink(s.sink)
	return hub
}

func (s *threeProcessStack) startDaemon(hub *holderhub.Hub, home string) *wsdashboard.Daemon {
	s.t.Helper()
	opts := wsdashboard.DaemonOptions{Dir: s.dir, Home: home, Port: 0, Version: "0.56.0", Log: io.Discard}
	if hub != nil {
		opts.Holders = hub
	}
	d, err := wsdashboard.StartDaemon(opts)
	if err != nil {
		s.t.Fatalf("StartDaemon 0.56.0: %v", err)
	}
	return d
}

func (s *threeProcessStack) safeEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"TEMP": os.TempDir(), "TMP": os.TempDir(), "SYSTEMROOT": os.Getenv("SYSTEMROOT"),
		"PATH": os.Getenv("PATH"), "HOME": os.Getenv("HOME"),
		"GOCACHE": os.Getenv("GOCACHE"), "GOMODCACHE": os.Getenv("GOMODCACHE"),
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func (s *threeProcessStack) spawnDirect(id string, pty bool) int {
	s.t.Helper()
	spec := wsholder.SpawnSpec{
		Argv: []string{s.exe, "-test.run=^TestHolderPTYWiringChild$", "--", "--holder-pty-wiring-child"},
		Env:  s.safeEnv(nil),
	}
	if pty {
		spec.Mode, spec.Rows, spec.Cols = "pty", 31, 97
	} else {
		spec.Mode = "pipe"
	}
	st, err := s.hub.Spawn(id, spec)
	if err != nil {
		s.t.Fatalf("spawn direct child %s: %v", id, err)
	}
	if st.PID > 0 {
		s.trackPID(st.PID)
	}
	if st.PID <= 0 || st.PayloadPID != 0 {
		s.t.Fatalf("direct child %s status=%+v", id, st)
	}
	wstestutil.Wait(s.t, "direct child ready "+id, func() (bool, string) {
		return strings.Contains(s.sink.output(id), "READY"), s.sink.dump(id)
	})
	return st.PID
}

func (s *threeProcessStack) launchShardSession(profile, name string) threeProcessSession {
	s.t.Helper()
	cwd := filepath.Join(s.cache, name)
	sessionRaw, err := json.Marshal(map[string]string{"kind": "worker", "name": name})
	if err != nil {
		s.t.Fatal(err)
	}
	id, err := s.hub.LaunchShard(wsholder.LaunchSpec{Session: sessionRaw, RingBytes: 4096},
		wsholder.ShardKey{Harness: wsagent.BackendPiRPC, Slot: "slot", Profile: profile, CredGen: 1})
	if err != nil {
		s.t.Fatalf("production shard launch profile=%s name=%s: %v", profile, name, err)
	}
	if !holderhub.IsShardID(id) {
		s.t.Fatalf("production shard launch returned non-tenant id %q", id)
	}
	st, err := s.hub.Spawn(id, wsholder.SpawnSpec{
		Cwd: cwd, Mode: "pipe",
		Argv: []string{s.exe, filepath.Join(s.cache, "pi-mux-host.mjs"), "--mux"},
		Env: s.safeEnv(map[string]string{
			"HOLDER_MUX_FIXTURE":  "1",
			"PI_CODING_AGENT_DIR": s.slot,
		}),
	})
	if err != nil {
		s.t.Fatalf("production tenant spawn profile=%s name=%s: %v", profile, name, err)
	}
	if st.PID > 0 {
		s.trackPID(st.PID)
	}
	if st.PID <= 0 || st.PayloadPID != 0 {
		s.t.Fatalf("tenant child %s profile=%s status=%+v", name, profile, st)
	}
	open, err := json.Marshal(map[string]any{
		"type": "open", "cwd": cwd, "agentDir": s.slot,
		"args": []string{"--mode", "rpc", "-e", "builtin:ws-bridge"},
		"mcp":  map[string]string{"url": "https://invalid.test/" + name, "token": "fixture-secret-" + name},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.hub.Input(id, append(open, []byte("\n{\"type\":\"get_state\"}\n")...), false); err != nil {
		s.t.Fatalf("tenant open input %s: %v", id, err)
	}
	session := threeProcessSession{ID: id, Name: name, Profile: profile, PID: st.PID}
	s.sessions = append(s.sessions, session)
	return session
}

func (s *threeProcessStack) stopFixtureTenants(strict bool) {
	t := s.t
	if s.hub == nil {
		return
	}
	running := func(id string) bool {
		if id == "" {
			return false
		}
		info, err := s.hub.Status(id)
		return err == nil && info.Child.State == "running"
	}
	for _, tenant := range s.tenants {
		if tenant.peerID == "" {
			continue
		}
		for _, other := range tenant.nonPeers {
			if tenant.opened && running(tenant.peerID) && running(other.ID) {
				done := make(chan error, 1)
				go func(id string) { done <- s.hub.Stop(id) }(other.ID)
				wstestutil.Wait(t, "closing marker for "+other.Name, func() (bool, string) {
					return strings.Contains(s.sink.output(tenant.peerID), "closing-"+other.Name), s.sink.dump(tenant.peerID)
				})
				if err := s.hub.Input(tenant.peerID, []byte("release\n"), false); err != nil && strict {
					t.Errorf("release peer for %s: %v", other.Name, err)
				}
				var stopErr error
				wstestutil.Wait(t, "non-peer stop "+other.Name, func() (bool, string) {
					select {
					case stopErr = <-done:
						return true, ""
					default:
						return false, "waiting for stop"
					}
				})
				if stopErr != nil && strict {
					t.Errorf("stop non-peer %s: %v", other.Name, stopErr)
				}
				continue
			}
			if err := s.hub.Stop(other.ID); err != nil && strict {
				t.Errorf("stop non-peer %s: %v", other.Name, err)
			}
		}
		if err := s.hub.Stop(tenant.peerID); err != nil && strict {
			t.Errorf("stop peer %s: %v", tenant.peerName, err)
		}
	}
}

func (s *threeProcessStack) cleanupTrackedPIDs(t *testing.T, strict bool) {
	pids := make([]int, 0, len(s.trackedPIDs))
	for pid := range s.trackedPIDs {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		if !wsstate.ProcessAlive(pid) {
			continue
		}
		stamp := s.trackedPIDs[pid]
		if stamp == "" {
			if strict {
				t.Errorf("tracked child pid=%d alive without captured kernel identity; refusing signal", pid)
			} else {
				t.Logf("tracked child pid=%d alive without captured kernel identity; refusing signal", pid)
			}
			continue
		}
		cleanupHolderProcess(t, pid, stamp)
	}
}

func (s *threeProcessStack) teardown(strict bool) {
	if s.tornDown {
		return
	}
	s.tornDown = true
	t := s.t
	// Register every phase as a defer so a fatal wait in an earlier phase
	// still closes later resources and no fixture child is left orphaned.
	defer s.cleanupTrackedPIDs(t, strict)
	defer func() {
		threeProcessCleanupHolders(t, []string{s.dir, s.cache})
	}()
	defer func() {
		if s.hub != nil {
			s.hub.Close()
			s.hub = nil
		}
	}()
	defer func() {
		if s.daemon != nil {
			s.daemon.Close()
			wstestutil.WaitSignal(t, "three-process daemon closed", s.daemon.Done())
			s.daemon = nil
		}
	}()
	defer func() {
		if s.hub == nil {
			return
		}
		s.stopFixtureTenants(strict)
		result, release := s.hub.StopAllFenced()
		release()
		if len(result.Remaining) > 0 {
			if strict {
				t.Errorf("StopAllFenced remaining children: %+v", result.Remaining)
			} else {
				t.Logf("StopAllFenced remaining children: %+v", result.Remaining)
			}
		}
	}()
	defer func() {
		for _, m := range s.managers {
			if err := m.Close(); err != nil && strict {
				t.Errorf("close standalone manager: %v", err)
			}
		}
		s.managers = nil
	}()
}

func threeProcessAssertFloor(t *testing.T, dir string) {
	t.Helper()
	floor, ok, err := wsdashboard.ReadMinorFloor(dir)
	if err != nil || !ok || floor.Major != 0 || floor.Minor != 56 {
		t.Fatalf("durable minor floor root=%s ok=%v floor=%s err=%v, want 0.56", dir, ok, floor, err)
	}
}

// threeProcessDirectInput returns the line terminator expected by the direct
// holder child. Windows ConPTY requires CR to submit a line to its scanner;
// Core pipe children and POSIX PTYs use LF.
func threeProcessDirectInput(goos, id, line string) []byte {
	if goos == "windows" && holderhub.IsPTYID(id) {
		return []byte(line + "\r")
	}
	return []byte(line + "\n")
}

// threeProcessExpectedHolderPath returns the exact executable path a
// dashboard-managed Core/PTY holder runs from. On Windows,
// wsdashboard.PrepareHolderLaunch publishes and launches the canonical
// <stateDir>/bin/ws-mcp-dashboard.exe staged image (stagedBinDir "bin",
// canonicalDaemonName "ws-mcp-dashboard.exe"); darwin likewise runs the
// single-link <stateDir>/bin/ws-mcp-dashboard (stableDaemonName); Linux
// launches the original source executable directly.
func threeProcessExpectedHolderPath(goos, stateDir, sourceExe string) string {
	switch goos {
	case "windows":
		return filepath.Join(stateDir, "bin", "ws-mcp-dashboard.exe")
	case "darwin":
		return filepath.Join(stateDir, "bin", "ws-mcp-dashboard")
	}
	return sourceExe
}

func TestThreeProcessExpectedHolderPath(t *testing.T) {
	stateDir := filepath.Join("state", "root")
	sourceExe := filepath.Join("source", "ws-mcp.exe")
	wantWindows := filepath.Join(stateDir, "bin", "ws-mcp-dashboard.exe")
	if got := threeProcessExpectedHolderPath("windows", stateDir, sourceExe); got != wantWindows {
		t.Fatalf("windows holder path=%q want %q", got, wantWindows)
	}
	wantDarwin := filepath.Join(stateDir, "bin", "ws-mcp-dashboard")
	if got := threeProcessExpectedHolderPath("darwin", stateDir, sourceExe); got != wantDarwin {
		t.Fatalf("darwin holder path=%q want %q", got, wantDarwin)
	}
	if got := threeProcessExpectedHolderPath("linux", stateDir, sourceExe); got != sourceExe {
		t.Fatalf("linux holder path=%q want source %q", got, sourceExe)
	}
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(base, "bin", "ws-mcp-dashboard.exe")
	unrelated := filepath.Join(base, "bin", "ws-mcp-unrelated.exe")
	for _, path := range []string{staged, unrelated} {
		if err := os.WriteFile(path, []byte("fixture"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if threeProcessSameImage(staged, unrelated) {
		t.Fatalf("unrelated executable path %q matched staged path %q", unrelated, staged)
	}
	if threeProcessImageMatches(os.Getpid(), unrelated) {
		t.Fatalf("unrelated executable path %q matched current process", unrelated)
	}
}

func TestThreeProcessDirectInputTerminator(t *testing.T) {
	for _, tc := range []struct {
		name, goos, id, line, want string
	}{
		{"windows-pty-live", "windows", "gp-tenant", "live", "live\r"},
		{"windows-pty-reopen", "windows", "gp-tenant", "reopen", "reopen\r"},
		{"windows-core-live", "windows", "gc-tenant", "live", "live\n"},
		{"posix-pty-live", "darwin", "gp-tenant", "live", "live\n"},
		{"posix-core-reopen", "linux", "gc-tenant", "reopen", "reopen\n"},
	} {
		if got := string(threeProcessDirectInput(tc.goos, tc.id, tc.line)); got != tc.want {
			t.Fatalf("%s input=%q want %q", tc.name, got, tc.want)
		}
	}
}

func threeProcessHolderKindLabel(kind string) string {
	switch kind {
	case "":
		return "core"
	case "pty":
		return "pty"
	case "shard":
		return "shard"
	default:
		return kind
	}
}

// threeProcessDiscoverAuth waits for exactly one authenticated live holder of
// kind and returns its record. It never prints the record because Record holds
// a bearer token.
func threeProcessDiscoverAuth(t *testing.T, cacheDir, kind string) core.Record {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	label := threeProcessHolderKindLabel(kind)
	var rec core.Record
	wstestutil.Wait(t, "authenticated "+label+" holder", func() (bool, string) {
		found, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: cacheDir, Kind: kind})
		if err != nil {
			return false, err.Error()
		}
		if len(found) != 1 || !found[0].Authenticated || found[0].Err != nil || found[0].Dead {
			auth, dead := false, false
			if len(found) == 1 {
				auth, dead = found[0].Authenticated, found[0].Dead
			}
			return false, fmt.Sprintf("entries=%d authenticated=%v dead=%v", len(found), auth, dead)
		}
		rec = found[0].Record
		return true, ""
	})
	return rec
}

type threeProcessHolderFile struct {
	Dir        string
	Kind       string
	ID         string
	PID        int
	Token      string
	StartedAt  string
	StartTicks uint64
}

func threeProcessScanHolderRecords(t *testing.T, roots []string) []threeProcessHolderFile {
	t.Helper()
	seenPath := map[string]bool{}
	var records []threeProcessHolderFile
	for _, root := range roots {
		for _, dir := range []string{
			filepath.Join(root, "holders-go"),
			filepath.Join(root, "holders-go", "pty"),
			filepath.Join(root, "holders-go", "shards"),
		} {
			entries, err := os.ReadDir(dir)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatalf("read holder record directory %s: %v", dir, err)
			}
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				path := filepath.Join(dir, entry.Name())
				if seenPath[path] {
					continue
				}
				seenPath[path] = true
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read holder record %s: %v", path, err)
				}
				var rec struct {
					Kind       string `json:"kind"`
					ID         string `json:"id"`
					PID        int    `json:"pid"`
					Token      string `json:"token"`
					StartedAt  string `json:"started_at"`
					StartTicks uint64 `json:"start_ticks,omitempty"`
				}
				if err := json.Unmarshal(raw, &rec); err != nil {
					t.Fatalf("parse holder record %s: %v", path, err)
				}
				if rec.Kind == "" || rec.PID <= 0 {
					t.Fatalf("holder record %s has kind=%q pid=%d", path, rec.Kind, rec.PID)
				}
				records = append(records, threeProcessHolderFile{
					Dir: dir, Kind: rec.Kind, ID: rec.ID, PID: rec.PID, Token: rec.Token,
					StartedAt: rec.StartedAt, StartTicks: rec.StartTicks,
				})
			}
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Dir != records[j].Dir {
			return records[i].Dir < records[j].Dir
		}
		if records[i].PID != records[j].PID {
			return records[i].PID < records[j].PID
		}
		return records[i].ID < records[j].ID
	})
	return records
}

func threeProcessRecordsByKind(records []threeProcessHolderFile, kind string) []threeProcessHolderFile {
	var out []threeProcessHolderFile
	for _, rec := range records {
		if rec.Kind == kind {
			out = append(out, rec)
		}
	}
	return out
}

type threeProcessAuditProc struct {
	PID, PPID int
	Name      string
	Role      string
	Root      string
}

type threeProcessAuditResult struct {
	Report            string
	Violations        []string
	Residents         []int
	Procs             []threeProcessAuditProc
	Records           []threeProcessHolderFile
	CoreHolderPIDs    []int
	PTYHolderPIDs     []int
	StandalonePIDs    []int
	HelperPIDs        []int
	DirectPayloadPIDs []int
}

type threeProcessAuditOptions struct {
	StateDir         string
	CacheDir         string
	DaemonPID        int
	ExpectedHostPIDs map[int]bool
	DirectPayloads   map[int]string
	ExePath          string
	WsMCPPath        string
	RequireLive      bool
}

func threeProcessSortedUnique(pids []int) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(pids))
	for _, pid := range pids {
		if pid > 0 && !seen[pid] {
			seen[pid] = true
			out = append(out, pid)
		}
	}
	sort.Ints(out)
	return out
}

func threeProcessSameImage(got, want string) bool {
	cleanGot, cleanWant := filepath.Clean(got), filepath.Clean(want)
	equal := func(a, b string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	if equal(cleanGot, cleanWant) {
		return true
	}
	resolvedGot, gotErr := filepath.EvalSymlinks(cleanGot)
	resolvedWant, wantErr := filepath.EvalSymlinks(cleanWant)
	return gotErr == nil && wantErr == nil && equal(filepath.Clean(resolvedGot), filepath.Clean(resolvedWant))
}

func threeProcessSameImageName(got, want string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(got, want)
	}
	return got == want
}

func threeProcessImageMatches(pid int, wantExe string) bool {
	if strings.TrimSpace(wantExe) == "" {
		return false
	}
	want := filepath.Clean(wantExe)
	wantBase := filepath.Base(want)
	got, err := dashboardProcessImage(pid)
	if err != nil {
		return false
	}
	got = strings.TrimSpace(got)
	if got == "" {
		return false
	}
	if threeProcessSameImage(got, want) {
		return true
	}
	// Some platforms report only a bare executable name.
	return !strings.ContainsAny(got, `/\`) && threeProcessSameImageName(got, wantBase)
}

func threeProcessWindowsPlatformHelperName(name string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	return strings.EqualFold(name, "conhost.exe") || strings.EqualFold(name, "openconsole.exe")
}

func threeProcessWindowsPlatformHelper(pid int, procName string) bool {
	if !threeProcessWindowsPlatformHelperName(procName) {
		return false
	}
	got, err := dashboardProcessImage(pid)
	if err != nil {
		return false
	}
	got = strings.TrimSpace(got)
	return got != "" && threeProcessWindowsPlatformHelperName(filepath.Base(got))
}

func threeProcessRecordIdentityStamp(rec core.Record) (string, bool) {
	switch runtime.GOOS {
	case "linux":
		if rec.StartTicks == 0 {
			return "", false
		}
		return strconv.FormatUint(rec.StartTicks, 10), true
	case "darwin":
		t, err := time.Parse(time.RFC3339Nano, rec.StartedAt)
		if err != nil || t.IsZero() {
			return "", false
		}
		return fmt.Sprintf("%d:%d", t.Unix(), t.Nanosecond()/1000), true
	case "windows":
		t, err := time.Parse(time.RFC3339Nano, rec.StartedAt)
		if err != nil || t.IsZero() {
			return "", false
		}
		// FILETIME is 100ns ticks since 1601-01-01 UTC.
		ticks := uint64(t.Unix()+11644473600)*10_000_000 + uint64(t.Nanosecond()/100)
		return fmt.Sprintf("%d:%d", uint32(ticks>>32), uint32(ticks)), true
	default:
		return "", false
	}
}

func threeProcessAudit(t *testing.T, opts threeProcessAuditOptions) threeProcessAuditResult {
	t.Helper()
	res := threeProcessAuditResult{
		Records: threeProcessScanHolderRecords(t, []string{opts.StateDir, opts.CacheDir}),
	}
	roleByPID := map[int]string{}
	rootByPID := map[int]string{}
	recordByPID := map[int]threeProcessHolderFile{}
	addRole := func(pid int, role, root string) bool {
		if prev, ok := roleByPID[pid]; ok && prev != role {
			res.Violations = append(res.Violations, fmt.Sprintf("duplicate physical holder pid: root=%s role=%s pid=%d previous-role=%s", root, role, pid, prev))
			return false
		}
		roleByPID[pid] = role
		rootByPID[pid] = root
		return true
	}
	for _, rec := range res.Records {
		switch rec.Kind {
		case "core":
			res.CoreHolderPIDs = append(res.CoreHolderPIDs, rec.PID)
			if addRole(rec.PID, "core-holder", rec.Dir) {
				recordByPID[rec.PID] = rec
			}
		case "pty":
			res.PTYHolderPIDs = append(res.PTYHolderPIDs, rec.PID)
			if addRole(rec.PID, "pty-holder", rec.Dir) {
				recordByPID[rec.PID] = rec
			}
		case "shard":
			res.StandalonePIDs = append(res.StandalonePIDs, rec.PID)
			if addRole(rec.PID, "standalone-shard-holder", rec.Dir) {
				recordByPID[rec.PID] = rec
			}
			res.Violations = append(res.Violations, fmt.Sprintf("standalone shard holder detected: root=%s role=standalone-shard-holder pid=%d", rec.Dir, rec.PID))
		default:
			res.Violations = append(res.Violations, fmt.Sprintf("unsupported holder record: root=%s role=%s pid=%d kind=%s", rec.Dir, "unsupported-holder", rec.PID, rec.Kind))
		}
	}
	res.CoreHolderPIDs = threeProcessSortedUnique(res.CoreHolderPIDs)
	res.PTYHolderPIDs = threeProcessSortedUnique(res.PTYHolderPIDs)
	res.StandalonePIDs = threeProcessSortedUnique(res.StandalonePIDs)
	if _, clash := roleByPID[opts.DaemonPID]; clash {
		res.Violations = append(res.Violations, fmt.Sprintf("duplicate physical pid: root=%s role=daemon pid=%d clashes with holder role=%s", opts.StateDir, opts.DaemonPID, roleByPID[opts.DaemonPID]))
	}
	if opts.RequireLive {
		if len(res.CoreHolderPIDs) != 1 {
			res.Violations = append(res.Violations, fmt.Sprintf("live guard requires exactly one core-holder, found pids=%v", res.CoreHolderPIDs))
		}
		if len(res.PTYHolderPIDs) != 1 {
			res.Violations = append(res.Violations, fmt.Sprintf("live guard requires exactly one pty-holder, found pids=%v", res.PTYHolderPIDs))
		}
	}

	rootSet := map[int]bool{opts.DaemonPID: true}
	for pid := range roleByPID {
		rootSet[pid] = true
	}
	var roots []int
	for pid := range rootSet {
		roots = append(roots, pid)
	}
	sort.Ints(roots)
	procs, err := wsproctree.Snapshot(roots)
	if err != nil {
		t.Fatalf("process snapshot roots=%v: %v", roots, err)
	}
	byPID := map[int]wsproctree.Proc{}
	for _, p := range procs {
		byPID[p.PID] = p
	}
	for _, pid := range roots {
		if _, ok := byPID[pid]; ok {
			continue
		}
		role, root := roleByPID[pid], rootByPID[pid]
		if pid == opts.DaemonPID {
			role, root = "daemon", opts.StateDir
		}
		if role == "" {
			role, root = "unaccounted-root", opts.StateDir
		}
		res.Violations = append(res.Violations, fmt.Sprintf("rooted process missing from OS snapshot: root=%s role=%s pid=%d", root, role, pid))
	}
	for pid := range opts.ExpectedHostPIDs {
		if pid == opts.DaemonPID || roleByPID[pid] != "" || opts.DirectPayloads[pid] != "" {
			res.Violations = append(res.Violations, fmt.Sprintf("expected pi-fake-host-helper pid=%d collides with another role", pid))
		}
	}
	for pid := range opts.DirectPayloads {
		if pid == opts.DaemonPID || roleByPID[pid] != "" {
			res.Violations = append(res.Violations, fmt.Sprintf("direct payload pid=%d collides with another role", pid))
		}
	}

	coreHolderPID := 0
	if len(res.CoreHolderPIDs) == 1 {
		coreHolderPID = res.CoreHolderPIDs[0]
	}
	ptyHolderPID := 0
	if len(res.PTYHolderPIDs) == 1 {
		ptyHolderPID = res.PTYHolderPIDs[0]
	}
	foundHost := map[int]bool{}
	residentSet := map[int]bool{}
	procRoleByPID := map[int]string{}
	procRootByPID := map[int]string{}
	sort.Slice(procs, func(i, j int) bool { return procs[i].PID < procs[j].PID })
	for _, proc := range procs {
		pid := proc.PID
		out := threeProcessAuditProc{PID: pid, PPID: proc.PPID, Name: proc.Name}
		// Count resident ws-mcp strictly from the OS snapshot's physical
		// executable identity, including processes that have no holder record.
		physicalWsMCP := pid == opts.DaemonPID || threeProcessImageMatches(pid, opts.WsMCPPath)
		if physicalWsMCP {
			residentSet[pid] = true
		}
		switch {
		case pid == opts.DaemonPID:
			out.Role, out.Root = "daemon", opts.StateDir
		case roleByPID[pid] != "":
			out.Role, out.Root = roleByPID[pid], rootByPID[pid]
			if !physicalWsMCP {
				res.Violations = append(res.Violations, fmt.Sprintf("holder image mismatch: root=%s role=%s pid=%d ppid=%d name=%s want-image=%s", out.Root, out.Role, pid, proc.PPID, proc.Name, filepath.Base(opts.WsMCPPath)))
			}
			if rec, ok := recordByPID[pid]; ok {
				if want, hasIdentity := threeProcessRecordIdentityStamp(core.Record{StartedAt: rec.StartedAt, StartTicks: rec.StartTicks}); hasIdentity {
					stamp, stampErr := dashboardProcessIdentity(pid)
					if stampErr != nil || stamp == "" || stamp != want {
						res.Violations = append(res.Violations, fmt.Sprintf("holder kernel identity mismatch: root=%s role=%s pid=%d identity=%q err=%v want-identity=%s", out.Root, out.Role, pid, stamp, stampErr, want))
					}
				}
			}
		case opts.ExpectedHostPIDs[pid]:
			out.Role = "pi-fake-host-helper"
			out.Root = filepath.Join(opts.CacheDir, "holders-go", "shards")
			if coreHolderPID == 0 || proc.PPID != coreHolderPID {
				res.Violations = append(res.Violations, fmt.Sprintf("pi-fake-host-helper parent mismatch: root=%s role=%s pid=%d ppid=%d want-ppid=%d name=%s", out.Root, out.Role, pid, proc.PPID, coreHolderPID, proc.Name))
			}
			if !threeProcessImageMatches(pid, opts.ExePath) {
				res.Violations = append(res.Violations, fmt.Sprintf("pi-fake-host-helper image mismatch: root=%s role=%s pid=%d ppid=%d name=%s want-image=%s", out.Root, out.Role, pid, proc.PPID, proc.Name, filepath.Base(opts.ExePath)))
			}
			res.HelperPIDs = append(res.HelperPIDs, pid)
			foundHost[pid] = true
		case opts.DirectPayloads[pid] != "":
			out.Role = opts.DirectPayloads[pid]
			wantPPID := coreHolderPID
			if out.Role == "pty-payload" {
				out.Root = filepath.Join(opts.CacheDir, "holders-go", "pty")
				wantPPID = ptyHolderPID
			} else {
				out.Root = filepath.Join(opts.CacheDir, "holders-go")
			}
			if wantPPID == 0 || proc.PPID != wantPPID {
				res.Violations = append(res.Violations, fmt.Sprintf("direct payload parent mismatch: root=%s role=%s pid=%d ppid=%d want-ppid=%d name=%s", out.Root, out.Role, pid, proc.PPID, wantPPID, proc.Name))
			}
			if !threeProcessImageMatches(pid, opts.ExePath) {
				res.Violations = append(res.Violations, fmt.Sprintf("direct payload image mismatch: root=%s role=%s pid=%d ppid=%d name=%s want-image=%s", out.Root, out.Role, pid, proc.PPID, proc.Name, filepath.Base(opts.ExePath)))
			}
			res.DirectPayloadPIDs = append(res.DirectPayloadPIDs, pid)
		case proc.Name == "ps" && proc.PPID == opts.DaemonPID && !physicalWsMCP:
			out.Role, out.Root = "snapshot-helper", opts.StateDir
		case physicalWsMCP:
			out.Role, out.Root = "unexpected-ws-mcp", "(unmanaged)"
			res.Violations = append(res.Violations, fmt.Sprintf("unexpected ws-mcp resident process: root=%s role=%s pid=%d ppid=%d name=%s", out.Root, out.Role, pid, proc.PPID, proc.Name))
		case threeProcessWindowsPlatformHelper(pid, proc.Name):
			out.Role, out.Root = "windows-conpty-helper", "(platform)"
		default:
			out.Role, out.Root = "unexpected-resident", "(unmanaged)"
			res.Violations = append(res.Violations, fmt.Sprintf("unexpected resident process: root=%s role=%s pid=%d ppid=%d name=%s", out.Root, out.Role, pid, proc.PPID, proc.Name))
		}
		procRoleByPID[pid], procRootByPID[pid] = out.Role, out.Root
		res.Procs = append(res.Procs, out)
	}
	for pid := range opts.ExpectedHostPIDs {
		if !foundHost[pid] {
			res.Violations = append(res.Violations, fmt.Sprintf("expected pi-fake-host-helper pid=%d was not classified as a helper process", pid))
		}
	}
	res.HelperPIDs = threeProcessSortedUnique(res.HelperPIDs)
	res.DirectPayloadPIDs = threeProcessSortedUnique(res.DirectPayloadPIDs)
	for pid := range residentSet {
		res.Residents = append(res.Residents, pid)
	}
	sort.Ints(res.Residents)
	if len(res.Residents) > 3 {
		var parts []string
		for _, pid := range res.Residents {
			role := procRoleByPID[pid]
			root := procRootByPID[pid]
			if pid == opts.DaemonPID {
				role, root = "daemon", opts.StateDir
			}
			parts = append(parts, fmt.Sprintf("root=%s role=%s pid=%d", root, role, pid))
		}
		res.Violations = append(res.Violations, fmt.Sprintf("ws-mcp resident identities=%d exceed 3: %s", len(res.Residents), strings.Join(parts, "; ")))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "three-process census: daemon=%d state-root=%s cache-root=%s resident-identities=%d\n",
		opts.DaemonPID, opts.StateDir, opts.CacheDir, len(res.Residents))
	for _, rec := range res.Records {
		fmt.Fprintf(&b, "holder-record root=%s kind=%s id=%s pid=%d\n", rec.Dir, rec.Kind, rec.ID, rec.PID)
	}
	for _, p := range res.Procs {
		fmt.Fprintf(&b, "process root=%s role=%s pid=%d ppid=%d name=%s\n", p.Root, p.Role, p.PID, p.PPID, p.Name)
	}
	res.Report = b.String()
	return res
}

func threeProcessFailAudit(t *testing.T, audit threeProcessAuditResult) {
	t.Helper()
	if len(audit.Violations) == 0 {
		return
	}
	t.Fatalf("three-process guard violations:\n%s\n%s", strings.Join(audit.Violations, "\n"), audit.Report)
}

type threeProcessInventory struct {
	Tenants            map[string]core.ShardTenant
	Direct             map[string]core.Status
	HostPIDByTenant    map[string]int
	VirtualCount       int
	ShardPages         int
	ListPages          int
	ShardChildrenByKey map[string][]core.Status
}

func threeProcessInventoryState(t *testing.T, client *core.Client) threeProcessInventory {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	merged := map[string]core.ShardTenant{}
	seenPairs := map[string]bool{}
	after := ""
	shardState := ""
	shardPages := 0
	for {
		inv, err := client.ShardInventory(ctx, core.ShardInventoryOptions{ListOptions: core.ListOptions{After: after, Limit: 1}})
		if err != nil {
			t.Fatalf("ShardInventory after=%q: %v", after, err)
		}
		if shardState == "" {
			shardState = inv.State
		} else if inv.State != shardState {
			t.Fatalf("ShardInventory state changed across pages: %q -> %q", shardState, inv.State)
		}
		if len(inv.Tenants) == 0 {
			if inv.Next != "" {
				t.Fatalf("empty ShardInventory page carried next=%q after=%q", inv.Next, after)
			}
			break
		}
		lastPair := ""
		pagePairs := 0
		for _, tenant := range inv.Tenants {
			if tenant.TenantID == "" {
				t.Fatalf("ShardInventory page has empty tenant id after=%q", after)
			}
			existing, ok := merged[tenant.TenantID]
			if ok {
				if existing.Key != tenant.Key || existing.State != tenant.State {
					t.Fatalf("tenant %s metadata changed across pages", tenant.TenantID)
				}
			} else {
				existing = tenant
				existing.Children = nil
			}
			if len(tenant.Children) == 0 {
				pair := tenant.TenantID + "/"
				if seenPairs[pair] {
					t.Fatalf("ShardInventory repeated pair %q", pair)
				}
				seenPairs[pair] = true
				lastPair = pair
				pagePairs++
			}
			for _, child := range tenant.Children {
				pair := tenant.TenantID + "/" + child.ChildID
				if seenPairs[pair] {
					t.Fatalf("ShardInventory repeated pair %q", pair)
				}
				seenPairs[pair] = true
				lastPair = pair
				pagePairs++
				existing.Children = append(existing.Children, child)
			}
			merged[tenant.TenantID] = existing
		}
		if pagePairs == 0 {
			t.Fatalf("ShardInventory page had no position rows after=%q", after)
		}
		if inv.Next != "" {
			if inv.Next == after || inv.Next <= after {
				t.Fatalf("ShardInventory cursor did not advance: after=%q next=%q", after, inv.Next)
			}
			if inv.Next != lastPair {
				t.Fatalf("ShardInventory next=%q does not equal final page pair %q", inv.Next, lastPair)
			}
		}
		shardPages++
		if shardPages > 128 {
			t.Fatalf("ShardInventory pagination did not terminate")
		}
		if inv.Next == "" {
			break
		}
		after = inv.Next
	}

	raw := map[string]core.Status{}
	listAfter := ""
	listState := ""
	listPages := 0
	for {
		inv, err := client.List(ctx, core.ListOptions{After: listAfter, Limit: 1})
		if err != nil {
			t.Fatalf("Core List after=%q: %v", listAfter, err)
		}
		if listState == "" {
			listState = inv.State
		} else if inv.State != listState {
			t.Fatalf("Core List state changed across pages: %q -> %q", listState, inv.State)
		}
		if len(inv.Children) == 0 {
			if inv.Next != "" {
				t.Fatalf("empty Core List page carried next=%q after=%q", inv.Next, listAfter)
			}
			break
		}
		lastChild := ""
		for _, child := range inv.Children {
			if _, dup := raw[child.ChildID]; dup {
				t.Fatalf("Core List repeated child %s after=%q", child.ChildID, listAfter)
			}
			raw[child.ChildID] = child
			lastChild = child.ChildID
		}
		if inv.Next != "" {
			if inv.Next == listAfter || inv.Next <= listAfter {
				t.Fatalf("Core List cursor did not advance: after=%q next=%q", listAfter, inv.Next)
			}
			if inv.Next != lastChild {
				t.Fatalf("Core List next=%q does not equal final page child %q", inv.Next, lastChild)
			}
		}
		listPages++
		if listPages > 128 {
			t.Fatalf("Core List pagination did not terminate")
		}
		if inv.Next == "" {
			break
		}
		listAfter = inv.Next
	}

	shardRaw := map[string]core.Status{}
	hostPID := map[string]int{}
	childrenByKey := map[string][]core.Status{}
	virtual := 0
	for tenantID, tenant := range merged {
		if len(tenant.Children) == 0 {
			t.Fatalf("tenant %s has no children", tenantID)
		}
		var pid int
		for _, child := range tenant.Children {
			virtual++
			st, ok := raw[child.ChildID]
			if !ok {
				t.Fatalf("ShardInventory child %s missing from Core List", child.ChildID)
			}
			shardRaw[child.ChildID] = st
			if child.PID <= 0 || child.State != "running" || child.Exit != nil || child.PayloadPID != 0 {
				t.Fatalf("ShardInventory child %s status=%+v", child.ChildID, child)
			}
			if st.PID != child.PID || st.State != "running" || st.PayloadPID != 0 || st.Exit != nil {
				t.Fatalf("Core List child %s status=%+v does not match ShardInventory status=%+v", child.ChildID, st, child)
			}
			if pid == 0 {
				pid = child.PID
			} else if pid != child.PID {
				t.Fatalf("tenant %s children share neither host PID: %d vs %d", tenantID, pid, child.PID)
			}
			childrenByKey[tenant.Key.Profile] = append(childrenByKey[tenant.Key.Profile], child)
		}
		hostPID[tenantID] = pid
	}
	direct := map[string]core.Status{}
	for rawID, st := range raw {
		if _, isShard := shardRaw[rawID]; isShard {
			continue
		}
		direct[rawID] = st
	}
	return threeProcessInventory{
		Tenants: merged, Direct: direct, HostPIDByTenant: hostPID,
		VirtualCount: virtual, ShardPages: shardPages, ListPages: listPages,
		ShardChildrenByKey: childrenByKey,
	}
}

func threeProcessCheckHubListing(t *testing.T, hub *holderhub.Hub, inv threeProcessInventory) (map[string]int, map[string]int, map[int]string) {
	t.Helper()
	listing := hub.List()
	if listing.Incomplete {
		t.Fatalf("hub listing incomplete: holders=%d", len(listing.Holders))
	}
	byID := map[string]wsholder.Info{}
	for _, info := range listing.Holders {
		byID[info.ID] = info
	}
	if len(byID) != len(listing.Holders) {
		t.Fatalf("hub listing has duplicate IDs: holders=%d unique=%d", len(listing.Holders), len(byID))
	}
	directCore := map[string]int{}
	shardIDs := map[string]int{}
	for _, tenant := range inv.Tenants {
		for _, child := range tenant.Children {
			publicID := "gs-" + strings.ReplaceAll(child.ChildID, ":", "-")
			info, ok := byID[publicID]
			if !ok {
				t.Fatalf("hub listing missing shard child %s for %s", publicID, child.ChildID)
			}
			if !info.Attached || info.PID != child.PID || info.Child == nil ||
				info.Child.PID != child.PID || info.Child.State != "running" || info.Child.PayloadPID != 0 {
				t.Fatalf("hub shard listing %s info=%+v want pid=%d state=running payload=0", publicID, info, child.PID)
			}
			st, err := hub.Status(publicID)
			if err != nil || st.Child.PID != child.PID || st.Child.State != "running" || st.Child.PayloadPID != 0 {
				t.Fatalf("hub shard status %s=%+v err=%v", publicID, st, err)
			}
			shardIDs[publicID] = child.PID
		}
	}
	directPayloads := map[int]string{}
	for rawID, st := range inv.Direct {
		publicID := "gc-" + strings.ReplaceAll(rawID, ":", "-")
		info, ok := byID[publicID]
		if !ok {
			t.Fatalf("hub listing missing direct Core child %s for raw %s", publicID, rawID)
		}
		if !info.Attached || info.PID != st.PID || info.Child == nil ||
			info.Child.PID != st.PID || info.Child.State != "running" || info.Child.PayloadPID != 0 {
			t.Fatalf("hub direct Core listing %s info=%+v want pid=%d state=running payload=0", publicID, info, st.PID)
		}
		status, err := hub.Status(publicID)
		if err != nil || status.Child.PID != st.PID || status.Child.State != "running" || status.Child.PayloadPID != 0 {
			t.Fatalf("hub direct Core status %s=%+v err=%v", publicID, status, err)
		}
		directCore[publicID] = st.PID
		directPayloads[st.PID] = "core-payload"
	}
	directPTY := map[string]int{}
	for _, info := range listing.Holders {
		if !holderhub.IsPTYID(info.ID) {
			continue
		}
		if !info.Attached || info.PID <= 0 || info.Child == nil ||
			info.Child.PID != info.PID || info.Child.State != "running" || info.Child.PayloadPID != 0 {
			t.Fatalf("hub direct PTY listing %s info=%+v", info.ID, info)
		}
		status, err := hub.Status(info.ID)
		if err != nil || status.Child.PID != info.PID || status.Child.State != "running" || status.Child.PayloadPID != 0 {
			t.Fatalf("hub direct PTY status %s=%+v err=%v", info.ID, status, err)
		}
		directPTY[info.ID] = info.PID
		directPayloads[info.PID] = "pty-payload"
	}
	for _, info := range listing.Holders {
		switch {
		case holderhub.IsShardID(info.ID):
			if _, ok := shardIDs[info.ID]; !ok {
				t.Fatalf("unexpected shard listing id %s", info.ID)
			}
		case holderhub.IsCoreID(info.ID):
			if _, ok := directCore[info.ID]; !ok {
				t.Fatalf("unexpected direct Core listing id %s", info.ID)
			}
		case holderhub.IsPTYID(info.ID):
			if _, ok := directPTY[info.ID]; !ok {
				t.Fatalf("unexpected direct PTY listing id %s", info.ID)
			}
		default:
			t.Fatalf("unlisted holder id %s", info.ID)
		}
	}
	if len(directCore) != len(inv.Direct) {
		t.Fatalf("direct Core listing ids=%d raw=%d", len(directCore), len(inv.Direct))
	}
	if len(shardIDs) != inv.VirtualCount {
		t.Fatalf("shard listing ids=%d virtual children=%d", len(shardIDs), inv.VirtualCount)
	}
	if len(directPTY) != 1 {
		t.Fatalf("direct PTY holders=%d want 1", len(directPTY))
	}
	if len(listing.Holders) != len(inv.Direct)+1+inv.VirtualCount {
		t.Fatalf("hub listing count=%d want direct-core=%d pty=1 shards=%d", len(listing.Holders), len(inv.Direct), inv.VirtualCount)
	}
	return directCore, directPTY, directPayloads
}

func threeProcessAssertSharedProcessPIDs(t *testing.T, hub *holderhub.Hub, want map[int]bool, forbidden map[int]bool) []int {
	t.Helper()
	got := hub.SharedProcessPIDs()
	seen := map[int]bool{}
	for _, pid := range got {
		if pid <= 0 {
			t.Fatalf("SharedProcessPIDs contains nonpositive pid %d in %v", pid, got)
		}
		if seen[pid] {
			t.Fatalf("SharedProcessPIDs contains duplicate pid=%d in %v", pid, got)
		}
		if forbidden[pid] {
			t.Fatalf("SharedProcessPIDs attributes forbidden pid=%d in %v", pid, got)
		}
		if !want[pid] {
			t.Fatalf("SharedProcessPIDs contains unexpected pid=%d in %v want=%v", pid, got, want)
		}
		seen[pid] = true
	}
	if len(got) != len(want) {
		t.Fatalf("SharedProcessPIDs len=%d got=%v want=%v", len(got), got, want)
	}
	for pid := range want {
		if !seen[pid] {
			t.Fatalf("SharedProcessPIDs missing pid=%d got=%v want=%v", pid, got, want)
		}
	}
	return append([]int(nil), got...)
}

func threeProcessCleanupHolders(t *testing.T, roots []string) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var attached []core.Record
	for _, root := range roots {
		for _, kind := range []string{"", "pty", "shard"} {
			entries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: root, Kind: kind})
			if err != nil {
				t.Errorf("discover holders root=%s kind=%q: %v", root, threeProcessHolderKindLabel(kind), err)
				continue
			}
			for _, entry := range entries {
				// Unauthenticated discovery proves no ownership and never supplies
				// a PID or kernel identity for signaling.
				if entry.Authenticated {
					attached = append(attached, entry.Record)
				}
			}
		}
	}
	verifiedStampByPID := map[int]string{}
	refusedPID := map[int]bool{}
	zero := int64(0)
	for _, rec := range attached {
		c, err := core.Attach(ctx, rec)
		if err != nil {
			continue
		}
		// Capture the kernel birth identity while the authenticated holder
		// connection is live, then prove it matches the record identity.
		stamp, stampErr := dashboardProcessIdentity(rec.PID)
		expected, recordHasIdentity := threeProcessRecordIdentityStamp(rec)
		switch {
		case !recordHasIdentity:
			t.Logf("holder pid=%d id=%s record has no verifiable kernel birth identity; refusing signal", rec.PID, rec.ID)
		case stampErr != nil || stamp == "":
			t.Errorf("holder pid=%d id=%s kernel birth identity unavailable: %v; refusing signal", rec.PID, rec.ID, stampErr)
		case stamp != expected:
			t.Errorf("holder pid=%d id=%s kernel birth identity %s does not match record %s; refusing signal", rec.PID, rec.ID, stamp, expected)
		default:
			if prev, ok := verifiedStampByPID[rec.PID]; ok {
				if prev != stamp {
					t.Errorf("holder pid=%d conflicting verified identities %s and %s; refusing signal", rec.PID, prev, stamp)
					delete(verifiedStampByPID, rec.PID)
					refusedPID[rec.PID] = true
				}
			} else if !refusedPID[rec.PID] {
				verifiedStampByPID[rec.PID] = stamp
			}
		}
		_, _ = c.Shutdown(ctx, core.ShutdownOptions{GraceMS: &zero})
		c.Close()
	}
	var pids []int
	for pid := range verifiedStampByPID {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		if !wsstate.ProcessAlive(pid) {
			continue
		}
		cleanupHolderProcess(t, pid, verifiedStampByPID[pid])
	}
}

func TestThreeProcessLiveGuard(t *testing.T) {
	s := newThreeProcessStack(t)
	for _, dir := range []string{s.cache, s.slot, filepath.Join(s.cache, "peer"), filepath.Join(s.cache, "second")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s.hub = s.openHub()
	s.daemon = s.startDaemon(s.hub, s.home)
	threeProcessAssertFloor(t, s.dir)

	ptyID, err := s.hub.Launch(json.RawMessage(`{"kind":"terminal"}`))
	if err != nil {
		t.Fatalf("launch PTY holder: %v", err)
	}
	if !holderhub.IsPTYID(ptyID) {
		t.Fatalf("PTY launch returned non-PTY id %q", ptyID)
	}
	ptyPayloadPID := s.spawnDirect(ptyID, true)
	coreID, err := s.hub.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"worker"}`)})
	if err != nil {
		t.Fatalf("launch direct Core child: %v", err)
	}
	if !holderhub.IsCoreID(coreID) {
		t.Fatalf("Core launch returned non-Core id %q", coreID)
	}
	corePayloadPID := s.spawnDirect(coreID, false)

	tenantA := &threeProcessTenant{profile: "shared-a"}
	s.tenants = append(s.tenants, tenantA)
	peerA := s.launchShardSession("shared-a", "peer")
	tenantA.peerID, tenantA.peerName = peerA.ID, peerA.Name
	secondA := s.launchShardSession("shared-a", "second")
	tenantA.nonPeers = append(tenantA.nonPeers, secondA)
	tenantB := &threeProcessTenant{profile: "shared-b"}
	s.tenants = append(s.tenants, tenantB)
	peerB := s.launchShardSession("shared-b", "peer")
	tenantB.peerID, tenantB.peerName = peerB.ID, peerB.Name
	tenantA.opened, tenantB.opened = true, true

	for _, session := range s.sessions {
		sess := session
		wstestutil.Wait(t, "initial shard session output "+sess.ID, func() (bool, string) {
			return strings.Count(s.sink.output(sess.ID), "state-"+sess.Name) >= 1, s.sink.dump(sess.ID)
		})
	}

	records := threeProcessScanHolderRecords(t, []string{s.dir, s.cache})
	coreRecords := threeProcessRecordsByKind(records, "core")
	ptyRecords := threeProcessRecordsByKind(records, "pty")
	standaloneRecords := threeProcessRecordsByKind(records, "shard")
	if len(coreRecords) != 1 || len(ptyRecords) != 1 || len(standaloneRecords) != 0 {
		t.Fatalf("initial holder records: core=%d pty=%d standalone=%d", len(coreRecords), len(ptyRecords), len(standaloneRecords))
	}
	coreHolderPID := coreRecords[0].PID
	ptyHolderPID := ptyRecords[0].PID
	if coreHolderPID == ptyHolderPID || coreHolderPID == os.Getpid() || ptyHolderPID == os.Getpid() {
		t.Fatalf("holder identities are not distinct: daemon=%d core=%d pty=%d", os.Getpid(), coreHolderPID, ptyHolderPID)
	}

	coreRecord := threeProcessDiscoverAuth(t, s.cache, "")
	ptyRecord := threeProcessDiscoverAuth(t, s.cache, "pty")
	if coreRecord.PID != coreHolderPID || ptyRecord.PID != ptyHolderPID {
		t.Fatalf("discovered holder PIDs core=%d/%d pty=%d/%d differ from records", coreRecord.PID, coreHolderPID, ptyRecord.PID, ptyHolderPID)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	coreClient, err := core.Attach(ctx, coreRecord)
	cancel()
	if err != nil {
		t.Fatalf("attach Core holder: %v", err)
	}
	var attachedClient *core.Client = coreClient
	detachClient := func() {
		if attachedClient != nil {
			attachedClient.Close()
			attachedClient = nil
		}
	}
	t.Cleanup(detachClient)

	inv := threeProcessInventoryState(t, coreClient)
	if inv.ShardPages < 2 || inv.ListPages < 2 {
		t.Fatalf("pagination did not span pages: shard_pages=%d list_pages=%d", inv.ShardPages, inv.ListPages)
	}
	if len(inv.Tenants) != 2 || inv.VirtualCount != 3 {
		t.Fatalf("inventory tenants=%d virtual_children=%d want 2 and 3", len(inv.Tenants), inv.VirtualCount)
	}
	tenantByProfile := map[string]string{}
	hostPIDs := map[int]bool{}
	hostPIDByProfile := map[string]int{}
	for tenantID, tenant := range inv.Tenants {
		if tenant.Key.Harness != wsagent.BackendPiRPC || tenant.Key.Slot != "slot" || tenant.Key.CredGen != 1 {
			t.Fatalf("tenant %s unexpected key=%+v", tenantID, tenant.Key)
		}
		switch tenant.Key.Profile {
		case "shared-a":
			if len(tenant.Children) != 2 {
				t.Fatalf("tenant shared-a children=%d want 2", len(tenant.Children))
			}
		case "shared-b":
			if len(tenant.Children) != 1 {
				t.Fatalf("tenant shared-b children=%d want 1", len(tenant.Children))
			}
		default:
			t.Fatalf("unexpected tenant profile %q id=%s", tenant.Key.Profile, tenantID)
		}
		if _, dup := tenantByProfile[tenant.Key.Profile]; dup {
			t.Fatalf("duplicate tenant profile %s", tenant.Key.Profile)
		}
		tenantByProfile[tenant.Key.Profile] = tenantID
		pid := inv.HostPIDByTenant[tenantID]
		if pid <= 0 {
			t.Fatalf("tenant %s has no physical host PID", tenantID)
		}
		if hostPIDs[pid] {
			t.Fatalf("tenant %s shares host PID %d with another tenant", tenantID, pid)
		}
		hostPIDs[pid] = true
		hostPIDByProfile[tenant.Key.Profile] = pid
	}
	if len(tenantByProfile) != 2 || len(hostPIDs) != 2 {
		t.Fatalf("distinct tenant keys=%d host pids=%d", len(tenantByProfile), len(hostPIDs))
	}
	if hostPIDs[coreHolderPID] || hostPIDs[ptyHolderPID] || hostPIDs[os.Getpid()] {
		t.Fatalf("tenant host PIDs overlap holder/daemon: hosts=%v core=%d pty=%d daemon=%d", hostPIDs, coreHolderPID, ptyHolderPID, os.Getpid())
	}
	if inv.VirtualCount <= len(hostPIDs) {
		t.Fatalf("virtual children=%d do not exceed physical tenant hosts=%d", inv.VirtualCount, len(hostPIDs))
	}
	if hostPIDByProfile["shared-a"] == hostPIDByProfile["shared-b"] {
		t.Fatalf("distinct tenant keys share host pid %d", hostPIDByProfile["shared-a"])
	}

	directCore, directPTY, directPayloads := threeProcessCheckHubListing(t, s.hub, inv)
	if len(directCore) != 1 || len(directPTY) != 1 {
		t.Fatalf("direct holder listing core=%d pty=%d", len(directCore), len(directPTY))
	}
	if directPayloads[corePayloadPID] != "core-payload" || directPayloads[ptyPayloadPID] != "pty-payload" {
		t.Fatalf("direct payload attribution=%v want core pid %d and pty pid %d", directPayloads, corePayloadPID, ptyPayloadPID)
	}
	if directCore[coreID] != corePayloadPID {
		t.Fatalf("Core direct child id=%s pid=%d/%d", coreID, directCore[coreID], corePayloadPID)
	}
	if directPTY[ptyID] != ptyPayloadPID {
		t.Fatalf("PTY direct child id=%s pid=%d/%d", ptyID, directPTY[ptyID], ptyPayloadPID)
	}

	wantShared := map[int]bool{coreHolderPID: true, ptyHolderPID: true}
	for pid := range hostPIDs {
		wantShared[pid] = true
	}
	forbidden := map[int]bool{os.Getpid(): true, corePayloadPID: true, ptyPayloadPID: true}
	sharedBefore := threeProcessAssertSharedProcessPIDs(t, s.hub, wantShared, forbidden)
	if len(sharedBefore) != 4 {
		t.Fatalf("SharedProcessPIDs=%v want 4 identities (2 holders + 2 tenant hosts)", sharedBefore)
	}
	for _, pid := range sharedBefore {
		if pid == corePayloadPID || pid == ptyPayloadPID || pid == os.Getpid() {
			t.Fatalf("SharedProcessPIDs=%v included direct payload or daemon pid %d", sharedBefore, pid)
		}
	}
	for pid := range hostPIDs {
		if !wsstate.ProcessAlive(pid) {
			t.Fatalf("tenant host pid=%d is not alive", pid)
		}
	}
	for _, session := range s.sessions {
		sess := session
		if err := s.hub.Input(sess.ID, []byte("{\"type\":\"get_state\"}\n"), false); err != nil {
			t.Fatalf("live probe input %s: %v", sess.ID, err)
		}
		wstestutil.Wait(t, "live tenant output "+sess.ID, func() (bool, string) {
			return strings.Count(s.sink.output(sess.ID), "state-"+sess.Name) >= 2, s.sink.dump(sess.ID)
		})
	}
	for _, id := range []string{coreID, ptyID} {
		if err := s.hub.Input(id, threeProcessDirectInput(runtime.GOOS, id, "live"), false); err != nil {
			t.Fatalf("direct live probe %s: %v", id, err)
		}
		wstestutil.Wait(t, "direct live output "+id, func() (bool, string) {
			return strings.Contains(s.sink.output(id), "REPLY[live]"), s.sink.dump(id)
		})
	}

	expectedHostPIDs := map[int]bool{}
	for pid := range hostPIDs {
		expectedHostPIDs[pid] = true
	}
	auditBefore := threeProcessAudit(t, threeProcessAuditOptions{
		StateDir: s.dir, CacheDir: s.cache, DaemonPID: os.Getpid(),
		ExpectedHostPIDs: expectedHostPIDs, DirectPayloads: directPayloads,
		ExePath: s.exe, WsMCPPath: threeProcessExpectedHolderPath(runtime.GOOS, s.dir, s.identity.Path), RequireLive: true,
	})
	threeProcessFailAudit(t, auditBefore)
	if len(auditBefore.Residents) != 3 {
		t.Fatalf("resident ws-mcp identities=%v want 3 (daemon, core-holder, pty-holder)", auditBefore.Residents)
	}
	if len(auditBefore.HelperPIDs) != len(hostPIDs) || len(auditBefore.DirectPayloadPIDs) != 2 {
		t.Fatalf("census helpers=%v direct_payloads=%v", auditBefore.HelperPIDs, auditBefore.DirectPayloadPIDs)
	}
	if len(auditBefore.CoreHolderPIDs) != 1 || auditBefore.CoreHolderPIDs[0] != coreHolderPID ||
		len(auditBefore.PTYHolderPIDs) != 1 || auditBefore.PTYHolderPIDs[0] != ptyHolderPID ||
		len(auditBefore.StandalonePIDs) != 0 {
		t.Fatalf("census holder roles core=%v pty=%v standalone=%v", auditBefore.CoreHolderPIDs, auditBefore.PTYHolderPIDs, auditBefore.StandalonePIDs)
	}
	for _, proc := range auditBefore.Procs {
		if proc.Role == "pi-fake-host-helper" && !expectedHostPIDs[proc.PID] {
			t.Fatalf("unexpected helper pid=%d", proc.PID)
		}
		if proc.Role == "unexpected-resident" {
			t.Fatalf("unexpected resident in audit: %+v", proc)
		}
	}

	// Same-minor successor restart: release the first daemon lock without
	// stopping holder children, adopt the existing Core/PTY generations, and
	// recover every live shard and direct child in place.
	detachClient()
	if s.daemon == nil {
		t.Fatal("missing first daemon")
	}
	s.daemon.Close()
	wstestutil.WaitSignal(t, "first daemon closed", s.daemon.Done())
	s.daemon = nil
	if s.hub == nil {
		t.Fatal("missing first hub")
	}
	s.hub.Close()
	s.hub = nil

	h2 := s.openHub()
	s.hub = h2
	d2 := s.startDaemon(h2, s.home2)
	s.daemon = d2
	threeProcessAssertFloor(t, s.dir)
	h2.Scan()
	wstestutil.Wait(t, "successor recovered live shard tenants and direct children", func() (bool, string) {
		all := h2.List()
		if all.Incomplete {
			return false, fmt.Sprintf("listing incomplete holders=%d", len(all.Holders))
		}
		shards := h2.ListForStartup(true)
		if shards.Incomplete {
			return false, "shard listing incomplete"
		}
		byID := map[string]wsholder.Info{}
		for _, info := range all.Holders {
			byID[info.ID] = info
		}
		for _, session := range s.sessions {
			info, ok := byID[session.ID]
			if !ok || !info.Attached || info.PID != session.PID || info.Child == nil ||
				info.Child.PID != session.PID || info.Child.State != "running" || info.Child.PayloadPID != 0 {
				return false, fmt.Sprintf("shard %s not recovered: info=%+v ok=%v want_pid=%d", session.ID, info, ok, session.PID)
			}
		}
		for id, pid := range map[string]int{coreID: corePayloadPID, ptyID: ptyPayloadPID} {
			info, ok := byID[id]
			if !ok || !info.Attached || info.PID != pid || info.Child == nil ||
				info.Child.PID != pid || info.Child.State != "running" || info.Child.PayloadPID != 0 {
				return false, fmt.Sprintf("direct child %s not recovered: info=%+v ok=%v want_pid=%d", id, info, ok, pid)
			}
		}
		return true, ""
	})

	coreRecord2 := threeProcessDiscoverAuth(t, s.cache, "")
	ptyRecord2 := threeProcessDiscoverAuth(t, s.cache, "pty")
	if coreRecord2.ID != coreRecord.ID || coreRecord2.PID != coreRecord.PID || ptyRecord2.ID != ptyRecord.ID || ptyRecord2.PID != ptyRecord.PID {
		t.Fatalf("successor replaced holder generations: core %s/%d -> %s/%d pty %s/%d -> %s/%d",
			coreRecord.ID, coreRecord.PID, coreRecord2.ID, coreRecord2.PID,
			ptyRecord.ID, ptyRecord.PID, ptyRecord2.ID, ptyRecord2.PID)
	}
	ctx2, cancel2 := wstestutil.WaitContext(t)
	coreClient2, err := core.Attach(ctx2, coreRecord2)
	cancel2()
	if err != nil {
		t.Fatalf("attach successor Core holder: %v", err)
	}
	attachedClient = coreClient2
	inv2 := threeProcessInventoryState(t, coreClient2)
	if len(inv2.Tenants) != len(inv.Tenants) || inv2.VirtualCount != inv.VirtualCount {
		t.Fatalf("successor inventory tenants=%d virtual=%d want %d/%d", len(inv2.Tenants), inv2.VirtualCount, len(inv.Tenants), inv.VirtualCount)
	}
	for tenantID, oldTenant := range inv.Tenants {
		newTenant, ok := inv2.Tenants[tenantID]
		if !ok || newTenant.Key != oldTenant.Key || newTenant.State != oldTenant.State || len(newTenant.Children) != len(oldTenant.Children) {
			t.Fatalf("successor tenant %s not recovered identically", tenantID)
		}
		if inv2.HostPIDByTenant[tenantID] != inv.HostPIDByTenant[tenantID] {
			t.Fatalf("successor tenant %s host pid changed %d -> %d", tenantID, inv.HostPIDByTenant[tenantID], inv2.HostPIDByTenant[tenantID])
		}
		oldChildren := map[string]core.Status{}
		for _, child := range oldTenant.Children {
			oldChildren[child.ChildID] = child
		}
		for _, child := range newTenant.Children {
			old, ok := oldChildren[child.ChildID]
			if !ok || old.PID != child.PID || old.State != child.State || child.State != "running" || child.PayloadPID != 0 {
				t.Fatalf("successor tenant %s child %s changed", tenantID, child.ChildID)
			}
		}
	}
	if len(inv2.Direct) != len(inv.Direct) {
		t.Fatalf("successor direct Core children=%d want %d", len(inv2.Direct), len(inv.Direct))
	}
	for rawID, old := range inv.Direct {
		now, ok := inv2.Direct[rawID]
		if !ok || now.PID != old.PID || now.State != "running" || now.PayloadPID != 0 {
			t.Fatalf("successor direct Core child %s changed", rawID)
		}
	}
	directCore2, directPTY2, directPayloads2 := threeProcessCheckHubListing(t, h2, inv2)
	if directCore2[coreID] != corePayloadPID || directPTY2[ptyID] != ptyPayloadPID {
		t.Fatalf("successor direct ids changed core=%v pty=%v", directCore2, directPTY2)
	}
	threeProcessAssertSharedProcessPIDs(t, h2, wantShared, forbidden)
	const successorMarker = "successor-after-restart"
	for _, session := range s.sessions {
		sess := session
		probe := fmt.Sprintf("{\"type\":\"get_state\",\"marker\":%q}\n", successorMarker)
		if err := h2.Input(sess.ID, []byte(probe), false); err != nil {
			t.Fatalf("successor shard input %s: %v", sess.ID, err)
		}
		reply := "state-" + sess.Name + "-" + successorMarker
		wstestutil.Wait(t, "successor shard output "+sess.ID, func() (bool, string) {
			return strings.Count(s.sink.output(sess.ID), reply) == 1, s.sink.dump(sess.ID)
		})
	}
	for _, id := range []string{coreID, ptyID} {
		if err := h2.Input(id, threeProcessDirectInput(runtime.GOOS, id, "reopen"), false); err != nil {
			t.Fatalf("successor direct input %s: %v", id, err)
		}
		wstestutil.Wait(t, "successor direct output "+id, func() (bool, string) {
			return strings.Contains(s.sink.output(id), "REPLY[reopen]"), s.sink.dump(id)
		})
	}
	auditAfter := threeProcessAudit(t, threeProcessAuditOptions{
		StateDir: s.dir, CacheDir: s.cache, DaemonPID: os.Getpid(),
		ExpectedHostPIDs: expectedHostPIDs, DirectPayloads: directPayloads2,
		ExePath: s.exe, WsMCPPath: threeProcessExpectedHolderPath(runtime.GOOS, s.dir, s.identity.Path), RequireLive: true,
	})
	threeProcessFailAudit(t, auditAfter)
	if len(auditAfter.Residents) != 3 {
		t.Fatalf("successor resident ws-mcp identities=%v want 3", auditAfter.Residents)
	}
	if len(auditAfter.HelperPIDs) != len(hostPIDs) || len(auditAfter.DirectPayloadPIDs) != 2 {
		t.Fatalf("successor census helpers=%v direct_payloads=%v", auditAfter.HelperPIDs, auditAfter.DirectPayloadPIDs)
	}

	s.teardown(true)
}

func TestThreeProcessStandaloneSelectionRejected(t *testing.T) {
	s := newThreeProcessStack(t)
	s.daemon = s.startDaemon(nil, s.home)
	threeProcessAssertFloor(t, s.dir)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	instances := []struct {
		cacheDir string
		instance string
	}{
		{s.cache, "0123456789abcdef0000000000000001"},
		{s.dir, "fedcba98765432100000000000000002"},
	}
	for _, item := range instances {
		mgr, err := core.NewManager(core.EnsureOptions{CacheDir: item.cacheDir, Executable: s.identity})
		if err != nil {
			t.Fatalf("standalone Core manager cache=%s: %v", item.cacheDir, err)
		}
		s.managers = append(s.managers, mgr)
		shardMgr, err := mgr.ShardManagerFor(item.instance, core.ShardAdapterFramed)
		if err != nil {
			t.Fatalf("standalone ShardManagerFor instance=%s: %v", item.instance, err)
		}
		s.managers = append(s.managers, shardMgr)
		client, err := shardMgr.Ensure(ctx)
		if err != nil {
			t.Fatalf("standalone shard Ensure instance=%s cache=%s: %v", item.instance, item.cacheDir, err)
		}
		if client == nil {
			t.Fatalf("standalone shard Ensure instance=%s returned no client", item.instance)
		}
	}

	records := threeProcessScanHolderRecords(t, []string{s.dir, s.cache})
	standalone := threeProcessRecordsByKind(records, "shard")
	if len(standalone) != 2 {
		t.Fatalf("standalone records=%d want 2", len(standalone))
	}
	dirByRoot := map[string]string{
		"cache": filepath.Join(s.cache, "holders-go", "shards"),
		"state": filepath.Join(s.dir, "holders-go", "shards"),
	}
	pidByRoot := map[string]int{}
	tokenByRoot := map[string]string{}
	for _, rec := range standalone {
		switch rec.Dir {
		case dirByRoot["cache"]:
			pidByRoot["cache"] = rec.PID
			tokenByRoot["cache"] = rec.Token
		case dirByRoot["state"]:
			pidByRoot["state"] = rec.PID
			tokenByRoot["state"] = rec.Token
		default:
			t.Fatalf("unexpected standalone record dir %s", rec.Dir)
		}
		if rec.Token == "" {
			t.Fatalf("standalone record root=%s has empty token", rec.Dir)
		}
	}
	if len(pidByRoot) != 2 || pidByRoot["cache"] == pidByRoot["state"] || pidByRoot["cache"] == os.Getpid() || pidByRoot["state"] == os.Getpid() {
		t.Fatalf("standalone pids not distinct: %v daemon=%d", pidByRoot, os.Getpid())
	}

	audit := threeProcessAudit(t, threeProcessAuditOptions{
		StateDir: s.dir, CacheDir: s.cache, DaemonPID: os.Getpid(),
		ExpectedHostPIDs: map[int]bool{}, DirectPayloads: map[int]string{},
		ExePath: s.exe, WsMCPPath: s.identity.Path, RequireLive: false,
	})
	if len(audit.StandalonePIDs) != 2 {
		t.Fatalf("audit standalone pids=%v want 2", audit.StandalonePIDs)
	}
	if len(audit.Residents) != 3 {
		t.Fatalf("resident identities=%v want 3 (daemon + two standalone, at cap)", audit.Residents)
	}
	if len(audit.Violations) != 2 {
		t.Fatalf("violations=%v want exactly the two standalone detections\n%s", audit.Violations, audit.Report)
	}
	joinedViolations := strings.Join(audit.Violations, "\n")
	for _, violation := range audit.Violations {
		if !strings.Contains(violation, "role=standalone-shard-holder") {
			t.Fatalf("non-standalone violation: %s", violation)
		}
		if strings.Contains(violation, "exceed 3") {
			t.Fatalf("standalone rejection relied on process cap instead of standalone detection: %s", violation)
		}
	}
	for rootName, dir := range dirByRoot {
		pidText := strconv.Itoa(pidByRoot[rootName])
		if !strings.Contains(audit.Report, "root="+dir) {
			t.Fatalf("report missing standalone root %s:\n%s", dir, audit.Report)
		}
		if !strings.Contains(joinedViolations, dir) || !strings.Contains(joinedViolations, pidText) {
			t.Fatalf("violations missing root=%s pid=%s:\n%s", dir, pidText, joinedViolations)
		}
		if !strings.Contains(audit.Report, "role=standalone-shard-holder") {
			t.Fatalf("report missing standalone role:\n%s", audit.Report)
		}
		token := tokenByRoot[rootName]
		if token == "" {
			t.Fatalf("missing standalone token for leak assertion root=%s", dir)
		}
		if strings.Contains(audit.Report, token) || strings.Contains(joinedViolations, token) {
			t.Fatalf("standalone credential leaked into diagnostics for root=%s", dir)
		}
	}

	pidsToCheck := []int{pidByRoot["cache"], pidByRoot["state"]}
	s.teardown(true)
	for _, pid := range pidsToCheck {
		if wsstate.ProcessAlive(pid) {
			t.Fatalf("standalone holder pid=%d still alive after cleanup", pid)
		}
	}
}
