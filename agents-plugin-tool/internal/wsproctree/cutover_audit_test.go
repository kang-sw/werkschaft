package wsproctree

// Proof gaps, kill-time re-attribution, global scope, stalled-starter
// isolation, and the audit trail. Helpers live in
// cutover_attribution_test.go and cutover_fake_test.go.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// --- proof gaps -----------------------------------------------------------

func TestCutoverIsolationOtherIsNeverAProofGap(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	noUID := cutoverImageProc(40, 1, other)
	noUID.UID = ""
	noBirth := cutoverHolderProc(41, 1, other)
	noBirth.Birth = ""
	f.add(noUID)
	f.add(noBirth)
	var log cutoverAuditRecorder
	if got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeCacheIsolated)); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	log.want(t, 40, "skipped-other image-path:other none skipped")
	log.want(t, 41, "skipped-other argv:go-holder:other none skipped")

	// An unreadable row that is not proven Other still fails closed.
	unreadable := cutoverFakeProc(42, 1, "ws-mcp", "")
	unreadable.CmdlineKnown = false
	f.add(unreadable)
	log = cutoverAuditRecorder{}
	got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeCacheIsolated))
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	cutoverAssertSurvivorPIDs(t, got, 42)
	assertCutoverKilled(t, f)
	log.want(t, 42, "proof-gap none:unverifiable none blocked-proof-gap")
}

// A failed list-time argv read leaves attribution to the image path.
func TestCutoverIsolationArgvReadFailureFallsThrough(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	for pid, dir := range map[int]string{45: target, 46: other} {
		p := cutoverImageProc(pid, 1, dir)
		p.Cmdline, p.CmdlineKnown = nil, false
		f.add(p)
	}
	if got, err := ForceStop(context.Background(), target); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 45)
}

// --- kill-time re-attribution ---------------------------------------------

// On the default root two unreadable rows look Unknown in every List.
// Inspect proves them Other exactly once; afterwards it only fails. The
// proof must hold through all rounds and the final census, shield the
// parent's child, and never be polled for exit. PID 310 respawns so
// that every round has something to kill.
func TestCutoverIsolationProvenOtherIsSticky(t *testing.T) {
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, f)
	target, other := cutoverRoots(t)
	for _, pid := range []int{300, 305} {
		hidden := cutoverHolderProc(pid, 1, other)
		f.inspOver[pid] = hidden
		hidden.Cmdline, hidden.CmdlineKnown = nil, false
		f.add(hidden)
	}
	f.add(cutoverFakeProc(301, 300, "other-child", cutoverTestOwnUser))
	f.add(cutoverImageProc(310, 1, target))
	f.add(cutoverImageProc(320, 1, other))
	inspected := map[int]int{}
	f.onInspect = func(f *cutoverFakeBackend, pid int) {
		inspected[pid]++
		if (pid == 300 || pid == 305) && inspected[pid] > 1 {
			f.inspErrs[pid] = errors.New("access denied")
		}
	}
	respawns := 0
	f.onTerm = func(f *cutoverFakeBackend, p ProcInfo, _ bool) {
		delete(f.procs, p.PID)
		if respawns++; respawns < cutoverMaxRounds {
			p.Birth += "+"
			f.procs[p.PID] = p
		}
	}

	var log cutoverAuditRecorder
	got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeCacheIsolated))
	if err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 310, 310, 310)
	if inspected[300] != 1 || inspected[305] != 1 {
		t.Errorf("proven Other processes were inspected again: %v", inspected)
	}
	refused := "skipped-other argv:go-holder:other none refused-other-at-kill"
	log.want(t, 300, refused)
	log.want(t, 305, refused)
	log.want(t, 320, "skipped-other image-path:other none skipped")
	kill := "image-root image-path:target "
	log.want(t, 310, kill+cutoverSignalName(false)+" signalled", kill+cutoverSignalName(true)+" signalled", kill+cutoverSignalName(true)+" signalled")
}

