package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Computer Use targets accepted by ResolveComputerUseTarget; "" is omission.
const (
	ComputerUseTargetLocal  = "local"
	ComputerUseTargetRemote = "remote"
)

// computerUseRemote reports the remote grant and its bound profile. The bit
// never counts without a bound profile name.
func (rec Record) computerUseRemote() (bool, string) {
	if !rec.ComputerUseRemoteAccess || rec.ComputerUseRemoteProfile == "" {
		return false, ""
	}
	return true, rec.ComputerUseRemoteProfile
}

// ResolveComputerUseTarget applies the four-way grant rule to the requested
// target ("" when omitted): both grants off refuses; exactly one grant
// defaults to it and refuses the other; both on requires an explicit target.
// It never substitutes one desktop for the other. Eligibility (top-level
// lead, open, permission level) is ComputerUseAccessRefusal's.
func (rec Record) ResolveComputerUseTarget(target string) (string, error) {
	local := rec.ComputerUseAccess
	remote, profile := rec.computerUseRemote()
	switch target {
	case "":
		switch {
		case local && remote:
			return "", fmt.Errorf("computer_use has both local and remote (profile %q) desktop control turned on; pass target: \"local\" or target: \"remote\" explicitly", profile)
		case local:
			return ComputerUseTargetLocal, nil
		case remote:
			return ComputerUseTargetRemote, nil
		}
		return "", errors.New("computer_use requires local or remote desktop control to be turned on")
	case ComputerUseTargetLocal:
		if local {
			return ComputerUseTargetLocal, nil
		}
		if remote {
			return "", fmt.Errorf("computer_use target \"local\" is refused: local desktop control is turned off for this session; only target: \"remote\" (profile %q) is allowed", profile)
		}
		return "", errors.New("computer_use target \"local\" is refused: local desktop control is turned off for this session")
	case ComputerUseTargetRemote:
		if remote {
			return ComputerUseTargetRemote, nil
		}
		if local {
			return "", errors.New("computer_use target \"remote\" is refused: remote desktop control is turned off for this session; only target: \"local\" is allowed")
		}
		return "", errors.New("computer_use target \"remote\" is refused: remote desktop control is turned off for this session")
	}
	return "", fmt.Errorf("computer_use target must be \"local\" or \"remote\"; got %q", target)
}

