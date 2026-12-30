//go:build unix

package wsfspipe

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeVFSSpecialFiles(t *testing.T) {
	for _, mode := range []string{"fifo", "linked_fifo", "device"} {
		t.Run(mode, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			path := filepath.Join(dir, "fifo")
			if err := unix.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "linked_fifo":
				link := filepath.Join(dir, "link")
				pipeTestSymlink(t, path, link)
				path = link
			case "device":
				path = os.DevNull
			}
			var code string
			var opened int
			i := pipeTestInvocation(t, dir, &pipeTestGuard{opened: func(f *os.File, info fs.FileInfo) (string, error) {
				opened++
				return f.Name(), nil
			}}, func(reason string) { code = reason })
			before := opened
			if _, err := i.vfs.Open(path); !errors.Is(err, errSpecialFile) {
				t.Fatalf("special file open: %v", err)
			}
			if opened != before {
				t.Fatal("opened special file before refusing")
			}
			if result := i.finish(0); result.ExitCode == 0 || code != reasonSpecialFile {
				t.Fatalf("special failure: %+v %q", result, code)
			}
		})
	}
}

func TestPipeVFSUnixNonblockingOpen(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	// Directly exercise the race defense for a FIFO swapped after pre-stat.
	f, err := openReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Mode()&fs.ModeNamedPipe == 0 {
		t.Fatalf("nonblocking FIFO fixture: %v %v", info, err)
	}
}

func TestPipeVFSUnixTrailingBackslashCwd(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "ending\\")
	sibling := filepath.Join(root, "ending")
	for _, path := range []string{dir, sibling} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pipeTestFile(t, dir, "data", "correct")
	pipeTestFile(t, sibling, "data", "wrong sibling")
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, nil)
	r, err := i.vfs.Open("data")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "correct" {
		t.Fatalf("literal backslash cwd resolved elsewhere: %q %v", data, err)
	}
}

func TestPipeVFSOpenedHandleLivesThroughCancellation(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "data", "hello")
	g := &pipeTestGuard{}
	i := pipeTestInvocation(t, dir, g, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	g.opened = func(f *os.File, info fs.FileInfo) (string, error) {
		fd := int(f.Fd())
		close(entered)
		<-release
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			t.Errorf("guard fd closed during callback: %v", err)
		}
		i.mu.Lock()
		count := i.openCount
		i.mu.Unlock()
		if count != 1 {
			t.Errorf("guard handle slot released during callback: %d", count)
		}
		return f.Name(), nil
	}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = i.vfs.Stat("data") }()
	wstestutil.WaitSignal(t, "opened callback entered", entered)
	i.cancel()
	wstestutil.Wait(t, "watchdog observed cancellation", func() (bool, string) {
		i.mu.Lock()
		defer i.mu.Unlock()
		return i.failed, "waiting for sticky cancellation"
	})
	unblock()
	wstestutil.WaitSignal(t, "opened callback joined", done)
	wstestutil.WaitSignal(t, "cancellation closed verified handles", i.joined)
	i.mu.Lock()
	count := i.openCount
	i.mu.Unlock()
	if count != 0 {
		t.Fatalf("retained handle slots: %d", count)
	}
}
