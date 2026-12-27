package wscomputeruse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// RemoteTarget is an approved, already resolved exec.lock_profiles entry.
// The caller owns authorization (Request.Authorize rechecks the remote bit and
// the bound profile); the manager never substitutes the local desktop.
type RemoteTarget struct {
	Name    string
	Profile wslockremote.Profile
}

var errRemoteDisabled = errors.New("cancelled: remote Computer Use access was turned off or its profile changed")
var errRemoteTransport = errors.New("remote Computer Use SSH connection lost")

const (
	// remoteKeepaliveCapSec keeps ServerAliveInterval (Keepalive()/3) <= 5s
	// for interactive desktop control; ServerAliveCountMax stays 3.
	remoteKeepaliveCapSec = 15
	remoteProbeBudget     = 15 * time.Second
	remoteSetupBudget     = 30 * time.Second
	remoteFetchBudget     = 60 * time.Second
	remoteCleanupBudget   = 20 * time.Second
	remoteSweepAge        = 24 * time.Hour
	remoteCacheTTL        = 30 * time.Second
	hostGrace             = 10 * time.Second
	remoteExcerptLimit    = 512
	// Remote SSH requires >=0.2.2 because v0.2.1's --bridge relay drops --out
	// capture files instead of decoding inline PNGs to --out.
	remoteMinMajor   = 0
	remoteMinMinor   = 2
	remoteMinPatch   = 2
	remoteMinVersion = "0.2.2"
)

type remoteGate struct {
	ch   chan struct{}
	refs int // holders plus waiters; the entry is dropped at zero
}

type remoteProbe struct {
	err error
	at  time.Time
}

// remoteRun carries one remote call's resolved, non-secret context.
type remoteRun struct {
	m      *Manager
	r      Request
	target RemoteTarget
	prof   wslockremote.Profile // keepalive-capped copy; the stored profile is untouched
	key    string               // connection key: queue, version cache, sweep debt
	ssh    string
	tr     remoteTransport
	hk     heldKey
}

func authorizeRequest(r Request) error {
	if r.Authorize != nil {
		return r.Authorize()
	}
	return nil
}

func validateRemoteTarget(t RemoteTarget) error {
	if err := wslockremote.ValidateProfileName(t.Name); err != nil {
		return fmt.Errorf("remote Computer Use target: %v", err)
	}
	h := t.Profile.Host
	if h == "" || strings.HasPrefix(h, "-") || strings.IndexFunc(h, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return fmt.Errorf("remote Computer Use profile %q has an invalid host", t.Name)
	}
	return nil
}

func cappedProfile(p wslockremote.Profile) wslockremote.Profile {
	if p.Keepalive() > remoteKeepaliveCapSec*time.Second {
		p.KeepaliveSec = remoteKeepaliveCapSec
	}
	return p
}

