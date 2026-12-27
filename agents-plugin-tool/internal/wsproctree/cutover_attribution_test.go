package wsproctree

// Cache-root attribution, isolation barrier, and path parity suites.
// Everything runs on the injected fake backend; the default-root seam
// replaces the user's real cache root, which is never inspected.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// installCutoverNonDefault makes every state directory a non-default
// cache root until the test ends.
func installCutoverNonDefault(t *testing.T) {
	t.Helper()
	t.Cleanup(installCutoverDefaultRoot(cutoverDefaultRootSeam{matches: func(string) bool { return false }}))
}

// cutoverRoots returns the target and one unrelated dashboard state
// directory; neither exists on disk.
func cutoverRoots(t *testing.T) (target, other string) {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	return filepath.Join(root, "target", "dashboard"), filepath.Join(root, "other", "dashboard")
}

func cutoverIsolatedFake(t *testing.T) *cutoverFakeBackend {
	t.Helper()
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, f)
	installCutoverNonDefault(t)
	return f
}

// cutoverImageProc is a ws-mcp-dashboard row launched from stateDir/bin.
func cutoverImageProc(pid, ppid int, stateDir string) ProcInfo {
	p := cutoverFakeProc(pid, ppid, "ws-mcp-dashboard", cutoverTestOwnUser)
	p.ImagePath = filepath.Join(stateDir, "bin", "ws-mcp-dashboard")
	p.Cmdline = []string{p.ImagePath, "daemon"}
	return p
}

func cutoverHolderProc(pid, ppid int, cacheDir string) ProcInfo {
	p := cutoverFakeProc(pid, ppid, "ws-mcp", cutoverTestOwnUser)
	p.Cmdline = []string{"ws-mcp", "holder", "serve", "--kind=core", "--cache-dir=" + cacheDir}
	return p
}

func cutoverLegacyProc(pid, ppid int, base string) ProcInfo {
	p := cutoverFakeProc(pid, ppid, "python3", cutoverTestOwnUser)
	p.Cmdline = cutoverLegacyArgv("python3", filepath.Join(base, "holders", "bin", "holder-0123456789abcdef.py"), filepath.Join(base, "holders", "h1"), "h1")
	return p
}

func assertCutoverKilled(t *testing.T, f *cutoverFakeBackend, want ...int) {
	t.Helper()
	got := f.killPIDs()
	sort.Ints(got)
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("killed PIDs = %v, want %v", got, want)
	}
}

// cutoverAuditRecorder collects audit events for assertions.
type cutoverAuditRecorder struct{ events []CutoverAuditEvent }

func (r *cutoverAuditRecorder) options(scope CutoverScope) CutoverOptions {
	return CutoverOptions{Scope: scope, Audit: func(ev CutoverAuditEvent) { r.events = append(r.events, ev) }}
}

// of returns "reason evidence signal outcome" for every event of pid.
func (r *cutoverAuditRecorder) of(pid int) []string {
	var out []string
	for _, ev := range r.events {
		if ev.PID == pid {
			out = append(out, strings.Join([]string{ev.MatchReason, ev.CacheEvidence, ev.Signal, ev.Outcome}, " "))
		}
	}
	return out
}

func (r *cutoverAuditRecorder) want(t *testing.T, pid int, want ...string) {
	t.Helper()
	if got := r.of(pid); !reflect.DeepEqual(got, want) {
		t.Errorf("audit events of pid %d = %q, want %q", pid, got, want)
	}
}

// --- evidence 1 and 2 ---------------------------------------------------

