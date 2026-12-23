package wsproctree

// Synthetic Census/ForceStop suites built entirely on an injected
// fake CutoverBackend: no real process table is ever read and no real
// process is ever signalled (see InstallCutoverBackend). These tests
// are shared coverage for every GOOS; the platform-tagged files
// (cutover_posix_test.go, cutover_windows_test.go) add OS-flavoured
// scenarios that reuse the helpers below.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- fake backend -----------------------------------------------------

type cutoverFakeKill struct {
	PID   int
	Birth string
	Force bool
}

type cutoverFakeBackend struct {
	mu sync.Mutex

	selfPID   int
	ownUser   string
	userErr   error
	listErr   error
	procs     map[int]ProcInfo
	remove    bool // default Terminate behaviour: delete the row
	survive   map[int]int
	termErr   error
	inspErrs  map[int]error
	inspOver  map[int]ProcInfo
	killed    []cutoverFakeKill
	onInspect func(f *cutoverFakeBackend, pid int)
	onTerm    func(f *cutoverFakeBackend, p ProcInfo, force bool)
}

func newCutoverFakeBackend(selfPID int, ownUser string) *cutoverFakeBackend {
	return &cutoverFakeBackend{
		selfPID:  selfPID,
		ownUser:  ownUser,
		procs:    map[int]ProcInfo{},
		remove:   true,
		survive:  map[int]int{},
		inspErrs: map[int]error{},
		inspOver: map[int]ProcInfo{},
	}
}

func (f *cutoverFakeBackend) add(p ProcInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.procs[p.PID] = p
}

func (f *cutoverFakeBackend) get(pid int) (ProcInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.procs[pid]
	return p, ok
}

func (f *cutoverFakeBackend) killPIDs() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int, 0, len(f.killed))
	for _, k := range f.killed {
		out = append(out, k.PID)
	}
	return out
}

func (f *cutoverFakeBackend) kills() []cutoverFakeKill {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cutoverFakeKill(nil), f.killed...)
}

