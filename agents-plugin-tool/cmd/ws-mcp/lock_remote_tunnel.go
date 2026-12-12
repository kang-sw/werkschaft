package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

const (
	defaultTunnelAcceptTTL   = 30 * time.Second
	maxTunnelAcceptTTL       = 5 * time.Minute
	tunnelHelloPrefix        = "WS-LOCK-TUNNEL-V1 "
	maxTunnelAuthFailures    = 16
	maxTunnelBannerLines     = 16
	maxTunnelLineBytes       = 4096
	maxTunnelForwardAttempts = 8
)

type tunnelAnnouncement struct {
	ListenPort int    `json:"listen_port"`
	Token      string `json:"token"`
	TTLSec     int    `json:"ttl_sec"`
}

// Reading only through the newline leaves pipelined mux bytes in the socket.
func readExactLineByteByByte(r io.Reader, maxBytes int) (string, error) {
	line := make([]byte, 0, maxBytes)
	var b [1]byte
	for len(line) < maxBytes {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return string(line), err
		}
		line = append(line, b[0])
		if b[0] == '\n' {
			return string(line), nil
		}
	}
	return string(line), errors.New("tunnel line exceeds limit")
}
func acceptLoopbackTunnel(ctx context.Context, stdout io.Writer, acceptTTL time.Duration) (net.Conn, error) {
	if acceptTTL <= 0 || acceptTTL > maxTunnelAcceptTTL {
		return nil, errors.New("invalid tunnel accept TTL")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	var tokenBytes [32]byte
	if _, err = rand.Read(tokenBytes[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(tokenBytes[:])
	deadline := time.Now().Add(acceptTTL)
	if err = ln.(*net.TCPListener).SetDeadline(deadline); err != nil {
		return nil, err
	}
	ann := tunnelAnnouncement{ln.Addr().(*net.TCPAddr).Port, token, int((acceptTTL + time.Second - 1) / time.Second)}
	if err = json.NewEncoder(stdout).Encode(ann); err != nil {
		return nil, err
	}
	if f, ok := stdout.(interface{ Flush() error }); ok {
		if err = f.Flush(); err != nil {
			return nil, err
		}
	}
	for failures := 0; failures < maxTunnelAuthFailures; failures++ {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("tunnel accept: %w", ctx.Err())
			}
			return nil, fmt.Errorf("tunnel accept: %w", err)
		}
		_ = conn.SetDeadline(deadline)
		// Cancellation must also unblock a client stalled midway through its token.
		stopConn := context.AfterFunc(ctx, func() { _ = conn.Close() })
		line, err := readExactLineByteByByte(conn, 256)
		stopConn()
		got := strings.TrimSuffix(line, "\n")
		if err != nil || !strings.HasPrefix(got, tunnelHelloPrefix) || subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(got, tunnelHelloPrefix)), []byte(token)) != 1 {
			_ = conn.Close()
			continue
		}
		_ = ln.Close()
		if _, err = io.WriteString(conn, "OK\n"); err != nil {
			_ = conn.Close()
			return nil, err
		}
		if err = conn.SetDeadline(time.Time{}); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	}
	return nil, errors.New("tunnel authentication failure limit reached")
}
func formatTunnelAcceptTTL(ttl time.Duration) string { return ttl.String() }

func buildLockRemoteWorkerSSHArgs(p wslockremote.Profile, detectedOS string, tunnel bool, bin string, workerArgs ...string) []string {
	// SSHArgs passes flags directly to exec.Command, with -- before Host;
	// Profile.validate validates host, user and identity_file before launch.
	remoteCmd := append([]string{bin}, workerArgs...)
	if detectedOS == "windows" || p.OSHint == "windows" {
		remoteCmd = formatWindowsRemoteCommand(bin, workerArgs...)
	}
	args := p.SSHArgs(remoteCmd...)
	if tunnel {
		args = append([]string{"-n"}, args...)
	}
	return args
}
func buildTunnelForwardArgs(p wslockremote.Profile, localPort, remotePort int) []string {
	interval := int(p.Keepalive()/time.Second) / 3
	if interval < 1 {
		interval = 1
	}
	args := []string{"-n", "-N", "-T", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes", "-o", fmt.Sprintf("ServerAliveInterval=%d", interval), "-o", "ServerAliveCountMax=3"}
	if p.Port != 0 {
		args = append(args, "-p", strconv.Itoa(p.Port))
	}
	if p.IdentityFile != "" {
		args = append(args, "-i", p.IdentityFile)
	}
	if p.User != "" {
		args = append(args, "-l", p.User)
	}
	return append(args, "-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", localPort, remotePort), "--", p.Host)
}

