package wsdashboard

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wscred"
)

var errHarnessAuthCLIUnavailable = errors.New("cli_unavailable")

// harnessAuthProvider describes a harness whose default-account interactive
// CLI login (and, for probed providers, auth-hold latch) is managed through
// /settings?section=account without extracting third-party OAuth or Keychain
// tokens (D15, D17, D18). Allowed login modes come from wscred.SlotLoginModes.
type harnessAuthProvider struct {
	harness string
	label   string
	state   func() harnessAuthSnapshot
	// resolveCmd returns the login executable, args, and environment for mode.
	resolveCmd func(mode wscred.SlotLoginMode) (exe string, args []string, env []string, err error)
	// loginEnv, when set, builds the login environment; it is used even when
	// the harnessAuthCmd test hook replaces the executable and args.
	loginEnv func() []string
	// opensAuthorizeURL makes the daemon open a parsed authorize URL itself
	// (for CLIs that only print it); otherwise only a device-mode verify URL is
	// auto-opened, matching account_slot_signin.go.
	opensAuthorizeURL    bool
	clearHoldAndReverify func() bool
	// signInBlocked reports that the CLI login would target a different account
	// than the one this provider currently reports (e.g. a named slot is active).
	signInBlocked func() bool
}

// harnessAuthSnapshot is the viewer-facing status of one single-account
// harness auth provider. Served purely from memory (zero disk/subprocess I/O).
// SlotID names the account slot the status describes ("default" for the
// implicit Keychain account), empty for providers without slots.
type harnessAuthSnapshot struct {
	HarnessBinaryStatus
	Harness        string                  `json:"harness"`
	Label          string                  `json:"label"`
	SingleSlot     bool                    `json:"single_slot"`
	SlotID         string                  `json:"slot_id,omitempty"`
	Available      bool                    `json:"available"`
	Probed         bool                    `json:"probed"`
	Probing        bool                    `json:"probing"`
	AuthRequired   bool                    `json:"auth_required"`
	BilledLatch    bool                    `json:"billed_latch,omitempty"`
	Status         string                  `json:"status,omitempty"`
	SignIn         harnessAuthSignInStatus `json:"sign_in"`
	Install        *harnessInstallInfo     `json:"install,omitempty"`
	InstallAttempt *harnessInstallAttempt  `json:"install_attempt,omitempty"`
}

// harnessAuthSignInStatus tracks an in-progress single-account CLI login
// attempt. Auth URLs are cleared immediately on completion, failure, or cancel.
type harnessAuthSignInStatus struct {
	State         string `json:"state"`
	Attempt       string `json:"attempt,omitempty"`
	Harness       string `json:"harness,omitempty"`
	Mode          string `json:"mode,omitempty"`
	Reason        string `json:"reason,omitempty"`
	AuthorizeURL  string `json:"authorize_url,omitempty"`
	VerifyURL     string `json:"verify_url,omitempty"`
	UserCode      string `json:"user_code,omitempty"`
	CallbackReady bool   `json:"callback_ready,omitempty"`
	StdinReady    bool   `json:"stdin_ready,omitempty"`
	BrowserError  bool   `json:"browser_error,omitempty"`
}

// harnessAuthManager holds at most one in-progress single-account harness CLI
// sign-in across HTTP requests. When both managers are locked, always acquire
// slotSignIn.mu before harnessAuth.mu; never acquire them in reverse order.
type harnessAuthManager struct {
	mu           sync.Mutex
	stdinMu      sync.Mutex
	state        harnessAuthSignInStatus
	cancel       context.CancelFunc
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	callbackPort int
	closed       bool
}

func (m *harnessAuthManager) status() harnessAuthSignInStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.State == "" {
		return harnessAuthSignInStatus{State: "idle"}
	}
	return m.state
}

func (m *harnessAuthManager) statusFor(harness string) harnessAuthSignInStatus {
	st := m.status()
	if st.Harness != "" && st.Harness != harness {
		return harnessAuthSignInStatus{State: "idle"}
	}
	return st
}

func (m *harnessAuthManager) stop() {
	m.mu.Lock()
	m.closed = true
	cancel := m.cancel
	stdin := m.stdin
	m.stdin = nil
	m.mu.Unlock()
	if stdin != nil {
		m.stdinMu.Lock()
		_ = stdin.Close()
		m.stdinMu.Unlock()
	}
	// Cancelling the context kills the process tree through cmd.Cancel.
	if cancel != nil {
		cancel()
	}
}

func (d *Daemon) harnessAuthProviders() []harnessAuthProvider {
	var providers []harnessAuthProvider
	if d.planUsage != nil {
		providers = d.planUsage.harnessAuthProviders()
	}
	return d.defaultLoginProviders(providers)
}

