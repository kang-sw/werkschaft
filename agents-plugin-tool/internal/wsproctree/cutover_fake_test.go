package wsproctree

// Synthetic Census/ForceStop suites built entirely on an injected
// fake CutoverBackend: no real process table is ever read and no real
// process is ever signalled (see InstallCutoverBackend). These tests
// are shared coverage for every GOOS; the platform-tagged files
// (cutover_posix_test.go, cutover_windows_test.go) add OS-flavoured
// scenarios that reuse the helpers below.

import (
	"context"
	"encoding/binary"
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
	"unicode/utf16"
	"unsafe"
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
	f := &cutoverFakeBackend{
		selfPID:  selfPID,
		ownUser:  ownUser,
		procs:    map[int]ProcInfo{},
		remove:   true,
		survive:  map[int]int{},
		inspErrs: map[int]error{},
		inspOver: map[int]ProcInfo{},
	}
	// A complete self-ancestry chain (self -> init -> parentless), as a
	// real process table always contains; tests needing a broken chain
	// remove rows explicitly.
	f.procs[selfPID] = ProcInfo{PID: selfPID, PPID: 1, Image: "cutover-self", UID: ownUser, Birth: "birth-self", BirthTime: cutoverTestBirthTime, CmdlineKnown: true}
	f.procs[1] = ProcInfo{PID: 1, PPID: 0, Image: "init", UID: "uid:0", Birth: "birth-1", BirthTime: cutoverTestBirthTime, CmdlineKnown: true}
	return f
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

// installCutoverFake installs f and treats every state directory as the
// user's real default cache root, where unmarked ws-mcp processes are in
// scope. Isolation tests override that with installCutoverNonDefault.
func installCutoverFake(t *testing.T, f *cutoverFakeBackend) {
	t.Helper()
	restore := InstallCutoverBackend(f)
	t.Cleanup(restore)
	t.Cleanup(installCutoverDefaultRoot(cutoverDefaultRootSeam{matches: func(string) bool { return true }}))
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
	if len(frag) > 16 {
		frag = frag[:16]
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
	// Truncated comm alone is only a candidate; with a canonical
	// image path it is a killable root.
	fake.add(cutoverFakeProc(123, 1, "ws-mcp-dashboar", own))
	trunc := cutoverFakeProc(124, 1, "ws-mcp-dashboar", own)
	trunc.ImagePath = filepath.Join(stateDir, "bin", "ws-mcp-dashboard")
	fake.add(trunc)
	// Go holders proven by OS image+argv (holder serve --cache-dir),
	// in the root, live, and shard namespaces alike.
	goHolder := func(pid int, cacheDir string) ProcInfo {
		p := cutoverFakeProc(pid, 1, "ws-mcp-dashboard", own)
		p.Cmdline = []string{filepath.Join(stateDir, "bin", "ws-mcp-dashboard"), "holder", "serve", "--kind=core", "--cache-dir=" + cacheDir}
		return p
	}
	fake.add(goHolder(130, stateDir))
	fake.add(cutoverFakeProc(131, 130, "holder-child", own))
	fake.add(goHolder(132, filepath.Join(stateDir, cutoverLiveDir)))
	fake.add(goHolder(133, stateDir))
	// Verified legacy Python holder under the live base.
	liveBase := filepath.Join(stateDir, cutoverLiveDir)
	script, holderDir := writeCutoverLegacySeed(t, liveBase, "legacy1", 140, cutoverTestBirthTime, "abc123def4567890")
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
	// 123 stays named as a blocked truncated-only candidate.
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	cutoverAssertSurvivorPIDs(t, got, 100, 101, 102, 110, 111, 120, 121, 122, 123, 124, 130, 131, 132, 133, 140, 141)
	// Census is read-only.
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("Census terminated %d processes, want 0", n)
	}
}

// --- Census/ForceStop: user proof ---------------------------------------

func TestCensusForeignUnknownAndIntermediateUsers(t *testing.T) {
	t.Run("foreign root is excluded, not blocking", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(200, 1, "ws-mcp", cutoverTestOtherUser))
		fake.add(cutoverFakeProc(201, 200, "child", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census over foreign-only tree: %v, want nil (foreign never blocks owned zero)", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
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
	t.Run("foreign intermediate is passed through, not blocking", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(240, 1, "ws-mcp", cutoverTestOwnUser))
		fake.add(cutoverFakeProc(241, 240, "foreign-intermediate", cutoverTestOtherUser))
		fake.add(cutoverFakeProc(242, 241, "grandchild", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census over foreign intermediate: %v, want nil", err)
		}
		cutoverAssertSurvivorPIDs(t, got, 240, 242)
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

	// Foreign-owned processes are excluded outright: never signalled,
	// and they never block cleanup of the owned tree (nor an owned
	// zero when only foreign processes remain).
	got, err := ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("ForceStop survivors = %v, want nil on verified owned zero", got)
	}
	if kills := fake.killPIDs(); !reflect.DeepEqual(kills, []int{501, 500}) {
		t.Fatalf("terminated PIDs = %v, want owned tree children-first [501 500]", kills)
	}
	for _, pid := range []int{510, 511} {
		if _, ok := fake.get(pid); !ok {
			t.Fatalf("pid %d row vanished; foreign processes must be left running", pid)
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
		11: {PID: 11, PPID: 10}, // cycle must terminate, incomplete
	}
	got, complete := cutoverAncestry(byPID, 10)
	if complete || !got[10] || !got[11] || len(got) != 2 {
		t.Fatalf("cyclic ancestry = %v complete=%v, want {10,11} incomplete", got, complete)
	}
	got, complete = cutoverAncestry(byPID, 4242) // self absent from the table
	if complete || !got[4242] || len(got) != 1 {
		t.Fatalf("broken-chain ancestry = %v complete=%v, want {4242} incomplete", got, complete)
	}
	if got, complete := cutoverAncestry(byPID, 0); complete || len(got) != 0 {
		t.Fatalf("zero self ancestry = %v complete=%v, want empty incomplete", got, complete)
	}
	chained := map[int]ProcInfo{
		10: {PID: 10, PPID: 11},
		11: {PID: 11, PPID: 0},
	}
	if got, complete := cutoverAncestry(chained, 10); !complete || len(got) != 2 {
		t.Fatalf("complete ancestry = %v complete=%v, want {10,11} complete", got, complete)
	}
}

// --- holder records are not authority --------------------------------------

func TestCensusRecordsAreNotAuthority(t *testing.T) {
	t.Run("planted go record with matching birth does not authorize arbitrary pid", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		writeCutoverGoHolderSeed(t, stateDir, "", "h.json", 400, cutoverTestBirthTime, 0)
		// Birth matches the record exactly, but the live image is an
		// arbitrary executable: descriptor-as-authority is removed.
		fake.add(cutoverFakeProc(400, 1, "ws-holder", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("go holder argv root needs no record", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(401, 1, "ws-mcp-dashboard", cutoverTestOwnUser)
		p.Cmdline = []string{filepath.Join(stateDir, "bin", "ws-mcp-dashboard"), "holder", "serve", "--kind=pty", "--cache-dir=" + filepath.Join(stateDir, cutoverLiveDir)}
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got, 401)
	})
	t.Run("legacy argv root ignores descriptor birth", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		script, holderDir := writeCutoverLegacySeed(t, stateDir, "leg1", 402, cutoverTestBirthTime, "abc123def4567890")
		p := cutoverFakeProc(402, 1, "python3", cutoverTestOwnUser)
		p.BirthTime = cutoverTestBirthTime.Add(time.Hour) // descriptor disagrees; it is not consulted
		p.Cmdline = cutoverLegacyArgv("python3", script, holderDir, "leg1")
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v", err)
		}
		cutoverAssertSurvivorPIDs(t, got, 402)
	})
	t.Run("malformed records never block the census", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		goDir := filepath.Join(stateDir, cutoverGoHoldersDir)
		if err := os.MkdirAll(goDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(goDir, "bad.json"), []byte("{nope"), 0o644); err != nil {
			t.Fatal(err)
		}
		legDir := filepath.Join(stateDir, "holders", "leg1")
		if err := os.MkdirAll(legDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legDir, "descriptor.json"), []byte("{nope"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census over malformed records: %v, want nil (quarantine is the caller's concern)", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("record for a dead pid is simply nothing", func(t *testing.T) {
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

func TestCensusLegacyArgvStrictness(t *testing.T) {
	stateDir := t.TempDir()
	script, holderDir := writeCutoverLegacySeed(t, stateDir, "leg1", 410, cutoverTestBirthTime, "abc123def4567890")
	shortScript := filepath.Join(stateDir, "holders", "bin", "holder-abc123.py")
	cases := []struct {
		name string
		argv []string
		root bool
	}{
		{"strict grammar", cutoverLegacyArgv("python3", script, holderDir, "leg1"), true},
		{"no-arg flag before script", []string{"python3", "-u", script, "--dir", holderDir, "--id", "leg1", "--session", "{}"}, true},
		{"direct shebang exec", []string{script, "--dir", holderDir, "--id", "leg1"}, true},
		{"script embedded in -c payload", []string{"python3", "-c", "exec(open(" + script + ").read())"}, false},
		{"script after -m", []string{"python3", "-m", "holder", script, "--dir", holderDir, "--id", "leg1"}, false},
		{"script not first positional", []string{"python3", "other.py", script, "--dir", holderDir, "--id", "leg1"}, false},
		{"short script hash fragment", []string{"python3", shortScript, "--dir", holderDir, "--id", "leg1"}, false},
		{"wrong holder dir", []string{"python3", script, "--dir", filepath.Join(stateDir, "holders", "other"), "--id", "leg1"}, false},
		{"id disagrees with dir", []string{"python3", script, "--dir", holderDir, "--id", "other"}, false},
		{"missing id pair", []string{"python3", script, "--dir", holderDir}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
			installCutoverFake(t, fake)
			p := cutoverFakeProc(410, 1, "python3", cutoverTestOwnUser)
			p.Cmdline = tc.argv
			fake.add(p)
			got, err := Census(context.Background(), stateDir)
			if err != nil {
				t.Fatalf("Census: %v, want exclusion without a proof gap", err)
			}
			if tc.root {
				cutoverAssertSurvivorPIDs(t, got, 410)
			} else {
				cutoverAssertSurvivorPIDs(t, got)
			}
		})
	}
	t.Run("unverifiable command line is not a holder root", func(t *testing.T) {
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(410, 1, "python3", cutoverTestOwnUser)
		p.CmdlineKnown = false
		p.Cmdline = nil
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v, want nil", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
	t.Run("non-python executable mentioning the script is not a root", func(t *testing.T) {
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(410, 1, "evilproc", cutoverTestOwnUser)
		p.Cmdline = []string{"evilproc", script, "--dir", holderDir, "--id", "leg1"}
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil {
			t.Fatalf("Census: %v, want nil", err)
		}
		cutoverAssertSurvivorPIDs(t, got)
	})
}

func TestCensusIncompleteAncestryBlocksKills(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.mu.Lock()
	delete(fake.procs, 9999) // self absent from the snapshot
	fake.mu.Unlock()
	fake.add(cutoverFakeProc(420, 1, "ws-mcp", cutoverTestOwnUser))

	got, err := Census(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	cutoverAssertSurvivorPIDs(t, got, 420)
	if _, err := ForceStop(context.Background(), stateDir); err == nil {
		t.Fatal("ForceStop over incomplete ancestry returned nil error")
	}
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("ForceStop signalled %d processes over incomplete ancestry", n)
	}
}

func TestCensusChildBornBeforeParentIsNotDescendant(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(430, 1, "ws-mcp", cutoverTestOwnUser))
	// Born an hour before its supposed parent: the parent PID was
	// recycled, so this is not the root's child.
	stale := cutoverFakeProc(431, 430, "helper", cutoverTestOwnUser)
	stale.BirthTime = cutoverTestBirthTime.Add(-time.Hour)
	fake.add(stale)
	real := cutoverFakeProc(432, 430, "helper", cutoverTestOwnUser)
	real.BirthTime = cutoverTestBirthTime.Add(time.Minute)
	fake.add(real)

	got, err := Census(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("Census: %v", err)
	}
	cutoverAssertSurvivorPIDs(t, got, 430, 432)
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
	// Round 0 is children-first and polite; the forced round keeps
	// the same children-first order via remembered incarnations.
	wantRound0 := []cutoverFakeKill{
		{PID: 201, Birth: "birth-201", Force: false},
		{PID: 200, Birth: "birth-200", Force: false},
	}
	if !reflect.DeepEqual(kills[:2], wantRound0) {
		t.Fatalf("round-0 kills = %+v, want %+v", kills[:2], wantRound0)
	}
	wantForced := []cutoverFakeKill{
		{PID: 201, Birth: "birth-201", Force: true},
		{PID: 200, Birth: "birth-200", Force: true},
	}
	if !reflect.DeepEqual(kills[2:], wantForced) {
		t.Fatalf("forced kills = %+v, want children-first %+v", kills[2:], wantForced)
	}
}

func TestForceStopNestedNamedChildrenFirst(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser
	fake.add(cutoverFakeProc(600, 1, "ws-mcp", own))
	fake.add(cutoverFakeProc(601, 600, "ws-mcp-dashboard", own)) // nested named root
	fake.add(cutoverFakeProc(602, 601, "helper", own))

	got, err := ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("survivors = %v, want nil", got)
	}
	if kills := fake.killPIDs(); !reflect.DeepEqual(kills, []int{602, 601, 600}) {
		t.Fatalf("kill order = %v, want children-first [602 601 600]", kills)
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
	scope := cutoverScopeResult{ownUser: cutoverTestOwnUser, ancestry: map[int]bool{}, rootKinds: map[int]rootKind{pid: rootImage}, known: map[int]cutoverKnown{pid: {birth: base.Birth}}}
	inspSentinel := errors.New("inspect denied")

	cases := []struct {
		name       string
		arrange    func(f *cutoverFakeBackend)
		scope      cutoverScopeResult
		proc       *ProcInfo // nil: use base
		wantErr    error     // nil means err must be nil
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
			name: "empty fresh birth denies",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				other := base
				other.Birth = ""
				f.inspOver[pid] = other
			},
			scope:   scope,
			wantErr: errCutoverFakeAny,
		},
		{
			name: "empty snapshot birth denies",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
			},
			scope:   scope,
			proc:    &ProcInfo{PID: pid, PPID: 1, Image: "ws-mcp", UID: cutoverTestOwnUser},
			wantErr: errCutoverFakeAny,
		},
		{
			name: "truncated-only fresh image denies named root",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
				other := base
				other.Image = "ws-mcp-dashboar"
				other.ImagePath = ""
				f.inspOver[pid] = other
			},
			scope:   scope,
			wantErr: errCutoverFakeAny,
		},
		{
			name: "ancestry is a no-op",
			arrange: func(f *cutoverFakeBackend) {
				f.add(base)
			},
			scope: cutoverScopeResult{ownUser: cutoverTestOwnUser, ancestry: map[int]bool{pid: true}, rootKinds: map[int]rootKind{pid: rootImage}, known: map[int]cutoverKnown{}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
			tc.arrange(fake)
			p := base
			if tc.proc != nil {
				p = *tc.proc
			}
			err := terminateOne(context.Background(), fake, tc.scope, p, true)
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

func TestForceStopTerminateOneDropsMismatchedKnown(t *testing.T) {
	const pid = 900
	base := cutoverFakeProc(pid, 1, "ws-mcp", cutoverTestOwnUser)
	for name, mutate := range map[string]func(p *ProcInfo){
		"fresh foreign owner":  func(p *ProcInfo) { p.UID = cutoverTestOtherUser },
		"fresh recycled birth": func(p *ProcInfo) { p.Birth = "birth-recycled" },
	} {
		t.Run(name, func(t *testing.T) {
			fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
			fresh := base
			mutate(&fresh)
			fake.inspOver[pid] = fresh
			known := map[int]cutoverKnown{pid: {birth: base.Birth}}
			scope := cutoverScopeResult{ownUser: cutoverTestOwnUser, ancestry: map[int]bool{}, rootKinds: map[int]rootKind{pid: rootImage}, known: known}
			_ = terminateOne(context.Background(), fake, scope, base, true)
			if _, tracked := known[pid]; tracked {
				t.Fatal("mismatched fresh identity is still tracked in known")
			}
			if n := len(fake.kills()); n != 0 {
				t.Fatalf("signalled %d processes on mismatched fresh identity", n)
			}
		})
	}
}

var errCutoverFakeAny = errors.New("wsproctree test: any denial")

// --- pure scope core: known reparented incarnations -------------------------

func TestCutoverKnownReparentedPureScope(t *testing.T) {
	own := cutoverTestOwnUser
	child := cutoverFakeProc(602, 1, "helper", own) // reparented to init
	chain := []ProcInfo{
		{PID: 9999, PPID: 1, Image: "cutover-self", UID: own, Birth: "birth-self", BirthTime: cutoverTestBirthTime},
		{PID: 1, PPID: 0, Image: "init", UID: "uid:0", Birth: "birth-1", BirthTime: cutoverTestBirthTime},
	}
	known := map[int]cutoverKnown{602: {birth: child.Birth, depth: 2}}

	res := computeCutoverScope(append(chain, child), nil, own, 9999, known)
	cutoverAssertSurvivorPIDs(t, res.survivors, 602)
	if len(res.killable) != 1 || len(res.gaps) != 0 {
		t.Fatalf("killable=%d gaps=%v, want 1 killable and no gaps", len(res.killable), res.gaps)
	}

	recycled := child
	recycled.Birth = "birth-recycled"
	res = computeCutoverScope(append(chain, recycled), nil, own, 9999, known)
	cutoverAssertSurvivorPIDs(t, res.survivors)
	if len(res.gaps) != 0 {
		t.Fatalf("recycled known PID produced gaps %v, want none", res.gaps)
	}
	if _, tracked := known[602]; tracked {
		t.Fatal("recycled known PID is still tracked")
	}

	known[602] = cutoverKnown{birth: child.Birth, depth: 2}
	foreign := child
	foreign.UID = cutoverTestOtherUser
	res = computeCutoverScope(append(chain, foreign), nil, own, 9999, known)
	cutoverAssertSurvivorPIDs(t, res.survivors)
	if len(res.killable) != 0 || len(res.gaps) != 0 {
		t.Fatalf("foreign known PID killable=%d gaps=%v, want excluded with no gaps", len(res.killable), res.gaps)
	}
	if _, tracked := known[602]; tracked {
		t.Fatal("foreign known PID is still tracked")
	}
}

// --- pure helpers ------------------------------------------------------------

func TestCutoverImageNameMatching(t *testing.T) {
	matches := []string{
		"ws-mcp", "WS-MCP.EXE", "ws-mcp-dashboard",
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
		"ws-mcp-dashboar", // truncated comm is uncertainty, not a canonical basename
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

func TestCutoverParentBirthAndFiletimeConversion(t *testing.T) {
	parent := cutoverFakeProc(1, 0, "ws-mcp", cutoverTestOwnUser)
	child := cutoverFakeProc(2, 1, "helper", cutoverTestOwnUser)
	if !parentBornBeforeChild(parent, child) {
		t.Error("equal birth times must validate a parent link")
	}
	child.BirthTime = parent.BirthTime.Add(-time.Second)
	if parentBornBeforeChild(parent, child) {
		t.Error("parent born after child validated a recycled-parent link")
	}
	// Numeric tick fallback when no wall-clock birth is available.
	parent.BirthTime, child.BirthTime = time.Time{}, time.Time{}
	parent.Birth, child.Birth = "100", "200"
	if !parentBornBeforeChild(parent, child) {
		t.Error("tick-ordered parent/child did not validate")
	}
	child.Birth = "50"
	if parentBornBeforeChild(parent, child) {
		t.Error("child ticks before parent ticks validated")
	}
	parent.Birth, child.Birth = "birth-a", "birth-b"
	if parentBornBeforeChild(parent, child) {
		t.Error("opaque incomparable births validated a link")
	}

	// FILETIME ticks are 100ns units since 1601; converting the Unix
	// epoch offset must land on the exact Unix time.
	ticks := cutoverTestBirthTime.Unix()*10_000_000 + 116444736000000000
	if got := windowsFiletimeBirthTime(ticks); !got.Equal(cutoverTestBirthTime) {
		t.Fatalf("windowsFiletimeBirthTime = %v, want %v", got, cutoverTestBirthTime)
	}
}

func TestCutoverLegacyHolderArgvMatching(t *testing.T) {
	base := filepath.Join("state")
	script := filepath.Join(base, "holders", "bin", "holder-abc123def4567890.py")
	holderDir := filepath.Join(base, "holders", "id1")
	bases := []string{base}
	mk := func(image string, argv []string) ProcInfo {
		return ProcInfo{Image: image, Cmdline: argv, CmdlineKnown: true}
	}

	accept := []ProcInfo{
		mk("python3", []string{"python3", script, "--dir", holderDir, "--id", "id1"}),
		mk("python3", []string{"python3", "-u", script, "--dir", holderDir, "--id", "id1", "--session", "s1"}),
		mk("python3", []string{script, "--dir", holderDir, "--id", "id1"}), // direct shebang exec
		mk("python.exe", []string{filepath.Join("bin", "python.exe"), script, "--dir", holderDir, "--id", "id1"}),
	}
	for _, p := range accept {
		if !legacyHolderMatches(p, bases) {
			t.Errorf("legacyHolderMatches(%v, image %q) = false, want true", p.Cmdline, p.Image)
		}
	}
	reject := []ProcInfo{
		mk("python3", nil),
		mk("python3", []string{"python3", script, "--id", "id1"}),
		mk("python3", []string{"python3", script, "--dir", filepath.Join(base, "holders", "other"), "--id", "id1"}),
		mk("python3", []string{"python3", script, "--dir", holderDir, "--id", "other"}),
		mk("python3", []string{"python3", filepath.Join(base, "holders", "bin", "holder-abc123.py"), "--dir", holderDir, "--id", "id1"}),
		mk("python3", []string{"python3", filepath.Join(base, "elsewhere", "holder-abc123def4567890.py"), "--dir", holderDir, "--id", "id1"}),
		mk("evilproc", []string{"evilproc", script, "--dir", holderDir, "--id", "id1"}),
		mk("python3", []string{"python3", "--dir", holderDir}),
		mk("python3", []string{"python3", "-c", script + " --dir " + holderDir}),
		mk("python3", []string{"python3", "-m", "holder-abc123def4567890", "--dir", holderDir, "--id", "id1"}),
		mk("python3", []string{"python3", "other.py", script, "--dir", holderDir, "--id", "id1"}),
		// The dashboard-nested base is not a cache root: only <dir> and
		// <dir>/live are.
		mk("python3", []string{"python3",
			filepath.Join(base, "dashboard", "holders", "bin", "holder-abc123def4567890.py"),
			"--dir", filepath.Join(base, "dashboard", "holders", "id1"), "--id", "id1"}),
	}
	for _, p := range reject {
		if legacyHolderMatches(p, bases) {
			t.Errorf("legacyHolderMatches(%v, image %q) = true, want false", p.Cmdline, p.Image)
		}
	}
	if legacyHolderMatches(accept[0], nil) {
		t.Error("no bases matched a legacy argv")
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
// lookalike census plus ForceStop, under a caller-supplied platform
// identity format (POSIX "uid:<euid>" or a Windows SID) and executable
// suffix. Foreign-owned processes are excluded: never signalled and
// never blocking the owned tree's verified zero.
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
	if err != nil {
		t.Fatalf("Census: %v, want nil (foreign excluded)", err)
	}
	cutoverAssertSurvivorPIDs(t, got, 100, 101, 110, 111, 120, 121)

	got, err = ForceStop(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got != nil {
		t.Fatalf("ForceStop survivors = %v, want nil on verified owned zero", got)
	}
	wantKills := []int{101, 111, 121, 100, 110, 120}
	if kills := fake.killPIDs(); !reflect.DeepEqual(kills, wantKills) {
		t.Fatalf("platform scenario kills = %v, want children-first %v", kills, wantKills)
	}
	for _, pid := range []int{130, 131} {
		if _, ok := fake.get(pid); !ok {
			t.Fatalf("foreign pid %d vanished; must be left running", pid)
		}
	}
}

// --- platform-adapter regressions (synthetic tables/buffers only) -------

// TestCutoverAncestryExitedCreatorModes pins the Windows Toolhelp
// rule in pure mode form: reachable live ancestors are excluded,
// a missing ancestor (proven-exited creator) or a proven-recycled
// parent link completes the chain, and self-absent/cycle still fail.
// The strict mode keeps the historical fail-closed behavior.
func TestCutoverAncestryExitedCreatorModes(t *testing.T) {
	birth := func(pid int, delta time.Duration) ProcInfo {
		return ProcInfo{PID: pid, Birth: fmt.Sprintf("birth-%d", pid), BirthTime: cutoverTestBirthTime.Add(delta)}
	}
	// self(10) -> launcher(11) -> exited creator(99, absent).
	chain := map[int]ProcInfo{}
	p10 := birth(10, 0)
	p10.PPID = 11
	p11 := birth(11, 0)
	p11.PPID = 99
	chain[10], chain[11] = p10, p11

	got, complete := cutoverAncestryMode(chain, 10, true)
	if !complete || !got[10] || !got[11] {
		t.Fatalf("exited-creator ancestry = %v complete=%v, want {10,11} complete", got, complete)
	}
	if _, complete := cutoverAncestryMode(chain, 10, false); complete {
		t.Fatal("strict ancestry over a missing ancestor reported complete")
	}
	// Recycled parent: parent(11) was born after self(10), so the
	// link names an unrelated later process — normalized away, not
	// excluded as ancestry and not a proof gap.
	recycled := map[int]ProcInfo{}
	p11late := birth(11, time.Hour)
	p11late.PPID = 0
	recycled[10] = p10
	recycled[11] = p11late
	got, complete = cutoverAncestryMode(recycled, 10, true)
	if !complete || got[11] {
		t.Fatalf("recycled-parent ancestry = %v complete=%v, want {10} complete without 11", got, complete)
	}
	// Self absent and cycles fail in both modes.
	if _, complete := cutoverAncestryMode(chain, 4242, true); complete {
		t.Fatal("absent self reported complete in exited-parent mode")
	}
	cyclic := map[int]ProcInfo{10: {PID: 10, PPID: 11}, 11: {PID: 11, PPID: 10}}
	if _, complete := cutoverAncestryMode(cyclic, 10, true); complete {
		t.Fatal("cyclic ancestry reported complete in exited-parent mode")
	}
}

// TestCensusPythonCmdlineDeniedHintBlocksNotAuthorizes pins the
// non-authorizing hint: a Python image whose command line was
// denied is a named incomplete-proof survivor (never a silent
// zero, never killable), while foreign or non-Python hinted rows
// stay excluded.
func TestCensusPythonCmdlineDeniedHintBlocksNotAuthorizes(t *testing.T) {
	t.Run("same-user python denied is blocked", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(700, 1, "python3", cutoverTestOwnUser)
		p.CmdlineKnown = false
		p.Cmdline = nil
		p.CmdlineAccessDenied = true
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 700)
		if _, err := ForceStop(context.Background(), stateDir); err == nil {
			t.Fatal("ForceStop over a denied-hint candidate returned nil")
		}
		if n := len(fake.kills()); n != 0 {
			t.Fatalf("ForceStop signalled %d processes over a proof gap", n)
		}
	})
	t.Run("foreign python denied stays excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(701, 1, "python3", cutoverTestOtherUser)
		p.CmdlineKnown = false
		p.CmdlineAccessDenied = true
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over foreign denied python = %v, %v; want empty nil", got, err)
		}
	})
	t.Run("non-python hint never authorizes", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(702, 1, "evilproc", cutoverTestOwnUser)
		p.CmdlineKnown = false
		p.CmdlineAccessDenied = true
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over non-python hint = %v, %v; want empty nil", got, err)
		}
	})
}

// TestCensusExecPathAndCmdlineSubstituteRules pins two identity
// rules: a readable actual executable path beats a truncated comm,
// and a command line alone never nominates a root.
func TestCensusExecPathAndCmdlineSubstituteRules(t *testing.T) {
	t.Run("truncated comm with lookalike exec path is excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(710, 1, "ws-mcp-dashboard", cutoverTestOwnUser)
		p.ImagePath = filepath.Join(stateDir, "bin", "ws-mcp-dashboard-extra")
		p.Cmdline = []string{p.ImagePath}
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over lookalike exec path = %v, %v; want empty nil", got, err)
		}
	})
	t.Run("argv0 family claim on a foreign image is excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(711, 1, "evilproc", cutoverTestOwnUser)
		p.ImagePath = filepath.Join(stateDir, "bin", "evilproc")
		p.Cmdline = []string{filepath.Join(stateDir, "bin", "ws-mcp-dashboard"), "holder", "serve", "--kind=core", "--cache-dir=" + stateDir}
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over argv0-substituted holder = %v, %v; want empty nil", got, err)
		}
	})
	t.Run("python argv0 claim on a non-python image is excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		script, holderDir := writeCutoverLegacySeed(t, stateDir, "leg1", 712, cutoverTestBirthTime, "abc123def4567890")
		p := cutoverFakeProc(712, 1, "evilproc", cutoverTestOwnUser)
		p.Cmdline = cutoverLegacyArgv("python3", script, holderDir, "leg1")
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over argv0-substituted python = %v, %v; want empty nil", got, err)
		}
	})
}

