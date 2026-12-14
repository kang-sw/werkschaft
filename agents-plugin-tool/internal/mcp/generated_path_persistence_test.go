package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type durablePathFixture struct {
	t     *testing.T
	dir   string
	now   time.Time
	store *wsmeta.Store
	g     generatedPathWrites
}

func newDurablePathFixture(t *testing.T) *durablePathFixture {
	t.Helper()
	f := &durablePathFixture{t: t, dir: t.TempDir(), now: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)}
	f.open()
	t.Cleanup(func() {
		f.drop()
		if err := f.store.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}
func (f *durablePathFixture) open() {
	f.t.Helper()
	s, err := wsmeta.Open(f.dir, wsmeta.Options{Now: func() time.Time { return f.now }})
	if err != nil {
		f.t.Fatal(err)
	}
	f.store = s
	f.g = generatedPathWrites{tokens: s, fds: &generatedPathFDCache{}}
}
func (f *durablePathFixture) drop() {
	f.g.fds.mu.Lock()
	defer f.g.fds.mu.Unlock()
	for key := range f.g.fds.entries {
		f.g.fds.dropLocked(key)
	}
}
func (f *durablePathFixture) restart() {
	f.t.Helper()
	f.drop()
	if err := f.store.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
}
func (f *durablePathFixture) artifact(name string) wsstate.GeneratedPath {
	f.t.Helper()
	path := filepath.Join(f.dir, "review-paths", name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		f.t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return wsstate.GeneratedPath{Path: path, Kind: "review", Created: info}
}
func (f *durablePathFixture) grant(session string, p wsstate.GeneratedPath) {
	f.t.Helper()
	if err := f.g.grant(session, []wsstate.GeneratedPath{p}); err != nil {
		f.t.Fatal(err)
	}
}
func assertDurableContents(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatalf("read %s = %q, %v; want %q", path, b, err, want)
	}
}
func TestGeneratedPathDurableRestartWrite(t *testing.T) {
	f := newDurablePathFixture(t)
	p := f.artifact("restart")
	f.grant("owner", p)
	f.restart()
	if err := f.g.write("other", p.Path, "wrong"); err == nil {
		t.Fatal("other session wrote")
	}
	if err := f.g.write("owner", p.Path, "restored"); err != nil {
		t.Fatal(err)
	}
	f.restart()
	if err := f.g.write("owner", p.Path, "twice"); err == nil || !strings.Contains(err.Error(), "already consumed") {
		t.Fatalf("second write: %v", err)
	}
	assertDurableContents(t, p.Path, "restored")
}
func TestGeneratedPathDurableRestartReplacement(t *testing.T) {
	for _, mode := range []string{"rename", "leaf symlink", "parent symlink"} {
		t.Run(mode, func(t *testing.T) {
			f := newDurablePathFixture(t)
			p := f.artifact("target")
			f.grant("owner", p)
			f.restart()
			victim := filepath.Join(f.dir, "victim")
			if mode == "parent symlink" {
				victim = filepath.Join(f.dir, "elsewhere", "target")
				if err := os.MkdirAll(filepath.Dir(victim), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(victim, []byte("victim"), 0600); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "rename":
				if err := os.Rename(victim, p.Path); err != nil {
					t.Fatal(err)
				}
				victim = p.Path
			case "leaf symlink":
				if err := os.Remove(p.Path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(victim, p.Path); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			case "parent symlink":
				if err := os.Rename(filepath.Dir(p.Path), filepath.Join(f.dir, "saved")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(victim), filepath.Dir(p.Path)); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			if err := f.g.write("owner", p.Path, "damage"); err == nil {
				t.Fatal("replacement accepted")
			}
			assertDurableContents(t, victim, "victim")
			if err := f.g.write("owner", p.Path, "retry"); err == nil || !strings.Contains(err.Error(), "already consumed") {
				t.Fatalf("failed attempt not consumed: %v", err)
			}
		})
	}
}
func TestGeneratedPathDurableParentSymlinkSameInodeRefused(t *testing.T) {
	for _, restart := range []bool{false, true} {
		name := "held"
		if restart {
			name = "restart"
		}
		t.Run(name, func(t *testing.T) {
			f := newDurablePathFixture(t)
			p := f.artifact("target")
			f.grant("owner", p)
			if restart {
				f.restart()
			}
			parent := filepath.Dir(p.Path)
			saved := filepath.Join(f.dir, "saved")
			if err := os.Rename(parent, saved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(saved, parent); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if err := f.g.write("owner", p.Path, "tampered"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Fatalf("parent symlink write = %v, want not a regular file refusal", err)
			}
			assertDurableContents(t, filepath.Join(saved, filepath.Base(p.Path)), "original")
			if err := f.g.write("owner", p.Path, "retry"); err == nil || !strings.Contains(err.Error(), "already consumed") {
				t.Fatalf("failed attempt not consumed: %v", err)
			}
		})
	}
}

// TestGeneratedPathDurableSwapAfterParentPinRefused swaps the artifact between
// parent validation and leaf access via the afterParentPinned barrier, so the
// held-descriptor and reopened paths must both detect the lost binding.
func TestGeneratedPathDurableSwapAfterParentPinRefused(t *testing.T) {
	for _, swap := range []string{"parent symlink", "leaf replace"} {
		for _, restart := range []bool{false, true} {
			name := swap + "/held"
			if restart {
				name = swap + "/restart"
			}
			t.Run(name, func(t *testing.T) {
				f := newDurablePathFixture(t)
				p := f.artifact("target")
				f.grant("owner", p)
				if restart {
					f.restart()
				}
				if !restart && holdGeneratedPathGrant {
					f.g.fds.mu.Lock()
					held := len(f.g.fds.entries)
					f.g.fds.mu.Unlock()
					if held != 1 {
						t.Fatalf("held descriptors = %d, want 1", held)
					}
				}
				parent := filepath.Dir(p.Path)
				saved := filepath.Join(f.dir, "saved")
				original := filepath.Join(saved, filepath.Base(p.Path))
				swapped, symlinkErr := false, error(nil)
				f.g.afterParentPinned = func() {
					swapped = true
					switch swap {
					case "parent symlink":
						if err := os.Rename(parent, saved); err != nil {
							t.Errorf("rename parent: %v", err)
							return
						}
						symlinkErr = os.Symlink(saved, parent)
					case "leaf replace":
						if err := os.MkdirAll(saved, 0700); err != nil {
							t.Errorf("mkdir saved: %v", err)
							return
						}
						if err := os.Rename(p.Path, original); err != nil {
							t.Errorf("rename leaf: %v", err)
							return
						}
						if err := os.WriteFile(p.Path, []byte("replacement"), 0600); err != nil {
							t.Errorf("write replacement: %v", err)
						}
					}
				}
				err := f.g.write("owner", p.Path, "tampered")
				if !swapped {
					t.Fatalf("barrier did not run; write = %v", err)
				}
				if symlinkErr != nil {
					t.Skipf("symlink unavailable: %v", symlinkErr)
				}
				if err == nil || !strings.Contains(err.Error(), "not a regular file") {
					t.Fatalf("swapped write = %v, want not a regular file refusal", err)
				}
				assertDurableContents(t, original, "original")
				if swap == "leaf replace" {
					assertDurableContents(t, p.Path, "replacement")
				}
				f.g.afterParentPinned = nil
				if err := f.g.write("owner", p.Path, "retry"); err == nil || !strings.Contains(err.Error(), "already consumed") {
					t.Fatalf("failed attempt not consumed: %v", err)
				}
			})
		}
	}
}
func TestGeneratedPathDurableConcurrentWrite(t *testing.T) {
	f := newDurablePathFixture(t)
	p := f.artifact("race")
	f.grant("owner", p)
	f.restart()
	const n = 12
	errs := make([]error, n)
	start, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); <-start; errs[i] = f.g.write("owner", p.Path, fmt.Sprint(i)) }(i)
	}
	go func() { wg.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "all path writers joined", done)
	winners := 0
	for i, err := range errs {
		if err == nil {
			winners++
			assertDurableContents(t, p.Path, fmt.Sprint(i))
		} else if !strings.Contains(err.Error(), "already consumed") {
			t.Errorf("writer %d: %v", i, err)
		}
	}
	if winners != 1 {
		t.Fatalf("winners=%d", winners)
	}
}
func TestGeneratedPathGrantIdentityAndNonArtifacts(t *testing.T) {
	for _, index := range []uint64{0, 7} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			f := newDurablePathFixture(t)
			p := f.artifact("id")
			f.g.fileID = func(*os.File, os.FileInfo, os.FileInfo) (wsstate.FileID, error) {
				return wsstate.FileID{Volume: 0, Index: index}, nil
			}
			err := f.g.grant("owner", []wsstate.GeneratedPath{p})
			if (err == nil) != (index != 0) {
				t.Fatalf("index %d grant: %v", index, err)
			}
			if index == 0 && len(f.g.fds.entries) != 0 {
				t.Fatal("invalid identity retained FD")
			}
		})
	}
	// A nil store makes any accidental store access fail immediately.
	g := generatedPathWrites{fds: &generatedPathFDCache{}}
	if err := g.grant("owner", []wsstate.GeneratedPath{{Kind: "plan"}, {Kind: "clone"}}); err != nil {
		t.Fatal(err)
	}
}
func durableCachedFD(t *testing.T, f *durablePathFixture, session, path string) *os.File {
	t.Helper()
	f.g.fds.mu.Lock()
	defer f.g.fds.mu.Unlock()
	e := f.g.fds.entries[wsmeta.GeneratedPathKey{SessionKey: session, Path: path}]
	if e == nil {
		t.Fatal("expected held FD")
	}
	return e.Value.(generatedPathFDEntry).file
}
func assertDurableClosed(t *testing.T, file *os.File) {
	t.Helper()
	if _, err := file.Stat(); err == nil {
		t.Fatal("descriptor still open")
	}
}
func TestGeneratedPathDurableFDLifetime(t *testing.T) {
	if !holdGeneratedPathGrant {
		t.Skip("platform does not retain grant descriptors")
	}
	f := newDurablePathFixture(t)
	p := f.artifact("protected")
	f.grant("quiet", p)
	oldest := durableCachedFD(t, f, "quiet", p.Path)
	for i := 0; i < 64; i++ {
		f.grant("busy", f.artifact(fmt.Sprint(i)))
	}
	if len(f.g.fds.entries) != 64 {
		t.Fatalf("held FDs=%d", len(f.g.fds.entries))
	}
	assertDurableClosed(t, oldest)
	if err := f.g.write("quiet", p.Path, "reopened"); err != nil {
		t.Fatal(err)
	}
	assertDurableContents(t, p.Path, "reopened")
	p = f.artifact("regrant")
	f.grant("quiet", p)
	old := durableCachedFD(t, f, "quiet", p.Path)
	f.grant("quiet", p)
	assertDurableClosed(t, old)
	current := durableCachedFD(t, f, "quiet", p.Path)
	if err := f.g.write("quiet", p.Path, "consumed"); err != nil {
		t.Fatal(err)
	}
	assertDurableClosed(t, current)
	expired := f.artifact("expired")
	f.grant("quiet", expired)
	old = durableCachedFD(t, f, "quiet", expired.Path)
	f.now = f.now.Add(wsmeta.GeneratedPathGrantTTL)
	f.grant("fresh", f.artifact("fresh"))
	assertDurableClosed(t, old)
	if err := f.g.write("quiet", expired.Path, "late"); err == nil {
		t.Fatal("expired grant accepted")
	}
	assertDurableContents(t, expired.Path, "original")
}