func TestCutoverIsolationTerminateOneRefusesOther(t *testing.T) {
	target, other := cutoverRoots(t)
	listed := cutoverFakeProc(330, 1, "ws-mcp", cutoverTestOwnUser)
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	f.add(cutoverHolderProc(330, 1, other))
	scope := cutoverScopeResult{
		ownUser:   cutoverTestOwnUser,
		ancestry:  map[int]bool{},
		rootKinds: map[int]rootKind{330: rootImage},
		bases:     cutoverBases(target),
		known:     map[int]cutoverKnown{330: {birth: listed.Birth}},
		policy:    cutoverPolicy{targetStateDir: target, isDefaultRoot: true, provenOther: map[int]string{}},
	}
	if err := terminateOne(context.Background(), f, scope, listed, false); err != nil {
		t.Fatalf("terminateOne = %v; a refused Other is not a denial", err)
	}
	assertCutoverKilled(t, f)
	if len(scope.known) != 0 || scope.policy.provenOther[330] != listed.Birth || !scope.refusedOther(listed) {
		t.Fatalf("known = %v, provenOther = %v", scope.known, scope.policy.provenOther)
	}

	scope.policy.scope = ScopeGlobalSameUser
	if err := terminateOne(context.Background(), f, scope, listed, false); err != nil {
		t.Fatalf("global terminateOne = %v", err)
	}
	assertCutoverKilled(t, f, 330)
}

func TestCutoverIsolationProvenOtherDropsReusedPID(t *testing.T) {
	target, _ := cutoverRoots(t)
	p := cutoverFakeProc(340, 1, "ws-mcp", cutoverTestOwnUser)
	policy := cutoverPolicy{targetStateDir: target, provenOther: map[int]string{340: p.Birth}}
	attribute := func() cutoverAttribution {
		return attributeCutoverTable(map[int]ProcInfo{340: p}, cutoverBases(target), cutoverTestOwnUser, policy).attrs[340]
	}
	if got := attribute(); got.class != attrOther || got.evidence != "inspect:proven-other" {
		t.Fatalf("attribution = %+v, want proven Other", got)
	}
	p.Birth = "reborn"
	if got := attribute(); got.class != attrUnknown || len(policy.provenOther) != 0 {
		t.Fatalf("attribution = %+v, provenOther = %v; want the stale proof dropped", got, policy.provenOther)
	}
}

// --- global scope -----------------------------------------------------------