func (d *Daemon) findHarnessAuthProvider(harness string) (harnessAuthProvider, bool) {
	for _, p := range d.harnessAuthProviders() {
		if p.harness == harness {
			return p, true
		}
	}
	return harnessAuthProvider{}, false
}

func (d *Daemon) harnessAuthSnapshots() []harnessAuthSnapshot {
	providers := d.harnessAuthProviders()

	out := make([]harnessAuthSnapshot, 0, len(providers))
	for _, p := range providers {
		snap := p.state()
		if d.harnessAuthCmd != nil {
			snap.Available = true
		}
		snap.SignIn = d.harnessAuth.statusFor(p.harness)
		out = append(out, snap)
	}
	out = d.withHarnessBinaryStatus(out)
	for i := range out {
		out[i] = d.withHarnessInstallStatus(out[i])
	}
	return out
}

func (d *Daemon) handleAccountHarnessAuth(w http.ResponseWriter, r *http.Request, action string) {
	if action == "harness-auth/status" {
		d.writeHarnessAuthStatus(w, r)
		return
	}
	if !loopbackPeer(r.RemoteAddr) && !remoteHarnessAccountAction(action) {
		accountError(w, http.StatusForbidden, "loopback_required")
		return
	}
	switch action {
	case "harness-auth/start":
		d.handleAccountHarnessAuthStart(w, r)
	case "harness-auth/complete":
		d.handleAccountHarnessAuthComplete(w, r)
	case "harness-auth/cancel":
		d.handleAccountHarnessAuthCancel(w, r)
	case "harness-auth/reverify":
		d.handleAccountHarnessAuthReverify(w, r)
	default:
		accountError(w, http.StatusNotFound, "not_found")
	}
}