func (f *cutoverFakeBackend) List(ctx context.Context) ([]ProcInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	pids := make([]int, 0, len(f.procs))
	for pid := range f.procs {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	out := make([]ProcInfo, 0, len(pids))
	for _, pid := range pids {
		out = append(out, f.procs[pid])
	}
	return out, nil
}

func (f *cutoverFakeBackend) Inspect(ctx context.Context, pid int) (ProcInfo, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onInspect != nil {
		f.onInspect(f, pid)
	}
	if err := f.inspErrs[pid]; err != nil {
		return ProcInfo{}, false, err
	}
	if p, ok := f.inspOver[pid]; ok {
		return p, true, nil
	}
	p, ok := f.procs[pid]
	return p, ok, nil
}

func (f *cutoverFakeBackend) CurrentUser(ctx context.Context) (string, error) {
	return f.ownUser, f.userErr
}

func (f *cutoverFakeBackend) SelfPID() int { return f.selfPID }

func (f *cutoverFakeBackend) Terminate(ctx context.Context, p ProcInfo, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.killed = append(f.killed, cutoverFakeKill{PID: p.PID, Birth: p.Birth, Force: force})
	if f.termErr != nil {
		return f.termErr
	}
	if f.survive[p.PID] > 0 {
		f.survive[p.PID]--
		if f.onTerm != nil {
			f.onTerm(f, p, force)
		}
		return nil
	}
	if f.onTerm != nil {
		f.onTerm(f, p, force)
		return nil
	}
	if f.remove {
		delete(f.procs, p.PID)
	}
	return nil
}

// --- builders and seed writers ----------------------------------------

var cutoverTestBirthTime = time.Date(2026, 12, 23, 4, 5, 6, 0, time.UTC)

const (
	cutoverTestOwnUser   = "uid:501"
	cutoverTestOtherUser = "uid:502"
)

func installCutoverFake(t *testing.T, f *cutoverFakeBackend) {
	t.Helper()
	restore := InstallCutoverBackend(f)
	t.Cleanup(restore)
}

func cutoverFakeProc(pid, ppid int, image, uid string) ProcInfo {
	return ProcInfo{
		PID:          pid,
		PPID:         ppid,
		Image:        image,
		UID:          uid,
		Birth:        fmt.Sprintf("birth-%d", pid),
		BirthTime:    cutoverTestBirthTime,
		Cmdline:      []string{image},
		CmdlineKnown: true,
	}
}

func writeCutoverGoHolderSeed(t *testing.T, base, subdir, name string, pid int, startedAt time.Time, startTicks uint64) {
	t.Helper()
	dir := filepath.Join(base, cutoverGoHoldersDir)
	if subdir != "" {
		dir = filepath.Join(dir, subdir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fields := []string{fmt.Sprintf("%q:%d", "pid", pid), fmt.Sprintf("%q:%q", "binary_hash", "deadbeefcafe")}
	if !startedAt.IsZero() {
		fields = append(fields, fmt.Sprintf("%q:%q", "started_at", startedAt.Format(time.RFC3339Nano)))
	}
	if startTicks != 0 {
		fields = append(fields, fmt.Sprintf("%q:%d", "start_ticks", startTicks))
	}
	body := "{" + strings.Join(fields, ",") + "}\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeCutoverLegacySeed writes holders/<id>/descriptor.json under base
// and returns the staged script path (holder-<frag>.py, frag a prefix
// of scriptHash) and the holder directory, for building argv rows.
func writeCutoverLegacySeed(t *testing.T, base, holderID string, pid int, startedAt time.Time, scriptHash string) (scriptPath, holderDir string) {
	t.Helper()
	holderDir = filepath.Join(base, cutoverLegacyDir, holderID)
	if err := os.MkdirAll(holderDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stamp := strconv.FormatFloat(float64(startedAt.UnixNano())/float64(time.Second), 'f', 3, 64)
	body := fmt.Sprintf("{\"id\":%q,\"pid\":%d,\"started_at\":%s,\"script_hash\":%q}\n", holderID, pid, stamp, scriptHash)
	if err := os.WriteFile(filepath.Join(holderDir, "descriptor.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	frag := scriptHash
	if len(frag) > 6 {
		frag = frag[:6]
	}
	scriptPath = filepath.Join(base, cutoverLegacyDir, cutoverLegacyBin, "holder-"+frag+".py")
	return scriptPath, holderDir
}

func cutoverLegacyArgv(pythonImage, scriptPath, holderDir, holderID string) []string {
	return []string{pythonImage, scriptPath, "--dir", holderDir, "--id", holderID}
}

// --- assertion helpers -------------------------------------------------

func cutoverAssertSurvivorPIDs(t *testing.T, got []Survivor, want ...int) {
	t.Helper()
	gotPIDs := make([]int, 0, len(got))
	for _, s := range got {
		gotPIDs = append(gotPIDs, s.PID)
	}
	if len(want) == 0 {
		want = []int{}
	}
	if !reflect.DeepEqual(gotPIDs, want) {
		t.Fatalf("survivor PIDs = %v (all: %+v), want %v", gotPIDs, got, want)
	}
}

func cutoverAssertErrIs(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("err = %v, want it to wrap %v", err, target)
	}
}

// --- Census: owned trees ------------------------------------------------

func TestCensusOwnedProcessTrees(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser

	// CLI ws-mcp tree.
	fake.add(ProcInfo{PID: 100, PPID: 1, Image: "ws-mcp", ImagePath: filepath.Join(stateDir, "bin", "ws-mcp"), UID: own, Birth: "birth-100", BirthTime: cutoverTestBirthTime, CmdlineKnown: true})
	fake.add(cutoverFakeProc(101, 100, "ws-helper", own))
	fake.add(cutoverFakeProc(102, 101, "ws-helper-minor", own))
	// Dashboard tree.
	fake.add(cutoverFakeProc(110, 1, "ws-mcp-dashboard", own))
	fake.add(cutoverFakeProc(111, 110, "dashboard-child", own))
	// Staged hashed builds, variant suffix, truncated Linux comm.
	fake.add(cutoverFakeProc(120, 1, "ws-mcp-dashboard-0123456789abcdef", own))
	fake.add(cutoverFakeProc(121, 1, "ws-mcp-dashboard-fedcba9876543210.v2-0123456789ab.exe", own))
	fake.add(cutoverFakeProc(122, 1, "ws-mcp-aaaabbbbccccdddd", own))
	fake.add(cutoverFakeProc(123, 1, "ws-mcp-dashboar", own))
	// Record-verified Go holders in all three namespaces.
	writeCutoverGoHolderSeed(t, stateDir, "", "holder-a.json", 130, cutoverTestBirthTime, 0)
	fake.add(cutoverFakeProc(130, 1, "ws-holder", own))
	fake.add(cutoverFakeProc(131, 130, "holder-child", own))
	writeCutoverGoHolderSeed(t, stateDir, "pty", "holder-b.json", 132, cutoverTestBirthTime, 0)
	fake.add(cutoverFakeProc(132, 1, "ws-holder", own))
	writeCutoverGoHolderSeed(t, stateDir, "shards", "holder-c.json", 133, cutoverTestBirthTime, 0)
	fake.add(cutoverFakeProc(133, 1, "ws-holder", own))
	// Verified legacy Python holder under the dashboard base.
	dashBase := filepath.Join(stateDir, cutoverDashboardDir)
	script, holderDir := writeCutoverLegacySeed(t, dashBase, "legacy1", 140, cutoverTestBirthTime, "abc123def4567890")
	legacy := cutoverFakeProc(140, 1, "python3", own)
	legacy.Cmdline = cutoverLegacyArgv("python3", script, holderDir, "legacy1")
	fake.add(legacy)
	fake.add(cutoverFakeProc(141, 140, "holder-worker", own))

	// Unrelated and lookalike processes are never in scope.
	fake.add(cutoverFakeProc(200, 1, "chrome", own))
	py := cutoverFakeProc(201, 1, "python3", own)
	py.Cmdline = []string{"python3", "-m", "http.server"}
	fake.add(py)
	for pid, image := range map[int]string{
		202: "ws-mcp-evil",
		203: "ws-mcp-dashboard-extra",
		204: "ws-mcp-dashboard-xyz",
		205: "ws-mcp-dashboard-0123456789abcdeg",
		206: "not-ws-mcp",
		207: "ws-mcpd",
	} {
		fake.add(cutoverFakeProc(pid, 1, image, own))
	}
	ghost := cutoverFakeProc(208, 1, "python3", own)
	ghost.Cmdline = []string{"python3",
		filepath.Join(stateDir, "holders", "bin", "holder-ffffff.py"),
		"--dir", filepath.Join(stateDir, "holders", "ghost"), "--id", "ghost"}
	fake.add(ghost)

	got, err := Census(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("Census: %v", err)
	}
	cutoverAssertSurvivorPIDs(t, got, 100, 101, 102, 110, 111, 120, 121, 122, 123, 130, 131, 132, 133, 140, 141)
	// Census is read-only.
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("Census terminated %d processes, want 0", n)
	}
}

// --- Census/ForceStop: user proof ---------------------------------------

func TestCensusForeignUnknownAndIntermediateUsers(t *testing.T) {
	t.Run("foreign root is blocked and named", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(200, 1, "ws-mcp", cutoverTestOtherUser))
		fake.add(cutoverFakeProc(201, 200, "child", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 200, 201)
	})
	t.Run("unknown owner candidate is blocked", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(210, 1, "ws-mcp-dashboard", "")
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 210)
	})
	t.Run("current user unknown blocks every candidate", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, "")
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(220, 1, "ws-mcp", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 220)
	})
	t.Run("current user error is an incomplete-proof gap", func(t *testing.T) {
		stateDir := t.TempDir()
		sentinel := errors.New("token query denied")
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		fake.userErr = sentinel
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(230, 1, "ws-mcp", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertErrIs(t, err, sentinel)
		cutoverAssertSurvivorPIDs(t, got, 230)
		// ForceStop must not signal anything over that gap either.
		if _, err := ForceStop(context.Background(), stateDir); err == nil {
			t.Fatal("ForceStop over a current-user gap returned nil error")
		}
		if n := len(fake.kills()); n != 0 {
			t.Fatalf("ForceStop signalled %d processes over a proof gap", n)
		}
	})
	t.Run("foreign intermediate breaks the tree", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(240, 1, "ws-mcp", cutoverTestOwnUser))
		fake.add(cutoverFakeProc(241, 240, "foreign-intermediate", cutoverTestOtherUser))
		fake.add(cutoverFakeProc(242, 241, "grandchild", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 240, 241, 242)
	})
}

