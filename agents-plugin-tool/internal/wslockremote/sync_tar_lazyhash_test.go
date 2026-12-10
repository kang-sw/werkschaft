package wslockremote

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type tarHashCounts struct {
	mu            sync.Mutex
	local, remote int
}

func observeTarHashes(t *testing.T, local, remote string) *tarHashCounts {
	t.Helper()
	local, err := filepath.EvalSymlinks(local)
	mustSync(t, err)
	remote, err = filepath.EvalSymlinks(remote)
	mustSync(t, err)
	c := new(tarHashCounts)
	fileHashObserver = func(root, _ string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if root == local || strings.HasPrefix(root, local+string(os.PathSeparator)) {
			c.local++
		} else if root == remote || strings.HasPrefix(root, remote+string(os.PathSeparator)) {
			c.remote++
		}
	}
	t.Cleanup(func() { fileHashObserver = nil })
	return c
}

func (c *tarHashCounts) checkReset(t *testing.T, local, remote int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.local != local || c.remote != remote {
		t.Fatalf("hashes local=%d remote=%d; want local=%d remote=%d", c.local, c.remote, local, remote)
	}
	c.local, c.remote = 0, 0
}

func tarFileTime(t *testing.T, root, name string, seconds int64) {
	t.Helper()
	stamp := time.Unix(seconds, 0)
	mustSync(t, os.Chtimes(filepath.Join(root, filepath.FromSlash(name)), stamp, stamp))
}

func TestTarLazyHashIncremental(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "tree/file", "body")
	counts := observeTarHashes(t, local, remote)
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"tree"}, Transport: f, Hello: Control{Features: []string{FeatureSyncV2, FeatureTarLazyHash}}}
	mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
	counts.checkReset(t, 0, 0)
	f.record.take()
	mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
	counts.checkReset(t, 0, 0)
	header, manifest, _, content := tarUploadWire(t, f.record.take())
	if header.ContentCheck || len(content) != 0 || len(manifest) != 1 || manifest[0].Racy || manifest[0].Entry.Mtime != 1700000000 {
		t.Fatalf("header=%+v manifest=%+v content=%v", header, manifest, content)
	}
}

func TestTarLazyHashChangedMtimeAndMetadata(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "tree/file", "old")
	counts := observeTarHashes(t, local, remote)
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"tree"}, Transport: f, Hello: Control{Features: []string{FeatureTarLazyHash}}}
	mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
	f.record.take()
	counts.checkReset(t, 0, 0)
	// Same-size content with a different timestamp hashes exactly the candidate
	// on each side, and uploads only when the hashes differ.
	putSync(t, local, "tree/file", "new")
	tarFileTime(t, local, "tree/file", 1700000100)
	mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
	counts.checkReset(t, 1, 1)
	_, _, _, content := tarUploadWire(t, f.record.take())
	if len(content) != 1 || content["file"] != 3 {
		t.Fatal(content)
	}
	assertFetchFile(t, remote, "tree/file", "new")
	tarFileTime(t, local, "tree/file", 1700000200)
	mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
	counts.checkReset(t, 1, 1)
	_, _, _, content = tarUploadWire(t, f.record.take())
	if len(content) != 0 {
		t.Fatal("matching candidate uploaded content", content)
	}
	info, err := os.Stat(filepath.Join(remote, "tree/file"))
	mustSync(t, err)
	if info.ModTime().Unix() != 1700000200 {
		t.Fatal("metadata-only timestamp was not applied", info.ModTime())
	}
}

