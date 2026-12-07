package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// RemoteFence opens one worker session to fence an explicitly selected attempt.
// The dashboard can use errors.Is(err, wslockremote.ErrAccessDenied) for UAC guidance.
func (l *hostedExecLink) RemoteFence(ctx context.Context, profile, lane, attempt string) error {
	id, err := uuid.Parse(attempt)
	if err != nil || id.String() != attempt {
		return errors.New("attempt must be a canonical UUID")
	}
	_, err = remoteLockInspect(ctx, profile, wslockremote.Control{Type: wslockremote.ControlFence, Lane: lane, Attempt: attempt}, lockRemoteOptions{})
	return err
}

// RemoteSnapshot returns the worker's raw lane->wslock.Snapshot object.
func (l *hostedExecLink) RemoteSnapshot(ctx context.Context, profile, lane string) (json.RawMessage, error) {
	return remoteLockInspect(ctx, profile, wslockremote.Control{Type: wslockremote.ControlSnapshot, Lane: lane}, lockRemoteOptions{})
}

func remoteLockInspect(ctx context.Context, name string, request wslockremote.Control, remote lockRemoteOptions) (json.RawMessage, error) {
	if err := wslockremote.ValidateProfileName(name); err != nil {
		return nil, err
	}
	if request.Lane != "" || request.Type == wslockremote.ControlFence {
		lane, err := wslock.NormalizeLane(request.Lane)
		if err != nil {
			return nil, err
		}
		request.Lane = lane
	}
	raw, _ := wsconfig.GlobalOverride(wsconfig.Options{}, wslockremote.ProfilesConfigKey)
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return nil, err
	}
	p, ok := profiles[name]
	if !ok {
		return nil, fmt.Errorf("unknown remote profile %q", name)
	}
	bin, err := resolveLockRemoteBinary(p)
	if err != nil {
		return nil, err
	}
	opts := lockControllerOptions{Env: os.Environ(), Stdout: io.Discard, Stderr: io.Discard, Remote: remote}
	opts.Remote.Binary = bin
	if p.RemoteBinPath == "" {
		opts.Remote.Platform = lockReadPlatform(p)
		if p.OSHint != "" {
			opts.Remote.Platform = lockPlatformHint{OS: p.OSHint}
		}
		opts.Remote.Binary = lockCachePath(opts.Remote.Platform.OS)
	}
	result, miss, err := attemptRemoteInspect(ctx, p, opts, request)
	if !miss || ctx.Err() != nil {
		return result, err
	}
	_ = os.Remove(lockPlatformFile(p))
	opts.Remote.Platform = lockPlatformHint{}
	if err = bootstrapLockRemote(ctx, &opts, p); err != nil {
		return nil, err
	}
	result, _, err = attemptRemoteInspect(ctx, p, opts, request)
	return result, err
}

func attemptRemoteInspect(ctx context.Context, p wslockremote.Profile, opts lockControllerOptions, request wslockremote.Control) (json.RawMessage, bool, error) {
	// Silence and hello are bounded even for callers without a deadline.
	ctx, cancel := context.WithTimeout(ctx, p.Keepalive())
	defer cancel()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		return nil, false, err
	}
	ssh := opts.Remote.SSHProgram
	if ssh == "" {
		ssh = "ssh"
	}
	cmd := exec.CommandContext(ctx, ssh, p.SSHArgs(opts.Remote.Binary, "lock-remote-worker", "--nonce", nonce.String(), "--keepalive", strconv.Itoa(int(p.Keepalive()/time.Second)))...)
	cmd.Env = opts.Env
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, false, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, false, err
	}
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, false, err
	}
	c := wslockremote.NewConn(output, input, nonce, wslockremote.ConnOptions{Keepalive: p.Keepalive()})
	if err = c.Start(ctx); err != nil {
		cancel()
		_ = cmd.Wait()
		return nil, false, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer func() {
		stop()
		_ = c.Close()
		// Kill only our child PID; Wait reaps it. The worker has already completed
		// its requested fence/snapshot before the response.
		cancel()
		_ = cmd.Wait()
	}()
	receive := func() (wslockremote.Control, error) {
		select {
		case <-ctx.Done():
			return wslockremote.Control{}, ctx.Err()
		case m, ok := <-c.Controls():
			if !ok {
				return m, fmt.Errorf("remote worker connection lost: %w", c.Err())
			}
			return m, nil
		}
	}
	hello, err := receive()
	if err != nil {
		return nil, p.RemoteBinPath == "", err
	}
	if hello.Type != wslockremote.ControlHello || hello.Version != wslockremote.ProtocolVersion ||
		p.RemoteBinPath == "" && (hello.Release != version || opts.Remote.Platform.OS != "" && hello.OS != opts.Remote.Platform.OS || opts.Remote.Platform.Arch != "" && hello.Arch != opts.Remote.Platform.Arch) {
		return nil, p.RemoteBinPath == "", errors.New("remote worker protocol mismatch; check remote_bin_path")
	}
	// Conn's writes are interruptible by the context closing its owned pipes.
	if err = c.SendControl(request); err != nil {
		return nil, false, err
	}
	m, err := receive()
	if err != nil {
		return nil, false, err
	}
	if m.Type == wslockremote.ControlError {
		if m.Code == "access_denied" {
			return nil, false, fmt.Errorf("%w: %s", wslockremote.ErrAccessDenied, m.Text)
		}
		return nil, false, fmt.Errorf("remote worker %v: %s", m.Code, m.Text)
	}
	if request.Type == wslockremote.ControlFence && m.Type == wslockremote.ControlFenced {
		return nil, false, nil
	}
	if request.Type == wslockremote.ControlSnapshot && m.Type == wslockremote.ControlState && json.Valid(m.Lanes) {
		return append(json.RawMessage(nil), m.Lanes...), false, nil
	}
	return nil, false, fmt.Errorf("unexpected remote inspection response %q", m.Type)
}
