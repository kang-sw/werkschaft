package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// lockedLaunchSpec validates the additive tool's envelope. Payload preparation
// still follows callHostedExec's ordinary argv/shell and read-only paths.
func lockedLaunchSpec(args map[string]any) (*execjob.LockSpec, error) {
	mode := wslockremote.ModeRun
	if raw, present := args["mode"]; present {
		value, ok := raw.(string)
		if !ok || (value != wslockremote.ModeRun && value != wslockremote.ModeHold) {
			return nil, errors.New("exec.locked: mode must be run or hold")
		}
		mode = value
	}
	raceGroup, raceMax, err := lockedRaceGroup(args, mode)
	if err != nil {
		return nil, err
	}
	if mode == wslockremote.ModeHold {
		if profile, _ := args["profile"].(string); profile == "" {
			return nil, errors.New("exec.locked: hold requires a remote profile")
		}
		for _, field := range []string{"sync_dirs", "sync_excludes", "fetch_paths", "fetch_dest", "sync_mode", "job_breakaway"} {
			if _, present := args[field]; present {
				return nil, fmt.Errorf("exec.locked: %s is not permitted in hold mode", field)
			}
		}
	}
	_, timeoutSet := args["timeout_sec"]
	timeoutSec, err := exactIntegerArgument(args, "timeout_sec", 0)
	if err != nil {
		return nil, err
	}
	if err := wslock.ValidateTimeoutSec(int64(timeoutSec)); err != nil {
		return nil, err
	}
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
	syncMode := ""
	if raw, present := args["sync_mode"]; present {
		value, ok := raw.(string)
		if !ok || (value != "incremental" && value != "ephemeral") {
			return nil, errors.New("sync_mode must be incremental or ephemeral")
		}
		if profile == "" {
			return nil, errors.New("sync_mode requires a remote profile")
		}
		syncMode = value
	}
	if profile != "" {
		if err := wslockremote.ValidateProfileName(profile); err != nil {
			return nil, err
		}
		raw, _ := wsconfig.GlobalOverride(wsconfig.Options{}, wslockremote.ProfilesConfigKey)
		if raw == "" {
			raw = "{}"
		}
		profiles, err := wslockremote.ParseProfiles(raw)
		if err != nil {
			return nil, err
		}
		if _, ok := profiles[profile]; !ok {
			return nil, fmt.Errorf("exec.locked: unknown remote profile %q", profile)
		}
	}
	paths := map[string][]string{}
	for _, field := range []string{"sync_dirs", "sync_excludes", "fetch_paths"} {
		if value, present := args[field]; present {
			if profile == "" {
				return nil, fmt.Errorf("exec.locked: %s requires a remote profile", field)
			}
			var entries []string
			switch v := value.(type) {
			case []string:
				entries = append([]string(nil), v...)
			case []any:
				for _, item := range v {
					str, ok := item.(string)
					if !ok {
						return nil, fmt.Errorf("%s must be a string array", field)
					}
					entries = append(entries, str)
				}
			default:
				return nil, fmt.Errorf("%s must be a string array", field)
			}
			if field == "sync_excludes" {
				if err := wslockremote.ValidateExcludes(entries); err != nil {
					return nil, fmt.Errorf("sync_excludes: %w", err)
				}
				paths[field] = entries
				continue
			}
			for i, path := range entries {
				var err error
				validate := wslockremote.ValidateRelPath
				if field == "sync_dirs" {
					validate = wslockremote.ValidateSyncRoot
				}
				entries[i], err = validate(path)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", field, err)
				}
			}
			paths[field] = entries
		}
	}
	if profile != "" && mode != wslockremote.ModeHold {
		if _, err := wslockremote.CheckSyncSelection(syncMode, paths["sync_dirs"]); err != nil {
			return nil, fmt.Errorf("exec.locked: %w", err)
		}
	}
	fetchDest, _ := args["fetch_dest"].(string)
	if err := wslockremote.ValidateFetchDest(profile, paths["fetch_paths"], fetchDest); err != nil {
		return nil, err
	}
	fetchDest = wslockremote.NormalizeFetchDest(fetchDest)
	eta, _ := args["eta"].(string)
	if _, present := args["eta"]; present {
		if _, err := time.ParseDuration(eta); err != nil {
			return nil, fmt.Errorf("exec.locked: invalid eta %q: expected a Go duration like \"15m\" or \"1h30m\" (%w)", eta, err)
		}
	}
	var exclusive bool
	if raw, present := args["exclusive"]; present {
		v, ok := raw.(bool)
		if !ok {
			return nil, errors.New("exec.locked: exclusive must be a boolean")
		}
		exclusive = v
	}
	priority := wslock.PriorityNormal
	if raw, present := args["priority"]; present {
		v, ok := raw.(string)
		if !ok {
			return nil, errors.New("exec.locked: priority must be a string (\"normal\" or \"user\")")
		}
		if v != wslock.PriorityNormal && v != wslock.PriorityUser {
			return nil, fmt.Errorf("exec.locked: invalid priority %q: must be %q or %q", v, wslock.PriorityNormal, wslock.PriorityUser)
		}
		priority = v
	}
	var jobBreakaway bool
	if raw, present := args["job_breakaway"]; present {
		v, ok := raw.(bool)
		if !ok {
			return nil, errors.New("exec.locked: job_breakaway must be a boolean")
		}
		jobBreakaway = v
	}
	var callReason string
	if raw, present := args["reason"]; present {
		v, ok := raw.(string)
		if !ok {
			return nil, errors.New("exec.locked: reason must be a string")
		}
		callReason = normalizeLockedReason(v)
	}
	return &execjob.LockSpec{
		CallReason:   callReason,
		Mode:         mode,
		SyncMode:     syncMode,
		Lane:         "default",
		ETA:          eta,
		TimeoutSec:   timeoutSec,
		TimeoutSet:   timeoutSet,
		Profile:      profile,
		Sync:         paths["sync_dirs"],
		SyncExcludes: paths["sync_excludes"],
		Fetch:        paths["fetch_paths"],
		FetchDest:    fetchDest,
		Exclusive:    exclusive,
		Priority:     priority,
		JobBreakaway: jobBreakaway,
		RaceGroup:    raceGroup,
		RaceGroupMax: raceMax,
	}, nil
}

