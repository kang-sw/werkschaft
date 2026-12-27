package wsproctree

// Portable synthetic coverage for the Windows rotated-canonical
// dashboard proof (production helpers in cutover_windows_image.go /
// cutover_windows.go). The pure DOS/native resolution is exercised
// with the exact backslash paths QueryFullProcessImageNameW returned
// for the reproduced PID 3492 capture, because those helpers are
// host-independent string functions. Census/Inspect rows below use
// host separators instead: canonicalFamilyImage resolves
// filepath.Base, and on Darwin a backslash DOS path has no separator
// to split on, so a fake Windows row fed to Census must be built
// with filepath.Join to mean the same basename on every host.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

const (
	cutoverRotatedTestDosDir  = `C:\Temp\ws-v0561-accept\S3\cache\dashboard\bin`
	cutoverRotatedTestAside   = "ws-mcp-dashboard.exe.ws-mcp-dashboard.2374073477.tmp.old"
	cutoverRotatedTestDevice  = `\Device\HarddiskVolume3`
	cutoverRotatedTestPID3492 = 3492
)

func cutoverRotatedTestPaths() (dosAside, canonical, nativeCanonical, nativeAside string) {
	dosAside = cutoverRotatedTestDosDir + `\` + cutoverRotatedTestAside
	canonical = cutoverRotatedTestDosDir + `\` + cutoverCanonicalDashboardExe
	nativeCanonical = cutoverRotatedTestDevice + canonical[2:]
	nativeAside = cutoverRotatedTestDevice + dosAside[2:]
	return dosAside, canonical, nativeCanonical, nativeAside
}

// TestCutoverWindowsRotatedPID3492CanonicalProof reproduces the
// field capture: Toolhelp keeps the launched canonical basename,
// QueryFullProcessImageNameW(0) reports the aside DOS path, and
// (1, PROCESS_NAME_NATIVE) names the canonical image under its
// \Device\ volume. Only that corroborated pair proves canonical.
func TestCutoverWindowsRotatedPID3492CanonicalProof(t *testing.T) {
	dosAside, canonical, nativeCanonical, _ := cutoverRotatedTestPaths()

	got, verdict := resolveCutoverRotatedDashboardImage(dosAside, nativeCanonical, cutoverRotatedTestDevice)
	if verdict != cutoverRotatedImageProven || got != canonical {
		t.Fatalf("resolve(PID %d capture) = (%q, %v), want (%q, proven)", cutoverRotatedTestPID3492, got, verdict, canonical)
	}
	// Whole-path comparison is ASCII case-insensitive.
	if got, verdict := resolveCutoverRotatedDashboardImage(dosAside, strings.ToUpper(nativeCanonical), cutoverRotatedTestDevice); verdict != cutoverRotatedImageProven || got != canonical {
		t.Fatalf("resolve(upper-case native) = (%q, %v), want (%q, proven)", got, verdict, canonical)
	}

	if !isCutoverRotatedDashboardAsideName(cutoverRotatedTestAside) {
		t.Fatal("aside basename not recognized as a rotation aside")
	}
	if !isCutoverDashboardRotationSuspectName(cutoverCanonicalDashboardExe) || !isCutoverDashboardRotationSuspectName(cutoverRotatedTestAside) {
		t.Fatal("canonical and aside basenames must both be rotation suspects")
	}
	if isCutoverDashboardRotationSuspectName("ws-mcp-dashboard-0123456789abcdef.exe") {
		t.Fatal("staged hashed dashboard must not be a rotation suspect")
	}

	// The Toolhelp row for PID 3492 carries the launched canonical
	// name; a proven verdict rewrites it to the canonical identity
	// with no unverified hint.
	p := ProcInfo{PID: cutoverRotatedTestPID3492, Image: cutoverCanonicalDashboardExe}
	applyCutoverRotatedImageVerdict(&p, dosAside, canonical, verdict)
	if p.Image != cutoverCanonicalDashboardExe || p.ImagePath != canonical || p.ImageTruncatedUnverified {
		t.Fatalf("proven row = image %q path %q truncated %v, want canonical %q clean", p.Image, p.ImagePath, p.ImageTruncatedUnverified, canonical)
	}
}

// TestCutoverWindowsRotatedRejectsLaunchAsAsideAndMismatches pins
// fail-closed resolution: a process launched directly from the
// aside name, any volume/name/directory mismatch, and any missing
// corroboration must never resolve to the canonical path.
func TestCutoverWindowsRotatedRejectsLaunchAsAsideAndMismatches(t *testing.T) {
	dosAside, canonical, nativeCanonical, nativeAside := cutoverRotatedTestPaths()
	otherDevice := `\Device\HarddiskVolume9`

	cases := []struct {
		name      string
		native    string
		device    string
		want      cutoverRotatedImageVerdict
		wantCanon string
	}{
		{"launched as aside", nativeAside, cutoverRotatedTestDevice, cutoverRotatedImageLaunchedAsAside, ""},
		{"missing native name", "", cutoverRotatedTestDevice, cutoverRotatedImageUncorroborated, ""},
		{"missing dos device", nativeCanonical, "", cutoverRotatedImageUncorroborated, ""},
		{"both missing", "", "", cutoverRotatedImageUncorroborated, ""},
		{"volume mismatch", otherDevice + canonical[2:], cutoverRotatedTestDevice, cutoverRotatedImageUncorroborated, ""},
		{"aside on wrong volume", otherDevice + dosAside[2:], cutoverRotatedTestDevice, cutoverRotatedImageUncorroborated, ""},
		{"native name mismatch", cutoverRotatedTestDevice + cutoverRotatedTestDosDir + `\ws-mcp-dashboard-other.exe`, cutoverRotatedTestDevice, cutoverRotatedImageUncorroborated, ""},
		{"native directory mismatch", cutoverRotatedTestDevice + `\Temp\ws-v0561-accept\S3\cache\other\bin\ws-mcp-dashboard.exe`, cutoverRotatedTestDevice, cutoverRotatedImageUncorroborated, ""},
		{"device is the aside volume path", nativeCanonical, nativeAside, cutoverRotatedImageUncorroborated, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, verdict := resolveCutoverRotatedDashboardImage(dosAside, tc.native, tc.device)
			if verdict != tc.want || got != tc.wantCanon {
				t.Fatalf("resolve = (%q, %v), want (%q, %v)", got, verdict, tc.wantCanon, tc.want)
			}
			if got == canonical {
				t.Fatalf("uncorroborated/aside case resolved to canonical %q", got)
			}
		})
	}

	// Applied verdicts: launch-as-aside keeps the aside identity
	// (never canonical); uncorroborated leaves no path and only the
	// non-authorizing unverified hint.
	aside := ProcInfo{PID: 3500, Image: cutoverRotatedTestAside}
	applyCutoverRotatedImageVerdict(&aside, dosAside, "", cutoverRotatedImageLaunchedAsAside)
	if aside.ImagePath != dosAside || aside.Image != cutoverRotatedTestAside || aside.ImageTruncatedUnverified {
		t.Fatalf("launched-as-aside row = image %q path %q truncated %v, want the aside identity clean", aside.Image, aside.ImagePath, aside.ImageTruncatedUnverified)
	}
	uncorroborated := ProcInfo{PID: 3501}
	applyCutoverRotatedImageVerdict(&uncorroborated, dosAside, "", cutoverRotatedImageUncorroborated)
	if uncorroborated.ImagePath != "" || uncorroborated.Image != cutoverRotatedTestAside || !uncorroborated.ImageTruncatedUnverified {
		t.Fatalf("uncorroborated row = image %q path %q truncated %v, want besteffort aside name, no path, hint set", uncorroborated.Image, uncorroborated.ImagePath, uncorroborated.ImageTruncatedUnverified)
	}
}

// TestCutoverWindowsRotatedMalformedAsideNames pins the strict
// aside grammar and DOS-path shape: only
// ws-mcp-dashboard.exe.ws-mcp-dashboard.<digits>.tmp.old directly
// under a dashboard\bin directory is even a candidate.
func TestCutoverWindowsRotatedMalformedAsideNames(t *testing.T) {
	rejects := []string{
		"ws-mcp-dashboard.exe.ws-mcp-dashboard.tmp.old",         // overlap: no digit middle fits
		"ws-mcp-dashboard.exe.ws-mcp-dashboard..tmp.old",        // empty middle
		"ws-mcp-dashboard.exe.ws-mcp-dashboard.12a.tmp.old",     // non-digit middle
		"ws-mcp-dashboard.exe.ws-mcp-dashboard.123.tmp.old.exe", // wrong suffix
		"ws-mcp-dashboard.exe.ws-mcp-dashboard123.tmp.old",      // missing dot before digits
		"ws-mcp-dashboard.exe.ws-mcp-dashboard.123.tmp.old ",    // trailing space
		"ws-mcp-dashboard-extra.exe",
		"ws-mcp-dashboard.exe",
		"",
	}
	for _, name := range rejects {
		if isCutoverRotatedDashboardAsideName(name) {
			t.Errorf("isCutoverRotatedDashboardAsideName(%q) = true, want false", name)
		}
	}
	if !isCutoverRotatedDashboardAsideName(strings.ToUpper(cutoverRotatedTestAside)) {
		t.Error("upper-case aside name must be recognized (ASCII case-insensitive frame)")
	}

	_, canonical, nativeCanonical, _ := cutoverRotatedTestPaths()
	badDOS := []string{
		`C:\Temp\cache\other\bin\` + cutoverRotatedTestAside, // grandparent is not dashboard
		cutoverRotatedTestDosDir[:len(cutoverRotatedTestDosDir)-3] + `notbin\` + cutoverRotatedTestAside,
		`C:/Temp/cache/dashboard/bin/` + cutoverRotatedTestAside,        // forward slashes
		cutoverRotatedTestDosDir + `\..\bin\` + cutoverRotatedTestAside, // dotdot component
		cutoverRotatedTestDosDir + `\` + "ws-mcp-dashboard.exe.ws-mcp-dashboard.tmp.old",
		`dashboard\bin\` + cutoverRotatedTestAside, // relative, no drive
	}
	for _, dos := range badDOS {
		if got, verdict := resolveCutoverRotatedDashboardImage(dos, nativeCanonical, cutoverRotatedTestDevice); verdict != cutoverRotatedImageNotCandidate || got != "" {
			t.Errorf("resolve(%q) = (%q, %v), want (\"\", notCandidate) (canonical is %q)", dos, got, verdict, canonical)
		}
	}
}

// TestCutoverWindowsRotatedCensusInspectParityAndReproof shows the
// same post-proof row shape is canonical in a List census and at
// kill-time Inspect reproof, while launch-as-aside and
// uncorroborated shapes never become killable. Fake rows use host
// separators (see file comment) so filepath.Base agrees everywhere.
func TestCutoverWindowsRotatedCensusInspectParityAndReproof(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "dashboard")
	fake := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, fake)
	own := cutoverTestOwnUser

	binDir := filepath.Join(stateDir, "bin")
	canonicalPath := filepath.Join(binDir, cutoverCanonicalDashboardExe)
	asidePath := filepath.Join(binDir, cutoverRotatedTestAside)

	proven := cutoverFakeProc(cutoverRotatedTestPID3492, 1, cutoverCanonicalDashboardExe, own)
	proven.ImagePath = canonicalPath
	proven.Cmdline = []string{canonicalPath}
	child := cutoverFakeProc(3493, cutoverRotatedTestPID3492, "dashboard-helper", own)

	launchedAside := cutoverFakeProc(3500, 1, cutoverRotatedTestAside, own)
	launchedAside.ImagePath = asidePath
	launchedAside.Cmdline = []string{asidePath}

	uncorroborated := cutoverFakeProc(3501, 1, "", own)
	uncorroborated.Cmdline = nil
	dosAside, _, _, _ := cutoverRotatedTestPaths()
	markCutoverImageUncorroborated(&uncorroborated, dosAside)

	fake.add(proven)
	fake.add(child)
	fake.add(launchedAside)
	fake.add(uncorroborated)

	for pid, want := range map[int]bool{cutoverRotatedTestPID3492: true, 3500: false, 3501: false} {
		row, found, err := fake.Inspect(context.Background(), pid)
		if err != nil || !found {
			t.Fatalf("Inspect(%d) = found %v err %v", pid, found, err)
		}
		if got := canonicalFamilyImage(row); got != want {
			t.Errorf("canonicalFamilyImage(Inspect %d) = %v, want %v (image %q path %q)", pid, got, want, row.Image, row.ImagePath)
		}
	}

	got, err := Census(context.Background(), stateDir)
	cutoverAssertErrIs(t, err, ErrIncompleteProof) // 3501 stays blocked, fail-closed
	cutoverAssertSurvivorPIDs(t, got, cutoverRotatedTestPID3492, 3493, 3501)
	if n := len(fake.kills()); n != 0 {
		t.Fatalf("Census terminated %d processes, want 0", n)
	}

	// Kill-time reproof (terminateOne): the fresh Inspect row must
	// still prove the same canonical incarnation, else no signal.
	reproof := []struct {
		name       string
		fresh      ProcInfo
		wantKilled bool
	}{
		{"proven canonical fresh signals", proven, true},
		{"launched-aside fresh denies", launchedAside, false},
		{"uncorroborated fresh denies", uncorroborated, false},
	}
	for _, tc := range reproof {
		t.Run(tc.name, func(t *testing.T) {
			f := newCutoverFakeBackend(9999, own)
			fresh := tc.fresh
			fresh.Birth = proven.Birth // same incarnation as the census row
			fresh.UID = own
			f.inspOver[cutoverRotatedTestPID3492] = fresh
			scope := cutoverScopeResult{
				ownUser:   own,
				ancestry:  map[int]bool{},
				rootKinds: map[int]rootKind{cutoverRotatedTestPID3492: rootImage},
				known:     map[int]cutoverKnown{cutoverRotatedTestPID3492: {birth: proven.Birth}},
			}
			err := terminateOne(context.Background(), f, scope, proven, true)
			if tc.wantKilled && err != nil {
				t.Fatalf("terminateOne: %v, want nil", err)
			}
			if !tc.wantKilled && err == nil {
				t.Fatal("terminateOne returned nil, want a reproof denial")
			}
			if killed := len(f.kills()) == 1; killed != tc.wantKilled {
				t.Fatalf("signalled = %v, want %v (kills=%+v)", killed, tc.wantKilled, f.kills())
			}
		})
	}
}
