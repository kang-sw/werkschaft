package wsproctree

// Relay starter attestation (cutover_relay.go) over the injected fake
// backend: codec strictness, exact relay-parent role, starter proof,
// immutable commit, and the Census/ForceStop/ForceStopWithKnown
// exclusion widening with per-census re-proof. No real process table
// is read and nothing real is signalled.

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// resetRelayAncestry starts the test from the uncommitted state and
// restores whatever was committed before on cleanup.
func resetRelayAncestry(t *testing.T) {
	t.Helper()
	t.Cleanup(installRelayAncestry(relayAncestryState{}, false))
}

func installAcceptedRelay(t *testing.T, pid int, birth string) {
	t.Helper()
	t.Cleanup(installRelayAncestry(relayAncestryState{
		mode: relayAncestryAccepted, starterPID: pid, starterBirth: birth, starterUID: cutoverTestOwnUser,
	}, true))
}

func installRejectedRelay(t *testing.T) {
	t.Helper()
	t.Cleanup(installRelayAncestry(relayAncestryState{mode: relayAncestryRejected, reason: "test rejection"}, true))
}

func relayProc(pid, ppid int, image string, argv ...string) ProcInfo {
	p := cutoverFakeProc(pid, ppid, image, cutoverTestOwnUser)
	p.Cmdline = append([]string{image}, argv...)
	return p
}

// relayTopology installs: launchd(1) -> relay(250) -> daemon self(300);
// launchd -> zsh(297) -> ws-mcp serve(298) -> waiting starter(299,
// daemon-start); an unrelated sh(400) -> ws-mcp-dashboard(401); and an
// unattested sibling daemon-start(402) with the starter's exact argv.
func relayTopology(t *testing.T) *cutoverFakeBackend {
	t.Helper()
	fake := newCutoverFakeBackend(300, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(1, 0, "launchd", "uid:0"))
	fake.add(relayProc(250, 1, "ws-mcp", DashboardRelayCommand))
	fake.add(relayProc(300, 250, "ws-mcp-dashboard", "dashboard"))
	fake.add(cutoverFakeProc(297, 1, "zsh", cutoverTestOwnUser))
	fake.add(relayProc(298, 297, "ws-mcp", "serve"))
	fake.add(relayProc(299, 298, "ws-mcp", "daemon-start"))
	fake.add(cutoverFakeProc(400, 1, "sh", cutoverTestOwnUser))
	fake.add(cutoverFakeProc(401, 400, "ws-mcp-dashboard", cutoverTestOwnUser))
	fake.add(relayProc(402, 1, "ws-mcp", "daemon-start"))
	return fake
}

func relayAssertKilled(t *testing.T, fake *cutoverFakeBackend, want ...int) {
	t.Helper()
	got := fake.killPIDs()
	sort.Ints(got)
	if len(want) == 0 {
		want = []int{}
	}
	if !reflect.DeepEqual(append([]int{}, got...), want) {
		t.Fatalf("terminated PIDs = %v, want %v", got, want)
	}
}

