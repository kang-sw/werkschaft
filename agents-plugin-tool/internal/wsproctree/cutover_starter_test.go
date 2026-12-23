package wsproctree

// Synthetic stalled-starter discharge suites (review C1). Every test
// runs against the injected fake backend from cutover_fake_test.go:
// no real process table is read and no real process is signalled.
// Waits are unnecessary: every fake completes synchronously.

import (
	"context"
	"errors"
	"testing"
)

const cutoverStarterSelfPID = 9000

// cutoverStarterProc builds a canonical staged-dashboard row whose
// OS-reported executable path is the staged build and whose argv is
// exactly ws-mcp-dashboard <daemon-start ...>.
func cutoverStarterProc(pid, ppid int) ProcInfo {
	p := cutoverFakeProc(pid, ppid, "ws-mcp-dashboard", cutoverTestOwnUser)
	p.ImagePath = "/stage/ws-mcp-dashboard-0123456789abcdef"
	p.Cmdline = []string{"/stage/ws-mcp-dashboard-0123456789abcdef", "daemon-start", "--desktop-start"}
	p.CmdlineKnown = true
	return p
}

func cutoverStarterFake(t *testing.T) *cutoverFakeBackend {
	t.Helper()
	f := newCutoverFakeBackend(cutoverStarterSelfPID, cutoverTestOwnUser)
	installCutoverFake(t, f)
	return f
}

// Positive path: a stable staged-dashboard daemon-start contender is
// captured with its descendant incarnations, narrowly terminated, and
// the reparented descendant remains in scope for the later locked
// ForceStopWithKnown.
func TestCutoverStarterCaptureTerminateAndCarriedForceStop(t *testing.T) {
	f := cutoverStarterFake(t)
	f.add(cutoverStarterProc(800, 1))
	child := cutoverFakeProc(801, 800, "helper-child", cutoverTestOwnUser)
	f.add(child)

	starters, carry, err := CaptureStalledStarters(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("CaptureStalledStarters: %v", err)
	}
	if len(starters) != 1 || starters[0].PID != 800 || starters[0].Birth != "birth-800" ||
		starters[0].UID != cutoverTestOwnUser || starters[0].Image != "ws-mcp-dashboard-0123456789abcdef" {
		t.Fatalf("starters = %+v; want the staged-dashboard starter 800", starters)
	}
	if len(carry) != 2 || carry[0].PID != 800 || carry[0].Depth != 0 || carry[1].PID != 801 || carry[1].Depth != 1 {
		t.Fatalf("carry = %+v; want starter depth 0 + child depth 1", carry)
	}

	survivors, err := TerminateStalledStarters(context.Background(), t.TempDir(), starters)
	if err != nil || len(survivors) != 0 {
		t.Fatalf("TerminateStalledStarters = %v, %v; want nil, nil", survivors, err)
	}
	if got := f.killPIDs(); len(got) != 1 || got[0] != 800 {
		t.Fatalf("killed = %v; want only starter 800 (never descendants here)", got)
	}
	if _, alive := f.get(801); !alive {
		t.Fatal("descendant 801 was removed by starter discharge; want it left for locked ForceStop")
	}

	// The child is now reparented (its parent row is gone); the
	// carried incarnation keeps it in scope for the locked force.
	survivors, err = ForceStopWithKnown(context.Background(), t.TempDir(), carry)
	if err != nil || len(survivors) != 0 {
		t.Fatalf("ForceStopWithKnown = %v, %v; want verified zero", survivors, err)
	}
	if got := f.killPIDs(); len(got) != 2 || got[1] != 801 {
		t.Fatalf("killed = %v; want carried descendant 801 killed second", got)
	}
}

// The ws-mcp (non-dashboard) canonical name qualifies identically,
// while every unverifiable or foreign shape is excluded at capture:
// wrong argv[1], wrong owner, Python launcher, argv0-only claims,
// non-family executables, zombies, and own-ancestry starters.
func TestCutoverStarterCaptureRejectsUnverifiedShapes(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(p *ProcInfo)
	}{
		{"wrong argv1", func(p *ProcInfo) { p.Cmdline[1] = "dashboard" }},
		{"no argv1", func(p *ProcInfo) { p.Cmdline = p.Cmdline[:1] }},
		{"cmdline unknown", func(p *ProcInfo) { p.CmdlineKnown = false }},
		{"wrong owner", func(p *ProcInfo) { p.UID = cutoverTestOtherUser }},
		{"missing owner", func(p *ProcInfo) { p.UID = "" }},
		{"missing birth", func(p *ProcInfo) { p.Birth = "" }},
		{"python launcher", func(p *ProcInfo) {
			p.Image = "python.exe"
			p.ImagePath = ""
			p.Cmdline = []string{"python.exe", "daemon-start"}
		}},
		{"argv0 claim only", func(p *ProcInfo) {
			p.Image = "unrelated"
			p.ImagePath = ""
			p.Cmdline = []string{"ws-mcp-dashboard", "daemon-start"}
		}},
		{"lookalike executable", func(p *ProcInfo) {
			p.Image = "ws-mcp-dashboard-extra"
			p.ImagePath = "/stage/ws-mcp-dashboard-extra"
		}},
		{"zombie", func(p *ProcInfo) { p.Zombie = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cutoverStarterFake(t)
			p := cutoverStarterProc(800, 1)
			tc.mutate(&p)
			f.add(p)
			starters, carry, err := CaptureStalledStarters(context.Background(), t.TempDir())
			if err != nil || len(starters) != 0 || len(carry) != 0 {
				t.Fatalf("capture = %+v carry %+v err %v; want empty refusal", starters, carry, err)
			}
			if got := f.killPIDs(); len(got) != 0 {
				t.Fatalf("killed = %v; want none", got)
			}
		})
	}

	// Own-ancestry starters are excluded: the self chain runs
	// self -> starter -> init, so the starter is our own launcher.
	t.Run("ancestry starter excluded", func(t *testing.T) {
		f := cutoverStarterFake(t)
		f.add(cutoverStarterProc(800, 1))
		self, _ := f.get(cutoverStarterSelfPID)
		self.PPID = 800
		f.add(self)
		starters, _, err := CaptureStalledStarters(context.Background(), t.TempDir())
		if err != nil || len(starters) != 0 {
			t.Fatalf("capture = %+v err %v; want ancestry excluded", starters, err)
		}
	})
}

