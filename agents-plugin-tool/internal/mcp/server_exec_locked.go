package mcp

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

// lockedLaunchSpec validates the additive tool's envelope. Payload preparation
// still follows callHostedExec's ordinary argv/shell and read-only paths.
func lockedLaunchSpec(args map[string]any) (*execjob.LockSpec, error) {
	cmdRaw, hasCmd := args["cmd"]
	cmd, _ := cmdRaw.(string)
	exeRaw, hasExe := args["exe"]
	exe, _ := exeRaw.(string)
	if hasCmd == hasExe {
		return nil, errors.New("exec.locked: exactly one of cmd or exe is required")
	}
	if hasCmd && strings.TrimSpace(cmd) == "" || hasExe && strings.TrimSpace(exe) == "" {
		return nil, errors.New("exec.locked: cmd or exe must not be empty")
	}
	if _, present := args["args"]; present && !hasExe {
		return nil, errors.New("exec.locked: args requires exe")
	}
	profile, _ := args["profile"].(string)
	if profile != "" {
		return nil, fmt.Errorf("exec.locked: remote profiles are not enabled in this build (profile=%s)", profile)
	}
	for _, field := range []string{"sync_dirs", "fetch_paths"} {
		if _, present := args[field]; present {
			return nil, fmt.Errorf("exec.locked: %s requires a remote profile", field)
		}
	}
	lane, _ := args["lane"].(string)
	lane, err := wslock.NormalizeLane(lane)
	if err != nil {
		return nil, fmt.Errorf("exec.locked: invalid lane: %w", err)
	}
	eta, _ := args["eta"].(string)
	if _, present := args["eta"]; present {
		if _, err := time.ParseDuration(eta); err != nil {
			return nil, fmt.Errorf("exec.locked: invalid eta: %w", err)
		}
	}
	return &execjob.LockSpec{Lane: lane, ETA: eta}, nil
}

// formatHostedLock adds nothing for unlocked jobs, preserving their replies.
func formatHostedLock(b *strings.Builder, v execjob.HostedView) {
	if v.LockDomain == "" {
		return
	}
	fmt.Fprintf(b, "lock_state: %s\n", v.LockState)
	if v.LockState == "queued" {
		fmt.Fprintf(b, "queue_position: %d\n", v.QueuePosition)
	}
	fmt.Fprintf(b, "lane: %s\n", v.LockLane)
	if v.LockProfile != "" {
		fmt.Fprintf(b, "profile: %s\n", v.LockProfile)
	}
	if v.LockETA != "" {
		fmt.Fprintf(b, "eta: %s\n", v.LockETA)
	}
	if v.LockNotice != "" {
		fmt.Fprintf(b, "lock_notice: %s\n", v.LockNotice)
	}
}