func relayRecord(t *testing.T, pid int, birth string) []byte {
	t.Helper()
	rec, err := EncodeRelayAttestation(pid, birth)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// --- codec ------------------------------------------------------------------

func TestRelayAttestationCodec(t *testing.T) {
	rec := relayRecord(t, 299, "1766000000.123456")
	if len(rec) != RelayAttestationRecordSize || string(rec[0:4]) != "WSRA" || rec[4] != 1 || rec[5] != 17 ||
		binary.BigEndian.Uint64(rec[8:16]) != 299 {
		t.Fatalf("record layout = %x", rec)
	}
	if pid, birth, err := DecodeRelayAttestation(rec); err != nil || pid != 299 || birth != "1766000000.123456" {
		t.Fatalf("decode = %d %q %v", pid, birth, err)
	}
	maxBirth := strings.Repeat("9", RelayAttestationMaxBirth)
	if pid, birth, err := DecodeRelayAttestation(relayRecord(t, math.MaxInt32, maxBirth)); err != nil || pid != math.MaxInt32 || birth != maxBirth {
		t.Fatalf("max-size decode = %d %q %v", pid, birth, err)
	}

	for name, enc := range map[string]struct {
		pid   int
		birth string
	}{
		"pid one": {1, "b"}, "pid zero": {0, "b"}, "negative pid": {-5, "b"},
		"empty birth": {299, ""}, "oversized birth": {299, maxBirth + "9"}, "nul birth": {299, "a\x00b"},
	} {
		if _, err := EncodeRelayAttestation(enc.pid, enc.birth); err == nil {
			t.Errorf("encode %s: want error", name)
		}
	}

	mutate := func(f func([]byte) []byte) []byte { return f(append([]byte(nil), rec...)) }
	bad := map[string][]byte{
		"short":            rec[:RelayAttestationRecordSize-1],
		"long":             append(append([]byte(nil), rec...), 0),
		"empty":            nil,
		"magic":            mutate(func(b []byte) []byte { b[0] = 'X'; return b }),
		"version":          mutate(func(b []byte) []byte { b[4] = 2; return b }),
		"zero birth len":   mutate(func(b []byte) []byte { b[5] = 0; return b }),
		"birth len > max":  mutate(func(b []byte) []byte { b[5] = RelayAttestationMaxBirth + 1; return b }),
		"reserved 6":       mutate(func(b []byte) []byte { b[6] = 1; return b }),
		"reserved 7":       mutate(func(b []byte) []byte { b[7] = 1; return b }),
		"pid one":          mutate(func(b []byte) []byte { binary.BigEndian.PutUint64(b[8:16], 1); return b }),
		"pid above int32":  mutate(func(b []byte) []byte { binary.BigEndian.PutUint64(b[8:16], math.MaxInt32+1); return b }),
		"nul in birth":     mutate(func(b []byte) []byte { b[relayRecordHeader+3] = 0; return b }),
		"nonzero padding":  mutate(func(b []byte) []byte { b[RelayAttestationRecordSize-1] = 'x'; return b }),
		"len past content": mutate(func(b []byte) []byte { b[5] = 18; return b }), // claims the zero pad byte
	}
	for name, b := range bad {
		if _, _, err := DecodeRelayAttestation(b); err == nil {
			t.Errorf("decode %s: want error", name)
		}
	}
}

// --- relay parent role ----------------------------------------------------------

func TestRelayClassifyParentExactRole(t *testing.T) {
	later := cutoverTestBirthTime.Add(time.Minute)
	cases := []struct {
		name   string
		mutate func(f *cutoverFakeBackend, parent *ProcInfo)
		want   RelayParentStatus
	}{
		{"exact relay", nil, RelayParentRelay},
		{"staged hashed relay image", func(_ *cutoverFakeBackend, p *ProcInfo) {
			p.Image = "ws-mcp-0123456789abcdef"
			p.ImagePath = "/x/bin/ws-mcp-0123456789abcdef"
		}, RelayParentRelay},
		{"argv1 dashboard", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Cmdline = []string{"ws-mcp", "dashboard"} }, RelayParentNotRelay},
		{"argv1 daemon-start", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Cmdline = []string{"ws-mcp", "daemon-start"} }, RelayParentNotRelay},
		{"argv1 prefixed", func(_ *cutoverFakeBackend, p *ProcInfo) {
			p.Cmdline = []string{"ws-mcp", DashboardRelayCommand + "x"}
		}, RelayParentNotRelay},
		{"relay token not argv1", func(_ *cutoverFakeBackend, p *ProcInfo) {
			p.Cmdline = []string{"ws-mcp", "--flag", DashboardRelayCommand}
		}, RelayParentNotRelay},
		{"argv0 only", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Cmdline = []string{"ws-mcp"} }, RelayParentNotRelay},
		{"non-family image with relay argv", func(_ *cutoverFakeBackend, p *ProcInfo) {
			p.Image = "bash"
			p.ImagePath = "/bin/bash"
		}, RelayParentNotRelay},
		{"verified lookalike path", func(_ *cutoverFakeBackend, p *ProcInfo) { p.ImagePath = "/x/ws-mcp-extra" }, RelayParentNotRelay},
		{"foreign owner", func(_ *cutoverFakeBackend, p *ProcInfo) { p.UID = cutoverTestOtherUser }, RelayParentNotRelay},
		{"argv unreadable", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Cmdline, p.CmdlineKnown = nil, false }, RelayParentUnverifiable},
		{"darwin truncated unverified", func(_ *cutoverFakeBackend, p *ProcInfo) {
			p.Image = "ws-mcp-012345678"
			p.ImageTruncatedUnverified = true
		}, RelayParentUnverifiable},
		{"linux truncated comm", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Image = "ws-mcp-dashboar" }, RelayParentUnverifiable},
		{"owner unknown", func(_ *cutoverFakeBackend, p *ProcInfo) { p.UID = "" }, RelayParentUnverifiable},
		{"birth unknown", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Birth = "" }, RelayParentUnverifiable},
		{"parent born after self", func(_ *cutoverFakeBackend, p *ProcInfo) { p.BirthTime = later }, RelayParentUnverifiable},
		{"parent zombie", func(_ *cutoverFakeBackend, p *ProcInfo) { p.Zombie = true }, RelayParentUnverifiable},
		{"parent gone", func(f *cutoverFakeBackend, _ *ProcInfo) { delete(f.procs, 250) }, RelayParentUnverifiable},
		{"reparented to launchd", func(f *cutoverFakeBackend, _ *ProcInfo) {
			self := f.procs[300]
			self.PPID = 1
			f.procs[300] = self
		}, RelayParentUnverifiable},
		{"self absent", func(f *cutoverFakeBackend, _ *ProcInfo) { delete(f.procs, 300) }, RelayParentUnverifiable},
		{"parent inspect error", func(f *cutoverFakeBackend, _ *ProcInfo) { f.inspErrs[250] = errCutoverFakeAny }, RelayParentUnverifiable},
		{"current user error", func(f *cutoverFakeBackend, _ *ProcInfo) { f.userErr = errCutoverFakeAny }, RelayParentUnverifiable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := relayTopology(t)
			if tc.mutate != nil {
				fake.mu.Lock()
				parent := fake.procs[250]
				tc.mutate(fake, &parent)
				if _, ok := fake.procs[250]; ok {
					fake.procs[250] = parent
				}
				fake.mu.Unlock()
			}
			status, _, err := ClassifyRelayParent(context.Background())
			if status != tc.want || (err != nil) != (tc.want == RelayParentUnverifiable) {
				t.Fatalf("ClassifyRelayParent = %v, %v; want %v (error iff unverifiable)", status, err, tc.want)
			}
			if n := len(fake.kills()); n != 0 {
				t.Fatalf("classification signalled %d processes", n)
			}
		})
	}
	t.Run("no backend installed under go test", func(t *testing.T) {
		t.Cleanup(installCutoverBackend(nil))
		if status, _, err := ClassifyRelayParent(context.Background()); status != RelayParentUnverifiable || !errors.Is(err, ErrGoTestGuard) {
			t.Fatalf("ClassifyRelayParent without backend = %v, %v; want unverifiable ErrGoTestGuard", status, err)
		}
	})
}

