package main

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type syncTestOpener struct {
	conn   *wslockremote.Conn
	errors <-chan error
}

func (o syncTestOpener) Open(ctx context.Context, kind string, argv []string, p string) (*wslockremote.Channel, error) {
	id := o.conn.NextChannel()
	ch := o.conn.Channel(id)
	if err := o.conn.SendControl(wslockremote.Control{Type: wslockremote.ControlOpen, Channel: id, Kind: kind, Argv: argv, Path: p}); err != nil {
		return nil, err
	}
	select {
	case m := <-o.conn.Controls():
		if m.Type != wslockremote.ControlOpened || m.Channel != id {
			return nil, fmt.Errorf("unexpected opened %+v", m)
		}
		return ch, nil
	case err := <-o.errors:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func syncTestConn(t *testing.T, ctx context.Context, root string) (syncTestOpener, <-chan wslockremote.Control) {
	t.Helper()
	a, b := net.Pipe()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	controller := wslockremote.NewConn(a, a, nonce, wslockremote.ConnOptions{})
	worker := wslockremote.NewConn(b, b, nonce, wslockremote.ConnOptions{})
	if err := controller.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	errors := make(chan error, 16)
	observed := make(chan wslockremote.Control, 64)
	done := make(chan struct{})
	var jobs sync.WaitGroup
	go func() {
		defer close(done)
		for req := range worker.Controls() {
			if req.Type != wslockremote.ControlOpen {
				continue
			}
			observed <- req
			jobs.Add(1)
			go func(req wslockremote.Control) {
				defer jobs.Done()
				if err := (wslockremote.Workspace{Root: root, Excludes: []string{"*.o", "node_modules/", "/anchored/"}}).ServeOpen(ctx, worker.Channel(req.Channel), req); err != nil {
					errors <- err
				}
			}(req)
		}
	}()
	t.Cleanup(func() {
		_ = controller.Close()
		_ = worker.Close()
		wstestutil.WaitSignal(t, "sync router stopped", done)
		joined := make(chan struct{})
		go func() { jobs.Wait(); close(joined) }()
		wstestutil.WaitSignal(t, "sync jobs joined", joined)
	})
	return syncTestOpener{controller, errors}, observed
}

func syncTestPut(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(p, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}
func syncTestStampDirs(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			stamp := time.Unix(1700000010, 0)
			return os.Chtimes(p, stamp, stamp)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func syncSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		i, err := d.Info()
		if err != nil {
			return err
		}
		mode := i.Mode().Perm()
		if runtime.GOOS == "windows" {
			mode = 0
		} // Windows has no Unix exec bit.
		switch {
		case i.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			out[rel] = "link:" + filepath.ToSlash(target)
		case i.IsDir():
			out[rel] = fmt.Sprintf("dir:%o:%d", mode, i.ModTime().Unix())
		default:
			body, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[rel] = fmt.Sprintf("file:%o:%d:%s", mode, i.ModTime().Unix(), body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSyncRsyncTarParityOneConn(t *testing.T) {
	rsync := wslockremote.LookRsync()
	if rsync == "" {
		t.Skip("rsync is absent; real rsync parity cannot run (tar tests still run)")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 3*time.Minute))
	defer cancel()
	local, remote := t.TempDir(), t.TempDir()
	op, observed := syncTestConn(t, ctx, remote)
	for _, transport := range []string{"tar", "rsync"} {
		prefix := transport + "/tree/"
		for name, body := range map[string]string{"edit": "old", "delete": "gone", "nested/tool": "#!/bin/sh\n", "local.o": "ignored", "node_modules/local": "ignored", "anchored/local": "ignored"} {
			syncTestPut(t, local, prefix+name, body)
		}
		if err := os.MkdirAll(filepath.Join(local, transport, "tree", "empty"), 0755); err != nil {
			t.Fatal(err)
		}
		// This test's rsync server runs on the controller OS. MSYS2/Cygwin rsync
		// cannot create a symlink before its target exists, so Windows remote
		// workers never advertise rsync; Windows covers the controller side only.
		if runtime.GOOS != "windows" {
			if err := os.Symlink("nested/tool", filepath.Join(local, transport, "tree", "link")); err != nil {
				t.Fatalf("fixture requires symlink support: %v", err)
			}
		}
		for name, body := range map[string]string{"node_modules/remote": "cache", "remote.o": "cache", "anchored/remote": "cache"} {
			syncTestPut(t, remote, prefix+name, body)
		}
		syncTestStampDirs(t, filepath.Join(local, transport, "tree"))
		syncTestStampDirs(t, filepath.Join(remote, transport, "tree"))
	}
	syncBoth := func() {
		t.Helper()
		for _, transport := range []string{"tar", "rsync"} {
			if err := wslockremote.PushSync(ctx, op, wslockremote.SyncOptions{LocalRoot: local, Dirs: []string{transport + "/tree"}, Excludes: []string{"*.o", "node_modules/", "/anchored/"}, Transport: transport, BridgeExe: self, Rsync: rsync}); err != nil {
				t.Fatal(err)
			}
			req := spikeResult(t, "transfer open", observed)
			if req.Kind == "rsync" {
				t.Logf("exclude-case server argv: %q", req.Argv)
				if _, err := wslockremote.ValidateRsyncServerArgv(req.Argv); err != nil {
					t.Fatal(err)
				}
			}
		}
		a, b := syncSnapshot(t, filepath.Join(remote, "tar/tree")), syncSnapshot(t, filepath.Join(remote, "rsync/tree"))
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("transport mismatch\ntar=%v\nrsync=%v", a, b)
		}
		for _, transport := range []string{"tar", "rsync"} {
			for _, name := range []string{"local.o", "node_modules/local", "anchored/local"} {
				if _, err := os.Lstat(filepath.Join(remote, transport, "tree", name)); !os.IsNotExist(err) {
					t.Fatalf("excluded local path sent: %s %s", transport, name)
				}
			}
		}
	}
	syncBoth()
	for _, transport := range []string{"tar", "rsync"} {
		syncTestPut(t, local, transport+"/tree/edit", "edited with different size")
		syncTestPut(t, local, transport+"/tree/add", strings.Repeat("content", 100000))
		if err := os.Remove(filepath.Join(local, transport, "tree/delete")); err != nil {
			t.Fatal(err)
		}
		syncTestStampDirs(t, filepath.Join(local, transport, "tree"))
	}
	syncBoth()
	syncBoth()
	for _, transport := range []string{"tar", "rsync"} {
		if _, err := os.Stat(filepath.Join(remote, transport, "tree/delete")); !os.IsNotExist(err) {
			t.Fatal("delete not applied")
		}
	}
}

func TestSyncRsyncTarRootRecursiveExcludes(t *testing.T) {
	rsync := wslockremote.LookRsync()
	if rsync == "" {
		t.Skip("rsync absent; tar root behavior is covered in wslockremote")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	var snapshots []map[string]string
	for _, transport := range []string{"tar", "rsync"} {
		local, remote := t.TempDir(), t.TempDir()
		for _, name := range []string{"a/b/local", "a/x/b/local", "nested/node_modules/local", "build/local", "keep"} {
			syncTestPut(t, local, name, "local")
		}
		for _, name := range []string{"a/b/remote", "a/x/b/remote", "nested/node_modules/remote", "build/remote", "obsolete"} {
			syncTestPut(t, remote, name, "remote")
		}
		syncTestStampDirs(t, local)
		syncTestStampDirs(t, remote)
		op, observed := syncTestConn(t, ctx, remote)
		opts := wslockremote.SyncOptions{LocalRoot: local, Dirs: []string{"."}, Excludes: []string{"a/**/b", "**/node_modules/", "/build/**"},
			Transport: transport, BridgeExe: self, Rsync: rsync}
		if err := wslockremote.PushSync(ctx, op, opts); err != nil {
			t.Fatal(transport, err)
		}
		req := spikeResult(t, "root sync open", observed)
		if req.Path != "." {
			t.Fatal(req)
		}
		for _, name := range []string{"a/b/remote", "a/x/b/remote", "nested/node_modules/remote", "build/remote", "keep"} {
			if _, err := os.Stat(filepath.Join(remote, name)); err != nil {
				t.Fatal(transport, name, err)
			}
		}
		for _, name := range []string{"a/b/local", "a/x/b/local", "nested/node_modules/local", "build/local", "obsolete"} {
			if _, err := os.Stat(filepath.Join(remote, name)); !os.IsNotExist(err) {
				t.Fatal(transport, name, err)
			}
		}
		snapshots = append(snapshots, syncSnapshot(t, remote))
	}
	if !reflect.DeepEqual(snapshots[0], snapshots[1]) {
		t.Fatalf("root parity\ntar=%v\nrsync=%v", snapshots[0], snapshots[1])
	}
}

// The process intentionally exits before opening a socket. Reusing the test
// binary avoids shell scripts, and completion is driven by process exit.
func init() {
	if len(os.Args) > 1 && os.Args[1] == "-a" {
		fmt.Fprintln(os.Stderr, "fixture rsync early exit")
		os.Exit(23)
	}
}
func TestSyncRsyncEarlyExitInterruptsAccept(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	syncTestPut(t, local, "tree/file", "x")
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	err = wslockremote.PushSync(ctx, nil, wslockremote.SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "rsync", BridgeExe: self, Rsync: self})
	if err == nil || !strings.Contains(err.Error(), "exit status 23") || !strings.Contains(err.Error(), "fixture rsync early exit") {
		t.Fatalf("early exit: %v", err)
	}
}
