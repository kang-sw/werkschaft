package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneSecondSnapshotRestoresLegacyPublication(t *testing.T) {
	for _, mode := range []string{"identity-less", "live", "unchanged", "recreated"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			first := pruneDir(t, o, "Projects/p/first__lane", 200*time.Hour, 1)
			second := pruneDir(t, o, "Projects/p/second__lane", 200*time.Hour, 1)
			snapshots, settles, deletes := 0, 0, 0
			o.Settle = func(interval time.Duration) {
				settles++
				if interval != 3*time.Second || snapshots != 1 {
					t.Fatalf("interval=%v snapshots=%d", interval, snapshots)
				}
				pruneExists(t, first, false)
				pruneExists(t, second, false)
				if mode == "recreated" {
					if err := os.Mkdir(first, 0700); err != nil {
						t.Fatal(err)
					}
				}
			}
			o.Snapshot = func() (map[string]bool, error) {
				snapshots++
				if snapshots == 1 {
					return nil, nil
				}
				if settles != 1 {
					t.Fatal("second snapshot did not follow settle")
				}
				switch mode {
				case "identity-less":
					return nil, errors.New("prune skipped: legacy record lacks workspace identity")
				case "live", "recreated":
					return map[string]bool{"p/first__lane": true}, nil
				default:
					return nil, nil
				}
			}
			o.Remove = func(path string) error { deletes++; return os.RemoveAll(path) }
			err := remotePrune(o)
			if snapshots != 2 || settles != 1 {
				t.Fatalf("snapshots=%d settles=%d", snapshots, settles)
			}
			switch mode {
			case "identity-less":
				if err == nil || deletes != 0 {
					t.Fatalf("err=%v deletes=%d", err, deletes)
				}
				pruneExists(t, first, true)
				pruneExists(t, second, true)
			case "live":
				if err != nil || deletes != 1 {
					t.Fatalf("err=%v deletes=%d", err, deletes)
				}
				pruneExists(t, filepath.Join(first, "data"), true)
				pruneExists(t, second, false)
			case "recreated":
				if err == nil || !strings.Contains(err.Error(), "restore notice") || deletes != 1 {
					t.Fatalf("err=%v deletes=%d", err, deletes)
				}
				entries, readErr := os.ReadDir(filepath.Join(o.Root, "Projects", "p", ".ws-prune-trash"))
				if readErr != nil || len(entries) != 1 {
					t.Fatalf("retained trash=%v err=%v", entries, readErr)
				}
				pruneExists(t, first, true)
			default:
				if err != nil || deletes != 2 {
					t.Fatalf("err=%v deletes=%d", err, deletes)
				}
				pruneExists(t, first, false)
				pruneExists(t, second, false)
			}
		})
	}
}