// runRemote executes on the target's own gotto-hando over SSH. Validation,
// including the -f confinement and every scalar flag, completes before any
// process is spawned.
func (m *Manager) runRemote(ctx context.Context, r Request) (res Result, err error) {
	m.init()
	target := *r.Remote
	if err := validateRemoteTarget(target); err != nil {
		return Result{}, err
	}
	p, err := validate(r.Args)
	if err != nil {
		return Result{}, err
	}
	spec, err := buildRemoteSpec(r.Args, p, r.WorkDir)
	if err != nil {
		return Result{}, err
	}
	if _, err = conversationDir(r.StateRoot, r.ConversationID); err != nil {
		return Result{}, err
	}
	tr := m.transportOrDefault()
	sshPath, err := tr.sshProgram()
	if err != nil {
		return Result{}, err
	}
	key := target.Profile.IdentityFingerprint()
	rr := &remoteRun{m: m, r: r, target: target, prof: cappedProfile(target.Profile), key: key, ssh: sshPath, tr: tr,
		hk: heldKey{r.ConversationID, "remote\x00" + key}}
	ctx, c, err := m.register(ctx, r.ConversationID, true)
	if err != nil {
		return Result{}, err
	}
	defer m.unregister(r.ConversationID, c)
	if err = authorizeRequest(r); err != nil {
		return Result{}, err
	}
	started := m.clock()
	d, _, err := timeoutAt(ctx, p, r.CodeMode, started)
	if err != nil {
		return Result{}, err
	}
	callDeadline := started.Add(d)
	// Queue time consumes the same host deadline as local calls.
	queueCtx, cancelQueue := context.WithTimeout(ctx, d+hostGrace)
	defer cancelQueue()
	release, err := m.acquireRemote(queueCtx, key)
	if err != nil {
		return Result{Text: err.Error()}, err
	}
	defer release()
	if err = authorizeRequest(r); err != nil {
		return Result{}, err
	}
	admitted := m.clock()
	if spec.standalone != "" {
		return rr.standalone(queueCtx, spec.standalone)
	}
	if err = rr.checkVersion(ctx); err != nil {
		return Result{Text: err.Error()}, err
	}
	localDir, err := m.openCaptureDir(r.StateRoot, r.ConversationID)
	if err != nil {
		return Result{}, err
	}
	defer m.releaseCaptureDir(localDir)
	// The SFTP helpers must use the same approved ssh as the control run.
	plan := wslockremote.SyncPlan{Profile: rr.prof, LocalRoot: localDir, SSHProgram: rr.ssh}
	// One setup budget covers the parent preflight, the call-dir creation and
	// the sequence upload.
	setupCtx, cancelSetup := context.WithTimeout(ctx, remoteSetupBudget)
	defer cancelSetup()
	// The parent is verified before any child is generated. A refused or
	// unverified parent returns here, before the cleanup defer exists, so no
	// child write, removal or sweep ever runs under it.
	if err = rr.tr.ensureParent(setupCtx, plan); err != nil {
		err = rr.parentError(err)
		return Result{Text: err.Error()}, err
	}
	remoteDir, err := wslockremote.NewSFTPCallDir(m.clock())
	if err != nil {
		return Result{}, err
	}
	var out remoteOutcome
	// Deferred so every exit after allocation (success, error, timeout,
	// cancel, disconnect, panic, including a failed or partial child create)
	// removes the remote dir. It runs before the capture-dir and queue
	// releases above and puts its warning before [exit].
	defer func() {
		out.body += rr.cleanup(ctx, plan, remoteDir, out.healthy)
		res = Result{Text: out.body, Images: out.images}
		if out.ran {
			res.Text += fmt.Sprintf("\n[exit %d]", out.code)
		}
		err = out.err
	}()
	out = rr.execute(ctx, setupCtx, plan, spec, p, remoteDir, localDir, callDeadline, admitted)
	return res, err
}

func (m *Manager) acquireRemote(ctx context.Context, key string) (func(), error) {
	m.mu.Lock()
	g := m.remoteGates[key]
	if g == nil {
		g = &remoteGate{ch: make(chan struct{}, 1)}
		m.remoteGates[key] = g
	}
	g.refs++
	m.mu.Unlock()
	drop := func() {
		m.mu.Lock()
		g.refs--
		if g.refs == 0 {
			delete(m.remoteGates, key)
		}
		m.mu.Unlock()
	}
	select {
	case g.ch <- struct{}{}:
	case <-ctx.Done():
		drop()
		return nil, context.Cause(ctx)
	}
	if err := context.Cause(ctx); err != nil {
		<-g.ch
		drop()
		return nil, err
	}
	return func() { <-g.ch; drop() }, nil
}

type remoteOutcome struct {
	body    string
	code    int
	ran     bool // the control SSH ran; the result carries [exit N]
	healthy bool // transport and remote binary were fine (sweep eligibility)
	images  []Image
	err     error
}

func (rr *remoteRun) name() string { return rr.target.Name }

