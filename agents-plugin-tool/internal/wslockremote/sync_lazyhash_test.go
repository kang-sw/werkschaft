//go:build !windows

package wslockremote

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type sftpHashCounts struct {
	mu                    sync.Mutex
	local, remote, staged int
}

func observeSftpHashes(t *testing.T, local, remote string) *sftpHashCounts {
	t.Helper()
	local, err := filepath.EvalSymlinks(local)
	mustSync(t, err)
	remote, err = filepath.EvalSymlinks(remote)
	mustSync(t, err)
	c := new(sftpHashCounts)
	fileHashObserver = func(root, _ string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case root == local || strings.HasPrefix(root, local+string(os.PathSeparator)):
			c.local++
		case strings.HasPrefix(root, filepath.Join(remote, ".ws-staging")+string(os.PathSeparator)):
			c.staged++
		case root == remote || strings.HasPrefix(root, remote+string(os.PathSeparator)):
			c.remote++
		}
	}
	t.Cleanup(func() { fileHashObserver = nil })
	return c
}

func (c *sftpHashCounts) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.local, c.remote, c.staged = 0, 0, 0
}

func (c *sftpHashCounts) check(t *testing.T, local, remote int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.local != local || c.remote != remote {
		t.Fatalf("hashes local=%d remote=%d staged=%d; want local=%d remote=%d", c.local, c.remote, c.staged, local, remote)
	}
}

func setSftpTime(t *testing.T, root, name string, seconds int64) {
	t.Helper()
	stamp := time.Unix(seconds, 0)
	mustSync(t, os.Chtimes(filepath.Join(root, name), stamp, stamp))
}

func checkSftpFile(t *testing.T, root, name, body string, mtime int64, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, name)
	got, err := os.ReadFile(p)
	mustSync(t, err)
	info, err := os.Stat(p)
	mustSync(t, err)
	if string(got) != body || info.ModTime().Unix() != mtime || info.Mode().Perm() != mode {
		t.Fatalf("%s: body=%q mtime=%d mode=%o; want %q %d %o", name, got, info.ModTime().Unix(), info.Mode().Perm(), body, mtime, mode)
	}
}

func TestSftpLazyHashIncremental(t *testing.T) {
	for _, lazy := range []bool{true, false} {
		name := "legacy"
		if lazy {
			name = "lazy"
		}
		t.Run(name, func(t *testing.T) {
			_, log := fakeSyncClients(t)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "file", "body")
			counts := observeSftpHashes(t, local, remote)
			f := newSyncFixture(t, remote)
			p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}}
			if lazy {
				p.Hello.Features = []string{FeatureSyncLazyHash}
			}
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			takeClientCalls(t, log)
			counts.reset()
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			remoteHashes := 0
			if !lazy {
				remoteHashes = 1
			}
			counts.check(t, 0, remoteHashes)
			if calls := takeClientCalls(t, log); len(calls) != 0 {
				t.Fatal(calls)
			}
		})
	}
}

func TestSftpLazyHashChangedMtimeAndMetadata(t *testing.T) {
	_, log := fakeSyncClients(t)
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "old")
	counts := observeSftpHashes(t, local, remote)
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Hello: Control{Features: []string{FeatureSyncLazyHash}}}
	push := func(uploads, localHashes, remoteHashes int) {
		t.Helper()
		counts.reset()
		mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
		counts.check(t, localHashes, remoteHashes)
		if calls := takeClientCalls(t, log); len(calls) != uploads {
			t.Fatalf("uploads=%v want=%d", calls, uploads)
		}
	}
	push(1, 0, 0)
	putSync(t, local, "file", "new")
	setSftpTime(t, local, "file", 1700000010)
	push(1, 1, 1) // Reuse the candidate hash for the individual upload.
	checkSftpFile(t, remote, "file", "new", 1700000010, 0755)
	setSftpTime(t, local, "file", 1700000020)
	mustSync(t, os.Chmod(filepath.Join(local, "file"), 0640))
	push(0, 1, 1)
	checkSftpFile(t, remote, "file", "new", 1700000020, 0640)
	push(0, 0, 0)
	mustSync(t, os.Chmod(filepath.Join(local, "file"), 0600))
	push(0, 0, 0)
	checkSftpFile(t, remote, "file", "new", 1700000020, 0600)
	putSync(t, local, "file", "different size")
	push(1, 1, 0) // Only the upload integrity hash; no remote comparison hash.
}

