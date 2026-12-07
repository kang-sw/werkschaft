package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Dispatch before TestMain parses test flags: rsync appends native bridge argv.
// Keep this fixture in its own file rather than growing the shared test entry.
func init() {
	if len(os.Args) > 1 && os.Args[1] == "lock-bridge" {
		os.Exit(lockBridgeMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
}

type spikeNoiseWriter struct {
	io.Writer
	once sync.Once
}

func (w *spikeNoiseWriter) Write(p []byte) (int, error) {
	var noiseErr error
	w.once.Do(func() { _, noiseErr = io.WriteString(w.Writer, "login banner\r\nprofile echo\r\n") })
	if noiseErr != nil {
		return 0, noiseErr
	}
	return w.Writer.Write(p)
}
func spikeResult[T any](t *testing.T, label string, c <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	select {
	case v := <-c:
		return v
	case <-timer.C:
		t.Fatalf("waiting for %s", label)
		var zero T
		return zero
	}
}

func TestRsyncBridgeSpike(t *testing.T) {
	rsync, err := exec.LookPath("rsync")
	if err != nil {
		t.Skip("rsync is not on PATH (expected on stock Windows)")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancel()
	a, b := net.Pipe()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	controller := wslockremote.NewConn(a, a, nonce, wslockremote.ConnOptions{})
	worker := wslockremote.NewConn(b, &spikeNoiseWriter{Writer: b}, nonce, wslockremote.ConnOptions{})
	defer controller.Close()
	defer worker.Close()
	if err := controller.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	remote := t.TempDir()
	workerDone := make(chan struct{})
	servers := make(chan error, 8)
	var jobs sync.WaitGroup
	go func() {
		defer close(workerDone)
		for msg := range worker.Controls() {
			if msg.Type != wslockremote.ControlOpen {
				continue
			}
			ch := worker.Channel(msg.Channel)
			parsed, err := wslockremote.ValidateRsyncServerArgv(msg.Argv)
			if err != nil {
				ch.Reset(err.Error())
				servers <- err
				continue
			}
			jobs.Add(1)
			go func() {
				defer jobs.Done()
				args := []string{"--server"}
				if parsed.Sender {
					args = append(args, "--sender")
				}
				args = append(args, parsed.Options...)
				args = append(args, ".", "tree/")
				cmd := exec.CommandContext(ctx, rsync, args...)
				cmd.Dir = remote
				var stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = ch, &stderr
				input, err := cmd.StdinPipe()
				if err == nil {
					err = cmd.Start()
				}
				if err != nil {
					ch.Reset(err.Error())
					servers <- err
					return
				}
				if err := worker.SendControl(wslockremote.Control{Type: wslockremote.ControlOpened, Channel: msg.Channel}); err != nil {
					ch.Reset(err.Error())
				}
				copied := make(chan struct{})
				go func() { defer close(copied); _, _ = io.Copy(input, ch); _ = input.Close() }()
				err = cmd.Wait()
				_ = ch.CloseWrite()
				<-copied
				if err != nil {
					err = fmt.Errorf("rsync server: %w: %s", err, stderr.String())
				}
				servers <- err
			}()
		}
	}()
	defer func() {
		cancel()
		_ = controller.Close()
		_ = worker.Close()
		wstestutil.WaitSignal(t, "worker dispatcher stopped", workerDone)
		joined := make(chan struct{})
		go func() { jobs.Wait(); close(joined) }()
		wstestutil.WaitSignal(t, "server jobs joined", joined)
	}()
	if err := worker.SendControl(wslockremote.Control{Type: wslockremote.ControlHello, Version: wslockremote.ProtocolVersion}); err != nil {
		t.Fatal(err)
	}
	hello := spikeResult(t, "hello", controller.Controls())
	if hello.Type != wslockremote.ControlHello || !strings.Contains(string(controller.Noise()), "profile echo") {
		t.Fatalf("hello=%+v noise=%q", hello, controller.Noise())
	}
	localRoot := t.TempDir()
	src, dst := filepath.Join(localRoot, "src"), filepath.Join(localRoot, "dst")
	for _, p := range []string{src, dst} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	transfer := func(pull bool) {
		t.Helper()
		transferCtx, cancelTransfer := context.WithCancel(ctx)
		defer cancelTransfer()
		l, err := wslockremote.ListenBridge()
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		shell := fmt.Sprintf("%q lock-bridge --socket %q --token %q", self, l.Socket(), l.Token())
		args := []string{"-a", "-e", shell}
		if pull {
			args = append(args, "wslock:tree/", "./dst/")
		} else {
			args = append(args, "--delete", "./src/", "wslock:tree/")
		}
		cmd := exec.CommandContext(transferCtx, rsync, args...)
		cmd.Dir = localRoot
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		// Kill by this process handle only if the fixture fails before Wait.
		waited := false
		defer func() {
			if !waited {
				_ = cmd.Process.Kill()
				<-exited
			}
		}()
		type acceptance struct {
			argv []string
			c    net.Conn
			err  error
		}
		accepted := make(chan acceptance, 1)
		go func() { argv, c, err := l.Accept(transferCtx); accepted <- acceptance{argv, c, err} }()
		var got acceptance
		select {
		case got = <-accepted:
		case err := <-exited:
			waited = true
			cancelTransfer()
			got = <-accepted
			if got.c != nil {
				_ = got.c.Close()
			}
			t.Fatalf("rsync exited before bridge: %v\n%s", err, &output)
		}
		if got.err != nil {
			t.Fatal(got.err)
		}
		argv, local := got.argv, got.c
		defer local.Close()
		t.Logf("observed rsync remote-shell argv: %q", argv)
		if len(argv) < 2 || argv[0] != "wslock" {
			t.Fatalf("unexpected shell argv %q", argv)
		}
		id := controller.NextChannel()
		ch := controller.Channel(id)
		if err := controller.SendControl(wslockremote.Control{Type: wslockremote.ControlOpen, Channel: id, Kind: "rsync", Argv: argv[1:]}); err != nil {
			t.Fatal(err)
		}
		opened := spikeResult(t, "opened", controller.Controls())
		if opened.Type != wslockremote.ControlOpened || opened.Channel != id {
			t.Fatalf("opened=%+v", opened)
		}
		inputDone := make(chan error, 1)
		outputDone := make(chan error, 1)
		go func() {
			_, err := io.Copy(ch, local)
			closeErr := ch.CloseWrite()
			if err == nil {
				err = closeErr
			}
			inputDone <- err
		}()
		go func() {
			_, err := io.Copy(local, ch)
			_ = local.(interface{ CloseWrite() error }).CloseWrite()
			outputDone <- err
		}()
		err = <-exited
		waited = true
		if err != nil {
			t.Fatalf("rsync client: %v\n%s", err, &output)
		}
		if err := spikeResult(t, "bridge input", inputDone); err != nil {
			t.Fatal(err)
		}
		if err := spikeResult(t, "bridge output", outputDone); err != nil {
			t.Fatal(err)
		}
		if err := spikeResult(t, "server exit", servers); err != nil {
			t.Fatal(err)
		}
	}
	put(src, "edit", "old")
	put(src, "delete", "obsolete")
	transfer(false)
	put(src, "edit", "new content with changed size")
	put(src, "add", strings.Repeat("payload", 100000))
	if err := os.Remove(filepath.Join(src, "delete")); err != nil {
		t.Fatal(err)
	}
	transfer(false)
	for _, dir := range []string{filepath.Join(remote, "tree")} {
		for _, name := range []string{"edit", "add"} {
			want, _ := os.ReadFile(filepath.Join(src, name))
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !bytes.Equal(want, got) {
				t.Fatalf("push %s: %v, match=%v", name, err, bytes.Equal(want, got))
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "delete")); !os.IsNotExist(err) {
			t.Fatalf("delete was not applied: %v", err)
		}
	}
	transfer(true)
	for _, name := range []string{"edit", "add"} {
		want, _ := os.ReadFile(filepath.Join(src, name))
		got, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || !bytes.Equal(want, got) {
			t.Fatalf("pull %s: %v, match=%v", name, err, bytes.Equal(want, got))
		}
	}
}
