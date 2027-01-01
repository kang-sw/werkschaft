//go:build darwin || linux

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// A local helper retains the marker's inherited open-file description after
// the native parent closes its copy. The spare fd 3 models the workspace claim.
func init() {
	if len(os.Args) != 2 || os.Args[1] != "shared-cache-inherited-fixture" {
		return
	}
	marker := os.NewFile(4, "inherited-cache-marker")
	if _, err := marker.Stat(); err != nil {
		os.Exit(91)
	}
	fmt.Fprintln(os.Stdout, "ready")
	var command [1]byte
	if _, err := io.ReadFull(os.Stdin, command[:]); err != nil {
		os.Exit(92)
	}
	if err := marker.Close(); err != nil {
		os.Exit(93)
	}
	fmt.Fprintln(os.Stdout, "released")
	os.Exit(0)
}

func TestSharedCacheInheritedMarkerLease(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	reader, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Release()
	claim, err := os.Create(filepath.Join(o.Root, "claim-placeholder"))
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Close()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "shared-cache-inherited-fixture")
	cmd.ExtraFiles = []*os.File{claim}
	remoteSharedCacheInherit(cmd, []*remoteSharedCacheLease{reader})
	if len(cmd.ExtraFiles) != 2 || cmd.ExtraFiles[1] != reader.marker {
		t.Fatal("cache lease did not follow workspace claim")
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	joined := false
	defer func() {
		if !joined {
			cancel()
			_ = cmd.Wait()
		}
		_ = input.Close()
		_ = output.Close()
	}()
	report := bufio.NewReader(output)
	if line, err := report.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("child readiness=%q %v", line, err)
	}
	if err := reader.Release(); err != nil {
		t.Fatal(err)
	}
	sharedCacheBusy(t, o, root)
	if _, err := input.Write([]byte("r")); err != nil {
		t.Fatal(err)
	}
	if line, err := report.ReadString('\n'); err != nil || line != "released\n" {
		t.Fatalf("child release=%q %v", line, err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	joined = true
	sharedCacheTrimLease(t, o, root)
}

func TestSharedCacheUnixNoFollowAndOwnership(t *testing.T) {
	for _, kind := range []string{"root_link", "ancestor_link", "marker_link", "marker_directory", "marker_fifo", "root_writable", "marker_writable"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			root := sharedCacheEnroll(t, o, "cache")
			target := root
			marker := filepath.Join(root, remoteSharedCacheMarker)
			switch kind {
			case "root_link":
				target = filepath.Join(o.Root, "alias")
				mustSymlink(t, root, target)
			case "ancestor_link":
				parent := filepath.Join(o.Root, "alias")
				mustSymlink(t, root, parent)
				target = filepath.Join(parent, "nested")
				if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
					t.Fatal(err)
				}
			case "marker_link":
				saved := filepath.Join(o.Root, "original-marker")
				if err := os.Rename(marker, saved); err != nil {
					t.Fatal(err)
				}
				mustSymlink(t, saved, marker)
			case "marker_directory":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(marker, 0700); err != nil {
					t.Fatal(err)
				}
			case "marker_fifo":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
				if err := unix.Mkfifo(marker, 0600); err != nil {
					t.Fatal(err)
				}
			case "root_writable":
				if err := os.Chmod(root, 0777); err != nil {
					t.Fatal(err)
				}
			case "marker_writable":
				if err := os.Chmod(marker, 0666); err != nil {
					t.Fatal(err)
				}
			}
			lease, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, target, false, false)
			if lease != nil {
				_ = lease.Release()
				t.Fatal("unsafe root/marker admitted")
			}
			if err == nil {
				t.Fatal("unsafe root/marker not diagnosed")
			}
		})
	}
}

func TestSharedCacheSwappedIdentity(t *testing.T) {
	for _, kind := range []string{"marker", "root", "ancestor"} {
		t.Run(kind, func(t *testing.T) {
			o := pruneFixture(t)
			parent := filepath.Join(o.Root, "parent")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			root := sharedCacheEnroll(t, o, "parent/cache")
			data := sharedCacheData(t, o, root, "data", 8, 0)
			lease, err := acquireRemoteSharedCacheTrim(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, root)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release()
			_, id, err := remotePruneLstatIdentity(data)
			if err != nil {
				t.Fatal(err)
			}
			path := root
			if kind == "marker" {
				path = filepath.Join(root, remoteSharedCacheMarker)
			}
			if kind == "ancestor" {
				path = parent
			}
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if kind == "marker" {
				controllerPut(t, path, remoteSharedCacheMarkerText)
			} else {
				controllerPut(t, filepath.Join(root, remoteSharedCacheMarker), remoteSharedCacheMarkerText)
				sharedCacheData(t, o, root, "data", 8, 0)
			}
			if err := lease.Recheck(); err == nil {
				t.Fatal("replacement retained removal permission")
			}
			if err := lease.CheckRemoval(data, id); err == nil {
				t.Fatal("replacement candidate authorized")
			}
			if err := lease.Release(); err == nil {
				t.Fatal("identity failure missing on release")
			}
			if lease.dir != nil || lease.marker != nil {
				t.Fatal("failed release leaked held handles")
			}
			pruneExists(t, data, true)
		})
	}
}

func TestSharedCacheScanDirectoryReplacementAndSymlink(t *testing.T) {
	o := pruneFixture(t)
	root := sharedCacheEnroll(t, o, "cache")
	data := sharedCacheData(t, o, root, "nested/data", 8, 0)
	lease := sharedCacheTrimLease(t, o, root)
	scanRoot := &remoteSharedCacheScanDir{remoteSharedCacheIdentity{root, lease.ancestry[0].id}, nil}
	scan := remoteSharedCacheScan{}
	if err := scan.walk(scanRoot, 0); err != nil {
		t.Fatal(err)
	}
	if len(scan.files) != 1 {
		t.Fatalf("files=%+v", scan.files)
	}
	candidate := scan.files[0]
	dir := filepath.Dir(data)
	if err := os.Rename(dir, dir+".saved"); err != nil {
		t.Fatal(err)
	}
	sharedCacheData(t, o, root, "nested/data", 8, 0)
	if err := candidate.parent.recheck(); err == nil {
		t.Fatal("replacement directory retained scan identity")
	}
	if err := lease.CheckRemoval(data, candidate.id); err == nil {
		t.Fatal("replacement leaf retained scanned identity")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, dir+".saved", dir)
	if err := lease.CheckRemoval(data, candidate.id); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("symlink ancestry: %v", err)
	}
	pruneExists(t, filepath.Join(dir+".saved", "data"), true)
}