func TestForceStopForeignNeverTerminated(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(500, 1, "ws-mcp", cutoverTestOwnUser))
	fake.add(cutoverFakeProc(501, 500, "child", cutoverTestOwnUser))
	fake.add(cutoverFakeProc(510, 1, "ws-mcp", cutoverTestOtherUser))
	fake.add(cutoverFakeProc(511, 510, "child", cutoverTestOwnUser))

	// Current engine semantics: a blocked foreign candidate makes the
	// census proof incomplete and ForceStop refuses to signal anything
	// at all over that gap, even the proven owned tree. Foreign
	// processes are therefore never terminated here; whether partial
	// progress on killable trees should proceed alongside is tracked
	// as a production-defect candidate in the handoff, not fixed by
	// this test-only leaf.
	got, err := ForceStop(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	cutoverAssertSurvivorPIDs(t, got, 500, 501, 510, 511)
	if kills := fake.killPIDs(); len(kills) != 0 {
		t.Fatalf("terminated PIDs = %v, want none over an incomplete-proof gap", kills)
	}
	for _, pid := range []int{500, 510} {
		if _, ok := fake.get(pid); !ok {
			t.Fatalf("pid %d row vanished; nothing may be signalled over a proof gap", pid)
		}
	}
}

// --- self / launcher ancestry -------------------------------------------

