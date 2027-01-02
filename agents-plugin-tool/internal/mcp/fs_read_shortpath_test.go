package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func fsReadHasShortSegment(path string) bool {
	_, segs, ok := fsReadWindowsCleanSplit(path)
	if !ok {
		return false
	}
	for _, seg := range segs {
		if fsReadIsShortSegment(seg) {
			return true
		}
	}
	return false
}

func TestFSReadIsShortSegment(t *testing.T) {
	valid := []string{
		"RUNNER~1",
		"PROGRA~1",
		"MICROS~1.NET",
		"A~1.GO",
		"AB12~10",
		"~1",
		"~1.TXT",
		"123456~1.123",
	}
	for _, seg := range valid {
		if !fsReadIsShortSegment(seg) {
			t.Errorf("fsReadIsShortSegment(%q) = false, want true", seg)
		}
	}
	invalid := []string{
		"",
		"a",
		"~",
		"a~",
		"runneradmin",
		"~user",
		"foo~bar",
		"longfilename~1",
		"1234567~1",
		"a.b.c~1",
		"a~1.toolong",
		"a~1.",
		".~1",
		"foo~1a",
		"foo~1.a.b",
		"normal.txt",
	}
	for _, seg := range invalid {
		if fsReadIsShortSegment(seg) {
			t.Errorf("fsReadIsShortSegment(%q) = true, want false", seg)
		}
	}
}