func TestSftpRacyTimestampGuard(t *testing.T) {
	for _, secondRacy := range []bool{true, false} {
		name := "second-non-racy"
		if secondRacy {
			name = "second-racy"
		}
		t.Run(name, func(t *testing.T) {
			_, log := fakeSyncClients(t)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "file", "old")
			counts := observeSftpHashes(t, local, remote)
			f := newSyncFixture(t, remote)
			scanTime := int64(1700000002) // Inclusive two-second boundary.
			p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Hello: Control{Features: []string{FeatureSyncLazyHash}}, now: func() time.Time { return time.Unix(scanTime, 0) }}
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p)) // Archive path validates the unbumped stat.
			checkSftpFile(t, remote, "file", "old", 1700000001, 0755)
			takeClientCalls(t, log)
			putSync(t, local, "file", "new") // Same size, same local second.
			if !secondRacy {
				scanTime = 1700000100
			}
			counts.reset()
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p)) // Individual staging uses the same invariant.
			counts.check(t, 1, 1)
			if calls := takeClientCalls(t, log); len(calls) != 1 {
				t.Fatal(calls)
			}
			wantTime := int64(1700000000)
			if secondRacy {
				wantTime++
			}
			checkSftpFile(t, remote, "file", "new", wantTime, 0755)
			scanTime = 1700000100
			counts.reset()
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			if secondRacy {
				counts.check(t, 1, 1)
			} else {
				counts.check(t, 0, 0)
			}
			checkSftpFile(t, remote, "file", "new", 1700000000, 0755)
			counts.reset()
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			counts.check(t, 0, 0)
			if calls := takeClientCalls(t, log); len(calls) != 0 {
				t.Fatal(calls)
			}
		})
	}
}

func TestSftpLazyHashPreservesTreeSemantics(t *testing.T) {
	_, log := fakeSyncClients(t)
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, ".gitignore", "artifact\n")
	putSync(t, local, "artifact", "included")
	putSync(t, local, "delete/me", "gone")
	makeSyncLink(t, "artifact", filepath.Join(local, "link"))
	counts := observeSftpHashes(t, local, remote)
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Hello: Control{Features: []string{FeatureSyncLazyHash}}}
	mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
	takeClientCalls(t, log)
	mustSync(t, os.RemoveAll(filepath.Join(local, "delete")))
	mustSync(t, os.Chmod(filepath.Join(local, "artifact"), 0640))
	counts.reset()
	mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
	counts.check(t, 0, 0)
	if calls := takeClientCalls(t, log); len(calls) != 0 {
		t.Fatal(calls)
	}
	checkSftpFile(t, remote, "artifact", "included", 1700000000, 0640)
	if target, err := os.Readlink(filepath.Join(remote, "link")); err != nil || target != "artifact" {
		t.Fatalf("link=%q err=%v", target, err)
	}
	if _, err := os.Stat(filepath.Join(remote, "delete")); !os.IsNotExist(err) {
		t.Fatalf("deletion: %v", err)
	}
}

func TestWriteTarBumpedValidatesOriginalStat(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "file", "body")
	info, err := os.Stat(filepath.Join(root, "file"))
	mustSync(t, err)
	e, err := describe(root, "file", info)
	mustSync(t, err)
	e.Mtime++
	var buf bytes.Buffer
	mustSync(t, writeTarBumped(context.Background(), &buf, root, []entry{e}, nil, map[string]bool{"file": true}))
	h, err := tar.NewReader(&buf).Next()
	mustSync(t, err)
	if h.ModTime.Unix() != e.Mtime {
		t.Fatal(h.ModTime)
	}
	setSftpTime(t, root, "file", 1700000001)
	if err := writeTarBumped(context.Background(), io.Discard, root, []entry{e}, nil, map[string]bool{"file": true}); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("changed source accepted: %v", err)
	}
}

func TestWriteTarBumpedToleratesDirDrift(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "dir/file", "body")
	info, err := os.Stat(filepath.Join(root, "dir"))
	mustSync(t, err)
	e, err := describe(root, "dir", info)
	mustSync(t, err)
	if e.Type != "dir" {
		t.Fatalf("type=%q want dir", e.Type)
	}
	// NTFS-style drift between the initial scan and the tar write: the
	// directory mtime moves on transient child churn and the mode drifts.
	// Neither is a conflict; only a type replacement is.
	stamp := time.Unix(e.Mtime+30, 0)
	mustSync(t, os.Chtimes(filepath.Join(root, "dir"), stamp, stamp))
	mustSync(t, os.Chmod(filepath.Join(root, "dir"), 0750))
	var buf bytes.Buffer
	mustSync(t, writeTarBumped(context.Background(), &buf, root, []entry{e}, nil, nil))
	h, err := tar.NewReader(&buf).Next()
	mustSync(t, err)
	if h.Typeflag != tar.TypeDir || h.Name != "dir" {
		t.Fatalf("header=%+v", h)
	}
}

func TestWriteTarBumpedRejectsDirTypeReplacement(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "dir/file", "body")
	info, err := os.Stat(filepath.Join(root, "dir"))
	mustSync(t, err)
	e, err := describe(root, "dir", info)
	mustSync(t, err)
	// A directory swapped for a regular file mid-sync is a real structural
	// conflict and must still fail the sync.
	mustSync(t, os.RemoveAll(filepath.Join(root, "dir")))
	putSync(t, root, "dir", "body")
	if err := writeTarBumped(context.Background(), io.Discard, root, []entry{e}, nil, nil); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("dir type replacement accepted: %v", err)
	}
}