func TestCensusSelfAndLauncherAncestryExcluded(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(300, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser
	// Self (300) -> launcher (299) -> grand-launcher (298), all with
	// in-scope image names; every one must be excluded.
	fake.add(cutoverFakeProc(300, 299, "ws-mcp", own))
	fake.add(cutoverFakeProc(299, 298, "ws-mcp-dashboard", own))
	fake.add(cutoverFakeProc(298, 1, "ws-mcp", own))
	// A child of self is not a root and not a descendant of any root.
	fake.add(cutoverFakeProc(301, 300, "helper", own))
	// Other branches off the launcher are ordinary roots.
	fake.add(cutoverFakeProc(302, 299, "ws-mcp", own))
	fake.add(cutoverFakeProc(303, 302, "helper", own))
	fake.add(cutoverFakeProc(310, 299, "ws-mcp-dashboard", own))
	fake.add(cutoverFakeProc(311, 310, "helper", own))

	got, err := Census(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("Census: %v", err)
	}
	cutoverAssertSurvivorPIDs(t, got, 302, 303, 310, 311)
}

func TestCutoverAncestryBrokenChainAndCycle(t *testing.T) {
	byPID := map[int]ProcInfo{
		10: {PID: 10, PPID: 11},
		11: {PID: 11, PPID: 10}, // cycle must terminate
	}
	got := cutoverAncestry(byPID, 10)
	if !got[10] || !got[11] || len(got) != 2 {
		t.Fatalf("cyclic ancestry = %v, want {10,11}", got)
	}
	got = cutoverAncestry(byPID, 4242) // self absent from the table
	if !got[4242] || len(got) != 1 {
		t.Fatalf("broken-chain ancestry = %v, want {4242}", got)
	}
	if got := cutoverAncestry(byPID, 0); len(got) != 0 {
		t.Fatalf("zero self ancestry = %v, want empty", got)
	}
}

// --- stale / recycled seed PIDs ------------------------------------------

func TestCensusStaleAndRecycledSeedPIDsIgnored(t *testing.T) {
	t.Run("go holder birth mismatch", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		writeCutoverGoHolderSeed(t, stateDir, "", "h.json", 400, cutoverTestBirthTime, 0)
		p := cutoverFakeProc(400, 1, "ws-holder", cutoverTestOwnUser)
		p.Birth = "birth-recycled"
		p.BirthTime = cutoverTestBirthTime.Add(time.Hour)
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("numeric ticks mismatch overrides wall clock", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		writeCutoverGoHolderSeed(t, stateDir, "", "h.json", 401, cutoverTestBirthTime, 777000)
		p := cutoverFakeProc(401, 1, "ws-holder", cutoverTestOwnUser)
		p.Birth = "777001" // reused PID, wall time still agrees
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("legacy birth mismatch is not a gap", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		script, holderDir := writeCutoverLegacySeed(t, stateDir, "leg1", 402, cutoverTestBirthTime, "abc123def4567890")
		p := cutoverFakeProc(402, 1, "python3", cutoverTestOwnUser)
		p.BirthTime = cutoverTestBirthTime.Add(time.Hour)
		p.Cmdline = cutoverLegacyArgv("python3", script, holderDir, "leg1")
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("seed pid dead entirely", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		writeCutoverGoHolderSeed(t, stateDir, "", "h.json", 403, cutoverTestBirthTime, 0)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
}

// --- incomplete legacy / record proof ------------------------------------

func TestCensusLegacyHolderVerificationGaps(t *testing.T) {
	setup := func(t *testing.T, pid int, mutate func(p *ProcInfo, script, holderDir, base string)) (*cutoverFakeBackend, string) {
		t.Helper()
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		script, holderDir := writeCutoverLegacySeed(t, stateDir, "leg1", pid, cutoverTestBirthTime, "abc123def4567890")
		p := cutoverFakeProc(pid, 1, "python3", cutoverTestOwnUser)
		p.Cmdline = cutoverLegacyArgv("python3", script, holderDir, "leg1")
		if mutate != nil {
			mutate(&p, script, holderDir, stateDir)
		}
		fake.add(p)
		return fake, stateDir
	}

	t.Run("command line unverifiable", func(t *testing.T) {
		_, stateDir := setup(t, 410, func(p *ProcInfo, _, _, _ string) {
			p.CmdlineKnown = false
			p.Cmdline = nil
		})
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 410)
	})
	t.Run("wrong holder dir in argv", func(t *testing.T) {
		_, stateDir := setup(t, 411, func(p *ProcInfo, script, _, base string) {
			p.Cmdline = []string{"python3", script, "--dir", filepath.Join(base, "holders", "other"), "--id", "leg1"}
		})
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 411)
	})
	t.Run("non-python argv0", func(t *testing.T) {
		_, stateDir := setup(t, 412, func(p *ProcInfo, script, holderDir, _ string) {
			p.Cmdline = []string{"evilproc", script, "--dir", holderDir, "--id", "leg1"}
		})
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 412)
	})
	t.Run("malformed go holder record", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		dir := filepath.Join(stateDir, cutoverGoHoldersDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{nope"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("malformed legacy descriptor", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		dir := filepath.Join(stateDir, "holders", "leg1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "descriptor.json"), []byte("{nope"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("descriptor id mismatch", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		dir := filepath.Join(stateDir, "holders", "leg1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf("{\"id\":\"other\",\"pid\":413,\"started_at\":%d,\"script_hash\":\"abc123def4567890\"}\n", cutoverTestBirthTime.Unix())
		if err := os.WriteFile(filepath.Join(dir, "descriptor.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got)
	})
}

// --- ForceStop behaviour ---------------------------------------------------

func TestForceStopZeroSurvivorsChildrenFirst(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser
	fake.add(cutoverFakeProc(100, 1, "ws-mcp", own))
	fake.add(cutoverFakeProc(101, 100, "child", own))
	fake.add(cutoverFakeProc(102, 100, "child", own))
	fake.add(cutoverFakeProc(103, 101, "grandchild", own))
	fake.add(cutoverFakeProc(104, 103, "great-grandchild", own))

	got, err := ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("ForceStop survivors = %v, want nil on verified zero", got)
	}
	want := []int{104, 103, 101, 102, 100}
	if kills := fake.killPIDs(); !reflect.DeepEqual(kills, want) {
		t.Fatalf("kill order = %v, want children-first %v", kills, want)
	}
	for _, k := range fake.kills() {
		if k.Force {
			t.Fatalf("round-0 kill of pid %d used force, want polite first", k.PID)
		}
	}
	again, err := Census(context.Background(), stateDir)
	if err != nil || len(again) != 0 {
		t.Fatalf("post-stop Census = %v, %v; want empty", again, err)
	}
}

func TestForceStopBoundedRetrySucceedsOnForce(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser
	fake.add(cutoverFakeProc(200, 1, "ws-mcp", own))
	fake.add(cutoverFakeProc(201, 200, "child", own))
	fake.survive[200] = 1 // ignores the polite round
	fake.survive[201] = 1

	got, err := ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("survivors = %v, want nil", got)
	}
	kills := fake.kills()
	// Round 0 is children-first and polite. In later rounds a
	// still-attached descendant is re-rooted via its known
	// incarnation at depth 0, so the force round is not guaranteed
	// children-first; only the forced escalation and completion are
	// pinned here (ordering deviation reported in the handoff).
	if len(kills) != 4 {
		t.Fatalf("total kills = %+v, want 2 polite + 2 forced", kills)
	}
	wantRound0 := []cutoverFakeKill{
		{PID: 201, Birth: "birth-201", Force: false},
		{PID: 200, Birth: "birth-200", Force: false},
	}
	if !reflect.DeepEqual(kills[:2], wantRound0) {
		t.Fatalf("round-0 kills = %+v, want %+v", kills[:2], wantRound0)
	}
	forced := map[int]bool{}
	for _, k := range kills[2:] {
		if !k.Force {
			t.Fatalf("retry kill was not forced: %+v", k)
		}
		forced[k.PID] = true
	}
	if !forced[200] || !forced[201] {
		t.Fatalf("forced round PIDs = %v, want both 200 and 201", forced)
	}
}

func TestForceStopReparentedDescendantReproven(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser
	fake.add(cutoverFakeProc(500, 1, "ws-mcp", own))
	fake.add(cutoverFakeProc(501, 500, "child", own))
	fake.add(cutoverFakeProc(502, 501, "grandchild", own))
	// The grandchild survives round 0, is reparented to init when its
	// parent dies, and must still be caught in round 1 purely by its
	// remembered PID+birth incarnation.
	fake.survive[502] = 1
	fake.onTerm = func(f *cutoverFakeBackend, p ProcInfo, force bool) {
		switch {
		case p.PID == 502 && force:
			delete(f.procs, 502)
		case p.PID == 502:
			row := f.procs[502]
			row.PPID = 1
			f.procs[502] = row
		default:
			delete(f.procs, p.PID)
		}
	}

	got, err := ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("survivors = %v, want nil", got)
	}
	want := []int{502, 501, 500, 502}
	if kills := fake.killPIDs(); !reflect.DeepEqual(kills, want) {
		t.Fatalf("kill order = %v, want %v", kills, want)
	}
	kills := fake.kills()
	if kills[3].Force != true {
		t.Fatalf("reparented descendant retry was not forced: %+v", kills[3])
	}
}

func TestForceStopDenialExhaustsBoundedRounds(t *testing.T) {
	stateDir := t.TempDir()
	denied := errors.New("access denied")
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	fake.termErr = denied
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(700, 1, "ws-mcp", cutoverTestOwnUser))

	got, err := ForceStop(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, ErrSurvivorsRemain)
	cutoverAssertErrIs(t, err, denied)
	cutoverAssertSurvivorPIDs(t, got, 700)
	kills := fake.kills()
	if len(kills) != cutoverMaxRounds {
		t.Fatalf("terminate attempts = %d, want the bounded %d rounds", len(kills), cutoverMaxRounds)
	}
	if kills[0].Force || !kills[1].Force || !kills[2].Force {
		t.Fatalf("force escalation across rounds = %+v, want polite then forced", kills)
	}
}

func TestForceStopRecycledPIDAtKillTime(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(800, 1, "ws-mcp", cutoverTestOwnUser))
	// Between the census List and the pre-kill Inspect the PID is
	// recycled by an unrelated process: it must never be signalled,
	// and the final census proves zero in-scope survivors.
	fake.onInspect = func(f *cutoverFakeBackend, pid int) {
		if pid != 800 {
			return
		}
		f.onInspect = nil
		f.procs[800] = ProcInfo{PID: 800, PPID: 1, Image: "recycled-app", UID: cutoverTestOwnUser, Birth: "birth-recycled", Cmdline: []string{"recycled-app"}, CmdlineKnown: true}
	}

	got, err := ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("survivors = %v, want nil", got)
	}
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("recycled PID was signalled %d times", n)
	}
	if _, ok := fake.get(800); !ok {
		t.Fatal("recycled unrelated process must be left running")
	}
}

