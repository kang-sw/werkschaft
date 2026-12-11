//go:build darwin || linux

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if len(os.Args) < 3 {
		return
	}
	switch os.Args[1] {
	case "claim-orphan-parent":
		// Preserve the payload's actual fd 3, as a shell does when backgrounding
		// a descendant. os/exec requires explicit ExtraFiles in this Go fixture.
		child := exec.Command(os.Args[0], "claim-orphan-child", os.Args[2])
		child.ExtraFiles = []*os.File{os.NewFile(3, "inherited-payload-lock")}
		if child.Start() != nil {
			os.Exit(91)
		}
		os.Exit(0)
	case "claim-orphan-child":
		conn, err := net.DialTimeout("tcp", os.Args[2], 30*time.Second)
		if err != nil {
			os.Exit(92)
		}
		defer conn.Close()
		fmt.Fprintln(conn, os.Getpid())
		var b [1]byte
		if _, err := io.ReadFull(conn, b[:]); err != nil {
			os.Exit(93)
		}
		if os.NewFile(3, "inherited-payload-lock").Close() != nil {
			os.Exit(94)
		}
		_, _ = conn.Write([]byte("released\n"))
		os.Exit(0)
	}
}

func TestRemoteClaimLockRefusesSymlink(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if f, err := remoteClaimLock(link, false); err == nil {
		_ = f.Close()
		t.Fatal("followed symlink")
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != "keep" {
		t.Fatalf("target=%q err=%v", body, err)
	}
}
func TestRemoteClaimOrphanPayloadPromotesUntilRelease(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	profile := claimTestProfile(t, root)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	// No worker owns the claim: this models the surviving payload after worker
	// death, with an independent payload flock as the accepted minimum seam.
	if _, _, err := remoteLayout(s); err != nil {
		t.Fatal(err)
	}
	if _, err := remoteWorkspaceSidecar(s); err != nil {
		t.Fatal(err)
	}
	_, payload := remoteClaimPaths(s)
	orphan := claimTestLock(t, payload)
	p, request := claimTestStart(t, root, profile)
	p.send(t, request)
	state, notices := claimTestSyncing(t, p)
	claimTestMode(t, request, state, notices, remotePromotedConcurrent)
	claimPath, _ := remoteClaimPaths(s)
	free := claimTestLock(t, claimPath)
	_ = free.Close()
	claimTestBegin(t, p, request, state)
	claimTestFinish(t, p, state.WorkDir)
	pruneExists(t, state.WorkDir, false)
	_ = orphan.Close()
	claimTestFree(t, s)
	next, ns := claimTestStart(t, root, profile)
	next.send(t, ns)
	st, nn := claimTestSyncing(t, next)
	claimTestMode(t, ns, st, nn, "")
	next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	next.control(t, wslockremote.ControlExit)
	next.wait(t, 0)
	claimTestFree(t, s)
}

func TestRemoteClaimAdapterDescendantInheritsFD3(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(root, "payload.lock")
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(wstestutil.Deadline(t, 15*time.Second)); err != nil {
		t.Fatal(err)
	}
	env := append(remoteWithoutPayloadPrivateEnv(os.Environ()), remotePayloadLockEnv+"="+path)
	// Adapter returns while the grandchild stays alive on its own control socket.
	code, out, diagnostic := claimTestAdapter(t, root, root, env, os.Args[0], "claim-orphan-parent", listener.Addr().String())
	if code != 0 {
		t.Fatalf("code=%d out=%s diagnostic=%s", code, out, diagnostic)
	}
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(wstestutil.Deadline(t, 15*time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(line[:len(line)-1])
	if err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = process.Kill()
		}
		_ = process.Release()
	})
	if f, err := remoteClaimLock(path, false); !errors.Is(err, errRemoteClaimBusy) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("descendant lost inherited fd 3 flock: %v", err)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if line, err := reader.ReadString('\n'); err != nil || line != "released\n" {
		t.Fatalf("release=%q err=%v", line, err)
	}
	released = true
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatal(err)
	}
	f := claimTestLock(t, path)
	_ = f.Close()
}