func (d *Daemon) handleAccountHarnessAuthStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Harness  string `json:"harness"`
		Mode     string `json:"mode"`
		CopyOnly bool   `json:"copy_only"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	harness := strings.TrimSpace(body.Harness)
	mode := wscred.SlotLoginMode(strings.TrimSpace(body.Mode))
	remote := !localViewer(r)
	if remote {
		body.CopyOnly = true
		if forced := d.harnesses[harness].RemoteLoginMode; forced != "" {
			mode = forced
		}
	}
	if mode == "" {
		mode = wscred.SlotLoginModeBrowser
	}
	provider, ok := d.findHarnessAuthProvider(harness)
	if !ok {
		accountError(w, http.StatusBadRequest, "harness_auth_unsupported")
		return
	}
	if !slices.Contains(wscred.SlotLoginModes(harness), mode) {
		accountError(w, http.StatusBadRequest, "harness_auth_unsupported")
		return
	}
	if remote && !d.harnessAuthInstalled(provider) {
		accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
		return
	}
	if provider.signInBlocked != nil && provider.signInBlocked() {
		accountError(w, http.StatusConflict, "harness_auth_slot_active")
		return
	}

	var (
		exe  string
		args []string
		env  []string
		err  error
	)
	if d.harnessAuthCmd != nil {
		exe, args, err = d.harnessAuthCmd(harness, mode)
		if provider.loginEnv != nil {
			env = provider.loginEnv()
		}
		if err != nil {
			accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
			return
		}
	} else {
		exe, args, env, err = provider.resolveCmd(mode)
		if err != nil {
			accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
			return
		}
	}

	m := &d.harnessAuth
	d.slotSignIn.mu.Lock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		d.slotSignIn.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "harness_auth_unavailable")
		return
	}
	if m.cancel != nil || d.slotSignIn.cancel != nil {
		m.mu.Unlock()
		d.slotSignIn.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_in_progress")
		return
	}

	timeout := d.harnessAuthTimeout
	if timeout <= 0 {
		timeout = defaultSlotSignInTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	attempt := uuid.NewString()
	m.cancel = cancel
	m.cmd = nil
	m.stdin = nil
	m.callbackPort = 0
	m.state = harnessAuthSignInStatus{
		State:   "starting",
		Attempt: attempt,
		Harness: harness,
		Mode:    string(mode),
	}
	resp := m.state
	m.mu.Unlock()
	d.slotSignIn.mu.Unlock()

	openFn := d.openSystem
	if body.CopyOnly {
		openFn = nil
	}
	env = d.binaryEnvironment(harness, env)
	if remote && d.harnesses[harness].SuppressRemoteLoginBrowser && runtime.GOOS != "windows" {
		// Apply last so a binary environment hook cannot restore the host
		// opener. An empty environment otherwise inherits the daemon's.
		if len(env) == 0 {
			env = os.Environ()
		}
		env = applyEnvContract(env, map[string]string{"BROWSER": "/usr/bin/false"}, nil, false)
	}
	go d.runHarnessAuth(ctx, attempt, mode, provider, exe, args, env, openFn)
	writeHarnessAuthSignIn(w, r, http.StatusAccepted, resp)
}

func (d *Daemon) runHarnessAuth(
	ctx context.Context,
	attempt string,
	mode wscred.SlotLoginMode,
	provider harnessAuthProvider,
	exe string,
	args, env []string,
	openBrowser func(string) error,
) {
	m := &d.harnessAuth
	// CommandContext guarantees Cancel never fires after Wait has reaped the
	// child, so the process-group kill can never hit a recycled PID/PGID.
	cmd := exec.CommandContext(ctx, exe, args...)
	configureSlotLoginCmd(cmd)
	cmd.Cancel = func() error {
		killSlotLoginProcessTree(cmd)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	if len(env) > 0 {
		cmd.Env = env
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		d.finishHarnessAuth(attempt, "failed", "login_failed")
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		d.finishHarnessAuth(attempt, "failed", "login_failed")
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		d.finishHarnessAuth(attempt, "failed", "login_failed")
		return
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		// CommandContext refuses to start once ctx is done; keep the cancel and
		// timeout outcomes distinct from a missing CLI.
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				d.finishHarnessAuth(attempt, "failed", "timed_out")
			} else {
				d.finishHarnessAuth(attempt, "cancelled", "")
			}
			return
		}
		d.finishHarnessAuth(attempt, "failed", "cli_unavailable")
		return
	}

	m.mu.Lock()
	if m.state.Attempt == attempt {
		m.cmd = cmd
		m.stdin = stdin
		m.state.StdinReady = true
		if m.state.State == "starting" {
			m.state.State = "waiting"
		}
	} else {
		_ = stdin.Close()
	}
	m.mu.Unlock()

	var openOnce sync.Once
	scanStream := func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 8192), 64*1024)
		for scanner.Scan() {
			authURL, verifyURL, userCode, cbPort := wscred.ParseSlotLoginLine(scanner.Text())
			if authURL == "" && verifyURL == "" && userCode == "" && cbPort == 0 {
				continue
			}
			var browserTarget string
			m.mu.Lock()
			if m.state.Attempt == attempt {
				if authURL != "" {
					m.state.AuthorizeURL = authURL
					if provider.opensAuthorizeURL && openBrowser != nil {
						browserTarget = authURL
					}
				}
				if verifyURL != "" {
					m.state.VerifyURL = verifyURL
					if mode == wscred.SlotLoginModeDeviceAuth && openBrowser != nil {
						browserTarget = verifyURL
					}
				}
				if userCode != "" {
					m.state.UserCode = userCode
				}
				if cbPort > 0 {
					m.callbackPort = cbPort
					m.state.CallbackReady = true
				}
				if m.state.State == "starting" {
					m.state.State = "waiting"
				}
			}
			m.mu.Unlock()
			if browserTarget != "" {
				openOnce.Do(func() {
					if openBrowser(browserTarget) != nil {
						m.mu.Lock()
						if m.state.Attempt == attempt {
							m.state.BrowserError = true
						}
						m.mu.Unlock()
					}
				})
			}
		}
	}

	var scanWG sync.WaitGroup
	scanWG.Add(2)
	go func() { defer scanWG.Done(); scanStream(stdout) }()
	go func() { defer scanWG.Done(); scanStream(stderr) }()
	scanWG.Wait()

	waitErr := cmd.Wait()

	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			d.finishHarnessAuth(attempt, "failed", "timed_out")
		} else {
			d.finishHarnessAuth(attempt, "cancelled", "")
		}
		return
	}
	if waitErr != nil {
		d.finishHarnessAuth(attempt, "failed", "login_failed")
		return
	}
	d.notifyAccountSignedIn(provider.harness, wscred.DefaultAccountSlotID)
	d.finishHarnessAuth(attempt, "succeeded", "")
	if provider.clearHoldAndReverify != nil {
		provider.clearHoldAndReverify()
	}
	d.refreshSupportChoices(provider.harness)
	d.accountChanged()
}

func (d *Daemon) finishHarnessAuth(attempt, state, reason string) {
	m := &d.harnessAuth
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Attempt != attempt {
		return
	}
	// Clear auth URLs and stdin handles on completion/failure/cancel (D18).
	m.state.State = state
	m.state.Reason = reason
	m.state.AuthorizeURL = ""
	m.state.VerifyURL = ""
	m.state.UserCode = ""
	m.state.CallbackReady = false
	m.state.StdinReady = false
	m.state.BrowserError = false
	m.callbackPort = 0
	m.cmd = nil
	stdin := m.stdin
	m.stdin = nil
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if stdin != nil {
		m.stdinMu.Lock()
		_ = stdin.Close()
		m.stdinMu.Unlock()
	}
}

func (d *Daemon) handleAccountHarnessAuthComplete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Harness string `json:"harness"`
		Attempt string `json:"attempt"`
		Input   string `json:"input"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	trimmed := strings.TrimSpace(body.Input)
	if body.Attempt == "" || trimmed == "" {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	m := &d.harnessAuth
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "harness_auth_unavailable")
		return
	}
	if m.cancel == nil || body.Attempt != m.state.Attempt || (body.Harness != "" && body.Harness != m.state.Harness) {
		m.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_changed")
		return
	}
	if m.state.Mode != string(wscred.SlotLoginModeBrowser) {
		m.mu.Unlock()
		accountError(w, http.StatusConflict, "callback_not_ready")
		return
	}
	port := m.callbackPort
	stdin := m.stdin
	m.mu.Unlock()

	lower := strings.ToLower(trimmed)
	looksURL := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.Contains(lower, "://")
	if looksURL {
		targetURL, err := wscred.ValidateLoopbackCallbackReplay(trimmed, port)
		if err != nil {
			switch {
			case errors.Is(err, wscred.ErrSlotCallbackInvalidHost):
				accountError(w, http.StatusUnprocessableEntity, "callback_host_not_loopback")
			case errors.Is(err, wscred.ErrSlotCallbackPortMismatch):
				if port <= 0 {
					accountError(w, http.StatusConflict, "callback_not_ready")
				} else {
					accountError(w, http.StatusUnprocessableEntity, "callback_port_mismatch")
				}
			default:
				accountError(w, http.StatusUnprocessableEntity, "invalid_callback_url")
			}
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, nil)
		if err != nil {
			accountError(w, http.StatusUnprocessableEntity, "invalid_callback_url")
			return
		}
		resp, err := slotCallbackReplayClient.Do(req)
		if err != nil {
			accountError(w, http.StatusBadGateway, "callback_replay_failed")
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			accountError(w, http.StatusUnprocessableEntity, "callback_rejected")
			return
		}
		writeHarnessAuthSignIn(w, r, http.StatusAccepted, m.status())
		return
	}

	// Non-URL input is written directly to the login subprocess's open stdin
	// pipe without logging or echoing the code (D17 + D18).
	code, err := wscred.ValidateAuthCodeInput(trimmed)
	if err != nil {
		accountError(w, http.StatusUnprocessableEntity, "invalid_auth_code")
		return
	}
	if stdin == nil {
		accountError(w, http.StatusConflict, "stdin_not_ready")
		return
	}
	m.stdinMu.Lock()
	_, writeErr := io.WriteString(stdin, code+"\n")
	m.stdinMu.Unlock()
	if writeErr != nil {
		accountError(w, http.StatusConflict, "stdin_write_failed")
		return
	}
	writeHarnessAuthSignIn(w, r, http.StatusAccepted, m.status())
}