func utf16LEBytes(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, 2*len(u16))
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[2*i:], v)
	}
	return buf
}

// TestCutoverWindowsCommandLineInformationDecode exercises the pure
// ProcessCommandLineInformation decoder on synthetic buffers for
// every accepted inline layout plus invalid lengths. No process is
// queried.
func TestCutoverWindowsCommandLineInformationDecode(t *testing.T) {
	line := `python.exe C:\state\holder.py --dir C:\state\holders\id1`
	raw := utf16LEBytes(line)

	// UNICODE_STRING header with Buffer naming the inline string at 16.
	buf := make([]byte, 16+len(raw))
	binary.LittleEndian.PutUint16(buf[0:2], uint16(len(raw)))
	binary.LittleEndian.PutUint16(buf[2:4], uint16(len(raw)+2))
	binary.LittleEndian.PutUint64(buf[8:16], uint64(uintptr(unsafe.Pointer(&buf[0]))+16))
	copy(buf[16:], raw)
	got, err := decodeWindowsCommandLineInformation(buf, uint32(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if err != nil || got != line {
		t.Fatalf("unicode-string form = %q, %v; want %q", got, err, line)
	}

	// UNICODE_STRING header with the string overwriting Buffer at 8:
	// the returned length fits the header prefix exactly.
	buf = make([]byte, 8+len(raw))
	binary.LittleEndian.PutUint16(buf[0:2], uint16(len(raw)))
	binary.LittleEndian.PutUint16(buf[2:4], uint16(len(raw)+2))
	copy(buf[8:], raw)
	got, err = decodeWindowsCommandLineInformation(buf, uint32(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if err != nil || got != line {
		t.Fatalf("inline-overwrite form = %q, %v; want %q", got, err, line)
	}

	// MaximumLength/Length u32 pair with the string at offset 8.
	buf = make([]byte, 8+len(raw))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(raw)+2))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(raw)))
	copy(buf[8:], raw)
	got, err = decodeWindowsCommandLineInformation(buf, uint32(len(buf)), 0)
	if err != nil || got != line {
		t.Fatalf("u32-pair form = %q, %v; want %q", got, err, line)
	}

	// Invalid shapes are errors, never partial strings.
	bad := make([]byte, 16+len(raw))
	binary.LittleEndian.PutUint16(bad[0:2], 0xffff)
	binary.LittleEndian.PutUint16(bad[2:4], 0xffff)
	binary.LittleEndian.PutUint64(bad[8:16], 0xdeadbeef)
	copy(bad[16:], raw)
	if _, err := decodeWindowsCommandLineInformation(bad, uint32(len(bad)), uintptr(unsafe.Pointer(&bad[0]))); err == nil {
		t.Fatal("oversized length decoded without error")
	}
	if _, err := decodeWindowsCommandLineInformation(raw[:4], uint32(len(raw)), 0); err == nil {
		t.Fatal("retLen beyond buffer decoded without error")
	}
}