// --- starter proof -----------------------------------------------------------------

func TestRelayProveStarterAndInspect(t *testing.T) {
	fake := relayTopology(t)
	p, err := ProveRelayStarter(context.Background(), 299)
	if err != nil || p.PID != 299 || p.Birth != "birth-299" || p.UID != cutoverTestOwnUser {
		t.Fatalf("ProveRelayStarter(299) = %+v, %v", p, err)
	}
	if got, found, err := InspectRelayProcess(context.Background(), 402); err != nil || !found || got.Birth != "birth-402" {
		t.Fatalf("InspectRelayProcess(402) = %+v %v %v", got, found, err)
	}
	if _, found, err := InspectRelayProcess(context.Background(), 777); err != nil || found {
		t.Fatalf("InspectRelayProcess(absent) found=%v err=%v", found, err)
	}

	fake.add(func() ProcInfo { z := relayProc(501, 1, "ws-mcp", "daemon-start"); z.Zombie = true; return z }())
	fake.add(cutoverFakeProc(502, 1, "ws-mcp", cutoverTestOtherUser))
	fake.add(func() ProcInfo { b := relayProc(503, 1, "ws-mcp", "daemon-start"); b.Birth = ""; return b }())
	fake.add(relayProc(504, 1, "python3", "x.py"))
	fake.add(func() ProcInfo {
		tr := relayProc(505, 1, "ws-mcp-012345678", "daemon-start")
		tr.ImageTruncatedUnverified = true
		return tr
	}())
	fake.add(func() ProcInfo { o := relayProc(506, 1, "ws-mcp", "daemon-start"); o.UID = ""; return o }())
	fake.inspErrs[507] = errCutoverFakeAny
	for _, pid := range []int{0, 1, 300, 777, 501, 502, 503, 504, 505, 506, 507} {
		if _, err := ProveRelayStarter(context.Background(), pid); !errors.Is(err, ErrRelayStarterUnproven) {
			t.Errorf("ProveRelayStarter(%d) err = %v, want ErrRelayStarterUnproven", pid, err)
		}
	}
	fake.userErr = errCutoverFakeAny
	if _, err := ProveRelayStarter(context.Background(), 299); !errors.Is(err, ErrRelayStarterUnproven) {
		t.Fatalf("ProveRelayStarter with unknown user err = %v", err)
	}
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("starter proof signalled %d processes", n)
	}
}