func TestCutoverIsolationGlobalScopeKillsOther(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	f.add(cutoverHolderProc(400, 1, other))
	f.add(cutoverLegacyProc(401, 1, other))
	f.add(cutoverImageProc(402, 1, other))
	f.add(cutoverFakeProc(403, 402, "ws-mcp", cutoverTestOwnUser))
	f.add(cutoverFakeProc(404, 1, "sleep", cutoverTestOwnUser))
	f.add(cutoverFakeProc(405, 1, "ws-mcp", cutoverTestOtherUser))
	var log cutoverAuditRecorder

	if got, err := ForceStop(context.Background(), target); err != nil || len(got) != 0 {
		t.Fatalf("isolated ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f)
	got, err := CensusWithOptions(context.Background(), target, log.options(ScopeGlobalSameUser))
	if err != nil {
		t.Fatalf("global census: %v", err)
	}
	cutoverAssertSurvivorPIDs(t, got, 400, 401, 402, 403)
	if got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeGlobalSameUser)); err != nil || len(got) != 0 {
		t.Fatalf("global ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 400, 401, 402, 403)
	signalled := " " + cutoverSignalName(false) + " signalled"
	log.want(t, 400, "go-holder argv:go-holder:other"+signalled)
	log.want(t, 401, "legacy-holder argv:legacy-holder:other"+signalled)
	log.want(t, 402, "image-root image-path:other"+signalled)
}

// --- stalled starters -------------------------------------------------------

func cutoverDaemonStartProc(pid, ppid int, stateDir string) ProcInfo {
	p := cutoverImageProc(pid, ppid, stateDir)
	p.Cmdline = []string{p.ImagePath, "daemon-start", "--token=SECRET_XYZ"}
	return p
}

func cutoverStarterPIDs(starters []StalledStarter) []int {
	var out []int
	for _, s := range starters {
		out = append(out, s.PID)
	}
	return out
}

func TestCutoverIsolationStarters(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	own := cutoverTestOwnUser
	unknown := cutoverStarterProc(820, 1)
	f.add(cutoverDaemonStartProc(800, 1, target))
	f.add(cutoverFakeProc(801, 800, "helper", own))
	f.add(cutoverHolderProc(802, 800, other))
	f.add(cutoverFakeProc(803, 802, "other-child", own))
	f.add(cutoverDaemonStartProc(810, 1, other))
	f.add(unknown)
	f.add(cutoverImageProc(830, 1, other))
	f.add(cutoverDaemonStartProc(831, 830, target)) // nested Target
	f.add(cutoverStarterProc(832, 830))
	gap := cutoverStarterProc(840, 1)
	gap.UID = ""
	f.add(gap)

	var log cutoverAuditRecorder
	starters, carry, err := CaptureStalledStartersWithOptions(context.Background(), target, log.options(ScopeCacheIsolated))
	if err != nil {
		t.Fatal(err)
	}
	if got := cutoverStarterPIDs(starters); !reflect.DeepEqual(got, []int{800, 831}) {
		t.Fatalf("starters = %v, want [800 831]", got)
	}
	wantCarry := []KnownIncarnation{{800, "birth-800", 0}, {801, "birth-801", 1}, {831, "birth-831", 0}}
	if !reflect.DeepEqual(carry, wantCarry) {
		t.Fatalf("carry = %v, want %v", carry, wantCarry)
	}
	log.want(t, 810, "skipped-other image-path:other none skipped")
	log.want(t, 820, "skipped-unknown none:unmarked none skipped")
	log.want(t, 832, "other-barrier other-ancestor:pid=830 none skipped")
	log.want(t, 840, "proof-gap none:unverifiable none blocked-proof-gap")
	if log.events[0].Action != "capture-stalled-starters" {
		t.Errorf("action = %q", log.events[0].Action)
	}

	// A starter outside the scope refuses the whole set unsignalled.
	for pid, want := range map[int]string{
		810: "skipped-other image-path:other none refused-other-at-kill",
		820: "skipped-unknown none:unmarked none refused-out-of-scope",
		832: "other-barrier other-ancestor:pid=830 none refused-out-of-scope",
	} {
		p, _ := f.get(pid)
		set := append(append([]StalledStarter(nil), starters...), StalledStarter{PID: pid, Image: p.Image, Birth: p.Birth, UID: p.UID})
		log = cutoverAuditRecorder{}
		survivors, err := TerminateStalledStartersWithOptions(context.Background(), target, set, log.options(ScopeCacheIsolated))
		cutoverAssertErrIs(t, err, ErrStalledStarterUnverified)
		cutoverAssertSurvivorPIDs(t, survivors, pid)
		log.want(t, pid, want)
	}
	assertCutoverKilled(t, f)

	log = cutoverAuditRecorder{}
	if got, err := TerminateStalledStartersWithOptions(context.Background(), target, starters, log.options(ScopeCacheIsolated)); err != nil || len(got) != 0 {
		t.Fatalf("TerminateStalledStarters = %v, %v", got, err)
	}
	assertCutoverKilled(t, f, 800, 831)
	killed := "stalled-starter image-path:target " + cutoverSignalName(true) + " signalled"
	log.want(t, 800, killed)
	log.want(t, 831, killed)
}

// A starter whose image turns out to be Other between the set check and
// its own signal is refused.
func TestCutoverIsolationStarterReattributedAtKill(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	f.add(cutoverDaemonStartProc(850, 1, target))
	starters, _, err := CaptureStalledStarters(context.Background(), target)
	if err != nil || len(starters) != 1 {
		t.Fatalf("capture = %v, %v", starters, err)
	}
	inspections := 0
	f.onInspect = func(f *cutoverFakeBackend, pid int) {
		if inspections++; inspections == 2 {
			f.procs[pid] = cutoverDaemonStartProc(pid, 1, other)
		}
	}
	survivors, err := TerminateStalledStarters(context.Background(), target, starters)
	cutoverAssertErrIs(t, err, ErrStalledStarterUnverified)
	cutoverAssertSurvivorPIDs(t, survivors, 850)
	assertCutoverKilled(t, f)
}

// A parent whose argv is only readable by Inspect still shields the
// Unknown starter below it, on the default root as well.
func TestCutoverIsolationStarterBelowHiddenOther(t *testing.T) {
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, f)
	target, other := cutoverRoots(t)
	hidden := cutoverHolderProc(860, 1, other)
	f.inspOver[860] = hidden
	hidden.Cmdline, hidden.CmdlineKnown = nil, false
	f.add(hidden)
	f.add(cutoverStarterProc(859, 860)) // enumerated before its parent
	f.add(cutoverStarterProc(861, 1))
	starters, _, err := CaptureStalledStarters(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if got := cutoverStarterPIDs(starters); !reflect.DeepEqual(got, []int{861}) {
		t.Fatalf("starters = %v, want only the unshielded Unknown 861", got)
	}
	shielded := []StalledStarter{{PID: 859, Image: "ws-mcp-dashboard", Birth: "birth-859", UID: cutoverTestOwnUser}}
	_, err = TerminateStalledStarters(context.Background(), target, shielded)
	cutoverAssertErrIs(t, err, ErrStalledStarterUnverified)
	assertCutoverKilled(t, f)

	global := CutoverOptions{Scope: ScopeGlobalSameUser}
	if starters, _, err = CaptureStalledStartersWithOptions(context.Background(), target, global); err != nil || len(starters) != 2 {
		t.Fatalf("global capture = %v, %v; want both starters", starters, err)
	}
	if got, err := TerminateStalledStartersWithOptions(context.Background(), target, starters, global); err != nil || len(got) != 0 {
		t.Fatalf("global terminate = %v, %v", got, err)
	}
	assertCutoverKilled(t, f, 859, 861)
}

// --- audit records ----------------------------------------------------------

func TestCutoverAuditEventsCarryNoSecrets(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	writeCutoverEndpoint(t, target, 503, cutoverTestBirthTime)
	secret := func(p ProcInfo) {
		p.Cmdline = append(p.Cmdline, "--token=SECRET_XYZ")
		f.add(p)
	}
	secret(cutoverHolderProc(500, 1, target))
	secret(cutoverHolderProc(501, 1, other))
	secret(cutoverFakeProc(502, 1, "ws-mcp", cutoverTestOwnUser))
	secret(cutoverFakeProc(503, 1, "ws-mcp", cutoverTestOwnUser))

	var out strings.Builder
	ctx := WithCutoverAudit(context.Background(), "unit-test", CutoverAuditLineWriter(&out, "audit: "))
	if got, err := ForceStop(ctx, target); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	gap := cutoverFakeProc(504, 1, "ws-mcp", "")
	secret(gap)
	_, err := ForceStop(ctx, target)
	cutoverAssertErrIs(t, err, ErrIncompleteProof)
	if _, _, err := CaptureStalledStarters(ctx, target); err != nil {
		t.Fatal(err)
	}
	assertCutoverKilled(t, f, 500, 503)

	if text := out.String(); strings.Contains(text, "SECRET_XYZ") || strings.Contains(text, "--") {
		t.Fatalf("audit output leaks argv or a token:\n%s", text)
	}
	outcomes := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		raw, ok := strings.CutPrefix(line, "audit: ")
		var ev map[string]any
		if err := json.Unmarshal([]byte(raw), &ev); !ok || err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		for _, field := range []string{"ts", "pid", "ppid", "image", "image_path", "birth", "match_reason", "cache_evidence", "signal", "outcome", "action", "scope"} {
			if _, ok := ev[field]; !ok {
				t.Errorf("audit line lacks %q: %s", field, raw)
			}
		}
		for _, field := range []string{"ts", "image", "birth", "match_reason", "cache_evidence", "signal", "outcome"} {
			if ev[field] == "" {
				t.Errorf("audit field %q is empty: %s", field, raw)
			}
		}
		if ev["action"] != "unit-test" || ev["scope"] != "cache-isolated" {
			t.Errorf("action or scope is wrong: %s", raw)
		}
		outcomes[ev["outcome"].(string)] = true
	}
	for _, want := range []string{"signalled", "skipped", "blocked-proof-gap"} {
		if !outcomes[want] {
			t.Errorf("no %q event in %v", want, outcomes)
		}
	}
}

func TestCutoverAuditLogsFailedTermination(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, _ := cutoverRoots(t)
	p := cutoverImageProc(520, 1, target)
	f.add(p)
	f.termErr = errors.New("operation not permitted")
	var log cutoverAuditRecorder
	op, err := newCutoverOperation(target, log.options(ScopeCacheIsolated), nil)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := censusScope(context.Background(), f, op)
	if err != nil {
		t.Fatal(err)
	}
	if err := terminateOne(context.Background(), f, scope, p, true); err == nil {
		t.Fatal("terminateOne hid the denial")
	}
	f.inspErrs[520] = errors.New("access denied")
	if err := terminateOne(context.Background(), f, scope, p, true); err == nil {
		t.Fatal("terminateOne hid the inspect failure")
	}
	log.want(t, 520,
		"image-root image-path:target "+cutoverSignalName(true)+" terminate-failed",
		"image-root image-path:target none refused-inspect-failed")
}

func TestCutoverAuditBoundedLog(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	absent := filepath.Join(root, "absent")
	if err := AppendBoundedCutoverAuditLog(absent, 0, "x"); err == nil {
		t.Error("append below an absent state directory succeeded")
	}
	if _, err := os.Lstat(absent); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("append created the state directory (err %v)", err)
	}

	path, rotated := filepath.Join(root, CutoverAuditLogFileName), filepath.Join(root, CutoverAuditLogRotatedName)
	read := func(p string) string {
		t.Helper()
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, line := range []string{"one", "two\n", "three", "four", "five"} {
		if err := AppendBoundedCutoverAuditLog(root, 10, line); err != nil {
			t.Fatal(err)
		}
	}
	if got, old := read(path), read(rotated); got != "four\nfive\n" || old != "three\n" {
		t.Errorf("log = %q, rotated = %q", got, old)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("log mode = %v (err %v), want 0600", info.Mode(), err)
		}
	}
}