// TestCutoverAdapterDeniedWindowsPythonBlocksCore pins the core
// half of the Windows denied-open repair on synthetic rows: a
// Python row carrying the denied hint (as applyWindowsOpenProcess-
// Failure sets on a denied OpenProcess) is blocked, never a false
// zero and never signalled; a foreign hinted row stays excluded;
// a Python row with no hint (the exited ERROR_INVALID_PARAMETER
// path) stays excluded; descendants of a proven root are still
// killed children-first.
func TestCutoverAdapterDeniedWindowsPythonBlocksCore(t *testing.T) {
	t.Run("same-user denied python and child blocked", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(830, 1, "python3", cutoverTestOwnUser)
		p.CmdlineKnown = false
		p.Cmdline = nil
		p.CmdlineAccessDenied = true
		fake.add(p)
		fake.add(cutoverFakeProc(831, 830, "holder-child", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 830, 831)
		if _, err := ForceStop(context.Background(), stateDir); err == nil {
			t.Fatal("ForceStop over a denied python candidate returned nil")
		}
		if n := len(fake.kills()); n != 0 {
			t.Fatalf("ForceStop signalled %d processes over a proof gap", n)
		}
	})
	t.Run("foreign denied python stays excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(832, 1, "python3", cutoverTestOtherUser)
		p.CmdlineKnown = false
		p.CmdlineAccessDenied = true
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over foreign denied python = %v, %v; want empty nil", got, err)
		}
	})
	t.Run("exited python without hint stays excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(833, 1, "python3", cutoverTestOwnUser)
		p.CmdlineKnown = false
		p.Cmdline = nil
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over hintless python = %v, %v; want empty nil", got, err)
		}
	})
	t.Run("descendants of a proven root still killed", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		fake.add(cutoverFakeProc(834, 1, "ws-mcp-dashboard", cutoverTestOwnUser))
		fake.add(cutoverFakeProc(835, 834, "dashboard-child", cutoverTestOwnUser))
		got, err := ForceStop(context.Background(), stateDir)
		if err != nil || got != nil {
			t.Fatalf("ForceStop over proven tree = %v, %v; want nil nil", got, err)
		}
		if kills := fake.killPIDs(); !reflect.DeepEqual(kills, []int{835, 834}) {
			t.Fatalf("kills = %v, want children-first [835 834]", kills)
		}
	})
}

