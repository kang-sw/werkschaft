package wswhiteboard

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type migrationFileStamp struct {
	Hash    [32]byte
	Size    int64
	Mode    fs.FileMode
	ModTime time.Time
}

func migrationTreeSnapshot(t *testing.T, dir string) map[string]migrationFileStamp {
	t.Helper()
	out := map[string]migrationFileStamp{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		stamp := migrationFileStamp{Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime()}
		if fi.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			stamp.Hash = sha256.Sum256(data)
		}
		out[rel] = stamp
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func migrationFixture(t *testing.T) (*State, []MockupBundle) {
	t.Helper()
	root := t.TempDir()
	writeMockupFixture(t, root, "mock/card", map[string][]byte{
		"index.html": []byte("<!DOCTYPE html><html><body>Migration</body></html>"),
		"card.css":   []byte("body{color:blue}"),
	})
	state := boardDBFixture()
	out, probs := Apply(state, `<wb:topic name="UI"><wb:panel name="card" recap="Migration" src="mock/card/index.html"/></wb:topic>`,
		Env{Now: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), SourceRoot: root})
	if len(probs) != 0 || len(out.MockupBundles) != 1 {
		t.Fatalf("mockup fixture = %+v, %d bundles", probs, len(out.MockupBundles))
	}
	return state, out.MockupBundles
}