func TestCutoverAttributionArgvAndImage(t *testing.T) {
	target, other := cutoverRoots(t)
	image := func(path string) ProcInfo {
		p := cutoverFakeProc(10, 1, "ws-mcp", cutoverTestOwnUser)
		p.ImagePath = path
		return p
	}
	with := func(p ProcInfo, change func(*ProcInfo)) ProcInfo {
		change(&p)
		return p
	}
	cases := []struct {
		name     string
		proc     ProcInfo
		class    cutoverAttrClass
		reason   string
		evidence string
	}{
		{"go holder target", cutoverHolderProc(10, 1, target), attrTarget, "go-holder", "argv:go-holder:target"},
		{"go holder live base", cutoverHolderProc(10, 1, filepath.Join(target, "live")), attrTarget, "go-holder", "argv:go-holder:target"},
		{"go holder spaced flags", with(cutoverHolderProc(10, 1, ""), func(p *ProcInfo) {
			p.Cmdline = []string{"ws-mcp", "holder", "serve", "--kind", "pty", "--cache-dir", target}
		}), attrTarget, "go-holder", "argv:go-holder:target"},
		{"go holder other", cutoverHolderProc(10, 1, other), attrOther, "skipped-other", "argv:go-holder:other"},
		{"go holder cache root itself", cutoverHolderProc(10, 1, filepath.Dir(target)), attrOther, "skipped-other", "argv:go-holder:other"},
		{"go holder empty cache dir", cutoverHolderProc(10, 1, ""), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"go holder invalid kind", with(cutoverHolderProc(10, 1, other), func(p *ProcInfo) { p.Cmdline[3] = "--kind=bogus" }), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"go holder argv unread", with(cutoverHolderProc(10, 1, other), func(p *ProcInfo) { p.CmdlineKnown = false }), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"holder argv on another image", with(cutoverHolderProc(10, 1, target), func(p *ProcInfo) { p.Image = "sleep" }), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"legacy holder target", cutoverLegacyProc(10, 1, target), attrTarget, "legacy-holder", "argv:legacy-holder:target"},
		{"legacy holder live base", cutoverLegacyProc(10, 1, filepath.Join(target, "live")), attrTarget, "legacy-holder", "argv:legacy-holder:target"},
		{"legacy holder other", cutoverLegacyProc(10, 1, other), attrOther, "skipped-other", "argv:legacy-holder:other"},
		{"legacy holder mixed bases", with(cutoverLegacyProc(10, 1, other), func(p *ProcInfo) { p.Cmdline[3] = filepath.Join(target, "holders", "h1") }), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"legacy grammar on another image", with(cutoverLegacyProc(10, 1, target), func(p *ProcInfo) { p.Image = "sleep" }), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"image target bin", image(filepath.Join(target, "bin", "ws-mcp")), attrTarget, "image-root", "image-path:target"},
		{"image target launcher", image(filepath.Join(target, "launcher", "v1", "ws-mcp")), attrTarget, "image-root", "image-path:target"},
		{"image other bin", image(filepath.Join(other, "bin", "ws-mcp")), attrOther, "skipped-other", "image-path:other"},
		{"image other launcher", image(filepath.Join(other, "launcher", "ws-mcp")), attrOther, "skipped-other", "image-path:other"},
		{"image on PATH", image(filepath.Join(filepath.Dir(target), "bin", "ws-mcp")), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"image below another dashboard dir", image(filepath.Join(other, "cache", "ws-mcp")), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"image without cache prefix", image("/dashboard/bin/ws-mcp"), attrUnknown, "skipped-unknown", "none:unmarked"},
		{"argv target beats image other", with(cutoverHolderProc(10, 1, target), func(p *ProcInfo) { p.ImagePath = filepath.Join(other, "bin", "ws-mcp") }), attrTarget, "go-holder", "argv:go-holder:target"},
		{"argv other beats image target", with(cutoverHolderProc(10, 1, other), func(p *ProcInfo) { p.ImagePath = filepath.Join(target, "bin", "ws-mcp") }), attrOther, "skipped-other", "argv:go-holder:other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyCutoverAttribution(tc.proc, target, cutoverBases(target), nil)
			want := cutoverAttribution{class: tc.class, reason: tc.reason, evidence: tc.evidence}
			if got != want {
				t.Fatalf("attribution = %+v, want %+v", got, want)
			}
		})
	}
}