// ComputerUseAccessRefusal checks the live capability and common permission
// intent, including external hosted leads that have no CurrentAuthority.
// Either desktop grant passes; the target-specific bit is
// ResolveComputerUseTarget's.
func (r *Runner) ComputerUseAccessRefusal(id string) string {
	r.mu.Lock()
	closing := r.closing
	r.mu.Unlock()
	if closing {
		return "computer_use is unavailable while the daemon is closing"
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" || rec.handedOff() {
		return "computer_use requires an open top-level hosted lead session"
	}
	if remote, _ := rec.computerUseRemote(); !rec.ComputerUseAccess && !remote {
		return "computer_use requires local or remote Computer Use access to be turned on"
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	selected, explicit, readErr := r.cachedPermissionSelection(rec.ReplyID, dir)
	level, _, err := r.resolveLeadPermission(rec, selected, explicit, readErr)
	if err != nil {
		return fmt.Sprintf("computer_use cannot resolve the current permission level: %v", err)
	}
	if level == PermissionReadOnly {
		return "computer_use is unavailable under the read-only permission level"
	}
	return ""
}

// RunComputerUse is the target-omitted form of RunComputerUseTarget.
func (r *Runner) RunComputerUse(ctx context.Context, id string, args []string, codeMode bool) (wscomputeruse.Result, error) {
	return r.RunComputerUseTarget(ctx, id, "", "", args, codeMode)
}

// RunComputerUseTarget uses the daemon's single manager for both direct and
// Code Mode calls. target is "local", "remote", or "" (omitted) and resolves
// through ResolveComputerUseTarget without rerouting. expectedProfile, when
// non-empty, pins a remote call to the profile name the caller read at
// dispatch (ignored for local calls). Authorize rechecks eligibility, the
// selected target's bit, and for remote calls the bound profile name and its
// connection config, after cancellation registration and queue admission.
// A remote call never resolves the local gotto-hando executable.
func (r *Runner) RunComputerUseTarget(ctx context.Context, id, target, expectedProfile string, args []string, codeMode bool) (wscomputeruse.Result, error) {
	if refusal := r.ComputerUseAccessRefusal(id); refusal != "" {
		return wscomputeruse.Result{}, errors.New(refusal)
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		return wscomputeruse.Result{}, errors.New("computer_use conversation is unavailable")
	}
	resolved, err := rec.ResolveComputerUseTarget(target)
	if err != nil {
		return wscomputeruse.Result{}, err
	}
	if resolved == ComputerUseTargetLocal {
		authorize := func() error { return r.computerUseTargetRefusal(id, ComputerUseTargetLocal, "", nil) }
		binaryPath, _, cacheRoot, err := r.computerUseConfig()
		if err != nil {
			return wscomputeruse.Result{}, err
		}
		return r.computerUse.Run(ctx, wscomputeruse.Request{
			ConversationID: id, WorkDir: rec.workDir(), BinaryPath: binaryPath,
			CacheRoot: cacheRoot, StateRoot: r.opts.Dir, Args: args, CodeMode: codeMode,
			Authorize: authorize,
		})
	}
	_, name := rec.computerUseRemote()
	if expectedProfile != "" && expectedProfile != name {
		return wscomputeruse.Result{}, fmt.Errorf("cancelled: the remote desktop-control profile changed from %q to %q before this call ran; retry to use the current binding", expectedProfile, name)
	}
	profile, err := r.computerUseRemoteProfile(name)
	if err != nil {
		return wscomputeruse.Result{}, fmt.Errorf("computer_use target \"remote\" is refused: %v", err)
	}
	authorize := func() error { return r.computerUseTargetRefusal(id, ComputerUseTargetRemote, name, &profile) }
	return r.computerUse.Run(ctx, wscomputeruse.Request{
		ConversationID: id, WorkDir: rec.workDir(), StateRoot: r.opts.Dir,
		Args: args, CodeMode: codeMode, Authorize: authorize,
		Remote: &wscomputeruse.RemoteTarget{Name: name, Profile: profile},
	})
}

// computerUseTargetRefusal is the live admission recheck: common
// eligibility, the selected target's bit, and for remote the exact profile
// name bound at dispatch whose connection config still matches.
func (r *Runner) computerUseTargetRefusal(id, target, profileName string, dispatched *wslockremote.Profile) error {
	if refusal := r.ComputerUseAccessRefusal(id); refusal != "" {
		return errors.New(refusal)
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		return errors.New("computer_use conversation is unavailable")
	}
	if _, err := rec.ResolveComputerUseTarget(target); err != nil {
		return err
	}
	if target != ComputerUseTargetRemote {
		return nil
	}
	if _, bound := rec.computerUseRemote(); bound != profileName {
		return fmt.Errorf("cancelled: the remote desktop-control profile changed from %q to %q", profileName, bound)
	}
	current, err := r.computerUseRemoteProfile(profileName)
	if err != nil {
		return fmt.Errorf("cancelled: %v", err)
	}
	if dispatched != nil && !sameRemoteConnection(*dispatched, current) {
		return fmt.Errorf("cancelled: the connection settings of exec.lock_profiles entry %q changed; retry to use the current settings", profileName)
	}
	return nil
}

// sameRemoteConnection compares the fields that select the SSH endpoint and
// its keepalive, never exposing them.
func sameRemoteConnection(a, b wslockremote.Profile) bool {
	return a.IdentityFingerprint() == b.IdentityFingerprint() && a.Keepalive() == b.Keepalive()
}

// RemoteProfileSummary is the non-secret display metadata of one
// exec.lock_profiles entry: never identity files, environments, commands, or
// keys. OS comes from the optional os_hint and may be empty.
type RemoteProfileSummary struct {
	Name string `json:"name"`
	Host string `json:"host"`
	OS   string `json:"os,omitempty"`
}

// computerUseGlobalOptions selects only the global config file; no project,
// repo, or session overlay can choose an executable or an SSH profile.
func (r *Runner) computerUseGlobalOptions() wsconfig.Options {
	return wsconfig.Options{ConfigHome: r.opts.Config.ConfigHome, CacheHome: r.opts.Config.CacheHome, Env: r.opts.Config.Env}
}

// computerUseRemoteProfiles reads exec.lock_profiles from the global config
// snapshot. Errors never echo the raw value or a parser error.
func (r *Runner) computerUseRemoteProfiles() (map[string]wslockremote.Profile, error) {
	raw, ok := wsconfig.GlobalOverride(r.computerUseGlobalOptions(), wslockremote.ProfilesConfigKey)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return nil, errors.New("exec.lock_profiles in the global config cannot be read; fix it in Settings")
	}
	return profiles, nil
}

