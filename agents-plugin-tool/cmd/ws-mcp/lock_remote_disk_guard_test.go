package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func diskGuardPolicy(rootFloor int64, mount string) *wslockremote.DiskGuard {
	p := &wslockremote.DiskGuard{}
	if rootFloor > 0 {
		p.MinFreeBytes = &rootFloor
	}
	if mount != "" {
		p.BackingMounts = []wslockremote.BackingMount{{Path: mount, MinFreeBytes: 200}}
	}
	return p
}

func assertDiskGuardRefusal(t *testing.T, got wslockremote.Control, target, stage string, floor int64, queryErr error) {
	t.Helper()
	if got.Type != wslockremote.ControlError || got.Code != "disk_guard" || got.Path != target ||
		got.DiskStage != stage || got.MinFreeBytes != floor {
		t.Fatalf("refusal=%+v; want target=%s stage=%s floor=%d", got, target, stage, floor)
	}
	for _, part := range []string{strconv.Quote(target), stage, strconv.FormatInt(floor, 10)} {
		if !strings.Contains(got.Text, part) {
			t.Fatalf("diagnostic %q omits %q", got.Text, part)
		}
	}
	if queryErr != nil {
		if got.FreeBytes != nil || got.Error != queryErr.Error() || !strings.Contains(got.Text, queryErr.Error()) {
			t.Fatalf("query error must not become measured zero bytes: %+v", got)
		}
	} else if got.FreeBytes == nil || *got.FreeBytes != 17 || got.Error != "" || !strings.Contains(got.Text, "17") {
		t.Fatalf("missing measured bytes: %+v", got)
	}
}

func TestDiskGuardTargets(t *testing.T) {
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "root")
	mount := filepath.Join(filepath.Dir(root), "backing")
	for _, stage := range []string{"entry", "post-queue", "post-sync"} {
		for _, target := range []string{root, mount} {
			for _, queryErr := range []error{nil, os.ErrNotExist, os.ErrPermission} {
				t.Run(fmt.Sprintf("%s/%s/%v", stage, filepath.Base(target), queryErr), func(t *testing.T) {
					start := wslockremote.Control{RemoteRoot: root, DiskGuard: diskGuardPolicy(100, mount)}
					var queried []string
					err := checkRemoteDiskGuard(start, stage, func(path string) (int64, error) {
						queried = append(queried, path)
						if path == target {
							return 17, queryErr
						}
						return 1000, nil
					})
					// Only an entry root ENOENT is allowed to resolve to its parent.
					if target == root && stage == "entry" && queryErr == os.ErrNotExist {
						if err != nil || !reflect.DeepEqual(queried, []string{root, filepath.Dir(root), mount}) {
							t.Fatalf("entry ancestor resolution: paths=%v err=%v", queried, err)
						}
						return
					}
					var refusal remoteDiskGuardError
					if !errors.As(err, &refusal) {
						t.Fatalf("expected typed refusal, got %v", err)
					}
					floor := int64(100)
					wantPaths := []string{root}
					if target == mount {
						floor = 200
						wantPaths = append(wantPaths, mount)
					}
					assertDiskGuardRefusal(t, refusal.control, target, stage, floor, queryErr)
					if !reflect.DeepEqual(queried, wantPaths) {
						t.Fatalf("unexpected filesystem/ancestor queries: %v want %v", queried, wantPaths)
					}
				})
			}
		}
	}
}

func TestDiskGuardDefaultsAndFloors(t *testing.T) {
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "root")
	mount := filepath.Join(filepath.Dir(root), "backing")
	for _, tc := range []struct {
		name   string
		policy *wslockremote.DiskGuard
		want   []string
	}{
		{"absent", nil, nil},
		{"empty", diskGuardPolicy(0, ""), nil},
		{"root_only", diskGuardPolicy(100, ""), []string{root}},
		{"mount_only", diskGuardPolicy(0, mount), []string{mount}},
		{"independent_floors", diskGuardPolicy(100, mount), []string{root, mount}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stage := range []string{"entry", "post-queue", "post-sync"} {
				var queried []string
				err := checkRemoteDiskGuard(wslockremote.Control{RemoteRoot: root, DiskGuard: tc.policy}, stage,
					func(path string) (int64, error) {
						queried = append(queried, path)
						if path == root {
							return 100, nil
						}
						return 200, nil
					})
				if err != nil || !reflect.DeepEqual(queried, tc.want) {
					t.Fatalf("stage=%s queries=%v want=%v err=%v", stage, queried, tc.want, err)
				}
			}
		})
	}
}

func TestDiskGuardEntryAncestorChain(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	root := filepath.Join(base, "missing", "nested")
	var queried []string
	start := wslockremote.Control{RemoteRoot: root, DiskGuard: diskGuardPolicy(100, "")}
	err := checkRemoteDiskGuard(start, "entry", func(path string) (int64, error) {
		queried = append(queried, path)
		if path != base {
			return 0, &os.PathError{Op: "statfs", Path: path, Err: os.ErrNotExist}
		}
		return 17, nil
	})
	var refusal remoteDiskGuardError
	if !errors.As(err, &refusal) {
		t.Fatalf("expected refusal at ancestor: %v", err)
	}
	assertDiskGuardRefusal(t, refusal.control, root, "entry", 100, nil)
	if !reflect.DeepEqual(queried, []string{root, filepath.Dir(root), base}) {
		t.Fatalf("ancestor sequence: %v", queried)
	}
}

func TestDiskGuardProbeBypassesQueries(t *testing.T) {
	start := wslockremote.Control{Mode: wslockremote.ModeProbe, DiskGuard: diskGuardPolicy(100, "/unqueryable")}
	for _, stage := range []string{"entry", "post-queue", "post-sync"} {
		if err := checkRemoteDiskGuard(start, stage, func(string) (int64, error) {
			t.Error("probe must not query hard floors")
			return 0, os.ErrNotExist
		}); err != nil {
			t.Fatal(err)
		}
	}
}