// --- evidence 3 ---------------------------------------------------------

func writeCutoverEndpoint(t *testing.T, stateDir string, pid int, startedAt time.Time) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"pid":%d,"token":"SECRET_XYZ","started_at":%q}`, pid, startedAt.Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(stateDir, "endpoint.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCutoverAttributionEndpointRecord(t *testing.T) {
	target, other := cutoverRoots(t)
	writeCutoverEndpoint(t, target, 50, cutoverTestBirthTime)
	unmarked := func(born time.Duration, change func(*ProcInfo)) ProcInfo {
		p := cutoverFakeProc(50, 1, "ws-mcp", cutoverTestOwnUser)
		p.BirthTime = cutoverTestBirthTime.Add(born)
		if change != nil {
			change(&p)
		}
		return p
	}
	cases := []struct {
		name string
		proc ProcInfo
		want cutoverAttribution
	}{
		{"slow start", unmarked(-15*time.Second, nil), cutoverAttribution{attrTarget, "record-corroborated", "record:endpoint"}},
		{"within slack", unmarked(time.Second, nil), cutoverAttribution{attrTarget, "record-corroborated", "record:endpoint"}},
		{"reused pid", unmarked(time.Second+time.Nanosecond, nil), cutoverAttribution{attrUnknown, "skipped-unknown", "none:unmarked"}},
		{"birth time unknown", unmarked(0, func(p *ProcInfo) { p.BirthTime = time.Time{} }), cutoverAttribution{attrUnknown, "skipped-unknown", "none:unmarked"}},
		{"birth unknown", unmarked(0, func(p *ProcInfo) { p.Birth = "" }), cutoverAttribution{attrUnknown, "skipped-unknown", "none:unmarked"}},
		{"foreign owner", unmarked(0, func(p *ProcInfo) { p.UID = cutoverTestOtherUser }), cutoverAttribution{attrUnknown, "skipped-unknown", "none:unmarked"}},
		{"other pid", unmarked(0, func(p *ProcInfo) { p.PID = 51 }), cutoverAttribution{attrUnknown, "skipped-unknown", "none:unmarked"}},
		{"non-family image", unmarked(0, func(p *ProcInfo) { p.Image = "sleep" }), cutoverAttribution{attrUnknown, "skipped-unknown", "none:unmarked"}},
		{"cannot override other image", unmarked(0, func(p *ProcInfo) { p.ImagePath = filepath.Join(other, "bin", "ws-mcp") }), cutoverAttribution{attrOther, "skipped-other", "image-path:other"}},
		{"cannot override other argv", unmarked(0, func(p *ProcInfo) { p.Cmdline = cutoverHolderProc(50, 1, other).Cmdline }), cutoverAttribution{attrOther, "skipped-other", "argv:go-holder:other"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			records := newCutoverTargetRecords(target, cutoverBases(target), cutoverTestOwnUser)
			if got := classifyCutoverAttribution(tc.proc, target, cutoverBases(target), records); got != tc.want {
				t.Fatalf("attribution = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCutoverAttributionHolderRecords(t *testing.T) {
	target, _ := cutoverRoots(t)
	live := filepath.Join(target, cutoverLiveDir)
	writeCutoverGoHolderSeed(t, target, "", "a.json", 60, cutoverTestBirthTime, 777)
	writeCutoverGoHolderSeed(t, target, "pty", "b.json", 61, cutoverTestBirthTime, 777)
	writeCutoverGoHolderSeed(t, live, "shards", "c.json", 62, cutoverTestBirthTime, 777)
	writeCutoverGoHolderSeed(t, target, "", "no-ticks.json", 63, cutoverTestBirthTime, 0)
	// Defective records are no evidence and never disturb valid ones.
	dir := filepath.Join(target, cutoverGoHoldersDir)
	for name, body := range map[string]string{
		"corrupt.json": "{\"pid\":64",
		"huge.json":    `{"pid":65,"start_ticks":777,"pad":"` + strings.Repeat("x", cutoverRecordMaxBytes) + `"}`,
		"ignored.txt":  `{"pid":66,"start_ticks":777}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	proc := func(pid int, birth string, born time.Time) ProcInfo {
		p := cutoverFakeProc(pid, 1, "ws-mcp", cutoverTestOwnUser)
		p.Birth, p.BirthTime = birth, born
		return p
	}
	cases := []struct {
		name string
		proc ProcInfo
		want bool
	}{
		{"core ticks", proc(60, "777", cutoverTestBirthTime), true},
		{"pty ticks", proc(61, "777", cutoverTestBirthTime), true},
		{"live shard ticks", proc(62, "777", cutoverTestBirthTime), true},
		{"wrong ticks", proc(60, "778", cutoverTestBirthTime), false},
		{"exact start time", proc(63, "birth-63", cutoverTestBirthTime), runtime.GOOS != "linux"},
		{"near start time", proc(63, "birth-63", cutoverTestBirthTime.Add(time.Millisecond)), false},
		{"corrupt", proc(64, "777", cutoverTestBirthTime), false},
		{"oversized", proc(65, "777", cutoverTestBirthTime), false},
		{"not json name", proc(66, "777", cutoverTestBirthTime), false},
	}
	records := newCutoverTargetRecords(target, cutoverBases(target), cutoverTestOwnUser)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyCutoverAttribution(tc.proc, target, cutoverBases(target), records)
			if (got.class == attrTarget) != tc.want {
				t.Fatalf("attribution = %+v, want target = %v", got, tc.want)
			}
			if tc.want && got.evidence != "record:holder-go" {
				t.Fatalf("evidence = %q", got.evidence)
			}
		})
	}
}