// --- intake commit ------------------------------------------------------------------

func TestRelayAcceptCommitsAndStateIsImmutable(t *testing.T) {
	t.Run("accept first", func(t *testing.T) {
		resetRelayAncestry(t)
		relayTopology(t)
		if err := AcceptRelayAttestation(context.Background(), relayRecord(t, 299, "birth-299")); err != nil {
			t.Fatalf("AcceptRelayAttestation: %v", err)
		}
		want := relayAncestryState{mode: relayAncestryAccepted, starterPID: 299, starterBirth: "birth-299", starterUID: cutoverTestOwnUser}
		if got := loadRelayAncestry(); got != want {
			t.Fatalf("committed state = %+v, want %+v", got, want)
		}
		cutoverAssertErrIs(t, RejectRelayAttestation("late"), ErrRelayAncestryCommitted)
		cutoverAssertErrIs(t, AcceptRelayAttestation(context.Background(), relayRecord(t, 402, "birth-402")), ErrRelayAncestryCommitted)
		cutoverAssertErrIs(t, AcceptRelayAttestation(context.Background(), []byte("garbage")), ErrRelayAncestryCommitted)
		if got := loadRelayAncestry(); got != want {
			t.Fatalf("state changed after later commits: %+v", got)
		}
	})
	t.Run("reject first", func(t *testing.T) {
		resetRelayAncestry(t)
		relayTopology(t)
		err := RejectRelayAttestation("descriptor missing")
		cutoverAssertErrIs(t, err, ErrRelayAttestationRejected)
		if errors.Is(err, ErrRelayAncestryCommitted) {
			t.Fatalf("first rejection reported already committed: %v", err)
		}
		want := relayAncestryState{mode: relayAncestryRejected, reason: "descriptor missing"}
		cutoverAssertErrIs(t, AcceptRelayAttestation(context.Background(), relayRecord(t, 299, "birth-299")), ErrRelayAncestryCommitted)
		cutoverAssertErrIs(t, RejectRelayAttestation("again"), ErrRelayAncestryCommitted)
		if got := loadRelayAncestry(); got != want {
			t.Fatalf("committed state = %+v, want %+v", got, want)
		}
	})
}