// TestCutoverAdapterDeniedDarwinAmbiguousBlocksCore pins the core
// half of the Darwin truncation repair on synthetic rows: a
// family-shaped row flagged ImageTruncatedUnverified with no
// verified executable path is blocked (argv[0] claiming the
// canonical path does not authorize it), never signalled, and its
// child is blocked with it; a foreign ambiguous row stays
// excluded; a verified canonical path is killable; a verified
// lookalike path is excluded outright.
func TestCutoverAdapterDeniedDarwinAmbiguousBlocksCore(t *testing.T) {
	t.Run("same-user ambiguous blocked despite argv0 claim", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(840, 1, "ws-mcp-dashboard", cutoverTestOwnUser)
		p.ImageTruncatedUnverified = true
		p.Cmdline = []string{filepath.Join(stateDir, "bin", "ws-mcp-dashboard")}
		p.CmdlineKnown = true
		fake.add(p)
		fake.add(cutoverFakeProc(841, 840, "dashboard-child", cutoverTestOwnUser))
		got, err := Census(context.Background(), stateDir)
		cutoverAssertErrIs(t, err, ErrIncompleteProof)
		cutoverAssertSurvivorPIDs(t, got, 840, 841)
		if _, err := ForceStop(context.Background(), stateDir); err == nil {
			t.Fatal("ForceStop over an ambiguous truncated candidate returned nil")
		}
		if n := len(fake.kills()); n != 0 {
			t.Fatalf("ForceStop signalled %d processes over a proof gap", n)
		}
	})
	t.Run("foreign ambiguous stays excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(842, 1, "ws-mcp-dashboard", cutoverTestOtherUser)
		p.ImageTruncatedUnverified = true
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over foreign ambiguous row = %v, %v; want empty nil", got, err)
		}
	})
	t.Run("verified canonical path is killable", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(843, 1, "ws-mcp-dashboard", cutoverTestOwnUser)
		p.ImagePath = filepath.Join(stateDir, "bin", "ws-mcp-dashboard")
		fake.add(p)
		got, err := ForceStop(context.Background(), stateDir)
		if err != nil || got != nil {
			t.Fatalf("ForceStop over verified canonical row = %v, %v; want nil nil", got, err)
		}
		if kills := fake.killPIDs(); !reflect.DeepEqual(kills, []int{843}) {
			t.Fatalf("kills = %v, want [843]", kills)
		}
	})
	t.Run("verified lookalike path is excluded", func(t *testing.T) {
		stateDir := t.TempDir()
		fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
		installCutoverFake(t, fake)
		p := cutoverFakeProc(844, 1, "ws-mcp-dashboard", cutoverTestOwnUser)
		p.ImagePath = filepath.Join(stateDir, "bin", "ws-mcp-dashboard-extra")
		p.Image = "ws-mcp-dashboard-extra"
		p.Cmdline = []string{p.ImagePath}
		fake.add(p)
		got, err := Census(context.Background(), stateDir)
		if err != nil || len(got) != 0 {
			t.Fatalf("Census over verified lookalike = %v, %v; want empty nil", got, err)
		}
	})
}