type remoteWorkerDialRequest struct {
	Force                          *lockForce
	Dir                            string
	Profile                        wslockremote.Profile
	DetectedOS, Binary, SSHProgram string
	Env                            []string
	Nonce                          wslockremote.Nonce
	KeepaliveSec                   int
	ConnOptions                    wslockremote.ConnOptions
	Stderr                         io.Writer
	OnWorkerStart                  func(*exec.Cmd)
	KillOnClose                    bool
	AcceptTTL                      time.Duration
	ReserveLocalPort               func() (int, error)
	DialContext                    func(context.Context, string, string) (net.Conn, error)
}
type remoteWorkerSession struct {
	Conn         *wslockremote.Conn
	worker       *tunnelProcess
	forward      *tunnelProcess
	outDrain     chan struct{}
	forwardDrain chan struct{}
	once         sync.Once
	killOnClose  bool
}

// forceStop interrupts transports without joining: the controller still owns
// Close and all waiter joins. This keeps holder KILL independent of remote
// keepalive and graceful cancel deadlines.
func (s *remoteWorkerSession) forceStop() {
	if s.Conn != nil {
		_ = s.Conn.Close()
	}
	s.forward.forceStop()
	s.worker.forceStop()
}
func (p *tunnelProcess) forceStop() {
	if p == nil {
		return
	}
	if p.input != nil {
		_ = p.input.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	if p.output != nil {
		_ = p.output.Close()
	}
	if p.warningsPipe != nil {
		_ = p.warningsPipe.Close()
	}
}

func (s *remoteWorkerSession) SSHFailed() bool { return s.worker.failed.Load() }
func (s *remoteWorkerSession) Close() {
	s.once.Do(func() {
		if s.Conn != nil {
			_ = s.Conn.Close()
		}
		if s.forward != nil {
			s.forward.close(true)
			if s.forwardDrain != nil {
				<-s.forwardDrain
			}
		}
		s.worker.close(s.killOnClose)
		if s.outDrain != nil {
			joinTunnelDrain(s.outDrain, s.worker.output)
		}
	})
}

// Each process owns its pipes. Wait never closes readers ahead of final frames.
type tunnelProcess struct {
	cmd                         *exec.Cmd
	output, input, warningsPipe *os.File
	waited, warnings            chan struct{}
	failed                      atomic.Bool
	waitErr                     error // published by closing waited
	sample                      tunnelSample
}
type tunnelSample struct {
	mu   sync.Mutex
	text string
}

func (b *tunnelSample) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if remaining := 8192 - len(b.text); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		b.text += string(p)
	}
	return n, nil
}
func (b *tunnelSample) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.text }
func startTunnelProcess(cmd *exec.Cmd, stdin bool, stderr io.Writer) (*tunnelProcess, error) {
	p := &tunnelProcess{cmd: cmd, waited: make(chan struct{}), warnings: make(chan struct{})}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return nil, err
	}
	p.output, p.warningsPipe = outR, errR
	var inR *os.File
	if stdin {
		inR, p.input, err = os.Pipe()
		if err != nil {
			outR.Close()
			outW.Close()
			errR.Close()
			errW.Close()
			return nil, err
		}
		cmd.Stdin = inR
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	err = cmd.Start()
	outW.Close()
	errW.Close()
	if inR != nil {
		inR.Close()
	}
	if err != nil {
		outR.Close()
		errR.Close()
		if p.input != nil {
			p.input.Close()
		}
		return nil, err
	}
	if stderr == nil {
		stderr = io.Discard
	}
	go func() {
		defer close(p.warnings)
		// A fixed buffer forwards diagnostics without unbounded banner allocation.
		_, _ = io.Copy(io.MultiWriter(&p.sample, stderr), errR)
	}()
	go func() {
		p.waitErr = cmd.Wait()
		p.failed.Store(p.waitErr != nil)
		close(p.waited)
	}()
	return p, nil
}
func joinTunnelDrain(done <-chan struct{}, pipe *os.File) {
	timer := time.NewTimer(lockDrainTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		_ = pipe.Close()
		<-done
	}
}
func (p *tunnelProcess) close(kill bool) {
	if p.input != nil {
		_ = p.input.Close()
	}
	if kill {
		_ = p.cmd.Process.Kill()
	}
	timer := time.NewTimer(lockDrainTimeout)
	defer timer.Stop()
	select {
	case <-p.waited:
	case <-timer.C:
		_ = p.cmd.Process.Kill()
		<-p.waited
	}
	joinTunnelDrain(p.warnings, p.warningsPipe)
	_ = p.warningsPipe.Close()
	_ = p.output.Close()
}
func reserveTunnelPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	return port, ln.Close()
}
func isTunnelForwardBindFailure(s string) bool {
	s = strings.ToLower(s)
	for _, text := range []string{"address already in use", "cannot listen to port", "could not request local forwarding", "port forwarding failed", "bind ["} {
		if strings.Contains(s, text) {
			return true
		}
	}
	return false
}
func tunnelExited(p *tunnelProcess) bool {
	select {
	case <-p.waited:
		return true
	default:
		return false
	}
}
func readTunnelAnnouncement(r io.Reader) (tunnelAnnouncement, error) {
	var ann tunnelAnnouncement
	for banners := 0; ; {
		line, err := readExactLineByteByByte(r, maxTunnelLineBytes)
		if err != nil {
			return ann, fmt.Errorf("read tunnel announcement: %w", err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "{") {
			banners++
			if banners > maxTunnelBannerLines {
				return ann, errors.New("too many tunnel login banner lines")
			}
			continue
		}
		// Never include untrusted announcement bytes in diagnostics: they contain a token.
		if json.Unmarshal([]byte(line), &ann) != nil {
			return ann, errors.New("invalid tunnel announcement JSON")
		}
		token, err := hex.DecodeString(ann.Token)
		if ann.ListenPort < 1 || ann.ListenPort > 65535 || len(ann.Token) != 64 || len(token) != 32 || err != nil || ann.TTLSec <= 0 {
			return ann, errors.New("invalid tunnel announcement fields")
		}
		return ann, nil
	}
}
func dialLockRemoteWorker(ctx context.Context, req remoteWorkerDialRequest) (_ *remoteWorkerSession, miss bool, err error) {
	rt := lockRuntime{Env: req.Env, Dir: req.Dir}
	if rt.Env == nil || rt.Dir == "" {
		// Legacy direct dial callers inherit process context; embedded callers
		// always pass a complete (possibly empty) env and absolute directory.
		process := processLockRuntime()
		if rt.Env == nil {
			rt.Env = process.Env
		}
		if rt.Dir == "" {
			rt.Dir = process.Dir
		}
	}
	ssh := req.SSHProgram
	if ssh == "" {
		ssh = "ssh"
	}
	tunnel := req.Profile.EffectiveControlTransport(req.DetectedOS) == wslockremote.ControlTransportTunnel
	ttl := req.AcceptTTL
	if ttl == 0 {
		ttl = defaultTunnelAcceptTTL
	}
	if ttl <= 0 || ttl > maxTunnelAcceptTTL {
		return nil, false, errors.New("invalid tunnel accept TTL")
	}
	args := []string{"lock-remote-worker", "--nonce", req.Nonce.String(), "--keepalive", strconv.Itoa(req.KeepaliveSec)}
	if tunnel {
		args = append(args, "--listen-loopback", "--accept-ttl", formatTunnelAcceptTTL(ttl))
	}
	// The session owns SSH lifetime: cancellation must send protocol stop and
	// finish fetch/release before closing SSH, as with the former exec.Command.
	cmd := rt.command(context.WithoutCancel(ctx), ssh, buildLockRemoteWorkerSSHArgs(req.Profile, req.DetectedOS, tunnel, req.Binary, args...)...)
	worker, err := startTunnelProcess(cmd, !tunnel, req.Stderr)
	if err != nil {
		return nil, false, fmt.Errorf("remote worker connection lost: %w", err)
	}
	if req.Force != nil {
		defer req.Force.register(worker.forceStop)()
	}
	sess := &remoteWorkerSession{worker: worker, killOnClose: req.KillOnClose}
	success := false
	defer func() {
		if !success {
			sess.killOnClose = true
			sess.Close()
		}
	}()
	if req.OnWorkerStart != nil {
		req.OnWorkerStart(cmd)
	}
	if !tunnel {
		sess.Conn = wslockremote.NewConn(worker.output, worker.input, req.Nonce, req.ConnOptions)
		if err = sess.Conn.Start(context.Background()); err != nil {
			return nil, false, err
		}
		success = true
		return sess, false, nil
	}
	handCtx, cancel := context.WithTimeout(ctx, ttl)
	defer cancel()
	handDeadline, _ := handCtx.Deadline()
	stopRead := context.AfterFunc(handCtx, func() { _ = worker.output.Close() })
	ann, err := readTunnelAnnouncement(worker.output)
	stopRead()
	if err != nil {
		// Let an exiting legacy worker publish its status and complete stderr first.
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-worker.waited:
		case <-handCtx.Done():
			_ = cmd.Process.Kill()
		case <-timer.C:
			_ = cmd.Process.Kill()
		}
		timer.Stop()
		<-worker.waited
		joinTunnelDrain(worker.warnings, worker.warningsPipe)
		code := -1
		var exit *exec.ExitError
		if errors.As(worker.waitErr, &exit) {
			code = exit.ExitCode()
		}
		diagnostic := strings.ToLower(worker.sample.String())
		if code == 2 || strings.Contains(diagnostic, "listen-loopback") || strings.Contains(diagnostic, "accept-ttl") || strings.Contains(diagnostic, "flag provided but not defined") {
			return nil, false, fmt.Errorf("remote worker rejected --listen-loopback (exit %d); upgrade remote_bin_path", code)
		}
		if ctx.Err() != nil {
			return nil, false, fmt.Errorf("tunnel announcement: %w", ctx.Err())
		}
		return nil, req.Profile.RemoteBinPath == "", err
	}
	// Clamp before multiplying untrusted seconds, avoiding time.Duration overflow.
	remaining := time.Until(handDeadline)
	if ann.TTLSec <= int(maxTunnelAcceptTTL/time.Second) && time.Duration(ann.TTLSec)*time.Second < remaining {
		handDeadline = time.Now().Add(time.Duration(ann.TTLSec) * time.Second)
	}
	narrowCtx, narrowCancel := context.WithDeadline(handCtx, handDeadline)
	defer narrowCancel()
	handCtx = narrowCtx
	sess.outDrain = make(chan struct{})
	go func() { defer close(sess.outDrain); _, _ = io.Copy(io.Discard, worker.output) }()
	reserve := req.ReserveLocalPort
	if reserve == nil {
		reserve = reserveTunnelPort
	}
	dial := req.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	for attempt := 0; attempt < maxTunnelForwardAttempts; attempt++ {
		port, err := reserve()
		if err != nil {
			return nil, false, fmt.Errorf("reserve tunnel port: %w", err)
		}
		fcmd := rt.command(context.WithoutCancel(ctx), ssh, buildTunnelForwardArgs(req.Profile, port, ann.ListenPort)...)
		forward, err := startTunnelProcess(fcmd, false, nil)
		if err != nil {
			return nil, false, fmt.Errorf("start tunnel forwarder: %w", err)
		}
		if req.Force != nil {
			defer req.Force.register(forward.forceStop)()
		}
		sess.forward = forward
		// Forward stdout is never a control transport.
		fwdDrain := make(chan struct{})
		sess.forwardDrain = fwdDrain
		go func() { defer close(fwdDrain); _, _ = io.Copy(io.Discard, forward.output) }()
		connected, dialErr := dialTunnelForward(handCtx, handDeadline, dial, port, ann.Token, worker, forward)
		if connected != nil {
			sess.Conn = wslockremote.NewConn(connected, connected, req.Nonce, req.ConnOptions)
			if err = sess.Conn.Start(context.Background()); err != nil {
				connected.Close()
				forward.close(true)
				<-fwdDrain
				return nil, false, err
			}
			// Close joins the process and closes stdout, so this drain cannot outlive it.
			success = true
			return sess, false, nil
		}
		exited := tunnelExited(forward)
		forward.close(true)
		<-fwdDrain
		sess.forward = nil
		diagnostic := strings.ReplaceAll(forward.sample.String(), ann.Token, "[redacted]")
		if exited && attempt+1 < maxTunnelForwardAttempts && handCtx.Err() == nil && !tunnelExited(worker) && isTunnelForwardBindFailure(diagnostic) {
			continue
		}
		if handCtx.Err() != nil {
			return nil, false, fmt.Errorf("tunnel handshake: %w", handCtx.Err())
		}
		if tunnelExited(worker) {
			return nil, false, errors.New("remote worker exited during tunnel handshake")
		}
		return nil, false, fmt.Errorf("tunnel forwarder: %w: %s", dialErr, diagnostic)
	}
	return nil, false, errors.New("tunnel forward attempts exhausted")
}