func TestRelayAcceptRejectsUnprovenAttestation(t *testing.T) {
	later := cutoverTestBirthTime.Add(time.Minute)
	cases := []struct {
		name   string
		record func(t *testing.T) []byte
		mutate func(f *cutoverFakeBackend)
	}{
		{"malformed record", func(t *testing.T) []byte { return []byte("WSRA") }, nil},
		{"stale birth", func(t *testing.T) []byte { return relayRecord(t, 299, "birth-old") }, nil},
		{"starter gone", nil, func(f *cutoverFakeBackend) { delete(f.procs, 299) }},
		{"starter is relay", func(t *testing.T) []byte { return relayRecord(t, 250, "birth-250") }, nil},
		{"starter is self", func(t *testing.T) []byte { return relayRecord(t, 300, "birth-300") }, nil},
		{"foreign starter", nil, func(f *cutoverFakeBackend) { s := f.procs[299]; s.UID = cutoverTestOtherUser; f.procs[299] = s }},
		{"non-family starter", nil, func(f *cutoverFakeBackend) { s := f.procs[299]; s.Image = "bash"; f.procs[299] = s }},
		{"starter born after daemon", nil, func(f *cutoverFakeBackend) { s := f.procs[299]; s.BirthTime = later; f.procs[299] = s }},
		{"parent not relay", nil, func(f *cutoverFakeBackend) {
			r := f.procs[250]
			r.Cmdline = []string{"ws-mcp", "dashboard"}
			f.procs[250] = r
		}},
		{"parent died", nil, func(f *cutoverFakeBackend) { delete(f.procs, 250) }},
		{"parent argv unreadable", nil, func(f *cutoverFakeBackend) {
			r := f.procs[250]
			r.CmdlineKnown = false
			f.procs[250] = r
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetRelayAncestry(t)
			fake := relayTopology(t)
			if tc.mutate != nil {
				fake.mu.Lock()
				tc.mutate(fake)
				fake.mu.Unlock()
			}
			rec := relayRecord(t, 299, "birth-299")
			if tc.record != nil {
				rec = tc.record(t)
			}
			err := AcceptRelayAttestation(context.Background(), rec)
			cutoverAssertErrIs(t, err, ErrRelayAttestationRejected)
			if got := loadRelayAncestry(); got.mode != relayAncestryRejected || got.reason == "" || got.starterPID != 0 {
				t.Fatalf("committed state = %+v, want rejected with a reason", got)
			}
			cutoverAssertErrIs(t, AcceptRelayAttestation(context.Background(), relayRecord(t, 299, "birth-299")), ErrRelayAncestryCommitted)
		})
	}
}

// --- accepted attestation in Census / ForceStop -------------------------------------

