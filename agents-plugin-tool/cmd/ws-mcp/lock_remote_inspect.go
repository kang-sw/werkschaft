package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"io"
	"os"
	"time"

	"github.com/google/uuid"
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

func remoteLockInspect(ctx context.Context, name string, request wslockremote.Control, remote lockRemoteOptions, rts ...*lockRuntime) (json.RawMessage, error) {
	rt := selectLockRuntime(rts...)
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
	raw, _ := wsconfig.GlobalOverride(rt.configOptions(), wslockremote.ProfilesConfigKey)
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
	opts := lockControllerOptions{Runtime: rt, Env: append([]string{}, rt.Env...), Stdout: io.Discard, Stderr: io.Discard, Remote: remote}
	opts.Remote.Binary = bin
	needsBootstrap := prepareLockRemoteAttemptBinary(p, &opts.Remote, rt)
	var result json.RawMessage
	if !needsBootstrap {
		var miss bool
		result, miss, err = attemptRemoteInspect(ctx, p, opts, request)
		if !miss || ctx.Err() != nil {
			return result, err
		}
	}
	_ = os.Remove(lockPlatformFile(p, rt))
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
	if opts.Remote.Binary == "" {
		return nil, true, errors.New("remote worker binary cache path unresolved; bootstrap required")
	}
	sess, miss, err := dialLockRemoteWorker(ctx, remoteWorkerDialRequest{Dir: opts.lockRuntime().Dir,
		Profile: p, DetectedOS: opts.Remote.Platform.OS, Binary: opts.Remote.Binary, SSHProgram: opts.Remote.SSHProgram,
		Env: opts.Env, Nonce: nonce, KeepaliveSec: int(p.Keepalive() / time.Second),
		ConnOptions: wslockremote.ConnOptions{Keepalive: p.Keepalive()}, KillOnClose: true,
	})
	if err != nil {
		return nil, miss, err
	}
	defer sess.Close()
	c := sess.Conn
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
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
		if request.Type == wslockremote.ControlFence && m.Code == remoteFenceNotFoundCode {
			return nil, false, fmt.Errorf("%w: %s", wslockremote.ErrFenceNotFound, m.Text)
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
