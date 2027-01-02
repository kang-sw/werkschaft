package mcp

import (
	"testing"
)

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