func TestForceStopCancelledContextAndEmptyStateDir(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(900, 1, "ws-mcp", cutoverTestOwnUser))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Census(ctx, stateDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("Census(cancelled) err = %v, want context.Canceled", err)
	}
	if _, err := ForceStop(ctx, stateDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("ForceStop(cancelled) err = %v, want context.Canceled", err)
	}
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("cancelled ForceStop signalled %d processes", n)
	}
	if _, err := Census(context.Background(), ""); err == nil {
		t.Fatal("Census with empty stateDir returned nil error")
	}
	if _, err := ForceStop(context.Background(), ""); err == nil {
		t.Fatal("ForceStop with empty stateDir returned nil error")
	}
}

func TestForceStopListErrorPropagates(t *testing.T) {
	stateDir := t.TempDir()
	sentinel := errors.New("process table unavailable")
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	fake.listErr = sentinel
	installCutoverFake(t, fake)

	got, err := Census(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, sentinel)
	cutoverAssertSurvivorPIDs(t, got)
	if _, err := ForceStop(context.Background(), stateDir); !errors.Is(err, sentinel) {
		t.Fatalf("ForceStop err = %v, want it to wrap %v", err, sentinel)
	}
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("signalled %d processes over a failed census", n)
	}
}

// --- kill-time reproof (pure terminateOne) ---------------------------------