// computerUseRemoteProfile resolves one bound profile name (400-class errors).
func (r *Runner) computerUseRemoteProfile(name string) (wslockremote.Profile, error) {
	if name == "" {
		return wslockremote.Profile{}, badRequest("computer_use_remote_access requires computer_use_remote_profile naming a configured exec.lock_profiles entry")
	}
	profiles, err := r.computerUseRemoteProfiles()
	if err != nil {
		return wslockremote.Profile{}, badRequest("%v", err)
	}
	if len(profiles) == 0 {
		return wslockremote.Profile{}, badRequest("remote desktop control requires an exec.lock_profiles SSH profile; none is configured in the global config")
	}
	profile, ok := profiles[name]
	if !ok {
		return wslockremote.Profile{}, badRequest("computer_use_remote_profile %q is not a configured exec.lock_profiles entry", name)
	}
	return profile, nil
}

// computerUseRemoteProfileSummaries lists the configured profiles by name
// for the New Session and Live Session Controls selectors; unreadable
// config lists none.
func (r *Runner) computerUseRemoteProfileSummaries() []RemoteProfileSummary {
	profiles, err := r.computerUseRemoteProfiles()
	if err != nil || len(profiles) == 0 {
		return nil
	}
	out := make([]RemoteProfileSummary, 0, len(profiles))
	for name, p := range profiles {
		out = append(out, RemoteProfileSummary{Name: name, Host: p.Host, OS: p.OSHint})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ComputerUseStatus reports resolution and the most recent install failure.
func (r *Runner) ComputerUseStatus(ctx context.Context) wscomputeruse.Status {
	binaryPath, _, cacheRoot, err := r.computerUseConfig()
	if err != nil {
		return wscomputeruse.Status{Error: err.Error()}
	}
	return r.computerUse.Status(ctx, binaryPath, cacheRoot)
}

// InstallComputerUse is the explicit Settings install action.
func (r *Runner) InstallComputerUse(ctx context.Context) (wscomputeruse.Status, error) {
	_, mirror, cacheRoot, err := r.computerUseConfig()
	if err != nil {
		return wscomputeruse.Status{Error: err.Error()}, err
	}
	return r.computerUse.Install(ctx, cacheRoot, mirror)
}

func (r *Runner) computerUseConfig() (binaryPath, mirror, cacheRoot string, err error) {
	// These executable-selection keys never read a project, repo, or session
	// overlay. GlobalOverrides uses wsconfig's cached global snapshot.
	cfg := r.computerUseGlobalOptions()
	overrides, err := wsconfig.GlobalOverrides(cfg)
	if err != nil {
		return "", "", "", fmt.Errorf("computer_use global config: %w", err)
	}
	cacheRoot, err = wsstate.CacheRoot(wsstate.Options{CacheHome: cfg.CacheHome, Env: cfg.Env})
	return overrides["computer_use.gotto_hando_path"], overrides["computer_use.gotto_hando_mirror_url"], cacheRoot, err
}

// prepareComputerUse never waits on resolution or a download on the toggle's
// path. Automatic installation is attempted only once during this daemon life;
// explicit Settings installs can retry after the user fixes a failure.
func (r *Runner) prepareComputerUse() {
	r.mu.Lock()
	if r.closing || r.computerUsePrepared {
		r.mu.Unlock()
		return
	}
	r.computerUsePrepared = true
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	r.computerUsePrepareCancel = cancel
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		defer cancel()
		binaryPath, mirror, cacheRoot, err := r.computerUseConfig()
		if err != nil {
			return
		}
		if _, err := r.computerUse.Resolve(ctx, binaryPath, cacheRoot); err == nil {
			return
		}
		// An explicit override owns executable selection even when invalid.
		if binaryPath == "" && ctx.Err() == nil {
			_, _ = r.computerUse.Install(ctx, cacheRoot, mirror)
		}
	}()
}

func (r *Runner) stopComputerUse(ids []string) {
	r.mu.Lock()
	cancel := r.computerUsePrepareCancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, id := range ids {
		r.computerUse.Cancel(id)
	}
}

// SetComputerUseAccess changes the local desired state without restarting a
// process. Turning it off cancels only the conversation's local calls.
func (r *Runner) SetComputerUseAccess(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error { return c.setComputerUseAccess(enabled) })
}