// execute runs one call under an already verified parent. setupCtx carries
// the remaining shared SFTP setup budget.
func (rr *remoteRun) execute(ctx, setupCtx context.Context, plan wslockremote.SyncPlan, spec remoteSpec, p parsedArgs, remoteDir, localDir string, callDeadline, admitted time.Time) (o remoteOutcome) {
	m, r := rr.m, rr.r
	if err := rr.tr.createDir(setupCtx, plan, remoteDir); err != nil {
		o.err = rr.sftpError("call directory setup", err)
		o.body = o.err.Error()
		return o
	}
	seqRemote := ""
	if spec.seq != nil {
		local := filepath.Join(localDir, "seq.txt")
		if err := os.WriteFile(local, spec.seq, 0600); err != nil {
			o.err = fmt.Errorf("remote Computer Use: cannot stage the sequence file locally")
			o.body = o.err.Error()
			return o
		}
		seqRemote = remoteDir + "/seq.txt"
		err := rr.tr.upload(setupCtx, plan, local, seqRemote)
		_ = os.Remove(local)
		if err != nil {
			o.err = rr.sftpError("sequence upload", err)
			o.body = o.err.Error()
			return o
		}
	}
	// SFTP setup runs on its own budget outside the gotto-hando deadline;
	// queue time still counts, and the Code Mode budget is re-evaluated now.
	now := m.clock()
	d, notice, err := timeoutAt(ctx, p, r.CodeMode, now)
	if err != nil {
		o.err, o.body = err, err.Error()
		return o
	}
	rem := callDeadline.Sub(admitted)
	if !r.CodeMode {
		if end, ok := ctx.Deadline(); ok {
			if ctxRem := end.Sub(now) - hostGrace; ctxRem < rem {
				rem = ctxRem
			}
		}
	}
	if rem <= 0 {
		o.err = fmt.Errorf("Computer Use deadline expired while queued")
		o.body = o.err.Error()
		return o
	}
	if d > rem {
		d = rem
	}
	if err = authorizeRequest(r); err != nil {
		o.err, o.body = err, err.Error()
		return o
	}
	words := append([]string{"gotto-hando", "local"}, spec.flags...)
	if seqRemote != "" {
		words = append(words, "-f", seqRemote)
	}
	words = append(words, "--out", remoteDir, "--cancel-on-stdin-eof", "--timeout", fmt.Sprintf("%dms", d.Milliseconds()))
	sshCtx, cancelSSH := context.WithTimeout(ctx, d+hostGrace)
	defer cancelSSH()
	if cause := context.Cause(sshCtx); cause != nil {
		o.err, o.body = cause, cause.Error()
		return o
	}
	out := m.executeNamed(sshCtx, "ssh", rr.ssh, r.WorkDir, rr.prof.SSHArgs(words...))
	o.ran, o.code = true, out.code
	text := maskIdentity(out.text, rr.target.Profile)
	body := notice + text
	cause := context.Cause(sshCtx)
	transportLost := out.code == 255 && !out.hardKilled && out.err == nil
	missing := !transportLost && out.err == nil && !out.hardKilled && missingBinary(out)
	// ssh itself terminated by a signal (code -1 with an ExitError that the
	// process layer surfaces as a host failure).
	var sshExit *exec.ExitError
	sshSignaled := out.code < 0 && !out.hardKilled && errors.As(out.err, &sshExit)
	// The remote CLI reported its own timeout/cancel while SSH succeeded:
	// input state is just as unknown as after a lost connection.
	remoteAborted := out.err == nil && !out.hardKilled && !transportLost && out.code != 0 &&
		(strings.Contains(out.text, "E_TIMEOUT") || strings.Contains(out.text, "E_CANCELED"))
	unknown := transportLost || out.hardKilled || cause != nil || sshSignaled || remoteAborted
	wasKilled := m.heldState(rr.hk)
	if unknown {
		m.setHeld(rr.hk, true)
	} else if !strings.Contains(out.text, "E_INPUT") {
		m.setHeld(rr.hk, false)
	}
	if out.code == 4 && strings.Contains(out.text, "E_INPUT") && wasKilled {
		body += fmt.Sprintf("\n[held-key warning] Keys may still be held on remote profile %q after the previous interrupted run. See --help for held-key release.\n", rr.name())
	}
	if missing {
		body += "\n" + rr.missingError().Error() + "\n"
	}
	if out.code == 4 && out.err == nil && cause == nil {
		switch {
		case strings.Contains(out.text, "E_SESSION"):
			body += "\n[remote bridge diagnostic] The remote host has no usable GUI session (E_SESSION). An SSH-started gotto-hando reaches the desktop only through `gotto-hando --bridge`, started by the user inside the logged-on GUI session of that host (for example a logon task or a terminal in that session); Werkschaft never starts, stops, or supervises it. Nothing was injected. See `gotto-hando --help-remote` on that host.\n"
			body += rr.readiness(ctx)
		case strings.Contains(out.text, "E_PERMISSION"):
			body += "\n[remote permission diagnostic] The remote bridge lacks desktop permissions (E_PERMISSION). Grant them on that host (see `gotto-hando --help-macos` or `--help-windows` there); on macOS request them with ws/computer_use(args: [\"local\", \"--request-perms\"], target: \"remote\").\n"
			body += rr.readiness(ctx)
		}
	}
	if cause != nil {
		body = cause.Error() + "\n" + body
		o.err = cause
	}
	if out.err != nil {
		o.err = out.err
		body = "Computer Use host failure: " + out.err.Error() + "\n" + body
	}
	if out.hardKilled {
		o.err = fmt.Errorf("Computer Use hard-killed after stdin EOF grace")
		body = o.err.Error() + "\n" + body
	}
	if transportLost {
		o.err = fmt.Errorf("%w: ssh to remote profile %q exited 255 mid-run; the call was not replayed", errRemoteTransport, rr.name())
		body = o.err.Error() + "\n" + body
	}
	if unknown {
		reason := "deadline or cancellation"
		switch {
		case transportLost:
			reason = "SSH connection lost"
		case out.hardKilled:
			reason = "hard-killed"
		case errors.Is(cause, context.DeadlineExceeded):
			reason = "host deadline expired"
		case cause != nil:
			reason = "cancelled"
		case sshSignaled:
			reason = "ssh terminated by a signal"
		case remoteAborted:
			reason = "remote gotto-hando reported a timeout or cancellation"
		}
		body += fmt.Sprintf("\n[held-key warning] The remote run on profile %q ended without a confirmed clean exit (%s) and was not replayed. Keys may still be held or input partially applied on the remote desktop: inspect it read-only first (args [\"local\", \"qinfo\"] or a capture, target \"remote\") before retrying.\n", rr.name(), reason)
	}
	o.healthy = !transportLost && out.err == nil && !out.hardKilled && !missing && !sshSignaled
	// Partial captures are still fetched when SSH itself succeeded, including
	// after a remote CLI error, timeout or cancel.
	if !transportLost && !out.hardKilled && !sshSignaled && cause == nil && out.err == nil && !missing && context.Cause(ctx) == nil {
		fetchCtx, cancelFetch := context.WithTimeout(ctx, remoteFetchBudget)
		if err := rr.tr.download(fetchCtx, plan, remoteDir, localDir); err != nil {
			body += fmt.Sprintf("\n[remote capture warning] %s\n", rr.sftpError("capture fetch", err).Error())
		}
		cancelFetch()
		o.images = readImages(localDir)
	}
	o.body = body
	return o
}