func TestForceStopTerminateOneReproof(t *testing.T) {
	const pid = 900
	base := cutoverFakeProc(pid, 1, "ws-mcp", cutoverTestOwnUser)
	scope := cutoverScopeResult{ownUser: cutoverTestOwnUser, ancestry: map[int]bool{}}
	inspSentinel := errors.New("inspect denied")

	cases := []struct {
		name       string
		arrange    func(f *cutoverFakeBackend)
		scope      cutoverScopeResult
		wantErr    error // nil means err must be nil
		wantKilled bool
	}{
		{
			name: "happy path signals the fresh incarnation",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
			},
			scope:      scope,
			wantKilled: true,
		},
		{
			name: "inspect error denies",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				f.inspErrs[pid] = inspSentinel
			},
			scope:   scope,
			wantErr: inspSentinel,
		},
		{
			name: "fresh foreign owner denies",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				other := base
				other.UID = cutoverTestOtherUser
				f.inspOver[pid] = other
			},
			scope:   scope,
			wantErr: errCutoverFakeAny,
		},
		{
			name: "fresh unknown owner denies",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				other := base
				other.UID = ""
				f.inspOver[pid] = other
			},
			scope:   scope,
			wantErr: errCutoverFakeAny,
		},
		{
			name: "recycled birth is a no-op",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				other := base
				other.Birth = "birth-recycled"
				f.inspOver[pid] = other
			},
			scope: scope,
		},
		{
			name: "zombie is a no-op",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				other := base
				other.Zombie = true
				f.inspOver[pid] = other
			},
			scope: scope,
		},
		{
			name:    "already gone is a no-op",
			arrange: func(f *cutoverFakeBackend) {},
			scope:   scope,
		},
		{
			name: "ancestry is a no-op",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
			},
			scope: cutoverScopeResult{ownUser: cutoverTestOwnUser, ancestry: map[int]bool{pid: true}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
			tc.arrange(fake)
			err := terminateOne(context.Background(), fake, tc.scope, base, true)
			switch {
			case tc.wantErr == errCutoverFakeAny:
				if err == nil {
					t.Fatal("terminateOne returned nil error, want a denial")
				}
			case tc.wantErr != nil:
				cutoverAssertErrIs(t, err, tc.wantErr)
			default:
				if err != nil {
					t.Fatalf("terminateOne: %v", err)
				}
			}
			killed := len(fake.kills()) == 1
			if killed != tc.wantKilled {
				t.Fatalf("signalled = %v, want %v (kills=%+v)", killed, tc.wantKilled, fake.kills())
			}
		})
	}
}

var errCutoverFakeAny = errors.New("wsproctree test: any denial")