// Records attribute a proven family image on a non-default root, but
// never nominate any other process.
func TestCutoverAttributionRecordsNeverNominate(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, _ := cutoverRoots(t)
	writeCutoverEndpoint(t, target, 70, cutoverTestBirthTime)
	writeCutoverGoHolderSeed(t, target, "", "h.json", 71, cutoverTestBirthTime, 777)
	for pid, image := range map[int]string{70: "sleep", 71: "python3"} {
		p := cutoverFakeProc(pid, 1, image, cutoverTestOwnUser)
		p.Birth = "777"
		f.add(p)
	}
	if got, err := ForceStop(context.Background(), target); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f)

	f.add(cutoverFakeProc(70, 1, "ws-mcp", cutoverTestOwnUser))
	if got, err := ForceStop(context.Background(), target); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 70)
}

// --- default root and Unknown -------------------------------------------

func TestCutoverIsolationDefaultRootUsesAccountHome(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	accountHome, fakeHome := filepath.Join(base, "account"), filepath.Join(base, "env")
	stateDir := func(home string) string {
		return filepath.Join(home, ".cache", wsstate.DefaultCacheDirName, "dashboard")
	}
	before, beforeErr := osRealUserHomeDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("WS_CACHE_HOME", "")
	after, afterErr := osRealUserHomeDir()
	if after != before || (afterErr == nil) != (beforeErr == nil) || after == fakeHome {
		t.Fatalf("account home follows the environment: %q (%v) -> %q (%v)", before, beforeErr, after, afterErr)
	}
	account := func() (string, error) { return accountHome, nil }
	cases := []struct {
		name     string
		stateDir string
		home     func() (string, error)
		want     bool
	}{
		{"account root", stateDir(accountHome), account, true},
		{"overridden home", stateDir(fakeHome), account, false},
		{"lookup error", stateDir(accountHome), func() (string, error) { return accountHome, errors.New("unknown userid") }, false},
		{"empty home", stateDir(accountHome), func() (string, error) { return "", nil }, false},
		{"relative home", stateDir(accountHome), func() (string, error) { return "account", nil }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
			installCutoverFake(t, f)
			t.Cleanup(installCutoverDefaultRoot(cutoverDefaultRootSeam{homeDir: tc.home}))
			f.add(cutoverFakeProc(80, 1, "ws-mcp", cutoverTestOwnUser))
			f.add(cutoverFakeProc(81, 80, "helper", cutoverTestOwnUser))
			var log cutoverAuditRecorder
			got, err := ForceStopWithOptions(context.Background(), tc.stateDir, log.options(ScopeCacheIsolated))
			if err != nil || len(got) != 0 {
				t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
			}
			if tc.want {
				assertCutoverKilled(t, f, 80, 81)
				log.want(t, 80, "default-root-unknown default-root:unmarked "+cutoverSignalName(false)+" signalled")
				return
			}
			assertCutoverKilled(t, f)
			log.want(t, 80, "skipped-unknown none:unmarked none skipped")
		})
	}
}