func TestFSReadShortPathMatch(t *testing.T) {
	const (
		shortRoot = `C:\Users\RUNNER~1\work`
		longRoot  = `C:\Users\runneradmin\work`
	)
	workID := fsShortPathIdentity{
		stored: longRoot,
		volume: 0x1234,
		high:   0x0001,
		low:    0x0002,
		isDir:  true,
	}

	t.Run("short root vs long descendant", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if path != shortRoot && path != longRoot {
				t.Fatalf("probed beyond authority prefix: %q", path)
			}
			return workID
		}
		matched, stored := fsReadShortPathMatch(shortRoot, longRoot+`\sub\file.txt`, probe)
		if matched != longRoot || stored != longRoot || probes != 2 {
			t.Fatalf("match = (%q, %q), probes=%d; want (%q, %q), 2", matched, stored, probes, longRoot, longRoot)
		}
	})

	t.Run("long root vs short descendant", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if path != shortRoot && path != longRoot {
				t.Fatalf("probed beyond authority prefix: %q", path)
			}
			return workID
		}
		matched, stored := fsReadShortPathMatch(longRoot, shortRoot+`\sub\file.txt`, probe)
		if matched != shortRoot || stored != longRoot || probes != 2 {
			t.Fatalf("match = (%q, %q), probes=%d; want (%q, %q), 2", matched, stored, probes, shortRoot, longRoot)
		}
	})

	t.Run("extended local drive prefix normalized", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if path != shortRoot && path != longRoot {
				t.Fatalf("unexpected extended probe path: %q", path)
			}
			return workID
		}
		matched, stored := fsReadShortPathMatch(`\\?\`+shortRoot, `\\?\`+longRoot+`\file.txt`, probe)
		if matched != longRoot || stored != longRoot || probes != 2 {
			t.Fatalf("extended match = (%q, %q), probes=%d; want (%q, %q), 2", matched, stored, probes, longRoot, longRoot)
		}
	})

	t.Run("zero-syscall rejections", func(t *testing.T) {
		cases := []struct {
			name string
			root string
			path string
		}{
			{"case-insensitive equal", `c:\users\runneradmin\work`, `C:\Users\RUNNERADMIN\Work\file.txt`},
			{"non-8.3 differing segment", `C:\Users\alice\work`, `C:\Users\bob\work\f`},
			{"different drive", `C:\Users\RUNNER~1\work`, `D:\Users\runneradmin\work\f`},
			{"UNC path", `\\server\share\RUNNER~1\work`, `\\server\share\runneradmin\work\f`},
			{"device namespace", `\\?\GLOBALROOT\Device\HarddiskVolume1\RUNNER~1`, `\\?\GLOBALROOT\Device\HarddiskVolume1\runneradmin\f`},
			{"volume GUID", `\\?\Volume{00000000-0000-0000-0000-000000000000}\RUNNER~1`, `\\?\Volume{00000000-0000-0000-0000-000000000000}\runneradmin\f`},
			{"relative path", `Users\RUNNER~1\work`, `Users\runneradmin\work\f`},
			{"colon ADS in root", `C:\Users\RUNNER~1\work:ads`, `C:\Users\runneradmin\work\f`},
			{"colon ADS in path", `C:\Users\RUNNER~1\work`, `C:\Users\runneradmin\work\f:ads`},
			{"NUL in root", "C:\\Users\\RUNNER~1\\work\x00", `C:\Users\runneradmin\work\f`},
			{"NUL in path", `C:\Users\RUNNER~1\work`, "C:\\Users\\runneradmin\\work\\f\x00"},
			{"path shorter than root", `C:\Users\RUNNER~1\work\sub`, `C:\Users\runneradmin\work`},
			{"drive root only", `C:\`, `C:\Users\RUNNER~1\work`},
			{"uncleaned traversal escaping root", `C:\Users\RUNNER~1\work`, `C:\Users\runneradmin\work\..\outside\file`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				probes := 0
				probe := func(path string) fsShortPathIdentity {
					probes++
					t.Fatalf("unexpected probe(%q) for %s", path, tc.name)
					return fsShortPathIdentity{}
				}
				matched, stored := fsReadShortPathMatch(tc.root, tc.path, probe)
				if matched != "" || stored != "" || probes != 0 {
					t.Fatalf("got (%q, %q) probes=%d, want empty and 0 probes", matched, stored, probes)
				}
			})
		}
	})

	t.Run("fail-closed probe failures", func(t *testing.T) {
		cases := []struct {
			name     string
			root     string
			path     string
			rootID   fsShortPathIdentity
			prefixID fsShortPathIdentity
		}{
			{
				name:     "zero file index on root",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   fsShortPathIdentity{stored: longRoot, volume: 1, high: 0, low: 0, isDir: true},
				prefixID: workID,
			},
			{
				name:     "zero file index on prefix",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   workID,
				prefixID: fsShortPathIdentity{stored: longRoot, volume: 1, high: 0, low: 0, isDir: true},
			},
			{
				name:     "reparse failure on root",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   fsShortPathIdentity{},
				prefixID: workID,
			},
			{
				name:     "reparse failure on prefix",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   workID,
				prefixID: fsShortPathIdentity{},
			},
			{
				name:     "distinct volume",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   workID,
				prefixID: fsShortPathIdentity{stored: longRoot, volume: 0x9999, high: workID.high, low: workID.low, isDir: true},
			},
			{
				name:     "distinct file index RUNNER~1 vs RUNNER~2",
				root:     shortRoot,
				path:     `C:\Users\RUNNER~2\work\f`,
				rootID:   workID,
				prefixID: fsShortPathIdentity{stored: longRoot, volume: workID.volume, high: workID.high, low: workID.low + 1, isDir: true},
			},
			{
				name:     "isDir mismatch",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   workID,
				prefixID: fsShortPathIdentity{stored: longRoot, volume: workID.volume, high: workID.high, low: workID.low, isDir: false},
			},
			{
				name:     "distinct stored paths hard-link alias",
				root:     `C:\Users\RUNNER~1\ALIAS~1.TXT`,
				path:     `C:\Users\runneradmin\other.txt`,
				rootID:   fsShortPathIdentity{stored: `C:\Users\runneradmin\alias.txt`, volume: 1, high: 1, low: 2},
				prefixID: fsShortPathIdentity{stored: `C:\Users\runneradmin\other.txt`, volume: 1, high: 1, low: 2},
			},
			{
				name:     "stored inconsistent SUBST redirect",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   fsShortPathIdentity{stored: `D:\Users\runneradmin\work`, volume: 1, high: 1, low: 2, isDir: true},
				prefixID: fsShortPathIdentity{stored: `D:\Users\runneradmin\work`, volume: 1, high: 1, low: 2, isDir: true},
			},
			{
				name:     "stored inconsistent non-8.3 segment change",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   fsShortPathIdentity{stored: `C:\Users\runneradmin\other`, volume: 1, high: 1, low: 2, isDir: true},
				prefixID: fsShortPathIdentity{stored: `C:\Users\runneradmin\other`, volume: 1, high: 1, low: 2, isDir: true},
			},
			{
				name:     "stored inconsistent depth",
				root:     shortRoot,
				path:     longRoot + `\f`,
				rootID:   fsShortPathIdentity{stored: `C:\Users\runneradmin\work\extra`, volume: 1, high: 1, low: 2, isDir: true},
				prefixID: fsShortPathIdentity{stored: `C:\Users\runneradmin\work\extra`, volume: 1, high: 1, low: 2, isDir: true},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				call := 0
				probe := func(string) fsShortPathIdentity {
					call++
					if call == 1 {
						return tc.rootID
					}
					return tc.prefixID
				}
				matched, stored := fsReadShortPathMatch(tc.root, tc.path, probe)
				if matched != "" || stored != "" {
					t.Fatalf("%s admitted (%q, %q), want empty", tc.name, matched, stored)
				}
			})
		}
	})
}

func TestFSReadShortPathSame(t *testing.T) {
	shortFile := `C:\Users\RUNNER~1\work\.git`
	longFile := `C:\Users\runneradmin\work\.git`
	fileID := fsShortPathIdentity{stored: longFile, volume: 7, high: 3, low: 4, isDir: false}

	t.Run("short vs long same object", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if path != shortFile && path != longFile {
				t.Fatalf("unexpected probe path: %q", path)
			}
			return fileID
		}
		if !fsReadShortPathSame(shortFile, longFile, probe) || probes != 2 {
			t.Fatalf("want true with 2 probes, got probes=%d", probes)
		}
	})

	t.Run("relative dotdot cleaned before probe", func(t *testing.T) {
		a := `C:\Users\RUNNER~1\work\..\main\.git\worktrees\linked\gitdir`
		b := `C:\Users\runneradmin\main\.git\worktrees\linked\gitdir`
		wantA := `C:\Users\RUNNER~1\main\.git\worktrees\linked\gitdir`
		gitdirID := fsShortPathIdentity{stored: b, volume: 7, high: 8, low: 9}
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if path != wantA && path != b {
				t.Fatalf("probe received uncleaned path: %q", path)
			}
			return gitdirID
		}
		if !fsReadShortPathSame(a, b, probe) || probes != 2 {
			t.Fatalf("cleaned dotdot same failed: probes=%d", probes)
		}
	})

	t.Run("zero-syscall rejections", func(t *testing.T) {
		cases := []struct {
			name, a, b string
		}{
			{"non-8.3 mismatch", `C:\Users\alice\.git`, `C:\Users\bob\.git`},
			{"equal paths", `c:\users\runner~1\work\.git`, `C:\Users\RUNNER~1\work\.git`},
			{"different depth", `C:\Users\RUNNER~1\work`, `C:\Users\runneradmin\work\sub`},
			{"different drive", `C:\Users\RUNNER~1\work`, `D:\Users\runneradmin\work`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				probes := 0
				probe := func(path string) fsShortPathIdentity {
					probes++
					t.Fatalf("unexpected probe(%q)", path)
					return fsShortPathIdentity{}
				}
				if fsReadShortPathSame(tc.a, tc.b, probe) || probes != 0 {
					t.Fatalf("%s returned true or probed (%d)", tc.name, probes)
				}
			})
		}
	})

	t.Run("fail-closed probe failures", func(t *testing.T) {
		cases := []struct {
			name     string
			idA, idB fsShortPathIdentity
		}{
			{"different object", fileID, fsShortPathIdentity{stored: longFile, volume: 7, high: 3, low: 5}},
			{"zero index", fsShortPathIdentity{stored: longFile, volume: 7}, fileID},
			{"inconsistent stored", fsShortPathIdentity{stored: `D:\Users\runneradmin\work\.git`, volume: 7, high: 3, low: 4}, fsShortPathIdentity{stored: `D:\Users\runneradmin\work\.git`, volume: 7, high: 3, low: 4}},
			{"reparse failure", fileID, fsShortPathIdentity{}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				call := 0
				probe := func(string) fsShortPathIdentity {
					call++
					if call == 1 {
						return tc.idA
					}
					return tc.idB
				}
				if fsReadShortPathSame(shortFile, longFile, probe) {
					t.Fatalf("%s unexpectedly returned true", tc.name)
				}
			})
		}
	})
}

func TestFSReadShortPathCanonicalWith(t *testing.T) {
	shortDir := `C:\Users\RUNNER~1\work`
	longDir := `C:\Users\runneradmin\work`
	dirID := fsShortPathIdentity{stored: longDir, volume: 1, high: 2, low: 3, isDir: true}

	t.Run("short path canonicalized", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if path != shortDir {
				t.Fatalf("unexpected probe path: %q", path)
			}
			return dirID
		}
		if got := fsReadShortPathCanonicalWith(shortDir, probe); got != longDir || probes != 1 {
			t.Fatalf("got %q (probes=%d), want %q (1)", got, probes, longDir)
		}
	})

	t.Run("zero-syscall rejections", func(t *testing.T) {
		for _, path := range []string{
			longDir,
			`C:\Users\RUNNER~1\work\..\other`,
			`C:\Users\RUNNER~1\.\work`,
			`C:\`,
			`\\server\share\RUNNER~1`,
		} {
			probes := 0
			probe := func(p string) fsShortPathIdentity {
				probes++
				t.Fatalf("unexpected probe(%q)", p)
				return fsShortPathIdentity{}
			}
			if got := fsReadShortPathCanonicalWith(path, probe); got != "" || probes != 0 {
				t.Fatalf("path %q: got %q probes=%d, want empty and 0", path, got, probes)
			}
		}
	})

	t.Run("inconsistent or failed probe", func(t *testing.T) {
		for _, id := range []fsShortPathIdentity{
			{},
			{stored: longDir, volume: 1, high: 0, low: 0, isDir: true},
			{stored: `D:\Users\runneradmin\work`, volume: 1, high: 2, low: 3, isDir: true},
			{stored: `C:\Users\runneradmin\other`, volume: 1, high: 2, low: 3, isDir: true},
		} {
			if got := fsReadShortPathCanonicalWith(shortDir, func(string) fsShortPathIdentity { return id }); got != "" {
				t.Fatalf("id %+v: got %q, want empty", id, got)
			}
		}
	})

	if !fsReadHasShortSegment(shortDir) || fsReadHasShortSegment(longDir) || fsReadHasShortSegment(`\\server\share\RUNNER~1`) {
		t.Fatal("fsReadHasShortSegment returned unexpected result")
	}
}

func TestFSReadShortPathReachMultiRootCaching(t *testing.T) {
	shortRoot := filepath.FromSlash("C:/Users/RUNNER~1/work")
	longRoot := filepath.FromSlash("C:/Users/runneradmin/work")
	grantRoot := filepath.FromSlash("C:/Users/runneradmin/grant")
	workID := fsShortPathIdentity{
		stored: longRoot,
		volume: 0x1234,
		high:   0x0001,
		low:    0x0002,
		isDir:  true,
	}

	t.Run("contains short-circuits in-memory on second root", func(t *testing.T) {
		probes := 0
		r := &fsReadReach{
			root:  shortRoot,
			roots: []string{shortRoot, grantRoot},
			shortProbe: func(path string) fsShortPathIdentity {
				probes++
				t.Fatalf("unexpected short-path probe(%q) when r.roots[1] matches in memory", path)
				return fsShortPathIdentity{}
			},
		}
		if !r.contains(filepath.FromSlash("C:/Users/runneradmin/grant/file.txt")) || probes != 0 {
			t.Fatalf("contains failed or probed: probes=%d", probes)
		}
	})

	t.Run("single root probe caches canonical long spelling and skips non-matching prefix", func(t *testing.T) {
		var probed []string
		r := &fsReadReach{
			root:  shortRoot,
			roots: []string{shortRoot},
			shortProbe: func(path string) fsShortPathIdentity {
				probed = append(probed, path)
				if path == `C:\Users\RUNNER~1\work` || path == `C:\Users\runneradmin\work` {
					return workID
				}
				return fsShortPathIdentity{}
			},
		}
		if got := r.admittedRoot(filepath.FromSlash("C:/Users/alice/work/file.txt")); got != "" {
			t.Fatalf("non-matching path admitted: %q", got)
		}
		if len(probed) != 1 || probed[0] != `C:\Users\RUNNER~1\work` {
			t.Fatalf("probed = %v, want single root probe only", probed)
		}
		if len(r.caseRoots) != 1 || r.caseRoots[0] != longRoot {
			t.Fatalf("caseRoots = %v, want [%q]", r.caseRoots, longRoot)
		}
		// Subsequent non-8.3 outside paths pay zero probes.
		for _, outside := range []string{
			filepath.FromSlash("C:/Users/bob/work/file.txt"),
			filepath.FromSlash("C:/Users/charlie/other/file.txt"),
		} {
			if got := r.admittedRoot(outside); got != "" {
				t.Fatalf("outside %q admitted: %q", outside, got)
			}
		}
		if len(probed) != 1 {
			t.Fatalf("non-8.3 outside paths triggered extra probes: %v", probed)
		}
		// Canonical long path under root is now admitted in-memory with zero probes.
		if got := r.admittedRoot(filepath.FromSlash("C:/Users/runneradmin/work/sub/file.txt")); got != longRoot {
			t.Fatalf("canonical long path admittedRoot = %q, want %q", got, longRoot)
		}
		if !r.contains(filepath.FromSlash("C:/Users/runneradmin/work/sub/file.txt")) || len(probed) != 1 {
			t.Fatalf("canonical long path triggered extra probes: %v", probed)
		}
	})

	t.Run("invalid root negative-probe cache stops after one probe", func(t *testing.T) {
		probes := 0
		juncRoot := filepath.FromSlash("C:/Users/RUNNER~1/junc")
		r := &fsReadReach{
			root:  juncRoot,
			roots: []string{juncRoot},
			shortProbe: func(string) fsShortPathIdentity {
				probes++
				return fsShortPathIdentity{}
			},
		}
		for _, path := range []string{
			filepath.FromSlash("C:/Users/runneradmin/junc/a.txt"),
			filepath.FromSlash("C:/Users/RUNNER~2/junc/b.txt"),
			filepath.FromSlash("C:/Users/other/junc/c.txt"),
		} {
			if got := r.admittedRoot(path); got != "" {
				t.Fatalf("junction root admitted %q: %q", path, got)
			}
		}
		if probes != 1 {
			t.Fatalf("probes = %d, want 1", probes)
		}
	})

	t.Run("hybrid short-long path reuses cached root without re-probing root", func(t *testing.T) {
		shortHybridRoot := filepath.FromSlash("C:/Users/RUNNER~1/WORKDI~1")
		longHybridRoot := filepath.FromSlash("C:/Users/runneradmin/WorkDirectory")
		hybridID := fsShortPathIdentity{
			stored: longHybridRoot,
			volume: 0x2345,
			high:   0x0010,
			low:    0x0020,
			isDir:  true,
		}
		var probed []string
		r := &fsReadReach{
			root:  shortHybridRoot,
			roots: []string{shortHybridRoot},
			shortProbe: func(path string) fsShortPathIdentity {
				probed = append(probed, path)
				switch path {
				case `C:\Users\RUNNER~1\WORKDI~1`,
					`C:\Users\runneradmin\WorkDirectory`,
					`C:\Users\runneradmin\WORKDI~1`:
					return hybridID
				default:
					return fsShortPathIdentity{}
				}
			},
		}
		if got := r.admittedRoot(filepath.FromSlash("C:/Users/runneradmin/WorkDirectory/a.txt")); got != `C:\Users\runneradmin\WorkDirectory` {
			t.Fatalf("initial match = %q", got)
		}
		if len(probed) != 2 {
			t.Fatalf("initial probes = %v, want 2", probed)
		}
		probed = nil
		if got := r.admittedRoot(filepath.FromSlash("C:/Users/runneradmin/WORKDI~1/b.txt")); got != `C:\Users\runneradmin\WORKDI~1` {
			t.Fatalf("hybrid match = %q, want %q", got, `C:\Users\runneradmin\WORKDI~1`)
		}
		if len(probed) != 1 || probed[0] != `C:\Users\runneradmin\WORKDI~1` {
			t.Fatalf("hybrid probes = %v, want single prefix probe only", probed)
		}
	})
}

func openNamedDirHandleForTest(t *testing.T, name string) *os.File {
	t.Helper()
	fd, err := syscall.Open(os.DevNull, syscall.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), name)
	if f == nil {
		t.Fatalf("os.NewFile(%v, %q) returned nil", fd, name)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestFSReadShortPathVerifiedDirDeniesEntryZeroProbes(t *testing.T) {
	isolateFSProviderEnv(t)
	base := wstestutil.CanonicalTempDir(t)
	realRoot := filepath.Join(base, "work")
	outsideDir := filepath.Join(base, "outside")
	for _, dir := range []string{realRoot, outsideDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	dirInfo, err := os.Stat(realRoot)
	if err != nil {
		t.Fatal(err)
	}

	longRoot := filepath.FromSlash("C:/Users/runneradmin/work")
	shortDir := filepath.FromSlash("C:/Users/RUNNER~1/work/sub")
	workID := fsShortPathIdentity{
		stored: longRoot,
		volume: 0x1234,
		high:   0x0001,
		low:    0x0002,
		isDir:  true,
	}

	probes := 0
	p, d := fsReadUnitProtection("enforce", longRoot, shortDir, shortDir, realRoot)
	p.guard.reach.handlePath = func(*os.File) (string, bool) {
		return realRoot, true
	}
	p.guard.reach.shortProbe = func(path string) fsShortPathIdentity {
		probes++
		if path == `C:\Users\runneradmin\work` || path == `C:\Users\RUNNER~1\work` {
			return workID
		}
		return fsShortPathIdentity{}
	}

	shortHandle := openNamedDirHandleForTest(t, shortDir)
	if err := p.CheckOpened(shortHandle, dirInfo); err != nil || d.active {
		t.Fatalf("CheckOpened(shortDir) = %v, active=%v", err, d.active)
	}
	if probes == 0 {
		t.Fatal("expected initial CheckOpened to exercise short-path probe")
	}

	// Repeated DeniesEntry calls for verified (shortDir, realRoot) pay 0 short-path probes.
	probes = 0
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("file%d.txt", i)
		if p.DeniesEntry(shortDir, realRoot, name) {
			t.Fatalf("DeniesEntry denied verified entry %q", name)
		}
	}
	if probes != 0 || d.active {
		t.Fatalf("verified DeniesEntry probed %d times, active=%v; want 0 and false", probes, d.active)
	}

	// Unverified (dir, outside) and (outside, root) fail closed.
	if !p.DeniesEntry(shortDir, outsideDir, "file.txt") {
		t.Fatal("DeniesEntry admitted unverified (dir, outside)")
	}
	if !p.DeniesEntry(outsideDir, realRoot, "file.txt") {
		t.Fatal("DeniesEntry admitted unverified (outside, root)")
	}

	// Traversal and path-separator entry names never take the verified-dir shortcut.
	for _, bad := range []string{"../escape", "sub/file", `sub\file`, "..", ".", ""} {
		if p.isVerifiedDirEntry(shortDir, realRoot, bad) {
			t.Fatalf("isVerifiedDirEntry unexpectedly accepted %q", bad)
		}
	}
	if !p.DeniesEntry(shortDir, realRoot, "../escape") {
		t.Fatal("DeniesEntry admitted traversal entry ../escape")
	}
	probes = 0
	_ = p.DeniesEntry(shortDir, realRoot, "sub/file")
	if probes == 0 {
		t.Fatal("separator entry sub/file bypassed reach.check short-path verification")
	}

	// Warn-mode unadmitted dir must not be recorded in verifiedDirs.
	pWarn, dWarn := fsReadUnitProtection("warn", longRoot, shortDir, shortDir, realRoot)
	pWarn.guard.reach.handlePath = func(*os.File) (string, bool) {
		return outsideDir, true
	}
	pWarn.guard.reach.shortProbe = func(path string) fsShortPathIdentity {
		if path == `C:\Users\runneradmin\work` || path == `C:\Users\RUNNER~1\work` {
			return workID
		}
		return fsShortPathIdentity{}
	}
	if err := pWarn.CheckOpened(shortHandle, dirInfo); err != nil {
		t.Fatalf("warn CheckOpened = %v", err)
	}
	if !dWarn.active {
		t.Fatal("warn CheckOpened on outside handle did not emit diagnostic")
	}
	if pWarn.isVerifiedDirEntry(shortDir, outsideDir, "file.txt") {
		t.Fatal("warn-mode unadmitted dir was recorded in verifiedDirs")
	}
	if pWarn.DeniesEntry(shortDir, outsideDir, "file.txt") {
		t.Fatal("warn-mode DeniesEntry unexpectedly denied")
	}
	if len(dWarn.walked.entries) == 0 {
		t.Fatal("warn-mode DeniesEntry on unadmitted dir failed to record walk diagnostic")
	}

	// verifiedDirs stays bounded by fsVerifiedDirCap.
	for i := 0; i < fsVerifiedDirCap+10; i++ {
		p.recordVerifiedDir(fmt.Sprintf("%s/%d", shortDir, i), realRoot)
	}
	if len(p.verifiedDirs) > fsVerifiedDirCap {
		t.Fatalf("len(verifiedDirs) = %d, exceeds cap %d", len(p.verifiedDirs), fsVerifiedDirCap)
	}
}

func TestFSReadShortWorktreesParent(t *testing.T) {
	const (
		shortCommon    = `C:\Users\RUNNER~1\main\.git`
		longCommon     = `C:\Users\runneradmin\main\.git`
		shortAncParent = `C:\Users\RUNNER~1\main\.git\WORKTR~1`
		longAncParent  = `C:\Users\runneradmin\main\.git\WORKTR~1`
		wantShortAnc   = `C:\Users\RUNNER~1\main\.git\worktrees`
		wantLongAnc    = `C:\Users\runneradmin\main\.git\worktrees`
		otherLong      = `C:\Users\runneradmin\main\.git\worktrees_other`
		shortOther     = `C:\Users\runneradmin\main\.git\WORKTR~2`
	)
	worktreesID := fsShortPathIdentity{stored: wantLongAnc, volume: 0x33, high: 1, low: 10, isDir: true}
	otherID := fsShortPathIdentity{stored: otherLong, volume: 0x33, high: 1, low: 20, isDir: true}

	t.Run("short ancestors and short parent match", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if !strings.EqualFold(path, shortAncParent) && !strings.EqualFold(path, wantShortAnc) {
				t.Fatalf("unexpected probe path: %q", path)
			}
			return worktreesID
		}
		if !fsReadShortWorktreesParent(shortAncParent, shortCommon, probe) || probes != 2 {
			t.Fatalf("want true with 2 probes, got probes=%d", probes)
		}
	})

	t.Run("long ancestors and parent-only short match", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if !strings.EqualFold(path, longAncParent) && !strings.EqualFold(path, wantLongAnc) {
				t.Fatalf("unexpected probe path: %q", path)
			}
			return worktreesID
		}
		if !fsReadShortWorktreesParent(longAncParent, longCommon, probe) || probes != 2 {
			t.Fatalf("want true with 2 probes, got probes=%d", probes)
		}
	})

	t.Run("extended local drive prefix matches", func(t *testing.T) {
		probes := 0
		probe := func(path string) fsShortPathIdentity {
			probes++
			if !strings.EqualFold(path, shortAncParent) && !strings.EqualFold(path, wantShortAnc) {
				t.Fatalf("unexpected extended probe path: %q", path)
			}
			return worktreesID
		}
		if !fsReadShortWorktreesParent(`\\?\`+shortAncParent, `\\?\`+shortCommon, probe) || probes != 2 {
			t.Fatalf("extended match failed: probes=%d", probes)
		}
	})

	t.Run("aliased non-worktrees siblings fail closed", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			parent string
			probe  func(string) fsShortPathIdentity
		}{
			{
				name:   "WORKTR~2 resolves to worktrees_other",
				parent: shortOther,
				probe: func(path string) fsShortPathIdentity {
					if strings.EqualFold(path, shortOther) {
						return otherID
					}
					return worktreesID
				},
			},
			{
				name:   "WORKTR~1 resolves to worktrees_other",
				parent: longAncParent,
				probe: func(path string) fsShortPathIdentity {
					if strings.EqualFold(path, longAncParent) {
						return otherID
					}
					return worktreesID
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if fsReadShortWorktreesParent(tc.parent, longCommon, tc.probe) {
					t.Fatalf("%s unexpectedly matched worktrees", tc.name)
				}
			})
		}
	})

	t.Run("zero-probe rejections", func(t *testing.T) {
		cases := []struct {
			name   string
			parent string
			common string
		}{
			{"non-short other", `C:\Users\runneradmin\main\.git\other`, longCommon},
			{"uppercase WORKTREES", `C:\Users\runneradmin\main\.git\WORKTREES`, longCommon},
			{"worktrees_other literal", otherLong, longCommon},
			{"literal worktrees", wantLongAnc, longCommon},
			{"unix path", `/tmp/main/.git/WORKTR~1`, `/tmp/main/.git`},
			{"mismatched common ancestor", longAncParent, `C:\Users\runneradmin\other\.git`},
			{"mismatched drive", longAncParent, `D:\Users\runneradmin\main\.git`},
			{"mismatched depth", longAncParent, `C:\Users\runneradmin\main`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				probes := 0
				probe := func(path string) fsShortPathIdentity {
					probes++
					t.Fatalf("unexpected probe(%q) for %s", path, tc.name)
					return fsShortPathIdentity{}
				}
				if fsReadShortWorktreesParent(tc.parent, tc.common, probe) || probes != 0 {
					t.Fatalf("%s returned true or probed (%d)", tc.name, probes)
				}
			})
		}
		if fsReadShortWorktreesParent(longAncParent, longCommon, nil) {
			t.Fatal("nil probe unexpectedly returned true")
		}
	})

	t.Run("probe identity failures fail closed", func(t *testing.T) {
		cases := []struct {
			name     string
			parentID fsShortPathIdentity
			wantID   fsShortPathIdentity
		}{
			{"empty parent identity", fsShortPathIdentity{}, worktreesID},
			{"empty want identity", worktreesID, fsShortPathIdentity{}},
			{"non-directory parent", fsShortPathIdentity{stored: wantLongAnc, volume: 0x33, high: 1, low: 10, isDir: false}, worktreesID},
			{"non-directory want", worktreesID, fsShortPathIdentity{stored: wantLongAnc, volume: 0x33, high: 1, low: 10, isDir: false}},
			{"mismatched volume", worktreesID, fsShortPathIdentity{stored: wantLongAnc, volume: 0x99, high: 1, low: 10, isDir: true}},
			{"mismatched file index", worktreesID, fsShortPathIdentity{stored: wantLongAnc, volume: 0x33, high: 1, low: 11, isDir: true}},
			{"inconsistent stored path", fsShortPathIdentity{stored: otherLong, volume: 0x33, high: 1, low: 10, isDir: true}, fsShortPathIdentity{stored: otherLong, volume: 0x33, high: 1, low: 10, isDir: true}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				probe := func(path string) fsShortPathIdentity {
					if strings.EqualFold(path, longAncParent) {
						return tc.parentID
					}
					return tc.wantID
				}
				if fsReadShortWorktreesParent(longAncParent, longCommon, probe) {
					t.Fatalf("%s unexpectedly returned true", tc.name)
				}
			})
		}
	})
}

func TestFSReadLinkedIgnoreShortWorktreesParent(t *testing.T) {
	isolateFSProviderEnv(t)
	base := wstestutil.CanonicalTempDir(t)
	common := filepath.Join(base, "main", ".git")
	linked := filepath.Join(base, "linked")
	linkedGit := filepath.Join(linked, ".git")
	adminShort := filepath.Join(common, "WORKTR~1", "wt")
	adminOtherShort := filepath.Join(common, "WORKTR~2", "wt")
	adminNonShort := filepath.Join(common, "other", "wt")

	for _, dir := range []string{
		filepath.Join(common, "info"),
		adminShort,
		adminOtherShort,
		adminNonShort,
		linked,
	} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, common, "info/exclude", "excluded.txt\n")
	mustWrite(t, linked, "excluded.txt", "secret\n")
	mustWrite(t, linked, "visible.txt", "ok\n")
	for _, adm := range []string{adminShort, adminOtherShort, adminNonShort} {
		mustWrite(t, adm, "gitdir", filepath.ToSlash(linkedGit)+"\n")
		mustWrite(t, adm, "commondir", "../..\n")
	}
	mustWrite(t, linked, ".git", "gitdir: "+filepath.ToSlash(adminShort)+"\n")

	mapToWin := func(p string) string {
		if runtime.GOOS == "windows" {
			return p
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			t.Fatalf("filepath.Rel(%q, %q): %v", base, p, err)
		}
		return `C:\fixture\` + strings.ReplaceAll(filepath.ToSlash(rel), "/", `\`)
	}
	winWorktrees := mapToWin(filepath.Join(common, "worktrees"))
	winOther := mapToWin(filepath.Join(common, "worktrees_other"))
	winShortParent := mapToWin(filepath.Join(common, "WORKTR~1"))
	winOtherShortParent := mapToWin(filepath.Join(common, "WORKTR~2"))

	makeProbe := func(probes *int) func(string) fsShortPathIdentity {
		return func(path string) fsShortPathIdentity {
			*probes++
			switch {
			case strings.EqualFold(path, winShortParent), strings.EqualFold(path, winWorktrees):
				return fsShortPathIdentity{stored: winWorktrees, volume: 0x42, high: 1, low: 100, isDir: true}
			case strings.EqualFold(path, winOtherShortParent), strings.EqualFold(path, winOther):
				return fsShortPathIdentity{stored: winOther, volume: 0x42, high: 1, low: 200, isDir: true}
			default:
				return fsShortPathIdentity{}
			}
		}
	}
	makeSameParent := func(calls *int) func(string, string, func(string) fsShortPathIdentity) bool {
		return func(parent, commonDir string, probe func(string) fsShortPathIdentity) bool {
			*calls++
			return fsReadShortWorktreesParent(mapToWin(parent), mapToWin(commonDir), probe)
		}
	}
	newOpts := func(mode string, probe func(string) fsShortPathIdentity) (*fsWalkOptions, *fsReadDiagnostics) {
		p, d := fsReadUnitProtection(mode, linked, linked, ".")
		p.guard.reach.shortProbe = probe
		return &fsWalkOptions{protection: p, ignoreCache: newFSIgnoreCache(8, 1<<20)}, d
	}

	if runtime.GOOS != "windows" {
		t.Run("non-windows production linkedIgnore fails closed", func(t *testing.T) {
			o, d := newOpts("enforce", nil)
			if rules := o.linkedIgnore(linked, linkedGit, adminShort, linked); rules != nil || d.active {
				t.Fatalf("nil shortProbe: rules=%+v active=%v, want nil and false", rules, d.active)
			}
			probes := 0
			oWithProbe, d2 := newOpts("enforce", makeProbe(&probes))
			if rules := oWithProbe.linkedIgnore(linked, linkedGit, adminShort, linked); rules != nil || probes != 0 || d2.active {
				t.Fatalf("unix path with probe: rules=%+v probes=%d active=%v, want nil, 0, false", rules, probes, d2.active)
			}
		})
	}

	t.Run("aliased WORKTR~1 resolves info/exclude", func(t *testing.T) {
		for _, mode := range []string{"warn", "enforce"} {
			t.Run(mode, func(t *testing.T) {
				probes, calls := 0, 0
				o, d := newOpts(mode, makeProbe(&probes))
				rules := o.linkedIgnoreWith(linked, linkedGit, adminShort, linked, makeSameParent(&calls))
				if calls != 1 || probes != 2 || d.active {
					t.Fatalf("calls=%d probes=%d active=%v; want 1, 2, false", calls, probes, d.active)
				}
				if !fsIgnored(rules, filepath.Join(linked, "excluded.txt"), false) {
					t.Fatalf("excluded.txt was not ignored; rules=%+v", rules)
				}
				if fsIgnored(rules, filepath.Join(linked, "visible.txt"), false) {
					t.Fatalf("visible.txt was unexpectedly ignored; rules=%+v", rules)
				}
			})
		}
	})

	t.Run("aliased non-worktrees sibling fails closed", func(t *testing.T) {
		probes, calls := 0, 0
		o, d := newOpts("enforce", makeProbe(&probes))
		rules := o.linkedIgnoreWith(linked, linkedGit, adminOtherShort, linked, makeSameParent(&calls))
		if rules != nil || calls != 1 || d.active {
			t.Fatalf("rules=%+v calls=%d active=%v; want nil, 1, false", rules, calls, d.active)
		}
	})

	t.Run("non-short mismatched parent fails closed with zero probes", func(t *testing.T) {
		probes, calls := 0, 0
		o, d := newOpts("enforce", makeProbe(&probes))
		rules := o.linkedIgnoreWith(linked, linkedGit, adminNonShort, linked, makeSameParent(&calls))
		if rules != nil || calls != 0 || probes != 0 || d.active {
			t.Fatalf("rules=%+v calls=%d probes=%d active=%v; want nil, 0, 0, false", rules, calls, probes, d.active)
		}
	})

	t.Run("trailing dotdot fails closed with zero calls", func(t *testing.T) {
		probes, calls := 0, 0
		o, d := newOpts("enforce", makeProbe(&probes))
		rawAdmin := filepath.Join(common, "WORKTR~1") + string(filepath.Separator) + ".."
		rules := o.linkedIgnoreWith(linked, linkedGit, rawAdmin, linked, makeSameParent(&calls))
		if rules != nil || calls != 0 || probes != 0 || d.active {
			t.Fatalf("rules=%+v calls=%d probes=%d active=%v; want nil, 0, 0, false", rules, calls, probes, d.active)
		}
	})

	t.Run("raw admin symlink rejections fail closed before probe", func(t *testing.T) {
		realAdmin := filepath.Join(base, "real-admin")
		if err := os.MkdirAll(realAdmin, 0700); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, realAdmin, "gitdir", filepath.ToSlash(linkedGit)+"\n")
		mustWrite(t, realAdmin, "commondir", "../..\n")

		adminLink := filepath.Join(common, "WORKTR~1", "wt-link")
		if err := os.Symlink(realAdmin, adminLink); err != nil {
			t.Skipf("os.Symlink unavailable: %v", err)
		}
		t.Run("symlinked admin dir", func(t *testing.T) {
			probes, calls := 0, 0
			o, d := newOpts("enforce", makeProbe(&probes))
			rules := o.linkedIgnoreWith(linked, linkedGit, adminLink, linked, makeSameParent(&calls))
			if rules != nil || calls != 0 || probes != 0 || d.active {
				t.Fatalf("rules=%+v calls=%d probes=%d active=%v; want nil, 0, 0, false", rules, calls, probes, d.active)
			}
		})

		symCommon := filepath.Join(base, "sym-main", ".git")
		if err := os.MkdirAll(filepath.Join(symCommon, "info"), 0700); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, symCommon, "info/exclude", "excluded.txt\n")
		realParent := filepath.Join(base, "real-parent")
		if err := os.MkdirAll(filepath.Join(realParent, "wt"), 0700); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(realParent, "wt"), "gitdir", filepath.ToSlash(linkedGit)+"\n")
		mustWrite(t, filepath.Join(realParent, "wt"), "commondir", "../..\n")
		parentLink := filepath.Join(symCommon, "WORKTR~1")
		if err := os.Symlink(realParent, parentLink); err != nil {
			t.Skipf("os.Symlink unavailable: %v", err)
		}
		t.Run("symlinked WORKTR~1 parent", func(t *testing.T) {
			probes, calls := 0, 0
			o, d := newOpts("enforce", makeProbe(&probes))
			rules := o.linkedIgnoreWith(linked, linkedGit, filepath.Join(parentLink, "wt"), linked, makeSameParent(&calls))
			if rules != nil || calls != 0 || probes != 0 || d.active {
				t.Fatalf("rules=%+v calls=%d probes=%d active=%v; want nil, 0, 0, false", rules, calls, probes, d.active)
			}
		})

		target := filepath.Join(base, "target")
		if err := os.MkdirAll(target, 0700); err != nil {
			t.Fatal(err)
		}
		junc := filepath.Join(base, "junc")
		if err := os.Symlink(target, junc); err != nil {
			t.Skipf("os.Symlink unavailable: %v", err)
		}
		t.Run("symlink before dotdot in raw admin", func(t *testing.T) {
			probes, calls := 0, 0
			o, d := newOpts("enforce", makeProbe(&probes))
			rawAdmin := junc + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Join("main", ".git", "WORKTR~1", "wt")
			rules := o.linkedIgnoreWith(linked, linkedGit, rawAdmin, linked, makeSameParent(&calls))
			if rules != nil || calls != 0 || probes != 0 || d.active {
				t.Fatalf("rules=%+v calls=%d probes=%d active=%v; want nil, 0, 0, false", rules, calls, probes, d.active)
			}
		})
	})
}