// cleanup removes the remote per-call dir under its own bounded context that
// survives caller cancellation. A failure is visible and owes the profile a
// stale-dir sweep on its next healthy call.
func (rr *remoteRun) cleanup(ctx context.Context, plan wslockremote.SyncPlan, remoteDir string, healthy bool) string {
	m := rr.m
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), remoteCleanupBudget)
	defer cancel()
	if err := rr.tr.remove(cctx, plan, remoteDir); err != nil {
		m.mu.Lock()
		m.remoteSweep[rr.key] = true
		m.mu.Unlock()
		return fmt.Sprintf("\n[remote cleanup warning] Remote profile %q: per-call directory %s was not removed (%s). The next successful remote call over this profile sweeps %s entries older than 24h.\n",
			rr.name(), remoteDir, sftpClass(err), wslockremote.SFTPCallDirParent)
	}
	if !healthy {
		return ""
	}
	m.mu.Lock()
	owed := m.remoteSweep[rr.key]
	m.mu.Unlock()
	if owed && rr.tr.sweep(cctx, plan, m.clock().Add(-remoteSweepAge)) == nil {
		m.mu.Lock()
		delete(m.remoteSweep, rr.key)
		m.mu.Unlock()
	}
	return ""
}

// standalone runs --help* / --version on the target host itself.
func (rr *remoteRun) standalone(ctx context.Context, flag string) (Result, error) {
	if err := authorizeRequest(rr.r); err != nil {
		return Result{}, err
	}
	if cause := context.Cause(ctx); cause != nil {
		return Result{Text: cause.Error()}, cause
	}
	out := rr.m.executeNamed(ctx, "ssh", rr.ssh, rr.r.WorkDir, rr.prof.SSHArgs("gotto-hando", flag))
	body := maskIdentity(out.text, rr.target.Profile)
	var err error
	switch {
	case out.err != nil:
		err = out.err
		body = "Computer Use host failure: " + out.err.Error() + "\n" + body
	case out.code == 255 && !out.hardKilled:
		err = fmt.Errorf("%w: ssh to remote profile %q exited 255", errRemoteTransport, rr.name())
		body = err.Error() + "\n" + body
	case !out.hardKilled && missingBinary(out):
		body += "\n" + rr.missingError().Error() + "\n"
	}
	if cause := context.Cause(ctx); cause != nil {
		body = cause.Error() + "\n" + body
		err = cause
	}
	if out.hardKilled {
		err = fmt.Errorf("Computer Use hard-killed after stdin EOF grace")
		body = err.Error() + "\n" + body
	}
	return Result{Text: body + fmt.Sprintf("\n[exit %d]", out.code)}, err
}

