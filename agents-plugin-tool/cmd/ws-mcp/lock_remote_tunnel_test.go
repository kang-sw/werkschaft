package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func tunnelTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 20*time.Second))
	t.Cleanup(cancel)
	return ctx
}
func tunnelTestListener(t *testing.T, ttl time.Duration) (tunnelAnnouncement, <-chan net.Conn, <-chan error) {
	t.Helper()
	r, w := io.Pipe()
	ctx, cancel := context.WithCancel(tunnelTestContext(t))
	t.Cleanup(cancel)
	conns := make(chan net.Conn, 1)
	errs := make(chan error, 1)
	go func() {
		conn, err := acceptLoopbackTunnel(ctx, w, ttl)
		conns <- conn
		errs <- err
		_ = w.Close()
	}()
	ann, err := readTunnelAnnouncement(r)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return ann, conns, errs
}
func tunnelTestDial(t *testing.T, ann tunnelAnnouncement, hello string) net.Conn {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(tunnelTestContext(t), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ann.ListenPort)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(wstestutil.Deadline(t, 10*time.Second))
	if _, err = io.WriteString(conn, hello); err != nil {
		t.Fatal(err)
	}
	return conn
}
func TestTunnelWorkerMuxBurst(t *testing.T) {
	ann, conns, errs := tunnelTestListener(t, defaultTunnelAcceptTTL)
	client := tunnelTestDial(t, ann, tunnelHelloPrefix+ann.Token+"\n")
	line, err := readExactLineByteByByte(client, 64)
	if err != nil || line != "OK\n" {
		t.Fatalf("hello %q: %v", line, err)
	}
	server := spikeResult(t, "authorized tunnel", conns)
	if err = spikeResult(t, "tunnel accept completion", errs); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	// Listener closes before authorization acknowledgement, independently of mux teardown.
	if second, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ann.ListenPort))); err == nil {
		second.Close()
		t.Fatal("second client accepted")
	}
	nonce, _ := wslockremote.NewNonce()
	a := wslockremote.NewConn(client, client, nonce, wslockremote.ConnOptions{})
	b := wslockremote.NewConn(server, server, nonce, wslockremote.ConnOptions{})
	_ = a.Start(context.Background())
	_ = b.Start(context.Background())
	defer a.Close()
	defer b.Close()
	echoDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(b.Channel(wslockremote.ChanStdout), b.Channel(wslockremote.ChanStdin))
		_ = b.Channel(wslockremote.ChanStdout).CloseWrite()
		echoDone <- err
	}()
	// More than 120 writes plus a large burst exercise mux credit replenishment.
	payload := bytes.Repeat([]byte("tunnel-frame-"), 1024)
	burst := bytes.Repeat([]byte{0x2d}, 2<<20)
	expected := sha256.New()
	writeDone := make(chan error, 1)
	go func() {
		for i := 0; i < 130; i++ {
			if _, err := a.Channel(wslockremote.ChanStdin).Write(payload); err != nil {
				writeDone <- err
				return
			}
		}
		_, err := a.Channel(wslockremote.ChanStdin).Write(burst)
		_ = a.Channel(wslockremote.ChanStdin).CloseWrite()
		writeDone <- err
	}()
	for i := 0; i < 130; i++ {
		expected.Write(payload)
	}
	expected.Write(burst)
	hash := sha256.New()
	if _, err := io.Copy(hash, a.Channel(wslockremote.ChanStdout)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(hash.Sum(nil), expected.Sum(nil)) {
		t.Fatal("burst digest mismatch")
	}
	if err := spikeResult(t, "mux writer", writeDone); err != nil {
		t.Fatal(err)
	}
	if err := spikeResult(t, "mux echo", echoDone); err != nil {
		t.Fatal(err)
	}
}
func TestTunnelWorkerBadAuthentication(t *testing.T) {
	ann, conns, errs := tunnelTestListener(t, defaultTunnelAcceptTTL)
	for _, hello := range []string{tunnelHelloPrefix + strings.Repeat("0", 64) + "\n", "WRONG " + ann.Token + "\n", tunnelHelloPrefix + ann.Token + "\r\n"} {
		conn := tunnelTestDial(t, ann, hello)
		var b [1]byte
		if _, err := conn.Read(b[:]); err == nil {
			t.Fatal("bad token accepted")
		}
		_ = conn.Close()
	}
	conn := tunnelTestDial(t, ann, tunnelHelloPrefix+ann.Token+"\n")
	if line, err := readExactLineByteByByte(conn, 64); err != nil || line != "OK\n" {
		t.Fatalf("%q %v", line, err)
	}
	server := spikeResult(t, "valid client accepted", conns)
	server.Close()
	if err := spikeResult(t, "accept completion", errs); err != nil {
		t.Fatal(err)
	}
}
func TestTunnelWorkerAcceptExpiryAndAuthLimit(t *testing.T) {
	for _, limit := range []bool{false, true} {
		t.Run(strconv.FormatBool(limit), func(t *testing.T) {
			ttl := defaultTunnelAcceptTTL
			// This exercises the production idle deadline, not a scheduler-speed assertion.
			if !limit {
				ttl = 150 * time.Millisecond
			}
			ann, conns, errs := tunnelTestListener(t, ttl)
			if limit {
				for i := 0; i < maxTunnelAuthFailures; i++ {
					conn := tunnelTestDial(t, ann, "bad\n")
					_, _ = io.Copy(io.Discard, conn)
					conn.Close()
				}
			}
			if err := spikeResult(t, "closed tunnel listener", errs); err == nil {
				t.Fatal("missing rejection")
			}
			if conn := spikeResult(t, "failed accept", conns); conn != nil {
				conn.Close()
				t.Fatal("unexpected connection")
			}
			if conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", ann.ListenPort)); err == nil {
				conn.Close()
				t.Fatal("listener leaked")
			}
		})
	}
}
func TestTunnelWorkerInvalidTTL(t *testing.T) {
	nonce, _ := wslockremote.NewNonce()
	for _, ttl := range []string{"0s", "-1s", "10m"} {
		var err bytes.Buffer
		code := lockRemoteWorkerMain([]string{"--nonce", nonce.String(), "--listen-loopback", "--accept-ttl", ttl}, strings.NewReader(""), io.Discard, &err)
		if code != 2 || !strings.Contains(err.String(), "invalid remote worker arguments") {
			t.Fatalf("%s: %d %s", ttl, code, err.String())
		}
	}
}
func TestTunnelExactLinePreservesMuxBytes(t *testing.T) {
	r := strings.NewReader("OK\nmux")
	line, err := readExactLineByteByByte(r, 64)
	rest, _ := io.ReadAll(r)
	if line != "OK\n" || err != nil || string(rest) != "mux" {
		t.Fatalf("%q %q %v", line, rest, err)
	}
}