func TestCutoverRelayAcceptedStarterAndAncestorsExcluded(t *testing.T) {
	dir := t.TempDir()
	resetRelayAncestry(t)
	fake := relayTopology(t)

	// Not attested: pure kernel-chain ancestry (relay + self only), so
	// the waiting starter and its ws-mcp ancestor are ordinary roots.
	got, err := Census(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	cutoverAssertSurvivorPIDs(t, got, 298, 299, 401, 402)

	installAcceptedRelay(t, 299, "birth-299")
	got, err = Census(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	cutoverAssertSurvivorPIDs(t, got, 401, 402)

	// Carrying the starter, its ancestor, and the sibling grants the
	// starter chain nothing: ancestry wins over known carry.
	carry := []KnownIncarnation{{PID: 299, Birth: "birth-299"}, {PID: 298, Birth: "birth-298"}, {PID: 402, Birth: "birth-402"}}
	if left, err := ForceStopWithKnown(context.Background(), dir, carry); err != nil || len(left) != 0 {
		t.Fatalf("ForceStopWithKnown = %+v, %v", left, err)
	}
	relayAssertKilled(t, fake, 401, 402)
	for _, pid := range []int{250, 297, 298, 299, 300} {
		if _, ok := fake.get(pid); !ok {
			t.Fatalf("protected pid %d was removed", pid)
		}
	}
	if left, err := ForceStop(context.Background(), dir); err != nil || len(left) != 0 {
		t.Fatalf("second ForceStop = %+v, %v", left, err)
	}
	relayAssertKilled(t, fake, 401, 402)
}

func TestCutoverRelayStaleAttestationContributesNothing(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(f *cutoverFakeBackend)
		want   []int
	}{
		{"pid reused", func(f *cutoverFakeBackend) { s := f.procs[299]; s.Birth = "birth-299-reused"; f.procs[299] = s }, []int{298, 299, 401, 402}},
		{"starter gone", func(f *cutoverFakeBackend) { delete(f.procs, 299) }, []int{298, 401, 402}},
		{"starter zombie", func(f *cutoverFakeBackend) { s := f.procs[299]; s.Zombie = true; f.procs[299] = s }, []int{298, 401, 402}},
		{"reused by foreign owner", func(f *cutoverFakeBackend) { s := f.procs[299]; s.UID = cutoverTestOtherUser; f.procs[299] = s }, []int{298, 401, 402}},
		{"exec'd away from family", func(f *cutoverFakeBackend) {
			s := f.procs[299]
			s.Image, s.ImagePath, s.Cmdline = "bash", "/bin/bash", []string{"bash"}
			f.procs[299] = s
		}, []int{298, 299, 401, 402}}, // now an ordinary descendant of root 298
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installAcceptedRelay(t, 299, "birth-299")
			fake := relayTopology(t)
			fake.mu.Lock()
			tc.mutate(fake)
			fake.mu.Unlock()
			got, err := Census(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cutoverAssertSurvivorPIDs(t, got, tc.want...)
		})
	}
}

func TestCutoverRelayReproofPerForceStopRound(t *testing.T) {
	installAcceptedRelay(t, 299, "birth-299")
	fake := relayTopology(t)
	// Killing the sibling coincides with the attested starter exiting
	// and its PID being reused: the next round's fresh snapshot must
	// stop protecting PID 299 and its former ancestor.
	fake.onTerm = func(f *cutoverFakeBackend, p ProcInfo, _ bool) {
		delete(f.procs, p.PID)
		if p.PID == 402 {
			s := f.procs[299]
			s.Birth = "birth-299-reused"
			f.procs[299] = s
		}
	}
	if left, err := ForceStop(context.Background(), t.TempDir()); err != nil || len(left) != 0 {
		t.Fatalf("ForceStop = %+v, %v", left, err)
	}
	relayAssertKilled(t, fake, 298, 299, 401, 402)
	for _, k := range fake.kills() {
		if k.PID == 299 && k.Birth != "birth-299-reused" {
			t.Fatalf("attested starter incarnation was signalled: %+v", k)
		}
	}
}