func assertMigratedBoard(t *testing.T, cache string, want *State, bundles []MockupBundle) {
	t.Helper()
	board, err := OpenBoardDB(cache, nil, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	if got := board.State(); !reflect.DeepEqual(got, want) {
		t.Fatalf("migrated state\ngot %s\nwant %s", folderJSON(got), folderJSON(want))
	}
	for _, bundle := range bundles {
		got, ok, err := board.ReadMockupBundle(bundle.EntryID)
		if err != nil || !ok || got.SHA256 != bundle.SHA256 || !bytes.Equal(got.Zip, bundle.Zip) {
			t.Fatalf("migrated bundle %s = %+v, %v, %v", bundle.EntryID, got, ok, err)
		}
	}
	if has, err := boardHasSentinel(cache); err != nil || !has {
		t.Fatalf("cache sentinel = %v, %v", has, err)
	}
	for _, name := range []string{"meta.json", "committed.json", "_mockups", "_rev", "t1", ".lock", "index.html"} {
		if exists(filepath.Join(cache, name)) {
			t.Errorf("cache retained legacy clutter %s", name)
		}
	}
}

func assertMigrationUnchanged(t *testing.T, dir string, before map[string]migrationFileStamp) {
	t.Helper()
	if after := migrationTreeSnapshot(t, dir); !reflect.DeepEqual(after, before) {
		t.Fatalf("legacy source changed:\nbefore %+v\nafter %+v", before, after)
	}
}

func migrationIncarnationKeys() map[any]bool {
	out := map[any]bool{}
	boardIncarnations.Range(func(key, _ any) bool { out[key] = true; return true })
	return out
}

func TestBoardDBMigrateSQLiteWALReadOnly(t *testing.T) {
	for _, sentinel := range []bool{false, true} {
		t.Run(map[bool]string{false: "without-sentinel", true: "with-sentinel"}[sentinel], func(t *testing.T) {
			legacy, cache := filepath.Join(t.TempDir(), "legacy"), filepath.Join(t.TempDir(), "abc")
			state, bundles := migrationFixture(t)
			board, err := CreateBoardDBWithBundles(legacy, state, bundles, BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer board.Close()
			board.mu.Lock()
			board.checkpointTimer.Stop()
			board.mu.Unlock()
			if _, err := board.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Fatal(err)
			}
			if err := board.Update(func(st *State) error {
				st.Topics[0].Body = "WAL-only update"
				st.Items[0].Title = "WAL-only item"
				st.Seq++
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			board.mu.Lock()
			board.checkpointTimer.Stop()
			board.mu.Unlock()
			if !sentinel {
				if err := os.Remove(filepath.Join(legacy, "pending.json")); err != nil {
					t.Fatal(err)
				}
			}
			fi, err := os.Stat(filepath.Join(legacy, boardDBName+"-wal"))
			if err != nil || fi.Size() <= 32 {
				t.Fatalf("fixture has no WAL frames: %v, %v", fi, err)
			}
			before, incarnations := migrationTreeSnapshot(t, legacy), migrationIncarnationKeys()
			migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{
				Fault: func(stage string) error {
					if !strings.HasPrefix(stage, "migrate-") {
						t.Errorf("unrelated fault invoked: %s", stage)
					}
					return nil
				},
				OnLoadArchive: func(string) { t.Error("staged load evicted live board") },
				OnMockupPrune: func(string) { t.Error("staged load pruned mockups") },
			})
			if err != nil || !migrated {
				t.Fatalf("migration = %v, %v", migrated, err)
			}
			assertMigrationUnchanged(t, legacy, before)
			if got := migrationIncarnationKeys(); !reflect.DeepEqual(got, incarnations) {
				t.Fatalf("migration published staging incarnations: %+v -> %+v", incarnations, got)
			}
			assertMigratedBoard(t, cache, board.State(), bundles)
			assertMigrationUnchanged(t, legacy, before)
			if migrated, err := MigrateLegacyBoardDir(filepath.Join(legacy, boardDBName, "not-a-dir"), cache, BoardDBOptions{}); err != nil || migrated {
				t.Fatalf("existing-cache case consulted source: %v, %v", migrated, err)
			}
		})
	}
}

func TestBoardDBMigrateFolderReadOnly(t *testing.T) {
	for _, uncommitted := range []bool{false, true} {
		t.Run(map[bool]string{false: "folder", true: "uncommitted-db"}[uncommitted], func(t *testing.T) {
			legacy, cache := filepath.Join(t.TempDir(), "legacy"), filepath.Join(t.TempDir(), "abc")
			state, bundles := migrationFixture(t)
			want := makeLegacyBoard(t, legacy, state)
			for _, b := range bundles {
				path := filepath.Join(legacy, "_mockups", b.EntryID+".zip")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, b.Zip, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if uncommitted {
				board, err := openBoardDBHandle(legacy, BoardDBOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if err := board.db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if has, err := boardHasSentinel(legacy); err != nil || has {
				t.Fatalf("fixture sentinel = %v, %v", has, err)
			}
			before, incarnations := migrationTreeSnapshot(t, legacy), migrationIncarnationKeys()
			migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{})
			if err != nil || !migrated {
				t.Fatalf("migration = %v, %v", migrated, err)
			}
			assertMigrationUnchanged(t, legacy, before)
			if got := migrationIncarnationKeys(); !reflect.DeepEqual(got, incarnations) {
				t.Fatal("migration published staging incarnation")
			}
			assertMigratedBoard(t, cache, want, bundles)
		})
	}
}

func TestBoardDBMigrateCrashSafeRetry(t *testing.T) {
	for _, stage := range []string{"migrate-before-rename", "migrate-crash-before-rename"} {
		t.Run(stage, func(t *testing.T) {
			legacy, cache := filepath.Join(t.TempDir(), "legacy"), filepath.Join(t.TempDir(), "abc")
			want := makeLegacyBoard(t, legacy, boardDBFixture())
			before := migrationTreeSnapshot(t, legacy)
			stopped := errors.New("migration interrupted")
			var observed int
			opts := BoardDBOptions{
				Observe: func(event string) {
					if event == "migrate-before-rename" {
						observed++
					}
				},
				Fault: func(event string) error {
					if event == stage {
						return stopped
					}
					return nil
				},
			}
			if migrated, err := MigrateLegacyBoardDir(legacy, cache, opts); migrated || !errors.Is(err, stopped) {
				t.Fatalf("interrupted migration = %v, %v", migrated, err)
			}
			if exists(cache) || observed != 1 {
				t.Fatalf("partial cache=%v observed=%d", exists(cache), observed)
			}
			staging, err := filepath.Glob(filepath.Join(filepath.Dir(cache), ".abc.migrate-*"))
			if err != nil {
				t.Fatal(err)
			}
			wantStaging := 0
			if stage == "migrate-crash-before-rename" {
				wantStaging = 1
			}
			if len(staging) != wantStaging {
				t.Fatalf("staging = %v, want %d", staging, wantStaging)
			}
			for _, dir := range staging {
				name := filepath.Base(dir)
				if retiredBoardID.MatchString(name) {
					t.Fatalf("staging matched retired board: %s", name)
				}
				if _, ok := backupBoardID(name); ok {
					t.Fatalf("staging matched backup: %s", name)
				}
			}
			if migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{}); err != nil || !migrated {
				t.Fatalf("retry = %v, %v", migrated, err)
			}
			staging, _ = filepath.Glob(filepath.Join(filepath.Dir(cache), ".abc.migrate-*"))
			if len(staging) != 0 {
				t.Fatalf("stale staging survived retry: %v", staging)
			}
			assertMigrationUnchanged(t, legacy, before)
			assertMigratedBoard(t, cache, want, nil)
		})
	}
}

func TestBoardDBMigrateRejectsUnsafeSources(t *testing.T) {
	for _, rel := range []string{boardDBName, "pending.json", "t1/link", "_mockups/link", "derived.html"} {
		t.Run(rel, func(t *testing.T) {
			legacy, cache := filepath.Join(t.TempDir(), "legacy"), filepath.Join(t.TempDir(), "abc")
			makeLegacyBoard(t, legacy, boardDBFixture())
			outside := t.TempDir()
			target := writeAged(t, outside, "secret", "outside secret", 0)
			link := filepath.Join(legacy, rel)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			symlinkOrSkip(t, target, link)
			before, external := migrationTreeSnapshot(t, legacy), migrationTreeSnapshot(t, outside)
			if migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{}); err == nil || migrated {
				t.Fatalf("unsafe migration = %v, %v", migrated, err)
			}
			if exists(cache) {
				t.Fatal("unsafe source created cache")
			}
			assertMigrationUnchanged(t, legacy, before)
			assertMigrationUnchanged(t, outside, external)
		})
	}
	t.Run("socket", func(t *testing.T) {
		// A Unix socket exercises non-symlink special files without a platform
		// syscall dependency; hosts without Unix sockets skip this subcase.
		legacy, err := os.MkdirTemp("", "wb-migrate-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(legacy)
		makeLegacyBoard(t, legacy, boardDBFixture())
		listener, err := net.Listen("unix", filepath.Join(legacy, "socket"))
		if err != nil {
			t.Skipf("Unix sockets unavailable: %v", err)
		}
		defer listener.Close()
		cache := filepath.Join(t.TempDir(), "abc")
		before := migrationTreeSnapshot(t, legacy)
		if migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{}); err == nil || migrated {
			t.Fatalf("socket migration = %v, %v", migrated, err)
		}
		assertMigrationUnchanged(t, legacy, before)
		if exists(cache) {
			t.Fatal("socket source created cache")
		}
	})
	t.Run("source-directory-symlink", func(t *testing.T) {
		outside, legacy, cache := t.TempDir(), filepath.Join(t.TempDir(), "link"), filepath.Join(t.TempDir(), "abc")
		makeLegacyBoard(t, outside, boardDBFixture())
		symlinkOrSkip(t, outside, legacy)
		before := migrationTreeSnapshot(t, outside)
		if migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{}); err == nil || migrated {
			t.Fatalf("symlink directory = %v, %v", migrated, err)
		}
		assertMigrationUnchanged(t, outside, before)
	})
}

func TestBoardDBMigrateCorruptAndUnsupported(t *testing.T) {
	for _, kind := range []string{"corrupt-db", "missing-sentinel-db", "newer-folder"} {
		t.Run(kind, func(t *testing.T) {
			legacy, cache := filepath.Join(t.TempDir(), "legacy"), filepath.Join(t.TempDir(), "abc")
			makeLegacyBoard(t, legacy, boardDBFixture())
			switch kind {
			case "corrupt-db":
				if err := os.WriteFile(filepath.Join(legacy, boardDBName), []byte("not sqlite"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "missing-sentinel-db":
				if err := os.WriteFile(filepath.Join(legacy, "pending.json"), []byte(`{"schema_version":3}`), 0o644); err != nil {
					t.Fatal(err)
				}
			case "newer-folder":
				if err := os.WriteFile(filepath.Join(legacy, "pending.json"), []byte(`{"schema_version":99}`), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before := migrationTreeSnapshot(t, legacy)
			if migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{}); err == nil || migrated {
				t.Fatalf("%s migration = %v, %v", kind, migrated, err)
			}
			if exists(cache) {
				t.Fatal("invalid source created cache")
			}
			staging, _ := filepath.Glob(filepath.Join(filepath.Dir(cache), ".abc.migrate-*"))
			if len(staging) != 0 {
				t.Fatalf("invalid source left staging %v", staging)
			}
			assertMigrationUnchanged(t, legacy, before)
		})
	}
}

func TestBoardDBMigrateMissingAndNonBoard(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "abc")
	for _, legacy := range []string{filepath.Join(t.TempDir(), "absent"), t.TempDir()} {
		if migrated, err := MigrateLegacyBoardDir(legacy, cache, BoardDBOptions{}); err != nil || migrated {
			t.Fatalf("non-board migration = %v, %v", migrated, err)
		}
		if exists(cache) {
			t.Fatal("non-board created cache")
		}
	}
	for _, dirs := range [][2]string{{"", cache}, {t.TempDir(), ""}} {
		if _, err := MigrateLegacyBoardDir(dirs[0], dirs[1], BoardDBOptions{}); err == nil {
			t.Fatal("empty path accepted")
		}
	}
}