func dialTunnelForward(ctx context.Context, deadline time.Time, dial func(context.Context, string, string) (net.Conn, error), port int, token string, worker, forward *tunnelProcess) (net.Conn, error) {
	backoff := 10 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if tunnelExited(worker) {
			return nil, errors.New("remote worker exited")
		}
		if tunnelExited(forward) {
			return nil, errors.New("SSH forwarding exited")
		}
		dialCtx, cancel := context.WithTimeout(ctx, time.Second)
		conn, err := dial(dialCtx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		cancel()
		if err == nil {
			_ = conn.SetDeadline(deadline)
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			_, err = io.WriteString(conn, tunnelHelloPrefix+token+"\n")
			if err == nil {
				var line string
				line, err = readExactLineByteByByte(conn, 64)
				if err == nil && line != "OK\n" {
					err = errors.New("tunnel authorization rejected")
				}
			}
			stop()
			if err == nil {
				if err = conn.SetDeadline(time.Time{}); err == nil {
					return conn, nil
				}
			}
			_ = conn.Close()
		}
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-forward.waited:
			timer.Stop()
			return nil, errors.New("SSH forwarding exited")
		case <-worker.waited:
			timer.Stop()
			return nil, errors.New("remote worker exited")
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		timer.Stop()
		if backoff < 100*time.Millisecond {
			backoff *= 2
			if backoff > 100*time.Millisecond {
				backoff = 100 * time.Millisecond
			}
		}
	}
}
