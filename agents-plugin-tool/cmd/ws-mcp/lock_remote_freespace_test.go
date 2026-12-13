package main

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRemoteEntryFreeSpaceNotice(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing", "root")
	for _, tc := range []struct {
		name, want  string
		warn, avail int64
		err         error
		ancestor    bool
		missing     bool
	}{
		{name: "disabled"},
		{name: "negative_disabled", warn: -1},
		{name: "below", warn: 2048, avail: 1024, want: "1.0 KiB available"},
		{name: "equal", warn: 2048, avail: 2048},
		{name: "above", warn: 2048, avail: 4096},
		{name: "ancestor", warn: 2048, avail: 1024, ancestor: true, want: "1.0 KiB available"},
		{name: "no_existing_ancestor", warn: 2048, missing: true},
		{name: "permission", warn: 2048, err: os.ErrPermission, want: "cannot query the filesystem"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			notice := remoteEntryFreeSpaceNotice(root, tc.warn, func(path string) (int64, error) {
				paths = append(paths, path)
				if tc.missing || tc.ancestor && path != filepath.Dir(filepath.Dir(root)) {
					return 0, &os.PathError{Op: "statfs", Path: path, Err: os.ErrNotExist}
				}
				return tc.avail, tc.err
			})
			if tc.want == "" && notice != "" || tc.want != "" && (!strings.Contains(notice, tc.want) || !strings.Contains(notice, "job continues")) {
				t.Fatal(notice)
			}
			var want []string
			if tc.warn > 0 {
				want = []string{root}
				if tc.ancestor {
					want = append(want, filepath.Dir(root), filepath.Dir(filepath.Dir(root)))
				} else if tc.missing {
					for path := filepath.Dir(root); path != want[len(want)-1]; path = filepath.Dir(path) {
						want = append(want, path)
					}
				}
			}
			if !reflect.DeepEqual(paths, want) {
				t.Fatal(paths, want)
			}
		})
	}
}

func TestRemoteFreeSpaceByteArithmetic(t *testing.T) {
	for _, tc := range []struct {
		blocks, size uint64
		want         int64
	}{
		{0, 4096, 0}, {2, 4096, 8192}, {math.MaxUint64, 4096, math.MaxInt64}, {math.MaxInt64, 1, math.MaxInt64},
	} {
		if got := statfsAvailable(tc.blocks, tc.size); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	if remoteSaturatingBytes(math.MaxInt64, 1) != math.MaxInt64 || remoteSaturatingBytes(1, 2) != 3 {
		t.Fatal("saturating addition")
	}
	for n, want := range map[int64]string{0: "0 B", 12: "12 B", 1024: "1.0 KiB", 12 << 30: "12.0 GiB", math.MaxInt64: "8.0 EiB"} {
		if got := remoteHumanBytes(n); got != want {
			t.Fatal(n, got, want)
		}
	}
}

func TestRemoteAvailableFreeSpace(t *testing.T) {
	root := t.TempDir()
	if available, err := remoteAvailableBytes(root); err != nil || available < 0 {
		t.Fatal(available, err)
	}
	if _, err := remoteAvailableBytes(filepath.Join(root, "absent")); !os.IsNotExist(err) {
		t.Fatalf("missing path error must preserve ENOENT: %v", err)
	}
}
