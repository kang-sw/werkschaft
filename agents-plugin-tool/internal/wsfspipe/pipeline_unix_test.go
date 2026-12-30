//go:build unix

package wsfspipe_test

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfspipe"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestPipeBypassFIFOAndSpecialSpellings(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	fifo := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	pipelineSymlink(t, fifo, filepath.Join(dir, "linked fifo"))
	for _, name := range []string{"fifo", "linked fifo"} {
		for _, op := range []string{"cat ", "cat <", "stat ", "test -r ", "find "} {
			t.Run(op+name, func(t *testing.T) {
				var reports []string
				got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: op + pipelineQuote(name) + `; true`, Report: func(s string) { reports = append(reports, s) }})
				if got.ExitCode == 0 || !reflect.DeepEqual(reports, []string{"special_file"}) || got.Stdout != "" {
					t.Fatalf("special file: %+v reports=%v", got, reports)
				}
			})
		}
	}
	// Historical FIFO spellings must still pass through the policy before any
	// host open/stat. These targets are denied without inspecting host devices.
	for _, name := range []string{"/dev/fd/63", "/proc/self/fd/0"} {
		for _, op := range []string{"cat ", "cat <", "stat ", "test -r ", "find "} {
			t.Run(op+name, func(t *testing.T) {
				var refused int
				g := &pipelineGuard{path: func(p string) error {
					if strings.HasPrefix(p, "/dev/") || strings.HasPrefix(p, "/proc/") {
						refused++
						return fs.ErrPermission
					}
					return nil
				}}
				got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: op + pipelineQuote(name) + `; true`, Guard: g})
				if refused == 0 || got.ExitCode == 0 || got.Stdout != "" {
					t.Fatalf("special spelling bypass: %+v refused=%d", got, refused)
				}
			})
		}
	}
}