// Stability is re-proven at discharge: PID reuse, wrong owner, or a
// changed argv between capture and terminate refuses with
// ErrStalledStarterUnverified, names the starter as a survivor, and
// signals nothing.
func TestCutoverStarterTerminateRejectsChangedIdentity(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(f *cutoverFakeBackend, p ProcInfo)
	}{
		{"pid reuse", func(f *cutoverFakeBackend, p ProcInfo) {
			p.Birth = "birth-reused"
			f.add(p)
		}},
		{"wrong owner at discharge", func(f *cutoverFakeBackend, p ProcInfo) {
			p.UID = cutoverTestOtherUser
			f.add(p)
		}},
		{"wrong argv at discharge", func(f *cutoverFakeBackend, p ProcInfo) {
			p.Cmdline = []string{p.Cmdline[0], "dashboard"}
			f.add(p)
		}},
		{"vanished", func(f *cutoverFakeBackend, p ProcInfo) {
			f.mu.Lock()
			delete(f.procs, p.PID)
			f.mu.Unlock()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cutoverStarterFake(t)
			p := cutoverStarterProc(800, 1)
			f.add(p)
			starters, _, err := CaptureStalledStarters(context.Background(), t.TempDir())
			if err != nil || len(starters) != 1 {
				t.Fatalf("capture = %+v err %v; want the starter first", starters, err)
			}
			tc.mutate(f, p)
			survivors, err := TerminateStalledStarters(context.Background(), t.TempDir(), starters)
			if !errors.Is(err, ErrStalledStarterUnverified) {
				t.Fatalf("terminate err = %v; want ErrStalledStarterUnverified", err)
			}
			if len(survivors) != 1 || survivors[0].PID != 800 {
				t.Fatalf("survivors = %+v; want the unverified starter named", survivors)
			}
			if got := f.killPIDs(); len(got) != 0 {
				t.Fatalf("killed = %v; want none on proof failure", got)
			}
		})
	}
}

// A real OS denial from Terminate is reported as a named survivor
// with a non-sentinel error (the caller maps it to
// termination_failed), after exactly one prove-then-signal attempt.
func TestCutoverStarterTerminateOSDenialReportsSurvivor(t *testing.T) {
	f := cutoverStarterFake(t)
	f.add(cutoverStarterProc(800, 1))
	starters, _, err := CaptureStalledStarters(context.Background(), t.TempDir())
	if err != nil || len(starters) != 1 {
		t.Fatalf("capture = %+v err %v; want the starter", starters, err)
	}
	f.termErr = errors.New("synthetic OS denial")
	survivors, err := TerminateStalledStarters(context.Background(), t.TempDir(), starters)
	if err == nil || errors.Is(err, ErrStalledStarterUnverified) {
		t.Fatalf("terminate err = %v; want the OS denial, not a proof refusal", err)
	}
	if len(survivors) != 1 || survivors[0].PID != 800 || survivors[0].Image != "ws-mcp-dashboard-0123456789abcdef" {
		t.Fatalf("survivors = %+v; want denied starter PID/image", survivors)
	}
	if got := f.kills(); len(got) != 1 || !got[0].Force {
		t.Fatalf("kills = %+v; want one forced attempt", got)
	}
}

// No captured starters, an unknown current user, and a broken
// self-ancestry chain all refuse capture/discharge without signals.
func TestCutoverStarterMissingProofRefuses(t *testing.T) {
	f := cutoverStarterFake(t)
	f.add(cutoverStarterProc(800, 1))
	if survivors, err := TerminateStalledStarters(context.Background(), t.TempDir(), nil); !errors.Is(err, ErrStalledStarterUnverified) || len(survivors) != 0 {
		t.Fatalf("empty terminate = %v, %v; want unverified refusal", survivors, err)
	}

	unknown := newCutoverFakeBackend(cutoverStarterSelfPID, "")
	installCutoverFake(t, unknown)
	unknown.add(cutoverStarterProc(800, 1))
	if starters, _, err := CaptureStalledStarters(context.Background(), t.TempDir()); !errors.Is(err, ErrStalledStarterUnverified) || len(starters) != 0 {
		t.Fatalf("unknown-user capture = %+v err %v; want unverified refusal", starters, err)
	}

	broken := newCutoverFakeBackend(cutoverStarterSelfPID, cutoverTestOwnUser)
	installCutoverFake(t, broken)
	broken.add(cutoverStarterProc(800, 1))
	broken.mu.Lock()
	delete(broken.procs, cutoverStarterSelfPID)
	broken.mu.Unlock()
	if starters, _, err := CaptureStalledStarters(context.Background(), t.TempDir()); !errors.Is(err, ErrStalledStarterUnverified) || len(starters) != 0 {
		t.Fatalf("broken-ancestry capture = %+v err %v; want unverified refusal", starters, err)
	}
	_ = f
}