func (d *Daemon) handleAccountHarnessAuthCancel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Harness string `json:"harness"`
		Attempt string `json:"attempt"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	m := &d.harnessAuth
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "harness_auth_unavailable")
		return
	}
	if m.cancel == nil || body.Attempt == "" || body.Attempt != m.state.Attempt || (body.Harness != "" && body.Harness != m.state.Harness) {
		m.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_changed")
		return
	}
	m.state.State = "cancelling"
	cancel := m.cancel
	resp := m.state
	m.mu.Unlock()

	cancel()
	writeHarnessAuthSignIn(w, r, http.StatusAccepted, resp)
}

func (d *Daemon) handleAccountHarnessAuthReverify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Harness string `json:"harness"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	harness := strings.TrimSpace(body.Harness)
	provider, ok := d.findHarnessAuthProvider(harness)
	if !ok {
		accountError(w, http.StatusBadRequest, "harness_auth_unsupported")
		return
	}
	if (!localViewer(r) && !d.harnessAuthInstalled(provider)) ||
		provider.clearHoldAndReverify == nil || !provider.clearHoldAndReverify() {
		accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
		return
	}
	d.refreshSupportChoices(provider.harness)
	d.accountChanged()
	snap := provider.state()
	if d.harnessAuthCmd != nil {
		snap.Available = true
	}
	snap.SignIn = d.harnessAuth.statusFor(provider.harness)
	if binary := d.harnessBinary(provider.harness); binary != nil && binary.Status != nil {
		snap.HarnessBinaryStatus = binary.Status()
		snap.Available = harnessUpdateBinaryAvailable(snap.HarnessBinaryStatus)
	}
	snap = d.withHarnessInstallStatus(snap)
	if !localViewer(r) {
		writeJSON(w, http.StatusAccepted, remoteHarnessAuthSnapshot(snap))
		return
	}
	writeJSON(w, http.StatusAccepted, snap)
}