func TestCutoverRelayAttestedChainUnprovenBlocksKills(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(f *cutoverFakeBackend)
	}{
		{"starter birth unknown", func(f *cutoverFakeBackend) { s := f.procs[299]; s.Birth = ""; f.procs[299] = s }},
		{"starter owner unknown", func(f *cutoverFakeBackend) { s := f.procs[299]; s.UID = ""; f.procs[299] = s }},
		{"starter image truncated", func(f *cutoverFakeBackend) {
			s := f.procs[299]
			s.Image, s.ImageTruncatedUnverified = "ws-mcp-012345678", true
			f.procs[299] = s
		}},
		{"starter linux truncated comm", func(f *cutoverFakeBackend) { s := f.procs[299]; s.Image = "ws-mcp-dashboar"; f.procs[299] = s }},
		{"starter image unknown", func(f *cutoverFakeBackend) { s := f.procs[299]; s.Image, s.ImagePath = "", ""; f.procs[299] = s }},
		{"starter chain cycle", func(f *cutoverFakeBackend) { a := f.procs[298]; a.PPID = 299; f.procs[298] = a }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			installAcceptedRelay(t, 299, "birth-299")
			fake := relayTopology(t)
			fake.mu.Lock()
			tc.mutate(fake)
			fake.mu.Unlock()
			got, err := Census(context.Background(), dir)
			cutoverAssertErrIs(t, err, ErrIncompleteProof)
			if !strings.Contains(err.Error(), "attested starter pid 299") {
				t.Fatalf("Census gap does not name the attested starter: %v", err)
			}
			if len(got) == 0 {
				t.Fatal("Census reported zero survivors over an unproven attested chain")
			}
			if _, err := ForceStop(context.Background(), dir); err == nil {
				t.Fatal("ForceStop over an unproven attested chain returned nil")
			}
			if _, err := ForceStopWithKnown(context.Background(), dir, []KnownIncarnation{{PID: 402, Birth: "birth-402"}}); err == nil {
				t.Fatal("ForceStopWithKnown over an unproven attested chain returned nil")
			}
			relayAssertKilled(t, fake)
		})
	}
}

// --- rejected / missing attestation -------------------------------------------------

// relayRejectedTopology: self(300) under relay(250), plus one killable
// non-starter root ws-mcp serve(410) that only dies once kills unblock.
func relayRejectedTopology(t *testing.T) *cutoverFakeBackend {
	t.Helper()
	fake := newCutoverFakeBackend(300, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	fake.add(cutoverFakeProc(1, 0, "launchd", "uid:0"))
	fake.add(relayProc(250, 1, "ws-mcp", DashboardRelayCommand))
	fake.add(relayProc(300, 250, "ws-mcp-dashboard", "dashboard"))
	fake.add(relayProc(410, 1, "ws-mcp", "serve"))
	return fake
}

func TestCutoverRelayRejectedBlocksUntilStarterGone(t *testing.T) {
	later := cutoverTestBirthTime.Add(time.Minute)
	blockers := map[string]ProcInfo{
		"older daemon-start":         relayProc(299, 1, "ws-mcp", "daemon-start"),
		"older LAN dashboard daemon": relayProc(280, 1, "ws-mcp-dashboard", "dashboard"),
		"staged starter image": func() ProcInfo {
			p := relayProc(281, 1, "ws-mcp-0123456789abcdef", "daemon-start")
			p.ImagePath = "/x/bin/ws-mcp-0123456789abcdef"
			return p
		}(),
		"family argv unknown": func() ProcInfo { p := relayProc(282, 1, "ws-mcp"); p.Cmdline, p.CmdlineKnown = nil, false; return p }(),
		"darwin truncated image": func() ProcInfo {
			p := relayProc(283, 1, "ws-mcp-012345678", "daemon-start")
			p.ImageTruncatedUnverified = true
			return p
		}(),
		"linux truncated comm": relayProc(284, 1, "ws-mcp-dashboar", "dashboard"),
		"starter birth unknown": func() ProcInfo {
			p := relayProc(285, 1, "ws-mcp", "daemon-start")
			p.Birth, p.BirthTime = "", time.Time{}
			return p
		}(),
		"starter owner unknown": func() ProcInfo { p := relayProc(286, 1, "ws-mcp", "dashboard"); p.UID = ""; return p }(),
	}
	for name, blocker := range blockers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			installRejectedRelay(t)
			fake := relayRejectedTopology(t)
			fake.add(blocker)
			got, err := Census(context.Background(), dir)
			cutoverAssertErrIs(t, err, ErrIncompleteProof)
			if !strings.Contains(err.Error(), "possible starter pid "+strconv.Itoa(blocker.PID)) {
				t.Fatalf("Census gap does not name blocker %d: %v", blocker.PID, err)
			}
			if len(got) == 0 {
				t.Fatal("Census reported zero survivors while kills are disabled")
			}
			if _, err := ForceStop(context.Background(), dir); err == nil {
				t.Fatal("ForceStop with a waiting possible starter returned nil")
			}
			if _, err := ForceStopWithKnown(context.Background(), dir, []KnownIncarnation{{PID: 410, Birth: "birth-410"}}); err == nil {
				t.Fatal("ForceStopWithKnown with a waiting possible starter returned nil")
			}
			relayAssertKilled(t, fake)

			// The possible starter exits: the block lifts on the next census.
			fake.mu.Lock()
			delete(fake.procs, blocker.PID)
			fake.mu.Unlock()
			if left, err := ForceStop(context.Background(), dir); err != nil || len(left) != 0 {
				t.Fatalf("ForceStop after starter exit = %+v, %v", left, err)
			}
			relayAssertKilled(t, fake, 410)
		})
	}

	nonBlockers := map[string]struct {
		proc   ProcInfo
		killed []int
	}{
		"daemon-start born after daemon": {func() ProcInfo {
			p := relayProc(290, 1, "ws-mcp", "daemon-start")
			p.BirthTime = later
			return p
		}(), []int{290, 410}},
		"foreign daemon-start": {func() ProcInfo {
			p := relayProc(291, 1, "ws-mcp", "daemon-start")
			p.UID = cutoverTestOtherUser
			return p
		}(), []int{410}},
		"non-starter family argv": {relayProc(292, 1, "ws-mcp", "serve"), []int{292, 410}},
		"non-family starter argv": {relayProc(293, 1, "bash", "daemon-start"), []int{410}},
		"zombie daemon-start": {func() ProcInfo {
			p := relayProc(294, 1, "ws-mcp", "daemon-start")
			p.Zombie = true
			return p
		}(), []int{410}},
		"nothing else alive": {relayProc(295, 1, "launchd-helper"), []int{410}},
	}
	for name, tc := range nonBlockers {
		t.Run(name, func(t *testing.T) {
			installRejectedRelay(t)
			fake := relayRejectedTopology(t)
			fake.add(tc.proc)
			if left, err := ForceStop(context.Background(), t.TempDir()); err != nil || len(left) != 0 {
				t.Fatalf("ForceStop = %+v, %v", left, err)
			}
			relayAssertKilled(t, fake, tc.killed...)
		})
	}
}