// --- pure scope core: known reparented incarnations -------------------------

func TestCutoverKnownReparentedPureScope(t *testing.T) {
	own := cutoverTestOwnUser
	child := cutoverFakeProc(602, 1, "helper", own) // reparented to init
	procs := []ProcInfo{child}
	known := map[int]cutoverKnown{602: {birth: child.Birth, depth: 2}}

	res := computeCutoverScope(procs, nil, own, 9999, known)
	cutoverAssertSurvivorPIDs(t, res.survivors, 602)
	if len(res.killable) != 1 || len(res.gaps) != 0 {
		t.Fatalf("killable=%d gaps=%v, want 1 killable and no gaps", len(res.killable), res.gaps)
	}

	recycled := child
	recycled.Birth = "birth-recycled"
	res = computeCutoverScope([]ProcInfo{recycled}, nil, own, 9999, known)
	cutoverAssertSurvivorPIDs(t, res.survivors)
	if len(res.gaps) != 0 {
		t.Fatalf("recycled known PID produced gaps %v, want none", res.gaps)
	}

	foreign := child
	foreign.UID = cutoverTestOtherUser
	res = computeCutoverScope([]ProcInfo{foreign}, nil, own, 9999, known)
	cutoverAssertSurvivorPIDs(t, res.survivors, 602)
	if len(res.killable) != 0 || len(res.gaps) == 0 {
		t.Fatalf("foreign known PID killable=%d gaps=%v, want blocked with gaps", len(res.killable), res.gaps)
	}
}

// --- pure helpers ------------------------------------------------------------

func TestCutoverImageNameMatching(t *testing.T) {
	matches := []string{
		"ws-mcp", "WS-MCP.EXE", "ws-mcp-dashboard", "ws-mcp-dashboar",
		"ws-mcp-dashboard-0123456789abcdef",
		"ws-mcp-dashboard-0123456789abcdef.exe",
		"ws-mcp-dashboard-0123456789abcdef.v2-0123456789ab",
		"ws-mcp-0123456789abcdef",
		"/opt/stage/ws-mcp-dashboard",
	}
	for _, name := range matches {
		if !matchCutoverImageName(name) {
			t.Errorf("matchCutoverImageName(%q) = false, want true", name)
		}
	}
	rejects := []string{
		"", ".", "python3", "ws-mcp-evil", "ws-mcpd", "my-ws-mcp",
		"ws-mcp-dashboard-extra", "ws-mcp-dashboarx",
		"ws-mcp-dashboard-0123",
		"ws-mcp-dashboard-0123456789abcdeg",
		"ws-mcp-dashboard-0123456789abcdef0",
		"ws-mcp-dashboard-0123456789abcdef.v2-0123",
		"ws-mcp-0123", "ws-mcp.exe.exe",
	}
	for _, name := range rejects {
		if matchCutoverImageName(name) {
			t.Errorf("matchCutoverImageName(%q) = true, want false", name)
		}
	}
}

func TestCutoverBirthMatchesSeed(t *testing.T) {
	base := cutoverFakeProc(1, 0, "ws-holder", cutoverTestOwnUser)
	wallSeed := cutoverSeed{startedAt: cutoverTestBirthTime, hasStartedAt: true}

	p := base
	if !birthMatchesSeed(p, wallSeed) {
		t.Error("exact wall birth did not match")
	}
	p.BirthTime = cutoverTestBirthTime.Add(cutoverBirthTolerance)
	if !birthMatchesSeed(p, wallSeed) {
		t.Error("wall birth at the tolerance boundary did not match")
	}
	p.BirthTime = cutoverTestBirthTime.Add(cutoverBirthTolerance + time.Nanosecond)
	if birthMatchesSeed(p, wallSeed) {
		t.Error("wall birth beyond tolerance matched")
	}

	ticksSeed := cutoverSeed{startedAt: cutoverTestBirthTime, hasStartedAt: true, startTicks: 777000}
	p = base
	p.Birth = "777000"
	p.BirthTime = cutoverTestBirthTime.Add(time.Hour) // ticks decide
	if !birthMatchesSeed(p, ticksSeed) {
		t.Error("exact tick birth did not match despite wall drift")
	}
	p.Birth = "777001"
	p.BirthTime = cutoverTestBirthTime // wall agrees, ticks refuse
	if birthMatchesSeed(p, ticksSeed) {
		t.Error("mismatched tick birth matched via wall-clock fallback")
	}
	p.Birth = "birth-opaque" // non-numeric: falls through to wall clock
	if !birthMatchesSeed(p, ticksSeed) {
		t.Error("opaque birth token with agreeing wall time did not match")
	}
	if birthMatchesSeed(base, cutoverSeed{}) {
		t.Error("seed without any birth identity matched")
	}
}

