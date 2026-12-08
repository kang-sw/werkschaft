package wslockremote

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTarExcludedAbsoluteLinkAndStrictRejection(t *testing.T) {
	for _, excluded := range []bool{false, true} {
		root := t.TempDir()
		var archive bytes.Buffer
		tw := tar.NewWriter(&archive)
		mustSync(t, tw.WriteHeader(&tar.Header{Name: "cache", Typeflag: tar.TypeSymlink, Linkname: filepath.ToSlash(t.TempDir()), Mode: 0777}))
		mustSync(t, tw.Close())
		var excludes []string
		if excluded {
			excludes = []string{"cache/"}
		}
		for _, dry := range []bool{false, true} {
			err := processTar(context.Background(), root, bytes.NewReader(archive.Bytes()), "", nil, excludes, dry)
			if excluded && err != nil {
				t.Fatal(err)
			}
			if !excluded && err == nil {
				t.Fatal("accepted nonexcluded absolute target")
			}
		}
	}
}

func TestMetadataWritesOnlyChangedFields(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "file", "data")
	p := filepath.Join(root, "file")
	info, err := os.Stat(p)
	mustSync(t, err)
	for _, tc := range []struct {
		mode           uint32
		mtime          int64
		chmod, chtimes int
	}{
		{uint32(info.Mode().Perm()), info.ModTime().Unix(), 0, 0},
		{uint32(info.Mode().Perm()) ^ 0100, info.ModTime().Unix(), 1, 0},
		{uint32(info.Mode().Perm()), info.ModTime().Unix() + 1, 0, 1},
	} {
		chmod, chtimes := 0, 0
		mustSync(t, updateMetadata(p, tc.mode, tc.mtime, info,
			func(string, os.FileMode) error { chmod++; return nil },
			func(string, time.Time, time.Time) error { chtimes++; return nil }))
		if chmod != tc.chmod || chtimes != tc.chtimes {
			t.Fatalf("writes=(%d,%d), want=(%d,%d)", chmod, chtimes, tc.chmod, tc.chtimes)
		}
	}
}

func TestRepeatedTarSyncPreservesMatchingMetadataPrecision(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "dir/file", "body")
	stamp := time.Unix(1700000000, 123456789)
	for _, p := range []string{filepath.Join(local, "dir/file"), filepath.Join(local, "dir"), local} {
		mustSync(t, os.Chtimes(p, stamp, stamp))
	}
	f := newSyncFixture(t, remote)
	opts := SyncOptions{LocalRoot: local, Dirs: []string{"."}, Transport: "tar"}
	mustSync(t, PushSync(f.ctx, f, opts))
	paths := []string{filepath.Join(remote, "dir/file"), filepath.Join(remote, "dir"), remote}
	before := make([]time.Time, len(paths))
	for i, p := range paths {
		mustSync(t, os.Chtimes(p, stamp, stamp))
		info, err := os.Stat(p)
		mustSync(t, err)
		before[i] = info.ModTime()
	}
	mustSync(t, PushSync(f.ctx, f, opts))
	for i, p := range paths {
		info, err := os.Stat(p)
		mustSync(t, err)
		if !info.ModTime().Equal(before[i]) {
			t.Fatalf("unchanged metadata rewritten: %s", p)
		}
	}
}

func TestDirectoryExcludesDistinguishLinkTargets(t *testing.T) {
	for _, kind := range []string{"directory", "file", "dangling"} {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			target := outside
			if kind != "directory" {
				target = filepath.Join(outside, "target")
				if kind == "file" {
					mustSync(t, os.WriteFile(target, []byte("keep"), 0600))
				}
			}
			makeSyncLink(t, target, filepath.Join(root, "node_modules"))
			excludes := []string{"node_modules/"}
			_, err := scanTree(context.Background(), root, excludes, true)
			if kind == "directory" {
				mustSync(t, err)
				mustSync(t, removeEntry(root, "node_modules", excludes))
				if _, err := os.Lstat(filepath.Join(root, "node_modules")); err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("directory exclude accepted absolute file/dangling link")
			}
		})
	}
}

func TestPlannedDirectoryStillRejectsExistingSymlinkChild(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	mustSync(t, os.Mkdir(filepath.Join(root, "dir"), 0755))
	makeSyncLink(t, outside, filepath.Join(root, "dir", "escape"))
	_, _, err := checkArchiveParentsDryRun(root, "dir/escape/file", map[string]bool{"dir": true})
	if err == nil {
		t.Fatal("planned existing directory hid symlink child")
	}
}

func TestPreflightPlannedFileReplacementHasNoTarget(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "dir", "file")
	_, info, err := checkArchiveParentsDryRun(root, "dir/nested/file", map[string]bool{"dir": true, "dir/nested": true})
	mustSync(t, err)
	if info != nil {
		t.Fatal("replacement descendant already exists")
	}
}

func TestSftpIncomingManifestFiltersOnlyExcludedDirectoryLinks(t *testing.T) {
	for _, kind := range []string{"directory", "file", "dangling"} {
		for _, exclude := range []bool{false, true} {
			t.Run(kind+map[bool]string{false: "/included", true: "/excluded"}[exclude], func(t *testing.T) {
				root, outside := t.TempDir(), t.TempDir()
				target := outside
				if kind != "directory" {
					target = filepath.Join(outside, "target")
					if kind == "file" {
						mustSync(t, os.WriteFile(target, []byte("keep"), 0600))
					}
				}
				var wire bytes.Buffer
				// Older senders can include this absolute link in either the
				// desired or needed manifest. Filtering must precede validation.
				link := entry{Path: "node_modules", Type: "link", Link: filepath.ToSlash(target)}
				file := entry{Path: "keep", Type: "file", Mode: 0600}
				mustSync(t, writeMessage(&wire, syncMessage{Entry: &link}))
				mustSync(t, writeMessage(&wire, syncMessage{Entry: &file}))
				mustSync(t, writeMessage(&wire, syncMessage{Done: true}))
				var excludes []string
				if exclude {
					excludes = []string{"node_modules/"}
				}
				got, end, err := readSftpEntries(&wire, root, excludes, SymlinkPreserve)
				if kind == "directory" && exclude {
					mustSync(t, err)
					if len(got) != 1 || *got[0].Entry != file || !end.Done {
						t.Fatalf("manifest=%v end=%+v", got, end)
					}
				} else if err == nil {
					t.Fatal("accepted nonexcluded absolute link")
				}
			})
		}
	}
}