func TestCutoverAuditRefusesSymlinks(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	victim := filepath.Join(root, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{CutoverAuditLogFileName, CutoverAuditLogRotatedName} {
		dir := filepath.Join(root, "state-"+name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if name == CutoverAuditLogRotatedName {
			if err := os.WriteFile(filepath.Join(dir, CutoverAuditLogFileName), []byte("full log\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(victim, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks are unavailable: %v", err)
		}
		if err := AppendBoundedCutoverAuditLog(dir, 10, "line"); err == nil {
			t.Errorf("append followed the %s symlink", name)
		}
	}
	if raw, err := os.ReadFile(victim); err != nil || string(raw) != "keep" {
		t.Errorf("symlink target = %q, %v", raw, err)
	}
}

func TestCutoverAuditRotationFailurePreservesBound(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	if err := AppendBoundedCutoverAuditLog(root, 10, "first"); err != nil {
		t.Fatal(err)
	}
	rotErr := errors.New("simulated rotation sharing hold")
	cutoverAuditFileMu.Lock()
	orig := cutoverAuditReplaceFile
	cutoverAuditReplaceFile = func(src, dst string) error { return rotErr }
	cutoverAuditFileMu.Unlock()
	t.Cleanup(func() {
		cutoverAuditFileMu.Lock()
		cutoverAuditReplaceFile = orig
		cutoverAuditFileMu.Unlock()
	})

	err := AppendBoundedCutoverAuditLog(root, 10, "second-exceeds")
	if !errors.Is(err, rotErr) {
		t.Fatalf("AppendBoundedCutoverAuditLog err = %v, want %v", err, rotErr)
	}
	raw, err := os.ReadFile(filepath.Join(root, CutoverAuditLogFileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "first\n" {
		t.Fatalf("log after failed rotation = %q, want unchanged \"first\\n\"", string(raw))
	}
}
