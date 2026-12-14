package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	defaultSlotSignInTimeout = 5 * time.Minute
)

// accountSlotSignIn tracks one in-progress harness CLI slot sign-in across
// HTTP requests (D14 + D18). When both managers are locked, always acquire
// slotSignIn.mu before harnessAuth.mu; never acquire them in reverse order.
type accountSlotSignIn struct {
	// mutationMu serializes start preparation with slot removal before cancel is armed.
	mutationMu   sync.Mutex
	mu           sync.Mutex
	stdinMu      sync.Mutex
	state        accountSlotSignInStatus
	cancel       context.CancelFunc
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	callbackPort int
	closed       bool
}

type accountSlotSignInStatus struct {
	Reauth        bool   `json:"reauth,omitempty"`
	State         string `json:"state"`
	Attempt       string `json:"attempt,omitempty"`
	Harness       string `json:"harness,omitempty"`
	SlotID        string `json:"slot_id,omitempty"`
	Label         string `json:"label,omitempty"`
	Mode          string `json:"mode,omitempty"`
	Reason        string `json:"reason,omitempty"`
	AuthorizeURL  string `json:"authorize_url,omitempty"`
	VerifyURL     string `json:"verify_url,omitempty"`
	UserCode      string `json:"user_code,omitempty"`
	CallbackReady bool   `json:"callback_ready,omitempty"`
	StdinReady    bool   `json:"stdin_ready,omitempty"`
	BrowserError  bool   `json:"browser_error,omitempty"`
}

func (s *accountSlotSignIn) status() accountSlotSignInStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.State == "" {
		return accountSlotSignInStatus{State: "idle"}
	}
	return s.state
}

func (s *accountSlotSignIn) stop() {
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	stdin := s.stdin
	s.stdin = nil
	s.mu.Unlock()
	if stdin != nil {
		s.stdinMu.Lock()
		_ = stdin.Close()
		s.stdinMu.Unlock()
	}
	// Cancelling the context kills the process tree through cmd.Cancel.
	if cancel != nil {
		cancel()
	}
}

var slotSlugCleanRe = regexp.MustCompile(`[^a-z0-9_-]+`)

func deriveSlotID(harness, rawID, label string) string {
	id := strings.TrimSpace(strings.ToLower(rawID))
	if id != "" {
		return id
	}
	base := strings.TrimSpace(strings.ToLower(label))
	base = slotSlugCleanRe.ReplaceAllString(base, "-")
	base = strings.Trim(base, "-_")
	if len(base) > 32 {
		base = base[:32]
	}
	suffix := uuid.NewString()[:8]
	if base != "" && base != wscred.DefaultAccountSlotID {
		cand := base + "-" + suffix
		if wscred.ValidAccountSlotID(cand) {
			return cand
		}
	}
	return harness + "-" + suffix
}

func replaceEnvVar(env []string, key, value string) []string {
	return setEnvVarFold(env, key, value, envFoldDefault())
}

// notifyAccountSignedIn forwards a committed, succeeded login to the agent host
// without holding any login controller mutex.
func (d *Daemon) notifyAccountSignedIn(harness, slotID string) {
	if d == nil {
		return
	}
	if host, ok := d.agents.(AgentSignInHost); ok {
		host.AccountSignedIn(harness, slotID)
	}
}

func (d *Daemon) handleAccountSlotSignIn(w http.ResponseWriter, r *http.Request, action string) {
	s := &d.slotSignIn
	if action == "slots/sign-in/status" {
		writeJSON(w, http.StatusOK, s.status())
		return
	}
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	switch action {
	case "slots/sign-in/cancel":
		d.handleAccountSlotSignInCancel(w, r)
	case "slots/sign-in/complete":
		d.handleAccountSlotSignInComplete(w, r)
	case "slots/sign-in/start":
		d.handleAccountSlotSignInStart(w, r)
	default:
		accountError(w, http.StatusNotFound, "not_found")
	}
}

func (d *Daemon) handleAccountSlotSignInStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Harness  string `json:"harness"`
		SlotID   string `json:"slot_id"`
		Label    string `json:"label"`
		Mode     string `json:"mode"`
		CopyOnly bool   `json:"copy_only"`
		Activate bool   `json:"activate"`
		Reauth   bool   `json:"reauth"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	harness := strings.TrimSpace(body.Harness)
	mode := wscred.SlotLoginMode(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = wscred.SlotLoginModeBrowser
	}
	isAgy := isAgySlotHarness(harness)
	var (
		defaultCmd  string
		defaultArgs []string
		envKey      string
		err         error
	)
	if isAgy {
		// AgY's slot login builds its own args/env once the slot dir exists.
		if mode != wscred.SlotLoginModeBrowser {
			accountError(w, http.StatusBadRequest, "account_slot_unsupported")
			return
		}
	} else if defaultCmd, defaultArgs, envKey, err = wscred.SlotLoginCommandSpec(harness, mode); err != nil {
		accountError(w, http.StatusBadRequest, "account_slot_unsupported")
		return
	}
	d.slotSignIn.mutationMu.Lock()
	defer d.slotSignIn.mutationMu.Unlock()
	slotID := strings.TrimSpace(strings.ToLower(body.SlotID))
	if !body.Reauth {
		slotID = deriveSlotID(harness, body.SlotID, body.Label)
	}
	if !wscred.ValidAccountSlotID(slotID) || slotID == wscred.DefaultAccountSlotID {
		accountError(w, http.StatusBadRequest, "invalid_slot_id")
		return
	}
	label := strings.TrimSpace(body.Label)
	// An unlabelled new AgY slot is named after the signed-in account email.
	labelFromEmail := isAgy && label == "" && !body.Reauth
	var slotDir string
	// Repeat this lookup under s.mu before arming cancel, including all ownership checks.
	resolveReauth := func() (int, string) {
		existing, exists := d.accountSlots.ResolveSlot(harness, slotID)
		if !exists {
			return http.StatusNotFound, "account_slot_not_found"
		}
		if !existing.Managed {
			return http.StatusBadRequest, "unmanaged_slot_unsupported"
		}
		cleanBaseDir := wscred.StripWindowsExtendedPrefix(strings.TrimSpace(d.dir))
		slotDir = wscred.StripWindowsExtendedPrefix(strings.TrimSpace(existing.ConfigDir))
		if cleanBaseDir == "" || slotDir == "" {
			return http.StatusBadRequest, "invalid_config_dir"
		}
		cleanBaseDir = filepath.Clean(cleanBaseDir)
		slotDir = filepath.Clean(slotDir)
		if !withinDir(slotDir, filepath.Join(cleanBaseDir, "slots", harness)) {
			return http.StatusBadRequest, "invalid_config_dir"
		}
		label = strings.TrimSpace(existing.Label)
		if label == "" {
			label = existing.ID
		}
		return 0, ""
	}
	if body.Reauth {
		if code, reason := resolveReauth(); code != 0 {
			accountError(w, code, reason)
			return
		}
	}
	if label == "" {
		label = slotID
	}
	if utf8.RuneCountInString(label) > 80 {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if !body.Reauth {
		if _, exists := d.accountSlots.ResolveSlot(harness, slotID); exists {
			accountError(w, http.StatusConflict, "slot_exists")
			return
		}
	}

	var exe string
	var args []string
	if d.slotLoginCmd != nil {
		exe, args, err = d.slotLoginCmd(harness, mode)
		if err != nil {
			accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
			return
		}
	} else if isAgy {
		exe, args, err = d.resolveAgySlotLoginCmd()
		if err != nil {
			accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
			return
		}
	} else {
		if binary := d.harnessBinary(harness); binary != nil && binary.Launch != nil {
			var pre []string
			exe, pre, err = binary.Launch()
			defaultArgs = append(pre, defaultArgs...)
		} else {
			exe, err = exec.LookPath(defaultCmd)
		}
		if err != nil {
			accountError(w, http.StatusServiceUnavailable, "cli_unavailable")
			return
		}
		args = defaultArgs
	}

	s := &d.slotSignIn
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	if s.cancel != nil {
		s.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_in_progress")
		return
	}
	d.harnessAuth.mu.Lock()
	harnessBusy := d.harnessAuth.cancel != nil
	d.harnessAuth.mu.Unlock()
	if harnessBusy {
		s.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_in_progress")
		return
	}

	if body.Reauth {
		if code, reason := resolveReauth(); code != 0 {
			s.mu.Unlock()
			accountError(w, code, reason)
			return
		}
		err = os.MkdirAll(slotDir, 0o700)
		if err == nil {
			err = wscred.RestrictPrivateDir(slotDir)
		}
	} else {
		slotDir, err = wscred.CreateManagedSlotDirUnder(d.dir, harness, slotID)
	}
	if err != nil {
		s.mu.Unlock()
		accountError(w, http.StatusInternalServerError, "slot_dir_failed")
		return
	}
	releaseTempDeny := wscred.RegisterTempSlotDir(slotDir)

	var env []string
	if isAgy {
		geminiDir := wscred.AgyGeminiDir(slotDir)
		dirErr := os.MkdirAll(geminiDir, 0o700)
		if dirErr == nil {
			dirErr = wscred.RestrictPrivateDir(geminiDir)
		}
		if dirErr != nil {
			s.mu.Unlock()
			releaseTempDeny()
			if !body.Reauth {
				_ = os.RemoveAll(slotDir)
			}
			accountError(w, http.StatusInternalServerError, "slot_dir_failed")
			return
		}
		agyArgs, contract := wscred.AgySlotLoginSpec(slotDir)
		args = append(slices.Clone(args), agyArgs...)
		env = applyEnvContract(os.Environ(), contract.Set, contract.Strip, envFoldDefault())
	} else {
		env = replaceEnvVar(os.Environ(), envKey, slotDir)
	}

	var backup wscred.SlotCredentialBackup
	if body.Reauth {
		backup = wscred.CaptureSlotCredentialBackup(harness, slotDir)
	}

	timeout := d.slotSignInTimeout
	if timeout <= 0 {
		timeout = defaultSlotSignInTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	attempt := uuid.NewString()
	s.cancel = cancel
	s.cmd = nil
	s.callbackPort = 0
	s.state = accountSlotSignInStatus{
		Reauth:  body.Reauth,
		State:   "starting",
		Attempt: attempt,
		Harness: harness,
		SlotID:  slotID,
		Label:   label,
		Mode:    string(mode),
	}
	resp := s.state
	s.mu.Unlock()

	openFn := d.openSystem
	if body.CopyOnly {
		openFn = nil
	}
	env = d.binaryEnvironment(harness, env)
	go d.runSlotSignIn(ctx, attempt, harness, slotID, label, labelFromEmail, body.Activate && !body.Reauth, mode, env, slotDir, exe, args, openFn, releaseTempDeny, body.Reauth, backup)
	writeJSON(w, http.StatusAccepted, resp)
}

func (d *Daemon) runSlotSignIn(
	ctx context.Context,
	attempt, harness, slotID, label string,
	labelFromEmail, activate bool,
	mode wscred.SlotLoginMode,
	env []string,
	slotDir, exe string,
	args []string,
	openBrowser func(string) error,
	releaseTempDeny func(),
	reauth bool,
	backup wscred.SlotCredentialBackup,
) {
	s := &d.slotSignIn
	defer releaseTempDeny()
	defer backup.Clear()

	registered := false
	defer func() {
		if !reauth && !registered {
			_ = wscred.CleanupSlotCredentials(harness, slotDir)
			_ = os.RemoveAll(slotDir)
		}
	}()

	// Keep cancel armed until recovery finishes: a terminal status must never
	// expose damaged credentials to a new attempt or a concurrent removal.
	restoreBackupIfDamaged := func() {
		if !reauth || !backup.Ready || wscred.SlotAuthReady(harness, slotDir) {
			return
		}
		if len(backup.FileBytes) > 0 {
			if err := restoreSlotCredentialFile(harness, slotDir, backup.CredPath, backup.FileBytes, d.slotRestoreHooks); err != nil && d.log != nil {
				fmt.Fprintf(d.log, "dashboard: account slot credential restore failed harness=%s slot_id=%s\n", harness, slotID)
			}
			return
		}
		if backup.KeychainService != "" {
			if err := backup.RestoreKeychain(); err != nil && d.log != nil {
				fmt.Fprintf(d.log, "dashboard: account slot credential restore failed harness=%s slot_id=%s\n", harness, slotID)
			}
		}
	}
	finish := func(state, reason string) {
		if state != "succeeded" {
			restoreBackupIfDamaged()
		}
		d.finishSlotSignIn(attempt, state, reason)
	}

	// CommandContext guarantees Cancel never fires after Wait has reaped the
	// child, so the process-group kill can never hit a recycled PID/PGID.
	cmd := exec.CommandContext(ctx, exe, args...)
	configureSlotLoginCmd(cmd)
	cmd.Cancel = func() error {
		killSlotLoginProcessTree(cmd)
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = slotDir
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		finish("failed", "login_failed")
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		finish("failed", "login_failed")
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		finish("failed", "login_failed")
		return
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		// CommandContext refuses to start once ctx is done; keep the cancel and
		// timeout outcomes distinct from a missing CLI.
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				finish("failed", "timed_out")
			} else {
				finish("cancelled", "")
			}
			return
		}
		finish("failed", "cli_unavailable")
		return
	}

	s.mu.Lock()
	if s.state.Attempt == attempt {
		s.cmd = cmd
		s.stdin = stdin
		s.state.StdinReady = true
		if s.state.State == "starting" {
			s.state.State = "waiting"
		}
	} else {
		_ = stdin.Close()
	}
	s.mu.Unlock()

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
			s.mu.Lock()
			if s.state.Attempt == attempt {
				if authURL != "" {
					s.state.AuthorizeURL = authURL
				}
				if verifyURL != "" {
					s.state.VerifyURL = verifyURL
					if mode == wscred.SlotLoginModeDeviceAuth && openBrowser != nil {
						browserTarget = verifyURL
					}
				}
				if userCode != "" {
					s.state.UserCode = userCode
				}
				if cbPort > 0 {
					s.callbackPort = cbPort
					s.state.CallbackReady = true
				}
				if s.state.State == "starting" {
					s.state.State = "waiting"
				}
			}
			s.mu.Unlock()
			if browserTarget != "" {
				openOnce.Do(func() {
					if openBrowser(browserTarget) != nil {
						s.mu.Lock()
						if s.state.Attempt == attempt {
							s.state.BrowserError = true
						}
						s.mu.Unlock()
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
			finish("failed", "timed_out")
		} else {
			finish("cancelled", "")
		}
		return
	}
	if waitErr != nil {
		finish("failed", "login_failed")
		return
	}
	if !wscred.SlotAuthReady(harness, slotDir) {
		finish("failed", "auth_not_ready")
		return
	}
	if isAgySlotHarness(harness) {
		// The CLI's own umask decides the token file mode; keep it owner-only.
		_ = wscred.RestrictAgySlotToken(slotDir)
	}
	if d.slotAuthPreflight != nil {
		if err := d.slotAuthPreflight(harness, slotDir); err != nil {
			finish("failed", "auth_not_ready")
			return
		}
	}
	if reauth && backup.Existed {
		postHash, ok := wscred.SlotCredentialFingerprint(harness, slotDir)
		if !ok || postHash == backup.Hash {
			finish("failed", "auth_not_ready")
			return
		}
	}
	if !reauth && labelFromEmail {
		if email := wscred.ReadAgySlotEmail(slotDir); email != "" && utf8.RuneCountInString(email) <= 80 {
			label = email
		}
	}
	if !reauth {
		if _, err := d.accountSlots.AddSlot(wscred.AccountSlot{
			ID:        slotID,
			Harness:   harness,
			Label:     label,
			ConfigDir: filepath.Clean(slotDir),
			Managed:   true,
		}); err != nil {
			finish("failed", "slot_register_failed")
			return
		}
		registered = true
	}
	d.notifyAccountSignedIn(harness, slotID)
	activated := false
	if activate && !reauth {
		if err := d.accountSlots.SetActive(harness, slotID); err == nil {
			activated = true
			if host, ok := d.agents.(AgentAccountSlotHost); ok {
				_, _, _ = host.QueueHarnessAccountSlot(harness, slotID)
			}
			d.notifyPiRuntimeChanged()
		}
	}
	if d.log != nil {
		fmt.Fprintf(d.log, "dashboard: account slot sign-in completed harness=%s slot_id=%s label=%q activated=%v\n", harness, slotID, label, activated)
	}
	if reauth && isAgySlotHarness(harness) && d.planUsage != nil &&
		wscred.NormalizeAccountSlotID(d.accountSlots.ActiveSlots()[harness]) == wscred.NormalizeAccountSlotID(slotID) {
		d.planUsage.clearAgyAuthHoldAndReverify()
	}
	finish("succeeded", "")
	d.refreshSupportChoices(harness)
	d.accountChanged()
}

func (d *Daemon) slotSignInBusyForSlot(harness, slotID string) bool {
	s := &d.slotSignIn
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancel != nil && s.state.Harness == harness &&
		wscred.NormalizeAccountSlotID(s.state.SlotID) == wscred.NormalizeAccountSlotID(slotID)
}

func (d *Daemon) finishSlotSignIn(attempt, state, reason string) {
	s := &d.slotSignIn
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Attempt != attempt {
		return
	}
	// Clear auth URLs and one-time codes on completion/failure/cancel (D18).
	s.state.State = state
	s.state.Reason = reason
	s.state.AuthorizeURL = ""
	s.state.VerifyURL = ""
	s.state.UserCode = ""
	s.state.CallbackReady = false
	s.state.StdinReady = false
	s.state.BrowserError = false
	s.callbackPort = 0
	s.cmd = nil
	stdin := s.stdin
	s.stdin = nil
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if stdin != nil {
		s.stdinMu.Lock()
		_ = stdin.Close()
		s.stdinMu.Unlock()
	}
}

func (d *Daemon) handleAccountSlotSignInCancel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Attempt string `json:"attempt"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	s := &d.slotSignIn
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	if s.cancel == nil || body.Attempt == "" || body.Attempt != s.state.Attempt {
		s.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_changed")
		return
	}
	s.state.State = "cancelling"
	cancel := s.cancel
	resp := s.state
	s.mu.Unlock()

	cancel()
	writeJSON(w, http.StatusAccepted, resp)
}

var slotCallbackReplayClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		// Never route loopback callback replays through HTTP_PROXY.
		Proxy: nil,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (d *Daemon) handleAccountSlotSignInComplete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Attempt string `json:"attempt"`
		Input   string `json:"input"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	if body.Attempt == "" || strings.TrimSpace(body.Input) == "" {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	s := &d.slotSignIn
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	if s.cancel == nil || body.Attempt != s.state.Attempt {
		s.mu.Unlock()
		accountError(w, http.StatusConflict, "sign_in_changed")
		return
	}
	port := s.callbackPort
	mode := s.state.Mode
	harness := s.state.Harness
	stdin := s.stdin
	s.mu.Unlock()

	if mode != string(wscred.SlotLoginModeBrowser) {
		accountError(w, http.StatusConflict, "callback_not_ready")
		return
	}
	trimmed := strings.TrimSpace(body.Input)
	if isAgySlotHarness(harness) {
		d.completeAgySlotSignIn(w, trimmed, stdin)
		return
	}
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
		writeJSON(w, http.StatusAccepted, s.status())
		return
	}

	// Non-URL input is delivered as a raw pasted authorization code over the
	// login subprocess's open stdin pipe without logging or echoing it (D18).
	code, err := wscred.ValidateAuthCodeInput(trimmed)
	if err != nil {
		accountError(w, http.StatusUnprocessableEntity, "invalid_auth_code")
		return
	}
	if stdin == nil {
		accountError(w, http.StatusConflict, "stdin_not_ready")
		return
	}
	s.stdinMu.Lock()
	_, writeErr := io.WriteString(stdin, code+"\n")
	s.stdinMu.Unlock()
	if writeErr != nil {
		accountError(w, http.StatusConflict, "stdin_write_failed")
		return
	}
	writeJSON(w, http.StatusAccepted, s.status())
}

// completeAgySlotSignIn delivers a pasted AgY authorization code (or the full
// https callback URL the browser landed on) to the login subprocess's stdin and
// closes stdin. AgY's redirect is https://antigravity.google/oauth-callback, so
// no loopback listener exists and the loopback replay path does not apply. The
// input is never logged, echoed, or stored.
func (d *Daemon) completeAgySlotSignIn(w http.ResponseWriter, trimmed string, stdin io.WriteCloser) {
	s := &d.slotSignIn
	if strings.Contains(trimmed, "://") && !strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		accountError(w, http.StatusUnprocessableEntity, "invalid_callback_url")
		return
	}
	input, err := wscred.ValidateAuthCodeInput(trimmed)
	if err != nil {
		accountError(w, http.StatusUnprocessableEntity, "invalid_auth_code")
		return
	}
	if stdin == nil {
		accountError(w, http.StatusConflict, "stdin_not_ready")
		return
	}
	s.mu.Lock()
	if s.stdin != stdin {
		s.mu.Unlock()
		accountError(w, http.StatusConflict, "stdin_not_ready")
		return
	}
	s.stdin = nil
	s.mu.Unlock()
	s.stdinMu.Lock()
	_, writeErr := io.WriteString(stdin, input+"\n")
	_ = stdin.Close()
	s.stdinMu.Unlock()
	if writeErr != nil {
		accountError(w, http.StatusConflict, "stdin_write_failed")
		return
	}
	writeJSON(w, http.StatusAccepted, s.status())
}

type exclusivePublishOps struct {
	link     func(oldname, newname string) error
	restrict func(f *os.File, dstPath string) error
	write    func(f *os.File, data []byte) (int, error)
	sync     func(f *os.File) error
	close    func(f *os.File) error
}

// publishPrivateFileExclusive publishes stagedPath at dstPath without ever
// overwriting an existing file. It prefers a hard link (atomic on POSIX and
// Windows NTFS, preserving stagedPath's 0600 mode / owner-only DACL) and falls
// back to O_CREATE|O_EXCL only when hard links are unsupported.
func publishPrivateFileExclusive(stagedPath, dstPath string) error {
	return publishPrivateFileExclusiveWithOps(stagedPath, dstPath, exclusivePublishOps{})
}

func restrictExclusiveFile(f *os.File, dstPath string) error {
	if runtime.GOOS == "windows" {
		return wscred.RestrictPrivateFile(dstPath)
	}
	return f.Chmod(0o600)
}

func publishPrivateFileExclusiveWithOps(stagedPath, dstPath string, ops exclusivePublishOps) error {
	linkFn := ops.link
	if linkFn == nil {
		linkFn = os.Link
	}
	err := linkFn(stagedPath, dstPath)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	data, readErr := os.ReadFile(stagedPath)
	if readErr != nil {
		return readErr
	}
	defer clear(data)
	f, openErr := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if openErr != nil {
		return openErr
	}
	restrictFn := ops.restrict
	if restrictFn == nil {
		restrictFn = restrictExclusiveFile
	}
	writeFn := ops.write
	if writeFn == nil {
		writeFn = func(f *os.File, p []byte) (int, error) { return f.Write(p) }
	}
	syncFn := ops.sync
	if syncFn == nil {
		syncFn = func(f *os.File) error { return f.Sync() }
	}
	closeFn := ops.close
	if closeFn == nil {
		closeFn = func(f *os.File) error { return f.Close() }
	}

	// Never call os.Remove(dstPath) on fallback error: a concurrent session may
	// have atomically replaced dstPath with a newer valid credential, and any
	// pathname-based unlink has an unavoidable TOCTOU window that could delete
	// it. Leave any unreplaced empty or partial file (already owner-only inside
	// a private directory) for guarded quarantine.
	if rErr := restrictFn(f, dstPath); rErr != nil {
		_ = f.Close()
		return rErr
	}
	if _, wErr := writeFn(f, data); wErr != nil {
		_ = f.Close()
		return wErr
	}
	if sErr := syncFn(f); sErr != nil {
		_ = f.Close()
		return sErr
	}
	if cErr := closeFn(f); cErr != nil {
		return cErr
	}
	return nil
}

func slotCredentialDiffers(pathA, pathB string) bool {
	a, errA := os.ReadFile(pathA)
	if errA != nil {
		return false
	}
	defer clear(a)
	b, errB := os.ReadFile(pathB)
	if errB != nil {
		return false
	}
	defer clear(b)
	return !bytes.Equal(a, b)
}

type slotRestoreHooks struct {
	beforePublish    func(attempt int, recoveringWinner bool)
	beforeQuarantine func(attempt int, recoveringWinner bool)
	publishExclusive func(stagedPath, dstPath string) error
	publishOps       exclusivePublishOps
}

// restoreSlotCredentialFile stages backupBytes into a private sibling temp file
// and publishes it to credPath without ever unconditionally overwriting an
// existing file. If a displaced file moved into a private sibling quarantine
// directory validates as a concurrent rotation, it supersedes backupBytes as
// the candidate to publish; if recovery then fails without confirming a valid
// destination, that private quarantine directory is retained on disk so the
// valid rotated credential is never destroyed.
func restoreSlotCredentialFile(harness, slotDir, credPath string, backupBytes []byte, hooks slotRestoreHooks) error {
	parent := filepath.Dir(credPath)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	if err := wscred.RestrictPrivateDir(parent); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(parent, ".slot-auth-restore-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	defer tmp.Close()
	if err := wscred.RestrictPrivateFile(tmpName); err != nil {
		return err
	}
	if _, err := tmp.Write(backupBytes); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	publishFn := hooks.publishExclusive
	if publishFn == nil {
		publishFn = func(stagedPath, dstPath string) error {
			return publishPrivateFileExclusiveWithOps(stagedPath, dstPath, hooks.publishOps)
		}
	}

	type restoreCandidate struct {
		path             string
		probeDir         string
		isExternalWinner bool
	}
	candidate := restoreCandidate{path: tmpName}
	cleanupCandidate := func() {
		if candidate.probeDir != "" {
			_ = os.RemoveAll(candidate.probeDir)
			candidate.probeDir = ""
		}
	}

	const maxRestoreAttempts = 6
	for attempt := 1; attempt <= maxRestoreAttempts; attempt++ {
		// A valid concurrent rotation must survive a failed login attempt.
		if wscred.SlotAuthReady(harness, slotDir) {
			cleanupCandidate()
			return nil
		}
		if hooks.beforePublish != nil {
			hooks.beforePublish(attempt, candidate.isExternalWinner)
		}
		if err := publishFn(candidate.path, credPath); err == nil {
			cleanupCandidate()
			return nil
		} else if !errors.Is(err, os.ErrExist) {
			if wscred.SlotAuthReady(harness, slotDir) && slotCredentialDiffers(credPath, candidate.path) {
				cleanupCandidate()
				return nil
			}
			// Retain candidate.probeDir when candidate.isExternalWinner is true
			// so a valid rotated credential moved to quarantine is never deleted.
			return err
		}
		if wscred.SlotAuthReady(harness, slotDir) {
			cleanupCandidate()
			return nil
		}
		if hooks.beforeQuarantine != nil {
			hooks.beforeQuarantine(attempt, candidate.isExternalWinner)
		}
		displacedDir, displacedPath, displacedValid, qErr := quarantineExistingSlotCredential(harness, credPath)
		if qErr != nil {
			if wscred.SlotAuthReady(harness, slotDir) {
				cleanupCandidate()
				return nil
			}
			return qErr
		}
		if displacedValid {
			// The displaced file is a newer validated rotation; promote it over
			// our previous candidate and drop any older quarantine directory.
			cleanupCandidate()
			candidate = restoreCandidate{
				path:             displacedPath,
				probeDir:         displacedDir,
				isExternalWinner: true,
			}
		}
	}
	if wscred.SlotAuthReady(harness, slotDir) {
		cleanupCandidate()
		return nil
	}
	return errors.New("concurrent credential write prevented restore")
}

// quarantineExistingSlotCredential moves an existing credPath into a fresh
// private sibling probe directory and validates it via wscred.SlotAuthReady.
// When valid, it returns (probeRoot, quarantinePath, true, nil) and keeps
// probeRoot on disk for the caller to republish or retain; otherwise it
// removes probeRoot before returning.
func quarantineExistingSlotCredential(harness, credPath string) (string, string, bool, error) {
	parent := filepath.Dir(credPath)
	probeRoot, err := os.MkdirTemp(parent, ".slot-auth-q-*")
	if err != nil {
		return "", "", false, err
	}
	keepProbe := false
	defer func() {
		if !keepProbe {
			_ = os.RemoveAll(probeRoot)
		}
	}()
	if err := wscred.RestrictPrivateDir(probeRoot); err != nil {
		return "", "", false, err
	}
	quarantinePath := wscred.SlotCredentialFilePath(harness, probeRoot)
	if quarantinePath == "" {
		return "", "", false, errors.New("unsupported harness credential path")
	}
	if qParent := filepath.Dir(quarantinePath); qParent != probeRoot {
		if err := os.MkdirAll(qParent, 0o700); err != nil {
			return "", "", false, err
		}
		if err := wscred.RestrictPrivateDir(qParent); err != nil {
			return "", "", false, err
		}
	}
	if err := os.Rename(credPath, quarantinePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	if !wscred.SlotAuthReady(harness, probeRoot) {
		return "", "", false, nil
	}
	keepProbe = true
	return probeRoot, quarantinePath, true, nil
}