// checkVersion probes the remote gotto-hando over the profile, cached per
// connection for 30s. Transport failures and cancellation are not cached.
func (rr *remoteRun) checkVersion(ctx context.Context) error {
	m := rr.m
	now := m.clock()
	m.mu.Lock()
	e, ok := m.remoteProbes[rr.key]
	m.mu.Unlock()
	if ok && !now.Before(e.at) && now.Sub(e.at) < remoteCacheTTL {
		return e.err
	}
	budget := m.probeTimeout
	if budget <= 0 {
		budget = remoteProbeBudget
	}
	pctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	out := m.executeNamed(pctx, "ssh", rr.ssh, rr.r.WorkDir, rr.prof.SSHArgs("gotto-hando", "--version"))
	cacheable := false
	var err error
	switch {
	case out.err != nil:
		err = fmt.Errorf("remote profile %q: gotto-hando version probe failed: %v", rr.name(), out.err)
	case pctx.Err() != nil:
		err = fmt.Errorf("remote profile %q: gotto-hando version probe did not finish: %v", rr.name(), context.Cause(pctx))
	case out.code == 255:
		err = fmt.Errorf("%w: ssh to remote profile %q failed before anything ran (exit 255)%s", errRemoteTransport, rr.name(), excerpt(maskIdentity(out.text, rr.target.Profile)))
	case missingBinary(out):
		err, cacheable = rr.missingError(), true
	case out.code != 0:
		err = fmt.Errorf("remote profile %q: gotto-hando --version exited %d%s", rr.name(), out.code, excerpt(maskIdentity(out.text, rr.target.Profile)))
		cacheable = true
	default:
		if _, perr := parseVersionAtLeast(maskIdentity(out.stdout, rr.target.Profile), remoteMinMajor, remoteMinMinor, remoteMinPatch); perr != nil {
			err = fmt.Errorf("remote profile %q: %v; nothing ran", rr.name(), perr)
		}
		cacheable = true
	}
	if cacheable && ctx.Err() == nil {
		m.mu.Lock()
		if len(m.remoteProbes) >= 32 {
			clear(m.remoteProbes)
		}
		m.remoteProbes[rr.key] = remoteProbe{err: err, at: now}
		m.mu.Unlock()
	}
	return err
}