func TestCutoverGlobalScopeSkipsDefaultRootLookup(t *testing.T) {
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, f)
	target, _ := cutoverRoots(t)
	var calls int
	t.Cleanup(installCutoverDefaultRoot(cutoverDefaultRootSeam{
		homeDir: func() (string, error) {
			calls++
			return "", errors.New("default-root lookup must not run under ScopeGlobalSameUser")
		},
	}))
	f.add(cutoverFakeProc(85, 1, "ws-mcp", cutoverTestOwnUser))
	if _, err := CensusWithOptions(context.Background(), target, CutoverOptions{Scope: ScopeGlobalSameUser}); err != nil {
		t.Fatalf("CensusWithOptions(global): %v", err)
	}
	if _, err := ForceStopWithOptions(context.Background(), target, CutoverOptions{Scope: ScopeGlobalSameUser}); err != nil {
		t.Fatalf("ForceStopWithOptions(global): %v", err)
	}
	if calls != 0 {
		t.Fatalf("homeDir lookup called %d times under ScopeGlobalSameUser, want 0", calls)
	}
	assertCutoverKilled(t, f, 85)
}

// An Unknown child of a Target root is a killable descendant and is
// never logged as skipped, even on a non-default root.
func TestCutoverIsolationUnknownDescendantOfTarget(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, _ := cutoverRoots(t)
	f.add(cutoverFakeProc(90, 91, "ws-mcp", cutoverTestOwnUser))
	f.add(cutoverImageProc(91, 1, target))
	var log cutoverAuditRecorder
	if got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeCacheIsolated)); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 90, 91)
	signalled := " " + cutoverSignalName(false) + " signalled"
	log.want(t, 90, "descendant parent:pid=91"+signalled)
	log.want(t, 91, "image-root image-path:target"+signalled)
}

// --- Other subtree barrier ------------------------------------------------

func TestCutoverIsolationBarrierDefaultDaemonHostsTarget(t *testing.T) {
	f := cutoverIsolatedFake(t)
	target, other := cutoverRoots(t)
	own := cutoverTestOwnUser
	f.add(cutoverImageProc(10, 1, other)) // live daemon
	f.add(cutoverFakeProc(11, 10, "agent", own))
	f.add(cutoverFakeProc(12, 11, "ws-mcp", own)) // its proxy
	f.add(cutoverFakeProc(13, 11, "go-test", own))
	f.add(cutoverImageProc(14, 13, target))
	f.add(cutoverFakeProc(15, 14, "target-child", own))
	f.add(cutoverHolderProc(16, 14, other)) // Other below the Target
	f.add(cutoverFakeProc(17, 16, "other-child", own))
	f.add(cutoverFakeProc(18, 1, "reparented", own))
	carry := []KnownIncarnation{{11, "birth-11", 1}, {15, "birth-15", 1}, {17, "birth-17", 2}, {18, "birth-18", 1}}

	var log cutoverAuditRecorder
	got, err := ForceStopWithKnownOptions(context.Background(), target, carry, log.options(ScopeCacheIsolated))
	if err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 14, 15, 18)
	log.want(t, 10, "skipped-other image-path:other none skipped")
	log.want(t, 11, "other-barrier other-ancestor:pid=10 none skipped")
	log.want(t, 12, "other-barrier other-ancestor:pid=10 none skipped")
	log.want(t, 16, "skipped-other argv:go-holder:other none skipped")
	log.want(t, 17, "other-barrier other-ancestor:pid=16 none skipped")
	log.want(t, 18, "descendant carried:known-incarnation "+cutoverSignalName(false)+" signalled")
}