func TestTarLazyHashSameSecondRacyEdit(t *testing.T) {
	for _, offset := range []int64{0, -2, -3} {
		t.Run((time.Duration(offset) * time.Second).String(), func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			// Freeze scan time so both pushes occur within the same racy window.
			now := time.Unix(1800000000, 0)
			mtime := now.Unix() + offset
			putSync(t, local, "tree/file", "old")
			tarFileTime(t, local, "tree/file", mtime)
			counts := observeTarHashes(t, local, remote)
			f := newSyncFixture(t, remote)
			p := SyncPlan{LocalRoot: local, Dirs: []string{"tree"}, Transport: f, Hello: Control{Features: []string{FeatureTarLazyHash}}, now: func() time.Time { return now }}
			mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
			_, manifest, _, _ := tarUploadWire(t, f.record.take())
			racy := offset >= -2
			wireMtime := mtime
			if racy {
				wireMtime++
			}
			if manifest[0].Racy != racy || manifest[0].Entry.Mtime != wireMtime {
				t.Fatalf("entry=%+v racy=%v timestamp=%d", manifest[0], racy, wireMtime)
			}
			counts.checkReset(t, 0, 0)
			// Preserve size and original local mtime while editing content.
			putSync(t, local, "tree/file", "new")
			tarFileTime(t, local, "tree/file", mtime)
			mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
			wantHashes := 0
			body := "old"
			if racy {
				wantHashes, body = 1, "new"
			}
			counts.checkReset(t, wantHashes, wantHashes)
			assertFetchFile(t, remote, "tree/file", body)
			info, err := os.Stat(filepath.Join(remote, "tree/file"))
			mustSync(t, err)
			if info.ModTime().Unix() != wireMtime {
				t.Fatalf("remote timestamp=%d want %d", info.ModTime().Unix(), wireMtime)
			}
			// Matching racy candidates still hash but carry metadata only.
			if racy {
				f.record.take()
				mustSync(t, muxSyncDriver(SyncDriverTar).Push(f.ctx, p))
				counts.checkReset(t, 1, 1)
				_, _, _, content := tarUploadWire(t, f.record.take())
				if len(content) != 0 {
					t.Fatal(content)
				}
			}
		})
	}
}

type tarSftpFallbackDriver struct{}

func (tarSftpFallbackDriver) Name() string { return SyncDriverSftp }
func (tarSftpFallbackDriver) Push(context.Context, SyncPlan) error {
	return &sftpFallbackError{errors.New("safe pre-mutation fallback")}
}

func TestTarLazyHashContentCheckCompatibility(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "old worker", true: "sftp fallback"}[fallback], func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "tree/file", "new")
			putSync(t, remote, "tree/file", "old")
			now := time.Unix(1800000000, 0)
			tarFileTime(t, local, "tree/file", now.Unix())
			tarFileTime(t, remote, "tree/file", now.Unix())
			counts := observeTarHashes(t, local, remote)
			f := newSyncFixture(t, remote)
			features := []string{FeatureSyncV2}
			drivers := []SyncDriver{muxSyncDriver(SyncDriverTar)}
			if fallback {
				features = append(features, FeatureTarLazyHash)
				drivers = append([]SyncDriver{tarSftpFallbackDriver{}}, drivers...)
			}
			p := SyncPlan{LocalRoot: local, Dirs: []string{"tree"}, Transport: f, Hello: Control{Features: features}, now: func() time.Time { return now }}
			mustSync(t, PushSyncDrivers(f.ctx, drivers, p))
			counts.checkReset(t, 1, 1)
			header, manifest, _, _ := tarUploadWire(t, f.record.take())
			if !header.ContentCheck || manifest[0].Racy || manifest[0].Entry.Mtime != now.Unix() {
				t.Fatalf("header=%+v manifest=%+v", header, manifest)
			}
			assertFetchFile(t, remote, "tree/file", "new")
		})
	}
}

func TestTarLazyHashSourceRestatUsesOriginalMtime(t *testing.T) {
	local := t.TempDir()
	putSync(t, local, "file", "old")
	info, err := os.Stat(filepath.Join(local, "file"))
	mustSync(t, err)
	e, err := describe(local, "file", info)
	mustSync(t, err)
	e.Mtime++
	// The bumped wire entry accepts its unadjusted source, then rejects a
	// later source timestamp change rather than treating the bump as local.
	mustSync(t, writeTarBumped(context.Background(), io.Discard, local, []entry{e}, nil, map[string]bool{"file": true}))
	tarFileTime(t, local, "file", e.Mtime)
	err = writeTarBumped(context.Background(), io.Discard, local, []entry{e}, nil, map[string]bool{"file": true})
	if err == nil || !strings.Contains(err.Error(), "source changed during sync") {
		t.Fatalf("changed source accepted: %v", err)
	}
}
