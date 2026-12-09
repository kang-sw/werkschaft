package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"

	"github.com/kang-sw/devenv/internal/wsgit"
	"strings"
	"testing"
)

func TestWindowsReservedNames(t *testing.T) {
	for _, name := range []string{"con", "PRN.txt", "aux", "nul", "CONIN$", "conout$", "COM0", "com9.txt", "COM¹", "LPT0", "lpt9", "LPT³", "tail.", "tail ", "NUL .txt"} {
		if !isWindowsReservedSegment(name) || !hasWindowsReservedSegment("tmp/"+name) {
			t.Errorf("missed %q", name)
		}
	}
	for _, name := range []string{".", "..", "null", "console", "com10", "normal.txt"} {
		if isWindowsReservedSegment(name) {
			t.Errorf("unsafe false positive %q", name)
		}
	}
}
func TestWindowsReservedExtendedPaths(t *testing.T) {
	b := string(rune(92))
	for _, tc := range [][2]string{
		{"D:/wt/nul", b + b + "?" + b + "D:" + b + "wt" + b + "nul"},
		{b + b + "server/share/tail. ", b + b + "?" + b + "UNC" + b + "server" + b + "share" + b + "tail. "},
		{b + b + "?" + b + "D:" + b + "nul", b + b + "?" + b + "D:" + b + "nul"},
	} {
		if got := toWindowsExtendedPath(tc[0]); got != tc[1] {
			t.Errorf("%q -> %q want %q", tc[0], got, tc[1])
		}
	}
}
func TestWindowsReservedCandidates(t *testing.T) {
	got, err := windowsCleanCandidates("Would remove nul\nWould remove space name/\nWould remove \"aux\t.txt\"\n")
	if err != nil || !reflect.DeepEqual(got, []string{"nul", "space name/", "aux\t.txt"}) {
		t.Fatalf("%q %v", got, err)
	}
	for _, p := range []string{"../nul", "/nul", "C:/nul", "a/../nul"} {
		if _, err := windowsCleanCandidates("Would remove " + p + "\n"); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
}

type reservedCleanRunner struct {
	calls     [][]string
	fail      bool
	retryFail bool
	dryFail   bool
	output    string
}

func (r *reservedCleanRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string(nil), args...))
	if strings.Contains(strings.Join(args, " "), "-ffndx") {
		if r.dryFail {
			return nil, errors.New("dry-run failed")
		}
		return []byte(r.output), nil
	}
	if r.fail && len(r.calls) == 2 || r.retryFail && len(r.calls) == 4 {
		return nil, errors.New("clean failed")
	}
	return nil, nil
}
func TestWorktreeWindowsReservedRecovery(t *testing.T) {
	oldOS, oldRemove := worktreeCurrentOS, worktreeRemoveReserved
	t.Cleanup(func() { worktreeCurrentOS, worktreeRemoveReserved = oldOS, oldRemove })
	for _, tc := range []struct {
		name, goos, output string
		fail               bool
		calls, removes     int
		wantErr            bool
	}{
		{"happy", "windows", "", false, 2, 0, false},
		{"recover", "windows", "Would remove nul\nWould remove normal.txt\n", true, 4, 1, false},
		{"no reserved", "windows", "Would remove normal.txt\n", true, 3, 0, true},
		{"linux", "linux", "Would remove nul\n", true, 2, 0, true},
		{"darwin", "darwin", "", true, 2, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worktreeCurrentOS = tc.goos
			removed := 0
			worktreeRemoveReserved = func(p string) error {
				removed++
				if !strings.HasPrefix(p, string(rune(92))+string(rune(92))+"?") || !strings.HasSuffix(p, "nul") {
					t.Errorf("remove %q", p)
				}
				return nil
			}
			r := &reservedCleanRunner{fail: tc.fail, output: tc.output}
			err := worktreeHygiene(context.Background(), r, t.TempDir(), []string{"kept/"})
			if (err != nil) != tc.wantErr || len(r.calls) != tc.calls || removed != tc.removes {
				t.Fatalf("err=%v calls=%d removed=%d", err, len(r.calls), removed)
			}
			if tc.calls >= 3 {
				want := []string{"-c", "submodule.recurse=false", "-c", "core.longPaths=true", "clean", "-ffndx", "-e", "kept/"}
				if !reflect.DeepEqual(r.calls[2], want) {
					t.Fatalf("dry-run %v", r.calls[2])
				}
			}
			if tc.calls == 4 && !reflect.DeepEqual(r.calls[1], r.calls[3]) {
				t.Fatal("retry differs")
			}
		})
	}
}

func TestWindowsReservedNestedSweep(t *testing.T) {
	// Use native paths to exercise traversal on Linux; extended spelling is
	// covered independently so this fixture never creates a Windows device.
	if runtime.GOOS == "windows" {
		t.Skip("reserved-name filesystem fixture runs on Linux")
	}
	oldPath, oldRemove := worktreeReservedPath, worktreeRemoveReserved
	t.Cleanup(func() { worktreeReservedPath, worktreeRemoveReserved = oldPath, oldRemove })
	worktreeReservedPath = func(p string) string { return p }
	worktreeRemoveReserved = os.RemoveAll
	root := t.TempDir()
	for _, p := range []string{"tmp/deep/nul", "tmp/deep/normal.txt", "kept/nul"} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := &reservedCleanRunner{output: "Would remove tmp/\n"}
	removed, err := recoverWindowsClean(context.Background(), r, root, []string{"clean", "-ffdx", "-e", "kept/"})
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(root, "tmp/deep/nul")); !os.IsNotExist(err) {
		t.Fatalf("reserved file remains: %v", err)
	}
	for _, p := range []string{"tmp/deep/normal.txt", "kept/nul"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWindowsReservedGitQuotedProtocol(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("quote filename fixture requires Linux")
	}
	root, _ := worktreeFixture(t)
	// Git quotes embedded newlines and quotes rather than emitting extra lines.
	name := "aux" + string(rune(34)) + ".txt"
	if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := (wsgit.ExecRunner{}).RunGit(context.Background(), root, "clean", "-ffndx")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := windowsCleanCandidates(string(out))
	if err != nil || !reflect.DeepEqual(paths, []string{name}) {
		t.Fatalf("output=%q paths=%q err=%v", out, paths, err)
	}
}

func TestWorktreeWindowsReservedRecoveryErrors(t *testing.T) {
	oldOS, oldRemove := worktreeCurrentOS, worktreeRemoveReserved
	t.Cleanup(func() { worktreeCurrentOS, worktreeRemoveReserved = oldOS, oldRemove })
	worktreeCurrentOS = "windows"
	for _, mode := range []string{"dry", "remove", "retry"} {
		t.Run(mode, func(t *testing.T) {
			worktreeRemoveReserved = func(string) error {
				if mode == "remove" {
					return errors.New("remove failed")
				}
				return nil
			}
			r := &reservedCleanRunner{fail: true, dryFail: mode == "dry", retryFail: mode == "retry", output: "Would remove nul\n"}
			if err := worktreeHygiene(context.Background(), r, t.TempDir(), nil); err == nil {
				t.Fatal("expected cleanup failure")
			}
			want := 3
			if mode == "retry" {
				want = 4
			}
			if len(r.calls) != want {
				t.Fatalf("calls=%d want=%d", len(r.calls), want)
			}
		})
	}
}