func TestCutoverIsolationBarrierIsolatedDaemonHostsDefaultTarget(t *testing.T) {
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, f) // default root
	target, other := cutoverRoots(t)
	own := cutoverTestOwnUser
	f.add(cutoverImageProc(20, 1, other))
	f.add(cutoverFakeProc(21, 20, "agent", own))
	f.add(cutoverImageProc(22, 21, target))
	f.add(cutoverFakeProc(23, 22, "target-child", own))
	f.add(cutoverFakeProc(24, 21, "ws-mcp", own))
	f.add(cutoverFakeProc(25, 1, "ws-mcp", own))
	var log cutoverAuditRecorder
	if got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeCacheIsolated)); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f, 22, 23, 25)
	log.want(t, 24, "other-barrier other-ancestor:pid=20 none skipped")
}

// An Other daemon above this very process is no kill candidate, yet it
// still shields its other children.
func TestCutoverIsolationBarrierInOwnAncestry(t *testing.T) {
	f := newCutoverFakeBackend(9999, cutoverTestOwnUser)
	installCutoverFake(t, f) // default root
	target, other := cutoverRoots(t)
	self, _ := f.get(9999)
	self.PPID = 30
	f.add(self)
	f.add(cutoverImageProc(30, 1, other))
	f.add(cutoverFakeProc(31, 30, "ws-mcp", cutoverTestOwnUser))
	var log cutoverAuditRecorder
	if got, err := ForceStopWithOptions(context.Background(), target, log.options(ScopeCacheIsolated)); err != nil || len(got) != 0 {
		t.Fatalf("ForceStop = %v, %v; want verified zero", got, err)
	}
	assertCutoverKilled(t, f)
	log.want(t, 30)
	log.want(t, 31, "other-barrier other-ancestor:pid=30 none skipped")
}

// --- paths ----------------------------------------------------------------