func TestCutoverLegacyHolderArgvMatching(t *testing.T) {
	base := filepath.Join("state")
	script := filepath.Join(base, "holders", "bin", "holder-abc123.py")
	holderDir := filepath.Join(base, "holders", "id1")
	seed := cutoverSeed{legacy: true, holderID: "id1", bases: []string{base}, scriptHash: "abc123def4567890"}

	accept := [][]string{
		{"python3", script, "--dir", holderDir, "--id", "id1"},
		{"python3", "-u", script, "--dir", holderDir, "--id", "id1", "--session", "s1"},
		{script, "--dir", holderDir, "--id", "id1"}, // direct shebang exec
		{filepath.Join("bin", "python.exe"), script, "--dir", holderDir},
	}
	for _, argv := range accept {
		if !legacyHolderArgvMatches(argv, seed) {
			t.Errorf("legacyHolderArgvMatches(%v) = false, want true", argv)
		}
	}
	reject := [][]string{
		{},
		{"python3", script, "--id", "id1"},
		{"python3", script, "--dir", filepath.Join(base, "holders", "other"), "--id", "id1"},
		{"python3", filepath.Join(base, "holders", "bin", "holder-999999.py"), "--dir", holderDir},
		{"python3", filepath.Join(base, "elsewhere", "holder-abc123.py"), "--dir", holderDir},
		{"evilproc", script, "--dir", holderDir},
		{"python3", "--dir", holderDir},
	}
	for _, argv := range reject {
		if legacyHolderArgvMatches(argv, seed) {
			t.Errorf("legacyHolderArgvMatches(%v) = true, want false", argv)
		}
	}
	noID := seed
	noID.holderID = ""
	if legacyHolderArgvMatches(accept[0], noID) {
		t.Error("seed without holderID matched an argv")
	}
}

func TestCutoverWindowsCommandLineParsingShared(t *testing.T) {
	// parseWindowsCommandLine is OS-independent production code, so
	// its quoting rules are pinned here on every platform; the
	// Windows-tagged file adds the quoted-path production shape.
	got := parseWindowsCommandLine(`a "b c" d`)
	if want := []string{"a", "b c", "d"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("parse = %v, want %v", got, want)
	}
	got = parseWindowsCommandLine(`"a\"b" c`)
	if want := []string{`a"b`, "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("parse escaped quote = %v, want %v", got, want)
	}
	if got := parseWindowsCommandLine(""); len(got) != 0 {
		t.Fatalf("parse empty = %v, want empty", got)
	}
}

// --- platform scenario reused by the tagged files ----------------------------

// cutoverPlatformScenario exercises one compact owned/foreign/
// lookalike census plus the fail-fast ForceStop behaviour over the
// foreign candidate's proof gap, under a caller-supplied platform
// identity format (POSIX "uid:<euid>" or a Windows SID) and
// executable suffix. Owned-tree verified-zero termination is covered
// by the shared ForceStop suites.
func cutoverPlatformScenario(t *testing.T, ownUser, otherUser, exeSuffix string) {
	t.Helper()
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, ownUser)
	installCutoverFake(t, fake)

	cliName := "ws-mcp" + exeSuffix
	cli := cutoverFakeProc(100, 1, cliName, ownUser)
	cli.ImagePath = filepath.Join(stateDir, "bin", cliName)
	fake.add(cli)
	fake.add(cutoverFakeProc(101, 100, "child", ownUser))

	hashedName := "ws-mcp-dashboard-0123456789abcdef" + exeSuffix
	fake.add(cutoverFakeProc(110, 1, hashedName, ownUser))
	fake.add(cutoverFakeProc(111, 110, "child", ownUser))

	script, holderDir := writeCutoverLegacySeed(t, stateDir, "leg1", 120, cutoverTestBirthTime, "abc123def4567890")
	pythonImage := "python3" + exeSuffix
	legacy := cutoverFakeProc(120, 1, pythonImage, ownUser)
	legacy.Cmdline = cutoverLegacyArgv(filepath.Join(stateDir, "bin", pythonImage), script, holderDir, "leg1")
	fake.add(legacy)
	fake.add(cutoverFakeProc(121, 120, "child", ownUser))

	fake.add(cutoverFakeProc(130, 1, cliName, otherUser))
	fake.add(cutoverFakeProc(131, 130, "child", ownUser))
	fake.add(cutoverFakeProc(140, 1, "ws-mcp-evil"+exeSuffix, ownUser))

	got, err := Census(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	cutoverAssertSurvivorPIDs(t, got, 100, 101, 110, 111, 120, 121, 130, 131)

	got, err = ForceStop(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	// Same fail-fast semantics as TestForceStopForeignNeverTerminated:
	// over the foreign candidate's proof gap nothing is signalled.
	cutoverAssertSurvivorPIDs(t, got, 100, 101, 110, 111, 120, 121, 130, 131)
	if kills := fake.killPIDs(); len(kills) != 0 {
		t.Fatalf("platform scenario kills = %v, want none over an incomplete-proof gap", kills)
	}
}