// readiness runs a remote qinfo over the same profile (never the local
// desktop), cached per connection for 30s.
func (rr *remoteRun) readiness(ctx context.Context) string {
	m := rr.m
	now := m.clock()
	m.mu.Lock()
	cached, ok := m.remoteDiags[rr.key]
	m.mu.Unlock()
	if ok && !now.Before(cached.at) && now.Sub(cached.at) < remoteCacheTTL {
		return cached.text
	}
	budget := m.probeTimeout
	if budget <= 0 {
		budget = remoteProbeBudget
	}
	qctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	out := m.executeNamed(qctx, "ssh", rr.ssh, rr.r.WorkDir, rr.prof.SSHArgs("gotto-hando", "local", "qinfo", "--cancel-on-stdin-eof", "--timeout", "5s"))
	if out.hardKilled {
		m.setHeld(rr.hk, true)
	}
	text := fmt.Sprintf("\n[readiness: remote qinfo on profile %q]\n", rr.name()) + maskIdentity(out.text, rr.target.Profile) + fmt.Sprintf("\n[qinfo exit %d]\n", out.code)
	if out.err != nil {
		text += out.err.Error() + "\n"
	}
	m.mu.Lock()
	if len(m.remoteDiags) >= 32 {
		clear(m.remoteDiags)
	}
	m.remoteDiags[rr.key] = diagnostic{text, now}
	m.mu.Unlock()
	return text
}

func (rr *remoteRun) missingError() error {
	osName := rr.target.Profile.OSHint
	if osName == "" {
		osName = "unknown"
	}
	return fmt.Errorf("[remote diagnostic] gotto-hando was not found on the remote PATH of profile %q (os: %s). Install gotto-hando >= %s on that host so `gotto-hando --version` succeeds over SSH; nothing ran.", rr.name(), osName, remoteMinVersion)
}

// parentError forwards an actionable parent refusal verbatim (its text is
// fixed and listing-free); any other failure is reduced to its class.
func (rr *remoteRun) parentError(err error) error {
	var refusal *wslockremote.SFTPParentError
	if errors.As(err, &refusal) {
		return fmt.Errorf("remote Computer Use over profile %q refused before creating a call directory: %w; nothing ran", rr.name(), refusal)
	}
	return rr.sftpError("call directory parent check", err)
}

// sftpError reports a remote file step without raw client output or config.
func (rr *remoteRun) sftpError(step string, err error) error {
	return fmt.Errorf("remote %s failed over profile %q (%s)", step, rr.name(), sftpClass(err))
}

func sftpClass(err error) string {
	var exitErr *exec.ExitError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &exitErr):
		return fmt.Sprintf("sftp exit %d", exitErr.ExitCode())
	}
	return "sftp transport failure"
}

// missingBinary detects a remote shell that could not find gotto-hando before
// it printed anything (POSIX exit 127, cmd.exe / PowerShell "not recognized").
func missingBinary(out processResult) bool {
	if out.code == 127 {
		return true
	}
	if strings.TrimSpace(out.stdout) != "" {
		return false
	}
	lower := strings.ToLower(out.text)
	return strings.Contains(lower, "command not found") || strings.Contains(lower, "is not recognized")
}

// maskIdentity redacts the profile's identity file (full path, either slash
// form, and basename) from SSH stdout/stderr before it reaches a result.
func maskIdentity(text string, p wslockremote.Profile) string {
	id := p.IdentityFile
	if id == "" || text == "" {
		return text
	}
	secrets := []string{id, filepath.ToSlash(id), strings.ReplaceAll(id, "/", `\`)}
	if base := filepath.Base(filepath.ToSlash(id)); len(base) >= 3 {
		secrets = append(secrets, base)
	}
	if i := strings.LastIndexAny(id, `/\`); i >= 0 && len(id)-i-1 >= 3 {
		secrets = append(secrets, id[i+1:])
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, "<identity>")
	}
	return text
}

func excerpt(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) > remoteExcerptLimit {
		s = s[len(s)-remoteExcerptLimit:]
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
		s = "..." + s
	}
	return ": " + s
}