func TestCutoverAttributionWindowsPaths(t *testing.T) {
	equal := []struct {
		a, b string
		want bool
	}{
		{`C:\Users\Me\Cache`, `c:/users/ME/cache/`, true},
		{`C:\Users\Me\Cache`, `\\?\C:\Users\Me\.\Cache`, true},
		{`C:\Users\Me\Cache`, `\??\C:\Users\Me\x\..\Cache`, true},
		{`\\Server\Share\Cache`, `\\?\UNC\server\share\cache`, true},
		{`\\server\share\..\..\cache`, `\\server\share\cache`, true},
		{`C:\Users\Me\Cache`, `D:\Users\Me\Cache`, false},
		{`C:\Users\Me\Cache`, `C:\Users\Me\Cache2`, false},
		{"C:\\Users\\K\\Cache", "C:\\Users\\\u212a\\Cache", false}, // Kelvin sign
		{"C:\\Users\\s\\Cache", "C:\\Users\\\u017f\\Cache", false}, // long s
		{"C:\\Users\\\u00c9\\Cache", "C:\\Users\\\u00e9\\Cache", false},
		{`C:\Users\Me\Cache`, "", false},
	}
	for _, tc := range equal {
		if got := cutoverPathEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("cutoverPathEqual(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
	prefix := []struct {
		child, dir string
		want       bool
	}{
		{`\\?\c:\cache\DASHBOARD\Bin\ws-mcp.exe`, `C:\Cache\dashboard\bin`, true},
		{`C:\Cache\dashboard\bin`, `C:\Cache\dashboard\bin`, false},
		{`C:\Cache\dashboard\bin2\ws-mcp.exe`, `C:\Cache\dashboard\bin`, false},
		{`C:\Cache\dashboard\bin\..\ws-mcp.exe`, `C:\Cache\dashboard\bin`, false},
	}
	for _, tc := range prefix {
		if got := cutoverPathHasDirPrefix(tc.child, tc.dir); got != tc.want {
			t.Errorf("cutoverPathHasDirPrefix(%q, %q) = %v, want %v", tc.child, tc.dir, got, tc.want)
		}
	}
}

func TestCutoverAttributionWindowsRows(t *testing.T) {
	const target = `C:\Users\Me\.cache\ws\dashboard`
	image := func(path string) ProcInfo {
		p := cutoverFakeProc(10, 1, "ws-mcp.exe", cutoverTestOwnUser)
		p.ImagePath = path
		return p
	}
	legacy := func(script, dir string) ProcInfo {
		p := cutoverFakeProc(10, 1, "python.exe", cutoverTestOwnUser)
		p.Cmdline = []string{`C:\Python\python.exe`, script, "--dir", dir, "--id", "h1"}
		return p
	}
	cases := []struct {
		name     string
		proc     ProcInfo
		evidence string
	}{
		{"image target", image(`\\?\c:\users\ME\.cache\ws\Dashboard\BIN\ws-mcp.exe`), "image-path:target"},
		{"image other", image(`D:\alt\DASHBOARD\Launcher\ws-mcp.exe`), "image-path:other"},
		{"image unc other", image(`\\srv\share\ws\dashboard\bin\ws-mcp.exe`), "image-path:other"},
		{"image drive root", image(`C:\tools\ws-mcp.exe`), "none:unmarked"},
		{"go holder target", cutoverHolderProc(10, 1, `c:/users/me/.cache/ws/dashboard/live`), "argv:go-holder:target"},
		{"go holder other", cutoverHolderProc(10, 1, `C:\Users\Me\.cache\ws2\dashboard`), "argv:go-holder:other"},
		{"legacy target", legacy(target+`\holders\bin\holder-0123456789abcdef.py`, `c:\users\me\.cache\WS\dashboard\holders\h1`), "argv:legacy-holder:target"},
		{"legacy other", legacy(`D:\x\holders\bin\holder-0123456789abcdef.py`, `D:\x\holders\h1`), "argv:legacy-holder:other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyCutoverAttribution(tc.proc, target, cutoverBases(target), nil); got.evidence != tc.evidence {
				t.Fatalf("attribution = %+v, want evidence %q", got, tc.evidence)
			}
		})
	}
}

func TestCutoverAttributionSymlinkedPrefix(t *testing.T) {
	if runtime.GOOS == "darwin" {
		a, b := "/var/ws-cutover-absent/x/dashboard", "/private/var/ws-cutover-absent/x/dashboard"
		if !cutoverPathEqual(a, b) || !cutoverPathHasDirPrefix(b+"/bin/ws-mcp", a) {
			t.Errorf("%q and %q differ for an absent leaf", a, b)
		}
	}
	root := wstestutil.CanonicalTempDir(t)
	real, link := filepath.Join(root, "real"), filepath.Join(root, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	// Neither dashboard directory exists yet.
	target := filepath.Join(link, "dashboard")
	if !cutoverPathEqual(target, filepath.Join(real, "dashboard")) {
		t.Error("symlinked prefix with an absent leaf does not compare equal")
	}
	if cutoverPathEqual(target, filepath.Join(root, "dashboard")) {
		t.Error("unrelated absent leaf compares equal")
	}
	for _, p := range []ProcInfo{cutoverImageProc(10, 1, filepath.Join(real, "dashboard")), cutoverHolderProc(10, 1, filepath.Join(real, "dashboard"))} {
		if got := classifyCutoverAttribution(p, target, cutoverBases(target), nil); got.class != attrTarget {
			t.Errorf("attribution through the symlink = %+v, want target", got)
		}
	}
}