func (c *conv) setComputerUseAccess(enabled bool) error {
	rec := c.record()
	if !rec.Lead || rec.Parent != nil {
		return &requestError{status: http.StatusForbidden, msg: "computer_use_access applies to top-level lead sessions only"}
	}
	if rec.ComputerUseAccess == enabled {
		if enabled {
			c.r.prepareComputerUse()
		} else {
			c.r.computerUse.CancelLocal(rec.ReplyID)
		}
		return nil
	}
	if err := c.update(func(rec *Record) {
		rec.ComputerUseAccess = enabled
		// Revoke immediately after the in-memory flag changes, before recovery
		// persistence can block or fail. Manager cancellation never calls Authorize.
		if !enabled {
			c.r.computerUse.CancelLocal(rec.ReplyID)
		}
	}); err != nil {
		return err
	}
	if enabled {
		c.r.prepareComputerUse()
	}
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

// ValidateComputerUseRemoteAccess is the side-effect-free prevalidation of a
// remote grant change. The pair is all-or-nothing: enabled requires a
// configured profile, disabled clears any profile, and a profile without the
// bit (enabled == nil) is refused.
func (r *Runner) ValidateComputerUseRemoteAccess(enabled *bool, profile *string) error {
	if enabled == nil {
		if profile != nil {
			return badRequest("computer_use_remote_profile must be sent together with computer_use_remote_access (true with a profile to bind it, false to clear it)")
		}
		return nil
	}
	if !*enabled {
		return nil
	}
	name := ""
	if profile != nil {
		name = *profile
	}
	_, err := r.computerUseRemoteProfile(name)
	return err
}

// computerUseRemoteRequestRefusal prevalidates an HTTP settings change before
// any setting is applied: a child, companion, or worker is 403, and the pair
// rule and profile resolution are 400.
func (r *Runner) computerUseRemoteRequestRefusal(id string, enabled *bool, profile *string) error {
	if rec, ok := r.recordOf(id); ok && !rec.topLevelInteractiveLead() {
		return &requestError{status: http.StatusForbidden, msg: "computer_use_remote_access applies to top-level lead sessions only"}
	}
	return r.ValidateComputerUseRemoteAccess(enabled, profile)
}

func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SetComputerUseRemoteAccess changes the remote grant and its bound profile
// without restarting a process. Turning it off, or changing or unbinding the
// profile, cancels only the conversation's remote calls; local preparation
// never runs for the remote grant.
func (r *Runner) SetComputerUseRemoteAccess(id string, enabled bool, profile string) (State, error) {
	if err := r.ValidateComputerUseRemoteAccess(&enabled, &profile); err != nil {
		return State{}, err
	}
	return r.act(id, func(c *conv) error { return c.setComputerUseRemoteAccess(enabled, profile) })
}

func (c *conv) setComputerUseRemoteAccess(enabled bool, profile string) error {
	rec := c.record()
	if !rec.topLevelInteractiveLead() {
		return &requestError{status: http.StatusForbidden, msg: "computer_use_remote_access applies to top-level lead sessions only"}
	}
	if !enabled {
		profile = ""
	} else if _, err := c.r.computerUseRemoteProfile(profile); err != nil {
		return err
	}
	if rec.ComputerUseRemoteAccess == enabled && rec.ComputerUseRemoteProfile == profile {
		if !enabled {
			c.r.computerUse.CancelRemote(rec.ReplyID)
		}
		return nil
	}
	prevOn, prevProfile := rec.computerUseRemote()
	if err := c.update(func(rec *Record) {
		rec.ComputerUseRemoteAccess, rec.ComputerUseRemoteProfile = enabled, profile
		// Revoke inside the in-memory change, before persistence can block
		// or fail; local calls stay untouched.
		if prevOn && (!enabled || profile != prevProfile) {
			c.r.computerUse.CancelRemote(rec.ReplyID)
		}
	}); err != nil {
		return err
	}
	c.r.notify(rec.ReplyID, rec.Root)
	return nil
}

func leadComputerUseAccess(rec Record, attach, durable bool) bool {
	if !rec.Lead || rec.Parent != nil {
		return false
	}
	if attach && !durable {
		return rec.MCPToken != "" && rec.MCPHolder == rec.HolderID && rec.MCPComputerUseAccess
	}
	return rec.ComputerUseAccess
}

// leadComputerUseRemoteAccess mirrors leadComputerUseAccess for the remote
// bit: a held rejoin keeps the launch snapshot.
func leadComputerUseRemoteAccess(rec Record, attach, durable bool) bool {
	if !rec.Lead || rec.Parent != nil {
		return false
	}
	if attach && !durable {
		return rec.MCPToken != "" && rec.MCPHolder == rec.HolderID && rec.MCPComputerUseRemoteAccess
	}
	remote, _ := rec.computerUseRemote()
	return remote
}

func (r *Runner) markMCPComputerUseAccess(id string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpMarkTargetLocked(id); t != nil {
		t.computerUseAccess = enabled
	}
}

func (r *Runner) markMCPComputerUseRemoteAccess(id string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpMarkTargetLocked(id); t != nil {
		t.computerUseRemoteAccess = enabled
	}
}

// computerUseAmbient is computed on the conversation loop for each turn.
// The three-line hint stays out of steering and all cached ambient text. It
// names the live grants; with both on every example passes an explicit target.
func (c *conv) computerUseAmbient() string {
	rec := c.record()
	if !rec.Lead || rec.Parent != nil {
		return ""
	}
	local := rec.ComputerUseAccess
	remote, profile := rec.computerUseRemote()
	if !local && !remote {
		return ""
	}
	var scope, target string
	switch {
	case local && remote:
		scope = fmt.Sprintf("for the local desktop and the remote desktop (profile %q); every call must pass target: \"local\" or target: \"remote\"", profile)
	case remote:
		scope = fmt.Sprintf("for the remote desktop only (profile %q; local is off)", profile)
		target = `target: "remote", `
	default:
		scope = "for the local desktop only (remote is off)"
		target = `target: "local", `
	}
	if c.computerUseAccessEffective || c.computerUseRemoteAccessEffective {
		first := `ws/computer_use(` + target + `args: ["--help"])`
		if local && remote {
			first = `ws/computer_use(target: "local", args: ["--help"]) or ws/computer_use(target: "remote", args: ["--help"])`
		}
		return "Desktop control is enabled " + scope + " via ws/computer_use(args: [...]).\n" +
			"On first use call " + first + ".\n" +
			"Batch multi-step GUI actions into one-line calls."
	}
	first := `ws.computer_use({` + target + `args: ["--help"]})`
	if local && remote {
		first = `ws.computer_use({target: "local", args: ["--help"]}) or ws.computer_use({target: "remote", args: ["--help"]})`
	}
	return "Desktop control is enabled " + scope + " via ws/do: ws.computer_use({args: [...]}).\n" +
		"On first use call " + first + " through ws/do.\n" +
		"Batch multi-step GUI actions into one-line calls; ws/do has a shorter execution budget."
}