// This self-exec fixture accepts real SSH argv but forwards only local TCP.
// Every helper process is an owned child reaped by the production session.
func init() {
	if os.Getenv("LOCK_TUNNEL_FAKE") != "1" || len(os.Args) < 2 || os.Args[1] != "-n" {
		return
	}
	args := os.Args[1:]
	if log := os.Getenv("LOCK_TUNNEL_ARGV"); log != "" {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(90)
		}
		b, _ := json.Marshal(args)
		fmt.Fprintln(f, string(b))
		f.Close()
	}
	if len(args) > 1 && args[1] == "-N" {
		count := 0
		if path := os.Getenv("LOCK_TUNNEL_FORWARDS"); path != "" {
			b, _ := os.ReadFile(path)
			count = len(bytes.Fields(b))
			f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				os.Exit(91)
			}
			fmt.Fprintln(f, "forward")
			f.Close()
		}
		mode := os.Getenv("LOCK_TUNNEL_FORWARD_FAIL")
		if mode == "permission" {
			fmt.Fprintln(os.Stderr, "Permission denied")
			os.Exit(255)
		}
		if mode == "bind" && count == 0 {
			fmt.Fprintln(os.Stderr, "bind [127.0.0.1]: Address already in use")
			os.Exit(255)
		}
		spec := ""
		for i, a := range args {
			if a == "-L" && i+1 < len(args) {
				spec = args[i+1]
			}
		}
		fields := strings.Split(spec, ":")
		if len(fields) != 4 {
			os.Exit(92)
		}
		ln, err := net.Listen("tcp", fields[0]+":"+fields[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "Address already in use")
			os.Exit(255)
		}
		for {
			conn, err := ln.Accept()
			if err != nil {
				os.Exit(0)
			}
			go func() {
				remote, err := net.Dial("tcp", fields[2]+":"+fields[3])
				if err != nil {
					conn.Close()
					return
				}
				defer conn.Close()
				defer remote.Close()
				done := make(chan struct{})
				go func() { _, _ = io.Copy(remote, conn); remote.Close(); close(done) }()
				_, _ = io.Copy(conn, remote)
				conn.Close()
				<-done
			}()
		}
	}
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 5 {
		os.Exit(93)
	}
	args = args[4:] // -- host binary lock-remote-worker
	if os.Getenv("LOCK_TUNNEL_OLD") == "1" {
		fmt.Fprintln(os.Stderr, "flag provided but not defined: -listen-loopback")
		os.Exit(2)
	}
	if os.Getenv("LOCK_TUNNEL_MOTD") == "1" {
		fmt.Fprintln(os.Stdout, "Welcome\nAuthorized access only")
	}
	args = append(args, "--lock-root", os.Getenv("LOCK_CONTROLLER_ROOT"), "--profile-file", os.Getenv("LOCK_CONTROLLER_PROFILE"))
	os.Exit(lockRemoteWorkerMain(args, os.Stdin, os.Stdout, os.Stderr))
}
func tunnelFixture(t *testing.T) *controllerFixture {
	t.Helper()
	f := newControllerFixture(t)
	f.opts.Env = append(f.opts.Env, "LOCK_TUNNEL_FAKE=1", "LOCK_TUNNEL_MOTD=1")
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, ControlTransport: "tunnel", SyncDriver: "tar"}})
	return f
}
func TestLockRemoteTunnelControllerAndInspect(t *testing.T) {
	f := tunnelFixture(t)
	log := filepath.Join(wstestutil.CanonicalTempDir(t), "argv")
	f.opts.Env = append(f.opts.Env, "LOCK_TUNNEL_ARGV="+log)
	controllerPut(t, filepath.Join(f.work, "tree", "input"), "input")
	f.opts.Remote.Sync = []string{"tree"}
	f.opts.Payload = []string{f.self, "remote-fixture", "exit", "0"}
	a := f.start(t, f.opts, lockRemoteControllerDeps{})
	a.wait(t, 0)
	p := wslockremote.Profile{Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, ControlTransport: "tunnel"}
	opts := f.opts
	opts.Remote.Binary = f.self
	raw, miss, err := attemptRemoteInspect(tunnelTestContext(t), p, opts, wslockremote.Control{Type: wslockremote.ControlSnapshot})
	if err != nil || miss || !json.Valid(raw) {
		t.Fatalf("%s miss=%v err=%v", raw, miss, err)
	}
	b, err := os.ReadFile(log)
	if err != nil || !bytes.Contains(b, []byte("--listen-loopback")) || !bytes.Contains(b, []byte("ExitOnForwardFailure=yes")) || !bytes.Contains(b, []byte("\"-n\"")) {
		t.Fatalf("argv %s: %v", b, err)
	}
}
func TestLockRemoteTunnelDialRetries(t *testing.T) {
	for _, mode := range []string{"ready", "bind", "permission", "old"} {
		t.Run(mode, func(t *testing.T) {
			f := tunnelFixture(t)
			counter := filepath.Join(wstestutil.CanonicalTempDir(t), "forwards")
			env := append(f.opts.Env, "LOCK_TUNNEL_FORWARDS="+counter)
			if mode == "bind" || mode == "permission" {
				env = append(env, "LOCK_TUNNEL_FORWARD_FAIL="+mode)
			}
			if mode == "old" {
				env = append(env, "LOCK_TUNNEL_OLD=1")
			}
			nonce, _ := wslockremote.NewNonce()
			var calls atomic.Int32
			var reserved []int
			sess, miss, err := dialLockRemoteWorker(tunnelTestContext(t), remoteWorkerDialRequest{
				Profile: wslockremote.Profile{Host: "host", RemoteBinPath: f.self, ControlTransport: "tunnel"}, Binary: f.self, SSHProgram: f.self, Env: env, Nonce: nonce, KeepaliveSec: 60, KillOnClose: true,
				ReserveLocalPort: func() (int, error) {
					p, e := reserveTunnelPort()
					reserved = append(reserved, p)
					return p, e
				},
				DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
					if calls.Add(1) <= 2 && mode == "ready" {
						return nil, errors.New("fixture not ready")
					}
					return (&net.Dialer{}).DialContext(ctx, network, address)
				},
			})
			if mode == "permission" || mode == "old" {
				if err == nil || miss {
					if sess != nil {
						sess.Close()
					}
					t.Fatalf("miss=%v err=%v", miss, err)
				}
				if mode == "old" && !strings.Contains(err.Error(), "upgrade remote_bin_path") {
					t.Fatal(err)
				}
				if mode == "permission" {
					b, _ := os.ReadFile(counter)
					if len(bytes.Fields(b)) != 1 {
						t.Fatalf("unexpected forward retries: %s", b)
					}
				}
				return
			}
			if err != nil || miss {
				t.Fatalf("miss=%v err=%v", miss, err)
			}
			defer sess.Close()
			if mode == "ready" && calls.Load() < 3 {
				t.Fatal("readiness injection not exercised")
			}
			if mode == "bind" && (len(reserved) != 2 || reserved[0] == reserved[1]) {
				t.Fatalf("ports %v", reserved)
			}
			worker, forward := sess.worker, sess.forward
			sess.Close()
			sess.Close()
			wstestutil.WaitSignal(t, "worker reaped", worker.waited)
			wstestutil.WaitSignal(t, "forwarder reaped", forward.waited)
			wstestutil.WaitSignal(t, "worker stderr joined", worker.warnings)
			wstestutil.WaitSignal(t, "worker stdout joined", sess.outDrain)
			wstestutil.WaitSignal(t, "forward stdout joined", sess.forwardDrain)
		})
	}
}
func TestTunnelTransportSelectionAndSSHArgs(t *testing.T) {
	for _, tc := range []struct{ hint, cached, explicit, want string }{
		{"windows", "", "", "tunnel"}, {"", "windows", "", "tunnel"}, {"windows", "", "stdio", "stdio"}, {"linux", "", "", "stdio"},
	} {
		p := wslockremote.Profile{Host: "host", OSHint: tc.hint, ControlTransport: tc.explicit}
		if got := p.EffectiveControlTransport(tc.cached); got != tc.want {
			t.Fatalf("%+v: %s", tc, got)
		}
	}
	p := wslockremote.Profile{Host: "host", User: "user", Port: 2222, IdentityFile: "identity", KeepaliveSec: 5}
	args := strings.Join(buildTunnelForwardArgs(p, 1234, 5678), " ")
	for _, want := range []string{"-n -N -T", "ExitOnForwardFailure=yes", "ServerAliveInterval=1", "-p 2222", "-i identity", "-l user", "-L 127.0.0.1:1234:127.0.0.1:5678 -- host"} {
		if !strings.Contains(args, want) {
			t.Fatalf("%s lacks %s", args, want)
		}
	}
}