// --- concurrency --------------------------------------------------------------------

// Concurrent Accept/Reject commits race census readers: exactly one
// commit wins, every loser reports ErrRelayAncestryCommitted, and the
// final state matches the winner.
func TestRelayAncestryConcurrentCommitAndCensus(t *testing.T) {
	resetRelayAncestry(t)
	relayTopology(t)
	dir := t.TempDir()
	rec := relayRecord(t, 299, "birth-299")
	const committers = 16
	start := make(chan struct{})
	results := make([]error, committers)
	var wg sync.WaitGroup
	for i := 0; i < committers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if i%2 == 0 {
				results[i] = AcceptRelayAttestation(context.Background(), rec)
			} else {
				results[i] = RejectRelayAttestation("race")
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = Census(context.Background(), dir)
		}()
	}
	close(start)
	wg.Wait()

	winners := 0
	acceptedWon := false
	for i, err := range results {
		if errors.Is(err, ErrRelayAncestryCommitted) {
			continue
		}
		winners++
		switch {
		case i%2 == 0 && err == nil:
			acceptedWon = true
		case i%2 == 1 && errors.Is(err, ErrRelayAttestationRejected):
		default:
			t.Fatalf("committer %d returned unexpected %v", i, err)
		}
	}
	if winners != 1 {
		t.Fatalf("winning commits = %d (%v), want exactly 1", winners, results)
	}
	state := loadRelayAncestry()
	if acceptedWon != (state.mode == relayAncestryAccepted) || (!acceptedWon && state.mode != relayAncestryRejected) {
		t.Fatalf("final state %+v does not match winner (accepted=%v)", state, acceptedWon)
	}
}
