package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

var _ wsdashboard.LockTelemetryStreamer = (*hostedExecLink)(nil)

// StreamRemoteTelemetry owns one SSH child until cancellation or stream loss.
func (l *hostedExecLink) StreamRemoteTelemetry(ctx context.Context, profile string, callbacks wsdashboard.LockTelemetryCallbacks) error {
	return streamRemoteTelemetry(ctx, profile, callbacks, lockRemoteOptions{})
}

func streamRemoteTelemetry(ctx context.Context, name string, callbacks wsdashboard.LockTelemetryCallbacks, remote lockRemoteOptions, rts ...*lockRuntime) error {
	rt := selectLockRuntime(rts...)
	if err := wslockremote.ValidateProfileName(name); err != nil {
		return err
	}
	raw, ok := wsconfig.GlobalOverride(rt.configOptions(), wslockremote.ProfilesConfigKey)
	if !ok {
		return fmt.Errorf("unknown remote profile %q", name)
	}
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return err
	}
	p, ok := profiles[name]
	if !ok {
		return fmt.Errorf("unknown remote profile %q", name)
	}
	bin, err := resolveLockRemoteBinary(p)
	if err != nil {
		return err
	}
	// Match inspection's version-keyed cache and target-native override rules.
	opts := lockControllerOptions{Runtime: rt, Env: append([]string{}, rt.Env...), Stdout: io.Discard, Stderr: io.Discard, Remote: remote}
	opts.Remote.Binary = bin
	needsBootstrap := prepareLockRemoteAttemptBinary(p, &opts.Remote, rt)
	if !needsBootstrap {
		miss, err := attemptRemoteTelemetry(ctx, p, opts, callbacks)
		if !miss || ctx.Err() != nil {
			return err
		}
	}
	_ = os.Remove(lockPlatformFile(p, rt))
	opts.Remote.Platform = lockPlatformHint{}
	if err = bootstrapLockRemote(ctx, &opts, p); err != nil {
		return err
	}
	_, err = attemptRemoteTelemetry(ctx, p, opts, callbacks)
	return err
}

// A cached release/platform mismatch is repaired once; explicit binaries are
// never replaced. The feature check makes old remotes a display-only failure.
func remoteTelemetryHello(p wslockremote.Profile, opts lockControllerOptions, hello wslockremote.Control) (bool, error) {
	miss := p.RemoteBinPath == ""
	if hello.Type != wslockremote.ControlHello || hello.Version != wslockremote.ProtocolVersion ||
		miss && (hello.Release != version ||
			opts.Remote.Platform.OS != "" && hello.OS != opts.Remote.Platform.OS ||
			opts.Remote.Platform.Arch != "" && hello.Arch != opts.Remote.Platform.Arch) {
		return miss, errors.New("remote telemetry protocol mismatch; check remote_bin_path")
	}
	if !wslockremote.HasFeature(hello.Features, wslockremote.FeatureTelemetry) {
		return miss, fmt.Errorf("%w: remote hello lacks telemetry capability", wslockremote.ErrRemoteTelemetryUnsupported)
	}
	return false, nil
}

func attemptRemoteTelemetry(ctx context.Context, p wslockremote.Profile, opts lockControllerOptions, callbacks wsdashboard.LockTelemetryCallbacks) (miss bool, err error) {
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		return false, err
	}
	ssh := opts.Remote.SSHProgram
	if ssh == "" {
		ssh = "ssh"
	}
	cmd := opts.childRuntime().command(childCtx, ssh, p.SSHArgs(opts.Remote.Binary,
		"lock-remote-telemetry", "--nonce", nonce.String(), "--interval", "1500ms")...)
	cmd.Env = opts.Env
	cmd.Cancel = func() error { return cmd.Process.Kill() }
	cmd.WaitDelay = time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return false, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return false, err
	}
	var diagnostic lockBootstrapBuffer
	cmd.Stderr = &diagnostic
	if err = cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return false, err
	}
	c := wslockremote.NewConn(output, input, nonce, wslockremote.ConnOptions{Keepalive: p.Keepalive()})
	beforeHello := true
	defer func() {
		_ = c.Close()
		cancel()
		waitErr := cmd.Wait() // Always reap, including failed or silent hellos.
		if ctx.Err() != nil {
			miss, err = false, ctx.Err()
			return
		}
		text := strings.Join(strings.Fields(diagnostic.buffer.String()), " ")
		text = text[:min(len(text), 2000)]
		if beforeHello && remoteTelemetryMissingCommand(text) {
			err = fmt.Errorf("%w: %v", wslockremote.ErrRemoteTelemetryUnsupported, err)
		}
		if waitErr != nil {
			err = fmt.Errorf("%w (ssh: %v)", err, waitErr)
		}
		if text != "" {
			err = fmt.Errorf("%w: %s", err, text)
		}
	}()
	if err = c.Start(childCtx); err != nil {
		return false, err
	}
	receive := func() (wslockremote.Control, error) {
		select {
		case <-ctx.Done():
			return wslockremote.Control{}, ctx.Err()
		case m, ok := <-c.Controls():
			if !ok {
				return m, fmt.Errorf("remote telemetry stream ended: %w", c.Err())
			}
			return m, nil
		}
	}
	hello, err := receive()
	if err != nil {
		return p.RemoteBinPath == "", err
	}
	beforeHello = false
	if miss, err = remoteTelemetryHello(p, opts, hello); err != nil {
		return miss, err
	}
	fingerprint := p.IdentityFingerprint()
	if callbacks.Hello != nil && hello.QueueID != "" {
		callbacks.Hello(fingerprint, hello.QueueID, hello.DeclaredLanes)
	}
	for {
		m, e := receive()
		if e != nil {
			return false, e
		}
		if m.Type == wslockremote.ControlTelemetry && m.Telemetry != nil {
			m.Telemetry.ProfileFingerprint = fingerprint
			callbacks.Frame(*m.Telemetry)
		}
	}
}

func remoteTelemetryMissingCommand(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "lock-remote-telemetry") &&
		(strings.Contains(text, "unknown subcommand") || strings.Contains(text, "unknown command") ||
			strings.Contains(text, "unrecognized command"))
}
