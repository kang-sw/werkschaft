package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// Capability results are bounded and keyed by absolute executable path. A
// version-only invocation parses -s without opening a transfer or touching files.
var rsyncCapabilities = struct {
	sync.Mutex
	paths map[string]bool
}{paths: make(map[string]bool)}

// RsyncSupportsProtectedArgs probes a resolved client path once per cache entry.
// Callers resolving against a job environment must pass that resolved path.
func RsyncSupportsProtectedArgs(program string) bool {
	return rsyncSupportsProtectedArgs(program, nil, "")
}

func RsyncSupportsProtectedArgsEnv(program string, env []string, dir string) bool {
	return rsyncSupportsProtectedArgs(program, append([]string{}, env...), dir)
}
func rsyncSupportsProtectedArgs(program string, env []string, dir string) bool {
	resolved, err := wsexec.LookPath(program, env)
	if err != nil {
		return false
	}
	if env != nil && !filepath.IsAbs(resolved) {
		resolved = filepath.Join(dir, resolved)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return false
	}
	key := resolved + "\x00" + dir + "\x00" + strings.Join(env, "\x00")
	rsyncCapabilities.Lock()
	defer rsyncCapabilities.Unlock()
	if supported, ok := rsyncCapabilities.paths[key]; ok {
		return supported
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, resolved, "-s", "--version"))
	cmd.Env = env
	cmd.Dir = dir
	supported := cmd.Run() == nil
	if len(rsyncCapabilities.paths) >= 16 {
		clear(rsyncCapabilities.paths)
	}
	rsyncCapabilities.paths[key] = supported
	return supported
}

// LookRsync returns only a client with the protected-argument support required
// by direct sync. Worker advertisement uses the same capability check.
func LookRsync() string {
	p, err := exec.LookPath("rsync")
	if err != nil || !RsyncSupportsProtectedArgs(p) {
		return ""
	}
	return p
}
func ChooseTransport(localRsync string, remoteHasRsync bool) string {
	if localRsync != "" && remoteHasRsync {
		return "rsync"
	}
	return "tar"
}

func pushRsync(ctx context.Context, op Opener, opts SyncOptions, effExcludes []string, source, dir string) error {
	if opts.Rsync == "" || opts.BridgeExe == "" {
		return fmt.Errorf("rsync transport needs Rsync and BridgeExe")
	}
	excludes, err := rsyncExcludes(effExcludes)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l, err := ListenBridge()
	if err != nil {
		return err
	}
	defer l.Close()
	shell := fmt.Sprintf("%q lock-bridge --socket %q --token %q", opts.BridgeExe, l.Socket(), l.Token())
	args := []string{"-a", "--delete", "-e", shell}
	for _, p := range append(reservedSyncExcludes(), excludes...) {
		args = append(args, "--exclude="+p)
	}
	// GNU rsync treats even C:/... as a remote host operand. Relative slash
	// paths work with native Unix and Windows controllers alike.
	sourceArg, targetArg := "./"+dir+"/", dir+"/"
	if dir == "." {
		sourceArg, targetArg = "./", "./"
	}
	args = append(args, sourceArg, "wslock:"+targetArg)
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, opts.Rsync, args...))
	cmd.Dir = opts.LocalRoot
	cmd.Env = opts.Env
	cmd.WaitDelay = time.Second
	var stderr diagnosticBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	type accepted struct {
		argv []string
		c    net.Conn
		err  error
	}
	accept := make(chan accepted, 1)
	go func() { argv, c, err := l.Accept(ctx); accept <- accepted{argv, c, err} }()
	var a accepted
	select {
	case a = <-accept:
	case err := <-waited:
		cancel()
		a = <-accept
		if a.c != nil {
			_ = a.c.Close()
		}
		return fmt.Errorf("rsync exited before bridge: %w: %s", errors.Join(err, errors.New("bridge not opened")), stderr.String())
	}
	if a.err != nil {
		cancel()
		err := <-waited
		return fmt.Errorf("rsync bridge: %w; client: %v: %s", a.err, err, stderr.String())
	}
	defer a.c.Close()
	if len(a.argv) < 2 || a.argv[0] != "wslock" {
		cancel()
		<-waited
		return fmt.Errorf("unexpected bridge host argv %q", a.argv)
	}
	if _, err := ValidateRsyncServerArgv(a.argv[1:]); err != nil {
		cancel()
		<-waited
		return err
	}
	ch, err := op.Open(ctx, "rsync", a.argv[1:], dir)
	if err != nil {
		cancel()
		<-waited
		return err
	}
	defer ch.abortSync(ctx)()
	defer ch.trackSync(ctx)()
	stop := context.AfterFunc(ctx, func() { _ = a.c.Close() })
	defer stop()
	sent, received := make(chan error, 1), make(chan error, 1)
	go func() { _, err := io.Copy(ch, a.c); err = errors.Join(err, ch.CloseWrite()); sent <- err }()
	go func() {
		_, err := io.Copy(a.c, ch)
		if h, ok := a.c.(interface{ CloseWrite() error }); ok {
			_ = h.CloseWrite()
		}
		received <- err
	}()
	err = <-waited
	if err != nil {
		cancel()
		ch.Reset("rsync client failed")
		_ = a.c.Close()
	}
	sendErr, receiveErr := <-sent, <-received
	if err != nil {
		return fmt.Errorf("rsync client: %w: %s", err, stderr.String())
	}
	return errors.Join(sendErr, receiveErr)
}