// lockedRaceGroup validates the optional race_group envelope: a valid token,
// run mode and async true. Only a present race_group reads the global sibling
// cap; an invalid configured cap rejects the launch.
func lockedRaceGroup(args map[string]any, mode string) (string, int, error) {
	raw, present := args["race_group"]
	if !present {
		return "", 0, nil
	}
	group, ok := raw.(string)
	if !ok {
		return "", 0, errors.New("exec.locked: race_group must be a string")
	}
	if err := wsracegroup.ValidateToken(group); err != nil {
		return "", 0, fmt.Errorf("exec.locked: %w", err)
	}
	if mode == wslockremote.ModeHold {
		return "", 0, errors.New("exec.locked: race_group is not permitted with mode \"hold\"")
	}
	if !boolArgument(args["async"]) {
		return "", 0, errors.New("exec.locked: race_group requires async: true")
	}
	configured, _ := wsconfig.GlobalOverride(wsconfig.Options{}, wsracegroup.ConfigKey)
	limit, err := wsracegroup.ParseMaxSiblings(configured)
	if err != nil {
		return "", 0, fmt.Errorf("exec.locked: %w", err)
	}
	return group, limit, nil
}

// normalizeLockedReason collapses whitespace, control, and Unicode format runes
// to single spaces and bounds the result to 512 valid UTF-8 bytes.
func normalizeLockedReason(reason string) string {
	reason = strings.ToValidUTF8(reason, "")
	parts := strings.FieldsFunc(reason, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	reason = strings.Join(parts, " ")
	if len(reason) > 512 {
		reason = strings.TrimSpace(strings.ToValidUTF8(reason[:512], ""))
	}
	return reason
}

// formatHostedLock adds nothing for unlocked jobs, preserving their replies.
func formatHostedLock(b *strings.Builder, v execjob.HostedView, launch bool) {
	if v.LockDomain == "" {
		return
	}
	fmt.Fprintf(b, "lock_state: %s\n", v.LockState)
	if v.LockState == "queued" {
		fmt.Fprintf(b, "queue_position: %d\n", v.QueuePosition)
	}
	if v.LockMode == wslockremote.ModeHold {
		b.WriteString("mode: hold\n")
	}
	if v.LockProfile != "" {
		fmt.Fprintf(b, "profile: %s\n", v.LockProfile)
	}
	if v.LockPriority != "" && v.LockPriority != wslock.PriorityNormal {
		fmt.Fprintf(b, "priority: %s\n", v.LockPriority)
	}
	if v.LockExclusive {
		b.WriteString("exclusive: true\n")
	}
	if v.LockJobBreakaway {
		b.WriteString("job_breakaway: true\n")
	}
	if v.LockETA != "" {
		fmt.Fprintf(b, "eta: %s\n", v.LockETA)
	}
	if v.LockTimeoutSec > 0 {
		fmt.Fprintf(b, "timeout_sec: %d\n", v.LockTimeoutSec)
	}
	if v.EndedAt > 0 {
		if v.LockOutcome != "" {
			fmt.Fprintf(b, "lock_outcome: %s\n", v.LockOutcome)
		}
		if v.FetchStatus != nil {
			raw, _ := json.Marshal(v.FetchStatus)
			fmt.Fprintf(b, "fetch_status: %s\n", raw)
			if v.FetchStatus.Error != "" {
				fmt.Fprintf(b, "fetch_error: %s\n", v.FetchStatus.Error)
			}
		}
	}
	if v.RaceGroup != "" {
		fmt.Fprintf(b, "race_group: %s\n", v.RaceGroup)
	}
	if v.RaceOutcome != "" {
		fmt.Fprintf(b, "race_outcome: %s\n", v.RaceOutcome)
	}
	if v.LockNotice != "" {
		fmt.Fprintf(b, "lock_notice: %s\n", v.LockNotice)
	}
	if launch && v.QueuedNormalExclusive() {
		fmt.Fprintf(b, "exclusive_wait: %s\n", v.LockQueue.ExclusiveWaitAdvice())
	}
	if launch && v.LockState == "queued" {
		formatLockHosts(b, v.LockHosts)
	}
}

func formatLockHosts(b *strings.Builder, hosts []execjob.LockHost) {
	if len(hosts) < 2 {
		return
	}
	b.WriteString("lock_hosts: ")
	for i, host := range hosts {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(host.Profile)
		switch {
		case host.Fresh:
			fmt.Fprintf(b, " %d running / %d waiting", host.Running, host.Waiting)
		case host.Age > 0:
			fmt.Fprintf(b, " unknown (age=%ds)", host.Age/time.Second)
		default:
			b.WriteString(" unknown")
		}
	}
	b.WriteByte('\n')
}

// remoteLockedLaunch keeps target-native payloads opaque on the controller.
func (s *Server) remoteLockedLaunch(owner, name, root, cwdArg string, args map[string]any, overlay map[string]string, spec *execjob.LockSpec, readOnly bool, reach execjob.Reach) (execjob.HostedLaunch, error) {
	raw, _ := wsconfig.GlobalOverride(wsconfig.Options{}, wslockremote.ProfilesConfigKey)
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return execjob.HostedLaunch{}, err
	}
	profile := profiles[spec.Profile]
	if err := wslockremote.CheckHoldNestingEnv(execjob.OverlayEnv(s.environ(), overlay), profile.Host, profile.RemoteRoot, spec.Lane); err != nil {
		return execjob.HostedLaunch{}, fmt.Errorf("hold_nesting: %w", err)
	}
	cwd, err := execjob.ResolveWorkingDir(root, cwdArg)
	if err != nil {
		return execjob.HostedLaunch{}, err
	}
	_, project, _, err := wsstate.NewManager(wsstate.Options{Env: s.environ()}).Resolve(root)
	if err != nil {
		return execjob.HostedLaunch{}, err
	}
	spec.Project = project.RepoBasename
	if len(overlay) > 0 {
		spec.Env = maps.Clone(overlay)
	} else {
		spec.Env = nil
	}
	req := execjob.HostedLaunch{Owner: owner, Tool: name, Root: root, Cwd: cwd, Environ: execjob.OverlayEnv(s.environ(), overlay), Env: overlay, Lock: spec}
	if exe, ok := args["exe"].(string); ok {
		req.Argv = append([]string{exe}, stringList(args["args"])...)
		req.Display = displayArgv(req.Argv)
	} else {
		line, _ := args["cmd"].(string)
		spec.Shell = true
		req.Argv = []string{line}
		if spec.Mode == wslockremote.ModeHold {
			req.Argv, err = execjob.ShellArgv(line, req.Environ)
			if err != nil {
				return req, err
			}
			spec.Shell = false
			req.Shell = req.Argv[0]
		}
		req.Command, req.Display = line, line
	}
	if readOnly {
		if err := execjob.CheckRemoteReadOnly(&req, reach); err != nil {
			return req, err
		}
	}
	return req, nil
}

// lockWithCallReason copies the launch spec so reused callers retain ownership.
// Precedence: normalized explicit reason > normalized toolCallReason(ctx).
func lockWithCallReason(ctx context.Context, spec *execjob.LockSpec) *execjob.LockSpec {
	if spec == nil {
		return nil
	}
	copied := *spec
	copied.CallReason = normalizeLockedReason(copied.CallReason)
	if copied.CallReason == "" {
		copied.CallReason = normalizeLockedReason(toolCallReason(ctx))
	}
	return &copied
}