func TestCutoverDetachedStarterAndLaunchdSibling(t *testing.T) {
	dir := t.TempDir()
	const own = cutoverTestOwnUser
	fake := newCutoverFakeBackend(300, own)
	installCutoverFake(t, fake)
	// launchd -> ws-mcp ancestor -> waiting starter -> detached dashboard.
	// A separate launchd job still has its own shell and prior daemon.
	fake.add(cutoverFakeProc(1, 0, "launchd", "uid:0"))
	fake.add(cutoverFakeProc(298, 1, "ws-mcp", own))
	starter := cutoverFakeProc(299, 298, "ws-mcp", own)
	starter.Cmdline = []string{"ws-mcp", "daemon-start"}
	fake.add(starter)
	fake.add(cutoverFakeProc(300, 299, "ws-mcp-dashboard", own))
	fake.add(cutoverFakeProc(400, 1, "sh", own))
	fake.add(cutoverFakeProc(401, 400, "ws-mcp-dashboard", own))
	// Matching the starter's name and argv grants no exclusion.
	other := cutoverFakeProc(402, 1, "ws-mcp", own)
	other.Cmdline = starter.Cmdline
	fake.add(other)

	got, err := Census(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	cutoverAssertSurvivorPIDs(t, got, 401, 402)
	if left, err := ForceStop(context.Background(), dir); err != nil || len(left) != 0 {
		t.Fatalf("ForceStop survivors = %+v, err = %v", left, err)
	}
	killed := fake.killPIDs()
	sort.Ints(killed)
	if !reflect.DeepEqual(killed, []int{401, 402}) {
		t.Fatalf("terminated PIDs = %v, want only siblings [401 402]", killed)
	}
}
