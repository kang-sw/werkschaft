package wsremote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	cfremoterelay "github.com/kang-sw/devenv/deploy/cf-remote-relay"
)

type DeployState string
type DeployStep string
type DeployErrorCode string

const (
	DeployIdle      DeployState = "idle"
	DeployRunning   DeployState = "running"
	DeploySucceeded DeployState = "succeeded"
	DeployFailed    DeployState = "failed"
	DeployCancelled DeployState = "cancelled"

	DeployPreflight DeployStep = "preflight"
	DeployOAuth     DeployStep = "oauth"
	DeployWorker    DeployStep = "deploy"
	DeploySecret    DeployStep = "secret"
	DeployVerify    DeployStep = "verify"
	DeployConnect   DeployStep = "connect"

	DeployMissingNodeToolchain   DeployErrorCode = "missing_node_toolchain"
	DeployMultipleAccountsSelect DeployErrorCode = "multiple_accounts_select"
	DeploySubdomainRequired      DeployErrorCode = "subdomain_required"
	DeployOAuthTimeout           DeployErrorCode = "oauth_timeout"
	DeployErrorCancelled         DeployErrorCode = "cancelled"
	DeployErrorFailed            DeployErrorCode = "deploy_failed"
	DeployErrorNoPending         DeployErrorCode = "no_pending_deploy"
	DeployErrorAuthRequired      DeployErrorCode = "auth_required"
	DeployErrorTeardownFailed    DeployErrorCode = "teardown_failed"
)

type DeployAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type DeployStepError struct {
	Step     DeployStep      `json:"step"`
	Code     DeployErrorCode `json:"code"`
	Message  string          `json:"message"`
	Accounts []DeployAccount `json:"accounts,omitempty"`
}

func (e *DeployStepError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return string(e.Code) + ": " + e.Message
}

type CFDeployStatus struct {
	JobID           string           `json:"job_id"`
	State           DeployState      `json:"state"`
	Step            DeployStep       `json:"step"`
	WorkerName      string           `json:"worker_name,omitempty"`
	OAuthURL        string           `json:"oauth_url,omitempty"`
	WorkerURL       string           `json:"worker_url,omitempty"`
	Error           *DeployStepError `json:"error,omitempty"`
	CanVerifyOnly   bool             `json:"can_verify_only"`
	LastProbeDetail string           `json:"last_probe_detail,omitempty"`
}

var ErrDeployRunning = errors.New("Cloudflare deploy already running")
var ErrNoPendingDeploy = errors.New("no pending Cloudflare deploy to verify")

// CommandSpec.Env overlays the inherited environment. Stdin is private input;
// runners must never log it or include it in errors.
type CommandSpec struct {
	Name  string
	Args  []string
	Dir   string
	Env   []string
	Stdin io.Reader
}

// CommandRunner streams combined output in order. Run must terminate and join
// the entire process tree before returning when ctx ends. It must not wrap
// command arguments, stdin, or output into returned errors.
type CommandRunner interface {
	LookPath(string) (string, error)
	Run(context.Context, CommandSpec, func(string)) error
}

type CFDeployOptions struct {
	Store interface {
		HostIdentity() HostIdentity
		ServeConfig() ServeConfig
		SetPendingHostToken(string) error
		PromotePendingHostToken(TransportKind, string) error
		CFDeployMetadata() CFDeployMetadata
		SetCFDeployMetadata(CFDeployMetadata) error
		ClearCFDeployMetadata() error
	}
	WorkDir         string
	Commands        CommandRunner
	HTTPClient      *http.Client
	OAuthTimeout    time.Duration
	CommandTimeout  time.Duration
	VerifyBudget    time.Duration
	TeardownTimeout time.Duration
	// Verification timing hooks allow deterministic propagation tests.
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error
	// Callbacks run on the deploy goroutine and must return promptly. They must
	// not call the joining Cancel or Close methods.
	OnProgress func(CFDeployStatus)
	OnConnect  func(context.Context, ServeConfig) error
}

type CFDeployRunner struct {
	mu                sync.Mutex
	opts              CFDeployOptions
	status            CFDeployStatus
	cancel            context.CancelFunc
	done              chan struct{}
	closed            bool
	sharedAccountID   string // Selected shared account; never borrowed by legacy deletion.
	hasStagedCFWorker bool
}

func CFWorkerName(hostID string) string {
	sum := sha256.Sum256([]byte(hostID))
	return "ws-remote-relay-" + hex.EncodeToString(sum[:4])
}

func NewCFDeployRunner(opts CFDeployOptions) *CFDeployRunner {
	if opts.Commands == nil {
		opts.Commands = cfCommandRunner{}
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if opts.OAuthTimeout <= 0 {
		opts.OAuthTimeout = 5 * time.Minute
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = 5 * time.Minute
	}
	if opts.VerifyBudget <= 0 {
		opts.VerifyBudget = 120 * time.Second
	}
	if opts.TeardownTimeout <= 0 {
		opts.TeardownTimeout = 60 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = func(ctx context.Context, delay time.Duration) error {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}
	}
	r := &CFDeployRunner{opts: opts, status: CFDeployStatus{State: DeployIdle}}
	if opts.Store != nil && opts.WorkDir != "" {
		worker := opts.Store.CFDeployMetadata().WorkerName
		if worker == "" {
			worker = CFWorkerName(opts.Store.HostIdentity().HostID)
		}
		if cfWorkerNamePattern.MatchString(worker) {
			info, err := os.Stat(filepath.Join(opts.WorkDir, worker))
			r.hasStagedCFWorker = err == nil && info.IsDir()
		}
	}
	return r
}

func cloneDeployStatus(s CFDeployStatus) CFDeployStatus {
	if s.Error != nil {
		e := *s.Error
		e.Accounts = append([]DeployAccount(nil), e.Accounts...)
		s.Error = &e
	}
	return s
}

func (r *CFDeployRunner) Status() CFDeployStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statusLocked()
}

// statusLocked derives recovery fields from the store's RAM cache.
func (r *CFDeployRunner) statusLocked() CFDeployStatus {
	s := cloneDeployStatus(r.status)
	if s.WorkerName == SharedCFWorkerName {
		return s
	}
	if r.opts.Store != nil {
		meta, cfg := r.opts.Store.CFDeployMetadata(), r.opts.Store.ServeConfig()
		s.CanVerifyOnly = cfg.PendingHostToken != "" && meta.PendingRelayURL != ""
		if meta.WorkerName != "" {
			s.WorkerName = meta.WorkerName
		} else if s.WorkerName == "" {
			s.WorkerName = CFWorkerName(r.opts.Store.HostIdentity().HostID)
		}
		workerURL := s.WorkerURL
		if s.CanVerifyOnly {
			workerURL = meta.PendingRelayURL
		}
		if _, err := ValidateRelayURL(workerURL); err == nil {
			s.WorkerURL = workerURL
		}
	}
	return s
}

func (r *CFDeployRunner) HasStagedWorker() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hasStagedCFWorker
}

func (r *CFDeployRunner) CanVerifyOnly() bool { return r.Status().CanVerifyOnly }

// TryBeginOperation shares the deployment gate with synchronous bridge actions.
// The caller must release it after its last local mutation.
func (r *CFDeployRunner) TryBeginOperation() (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrClosed
	}
	if r.done != nil {
		return nil, ErrDeployRunning
	}
	_, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.cancel()
			close(r.done)
			r.cancel, r.done = nil, nil
		})
	}, nil
}

func (r *CFDeployRunner) Start(accountID string) (CFDeployStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.statusLocked(), ErrClosed
	}
	if r.done != nil {
		return r.statusLocked(), ErrDeployRunning
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return r.statusLocked(), errors.New("cannot generate deploy job ID")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	r.status = CFDeployStatus{JobID: hex.EncodeToString(id[:]), State: DeployRunning, Step: DeployPreflight}
	initial := r.statusLocked()
	go r.run(ctx, func() *DeployStepError { return r.deploy(ctx, accountID) })
	return initial, nil
}

func (r *CFDeployRunner) VerifyPending() (CFDeployStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.statusLocked(), ErrClosed
	}
	if r.done != nil {
		return r.statusLocked(), ErrDeployRunning
	}
	if r.opts.Store == nil {
		return r.statusLocked(), ErrNoPendingDeploy
	}
	cfg, meta := r.opts.Store.ServeConfig(), r.opts.Store.CFDeployMetadata()
	if cfg.PendingHostToken == "" || meta.PendingRelayURL == "" {
		return r.statusLocked(), ErrNoPendingDeploy
	}
	if _, err := ValidateRelayURL(meta.PendingRelayURL); err != nil {
		return r.statusLocked(), &DeployStepError{Step: DeployVerify, Code: DeployErrorFailed, Message: "The pending relay URL is invalid."}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return r.statusLocked(), errors.New("cannot generate deploy job ID")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	r.status = CFDeployStatus{JobID: hex.EncodeToString(id[:]), State: DeployRunning, Step: DeployVerify, WorkerURL: meta.PendingRelayURL}
	initial := r.statusLocked()
	go r.run(ctx, func() *DeployStepError {
		return r.verifyAndConnect(ctx, meta.PendingRelayURL, r.opts.Store.HostIdentity().HostID, cfg.PendingHostToken)
	})
	return initial, nil
}

// Cancel returns only after the running job and its child processes have exited.
func (r *CFDeployRunner) Cancel() bool {
	r.mu.Lock()
	done := r.done
	if done != nil {
		r.cancel()
	}
	r.mu.Unlock()
	if done == nil {
		return false
	}
	<-done
	return true
}

func (r *CFDeployRunner) Close() error {
	r.mu.Lock()
	r.closed = true
	done := r.done
	if done != nil {
		r.cancel()
	}
	r.mu.Unlock()
	if done != nil {
		<-done
	}
	return nil
}

func (r *CFDeployRunner) progress(change func(*CFDeployStatus)) {
	r.mu.Lock()
	change(&r.status)
	if r.status.Step != DeployOAuth || r.status.State != DeployRunning {
		r.status.OAuthURL = ""
	}
	s := r.statusLocked()
	r.mu.Unlock()
	if r.opts.OnProgress != nil {
		r.opts.OnProgress(s)
	}
}

func (r *CFDeployRunner) run(ctx context.Context, operation func() *DeployStepError) {
	err := operation()
	r.mu.Lock()
	if ctx.Err() != nil {
		err = &DeployStepError{Step: r.status.Step, Code: DeployErrorCancelled, Message: "Deployment cancelled."}
	}
	if err == nil {
		r.status.State = DeploySucceeded
	} else {
		r.status.Error = err
		r.status.State = DeployFailed
		if err.Code == DeployErrorCancelled {
			r.status.State = DeployCancelled
		}
	}
	r.status.OAuthURL = ""
	r.cancel()
	done := r.done
	s := r.statusLocked()
	r.mu.Unlock()
	if r.opts.OnProgress != nil {
		r.opts.OnProgress(s)
	}
	r.mu.Lock()
	r.done, r.cancel = nil, nil
	close(done)
	r.mu.Unlock()
}

func (r *CFDeployRunner) deploy(ctx context.Context, accountID string) *DeployStepError {
	fail := func(step DeployStep, message string) *DeployStepError {
		return &DeployStepError{Step: step, Code: DeployErrorFailed, Message: message}
	}
	for _, name := range []string{"node", "npx"} {
		if _, err := r.opts.Commands.LookPath(name); err != nil {
			return &DeployStepError{Step: DeployPreflight, Code: DeployMissingNodeToolchain, Message: "Install Node.js with npm (node and npx on PATH), or use the advanced direct relay URL setup."}
		}
	}
	if r.opts.Store == nil || r.opts.WorkDir == "" {
		return fail(DeployPreflight, "Deployment store and cache working directory are required.")
	}
	meta := r.opts.Store.CFDeployMetadata()
	if accountID == "" {
		accountID = meta.AccountID
	}
	hostID := r.opts.Store.HostIdentity().HostID
	if hostID == "" {
		return fail(DeployPreflight, "A persisted host identity is required.")
	}
	worker := CFWorkerName(hostID)
	r.progress(func(s *CFDeployStatus) { s.WorkerName = worker })
	dir := filepath.Join(r.opts.WorkDir, worker)
	if err := stageCFTemplate(dir, worker); err != nil {
		return fail(DeployPreflight, "Could not stage the bundled relay template.")
	}
	r.mu.Lock()
	r.hasStagedCFWorker = true
	r.mu.Unlock()
	if ctx.Err() != nil {
		return fail(DeployPreflight, "Deployment cancelled.")
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployOAuth })
	output, err := r.command(ctx, dir, accountID, []string{"login"}, nil, true)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &DeployStepError{Step: DeployOAuth, Code: DeployOAuthTimeout, Message: "Cloudflare sign-in timed out. Retry sign-in or use a direct relay URL."}
		}
		return classifyCFError(DeployOAuth, output)
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployWorker })
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return fail(DeployWorker, "Could not generate the relay credential.")
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes[:])
	if ctx.Err() != nil {
		return fail(DeployWorker, "Deployment cancelled.")
	}
	// A full redeploy rotates the token. Retire the previous pending URL first
	// so a failed deploy cannot verify an old Worker with the new credential.
	if meta.PendingRelayURL != "" {
		meta.PendingRelayURL = ""
		meta.UpdatedAt = r.opts.Now()
		if err := r.opts.Store.SetCFDeployMetadata(meta); err != nil {
			return fail(DeployWorker, "Could not reset pending relay metadata.")
		}
	}
	if err := r.opts.Store.SetPendingHostToken(token); err != nil {
		return fail(DeployWorker, "Could not persist the pending relay credential.")
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployWorker })
	output, err = r.command(ctx, dir, accountID, []string{"deploy"}, nil, false)
	if err != nil {
		return classifyCFError(DeployWorker, output)
	}
	workerURL := deployedCFURL(output, worker)
	if workerURL == "" {
		return fail(DeployWorker, "Wrangler did not return the deployed workers.dev URL.")
	}
	r.progress(func(s *CFDeployStatus) { s.WorkerURL = workerURL; s.Step = DeploySecret })
	// Secret output is deliberately discarded, even on failure: a CLI or wrapper
	// can echo stdin. The only public diagnostics are fixed messages and codes.
	_, err = r.command(ctx, dir, accountID, []string{"secret", "put", "HOST_TOKEN"}, strings.NewReader(token+"\n"), false)
	if err != nil {
		return fail(DeploySecret, "Could not set the relay credential. Retry deployment.")
	}
	meta = CFDeployMetadata{WorkerName: worker, AccountID: accountID, PendingRelayURL: workerURL, CFOwnedDevices: meta.CFOwnedDevices, UpdatedAt: r.opts.Now()}
	if err := r.opts.Store.SetCFDeployMetadata(meta); err != nil {
		return fail(DeploySecret, "Could not persist the pending relay metadata.")
	}
	return r.verifyAndConnect(ctx, workerURL, hostID, token)
}

func (r *CFDeployRunner) verifyAndConnect(ctx context.Context, workerURL, hostID, token string) *DeployStepError {
	fail := func(step DeployStep, message string) *DeployStepError {
		return &DeployStepError{Step: step, Code: DeployErrorFailed, Message: message}
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployVerify })
	if message := r.verifyPropagation(ctx, workerURL, hostID, token); message != "" {
		return fail(DeployVerify, message)
	}
	if ctx.Err() != nil {
		return fail(DeployVerify, "Deployment cancelled.")
	}
	if err := r.opts.Store.PromotePendingHostToken(TransportCFOAuth, workerURL); err != nil {
		return fail(DeployVerify, "Could not activate the verified relay configuration.")
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployConnect })
	if r.opts.OnConnect != nil {
		if err := r.opts.OnConnect(ctx, r.opts.Store.ServeConfig()); err != nil {
			return fail(DeployConnect, "Relay configured, but connecting failed. Retry deployment.")
		}
	}
	return nil
}

// Verification is read-only: retrying propagation adds no file or store writes.
func (r *CFDeployRunner) verifyPropagation(ctx context.Context, workerURL, hostID, token string) string {
	budget := r.opts.VerifyBudget
	verifyCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	started := r.opts.Now()
	var health TransportHealth
	var err error
	attempts := 0
	for {
		remaining := budget - r.opts.Now().Sub(started)
		if verifyCtx.Err() != nil || remaining <= 0 {
			break
		}
		attempts++
		probeCtx, probeCancel := context.WithTimeout(verifyCtx, min(15*time.Second, remaining))
		health, err = CheckRelayHealth(probeCtx, r.opts.HTTPClient, workerURL, hostID, token)
		probeCancel()
		if err == nil && health.HealthOK && health.AuthOK {
			return ""
		}
		probe := relayProbeError(err)
		r.progress(func(s *CFDeployStatus) { s.LastProbeDetail = probe.Message })
		remaining = budget - r.opts.Now().Sub(started)
		if remaining <= 0 || verifyCtx.Err() != nil {
			break
		}
		delay := relayPollDelay(err, time.Duration(min(attempts, 5))*time.Second)
		if delay > remaining {
			delay = remaining
		}
		if r.opts.Sleep(verifyCtx, delay) != nil {
			break
		}
	}
	// Never render remote messages, arbitrary codes, URLs or transport errors:
	// each can contain reflected credentials. Only known codes are public.
	code := "verification_failed"
	status := 0
	if health.Error != nil {
		status = health.Error.StatusCode
		switch health.Error.Code {
		case "unconfigured", "unauthorized", "forbidden", "not_found", "rate_limited", "quota_exceeded", "store_error", "dns_lookup_failed", "tls_handshake_failed", "connection_refused", "timeout", "decode_error", "network_or_protocol_error":
			code = health.Error.Code
		default:
			if status == 0 && err != nil {
				code = "network_or_protocol_error"
			}
		}
	}
	healthSummary, authSummary := fmt.Sprintf("%d %s", status, code), "not_checked"
	if health.HealthOK {
		healthSummary = "200 ok"
		authSummary = fmt.Sprintf("%d %s", status, code)
	}
	return fmt.Sprintf("Relay verification failed after %d attempts (health %s; auth %s). Check the Cloudflare Worker deployment and relay credential configuration, then retry verification.", attempts, healthSummary, authSummary)
}

var cfWorkerNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var cfAuthErrorCode = regexp.MustCompile(`(?:code["'\s:=\[]*|\[)(?:10000|9109)\b`)
var cfScriptNotFoundCode = regexp.MustCompile(`(?:code["'\s:=\[]*|\[)10007\b`)
var cfWorkerAbsentPhrase = regexp.MustCompile(`(?:^|[\s"'(])(?:this\s+)?(?:worker|script)\b[^\r\n]{0,80}\b(?:does not exist|not found|could not be found)\b`)

// isCFWorkerAbsentOutput confirms that Cloudflare's Workers API reported the
// target Worker absent rather than an npm/npx download error, missing
// executable, missing local config file, or unrelated HTTP 404.
func isCFWorkerAbsentOutput(output string) bool {
	lower := strings.ToLower(output)
	for _, nonAPI := range []string{
		"npm error", "npm err!", "code e404", "registry.npmjs.org",
		"command not found", "cannot find module", "not recognized as an internal or external command",
		"enoent", "no such file or directory",
	} {
		if strings.Contains(lower, nonAPI) {
			return false
		}
	}
	if strings.Contains(lower, "workers.api.error.script_not_found") ||
		strings.Contains(lower, "script_not_found") ||
		cfScriptNotFoundCode.MatchString(lower) {
		return true
	}
	for _, localCfg := range []string{"wrangler.toml", "wrangler.json", "config file"} {
		if strings.Contains(lower, localCfg) {
			return false
		}
	}
	if strings.Contains(lower, "/workers/scripts/") {
		for _, phrase := range []string{"404", "not found", "does not exist", "could not be found"} {
			if strings.Contains(lower, phrase) {
				return true
			}
		}
	}
	if strings.Contains(lower, "cloudflare") && (strings.Contains(lower, "worker") || strings.Contains(lower, "script")) && strings.Contains(lower, "404") {
		return true
	}
	return cfWorkerAbsentPhrase.MatchString(lower)
}

func cfWorkerDir(workDir, worker string) (string, error) {
	if workDir == "" || !cfWorkerNamePattern.MatchString(worker) {
		return "", errors.New("Invalid Cloudflare worker name or working directory.")
	}
	root := filepath.Clean(workDir)
	target := filepath.Join(root, worker)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel != worker || rel == "." || strings.ContainsAny(rel, "/\\") {
		return "", errors.New("Invalid Cloudflare worker directory.")
	}
	return target, nil
}

// Teardown confirms remote destruction before invoking any local cleanup.
// CLI diagnostics never escape this boundary; even failures may echo secrets.
func (r *CFDeployRunner) Teardown(ctx context.Context, accountID string, onRemoteDeleted func(context.Context) error) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	if r.done != nil {
		r.mu.Unlock()
		return ErrDeployRunning
	}
	if r.opts.Store == nil {
		r.mu.Unlock()
		return &DeployStepError{Code: DeployErrorTeardownFailed, Message: "A deployment store is required."}
	}
	meta := r.opts.Store.CFDeployMetadata()
	worker := meta.WorkerName
	if worker == "" {
		worker = CFWorkerName(r.opts.Store.HostIdentity().HostID)
	}
	if worker == SharedCFWorkerName {
		r.mu.Unlock()
		return ErrSharedConfirmationRequired
	}
	target, err := cfWorkerDir(r.opts.WorkDir, worker)
	if err != nil {
		r.mu.Unlock()
		return &DeployStepError{Code: DeployErrorTeardownFailed, Message: "The Cloudflare worker name or directory is invalid."}
	}
	if accountID == "" {
		accountID = meta.AccountID
	}
	opCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		r.cancel, r.done = nil, nil
		close(done)
		r.mu.Unlock()
	}()
	fail := func(code DeployErrorCode, message string) error {
		return &DeployStepError{Code: code, Message: message}
	}
	if opCtx.Err() != nil {
		return fail(DeployErrorCancelled, "Worker deletion cancelled.")
	}
	dir := r.opts.WorkDir
	if info, statErr := os.Lstat(target); statErr == nil && info.IsDir() {
		dir = target
	}
	output, cmdErr := r.commandWithTimeout(opCtx, dir, accountID, []string{"delete", "--force", "--name", worker}, nil, false, r.opts.TeardownTimeout)
	if opCtx.Err() != nil || errors.Is(cmdErr, context.Canceled) {
		return fail(DeployErrorCancelled, "Worker deletion cancelled.")
	}
	if errors.Is(cmdErr, context.DeadlineExceeded) {
		return fail(DeployErrorTeardownFailed, "Worker deletion timed out.")
	}
	if cmdErr != nil {
		lower := strings.ToLower(output)
		for _, phrase := range []string{"not authenticated", "not logged in", "wrangler login", "authentication error", "authentication failed", "authentication failure", "requires authentication", "failed to authenticate", "unable to authenticate", "invalid access token", "invalid api token", "unauthorized", "oauth", "code: 10000", "code:10000", "code: 9109", "code:9109", "[10000]", "[9109]"} {
			if strings.Contains(lower, phrase) {
				return fail(DeployErrorAuthRequired, "Sign in to Cloudflare before deleting the Worker.")
			}
		}
		if cfAuthErrorCode.MatchString(lower) {
			return fail(DeployErrorAuthRequired, "Sign in to Cloudflare before deleting the Worker.")
		}
		if accountErr := classifyCFAccounts("", output); accountErr != nil {
			return accountErr
		}
		if !isCFWorkerAbsentOutput(output) {
			return fail(DeployErrorTeardownFailed, "Cloudflare Worker deletion failed. Retry deletion.")
		}
	}
	if onRemoteDeleted != nil {
		err = onRemoteDeleted(opCtx)
	} else {
		err = r.opts.Store.ClearCFDeployMetadata()
	}
	if err != nil {
		return fail(DeployErrorTeardownFailed, "Worker deleted, but local cleanup failed. Retry deletion.")
	}
	if err = os.RemoveAll(target); err != nil {
		return fail(DeployErrorTeardownFailed, "Worker deleted, but the staged directory could not be removed.")
	}
	r.mu.Lock()
	r.hasStagedCFWorker = false
	r.status = CFDeployStatus{State: DeployIdle}
	r.mu.Unlock()
	r.progress(func(*CFDeployStatus) {})
	return nil
}

const cfOutputLimit = 128 * 1024

var (
	cfOAuthURL      = regexp.MustCompile(`https://dash\.cloudflare\.com/[^\s<>"'\x1b]+`)
	cfWorkerURL     = regexp.MustCompile(`https://[a-z0-9-]+\.[a-z0-9-]+\.workers\.dev`)
	cfAccountRow    = regexp.MustCompile(`(?m)([^\r\n]+?)\s*\(([a-fA-F0-9]{32})\)`)
	cfAccountTable  = regexp.MustCompile(`(?m)[│|]\s*([^│|\r\n]+?)\s*[│|]\s*([a-fA-F0-9]{32})\s*[│|]`)
	cfAccountQuoted = regexp.MustCompile("`([^`\\r\\n]+)`:\\s*`([a-fA-F0-9]{32})`")
)

func deployedCFURL(output, worker string) string {
	for _, candidate := range cfWorkerURL.FindAllString(output, -1) {
		if strings.HasPrefix(candidate, "https://"+worker+".") {
			return candidate
		}
	}
	return ""
}

func classifyCFError(step DeployStep, output string) *DeployStepError {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "subdomain") && (strings.Contains(lower, "register") || strings.Contains(lower, "required") || strings.Contains(lower, "set up") || strings.Contains(lower, "workers.dev")) {
		return &DeployStepError{Step: step, Code: DeploySubdomainRequired, Message: "Activate your workers.dev subdomain at https://dash.cloudflare.com/ then retry deployment."}
	}
	if e := classifyCFAccounts(step, output); e != nil {
		return e
	}
	return &DeployStepError{Step: step, Code: DeployErrorFailed, Message: "Cloudflare deployment failed. Retry sign-in or use a direct relay URL."}
}

func classifyCFAccounts(step DeployStep, output string) *DeployStepError {
	lower := strings.ToLower(output)
	if !strings.Contains(lower, "multiple accounts") && !strings.Contains(lower, "more than one account") && !(strings.Contains(lower, "account_id") && strings.Contains(lower, "account")) {
		return nil
	}
	e := &DeployStepError{Step: step, Code: DeployMultipleAccountsSelect, Message: "Select a Cloudflare account and retry with its account_id."}
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{cfAccountRow, cfAccountTable, cfAccountQuoted} {
		for _, match := range re.FindAllStringSubmatch(output, -1) {
			id := strings.ToLower(match[2])
			if !seen[id] {
				e.Accounts = append(e.Accounts, DeployAccount{ID: id, Name: strings.Trim(strings.TrimSpace(match[1]), "-• ")})
				seen[id] = true
			}
		}
	}
	return e
}

func (r *CFDeployRunner) command(ctx context.Context, dir, accountID string, args []string, stdin io.Reader, oauth bool) (string, error) {
	timeout := r.opts.CommandTimeout
	if oauth {
		timeout = r.opts.OAuthTimeout
	}
	return r.commandWithTimeout(ctx, dir, accountID, args, stdin, oauth, timeout)
}

func (r *CFDeployRunner) commandWithTimeout(ctx context.Context, dir, accountID string, args []string, stdin io.Reader, oauth bool, timeout time.Duration) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	env := []string{"CI=1", "CLOUDFLARE_ACCOUNT_ID="}
	if accountID != "" {
		env[1] = "CLOUDFLARE_ACCOUNT_ID=" + accountID
	}
	if oauth {
		env = []string{"CLOUDFLARE_ACCOUNT_ID="}
	}
	spec := CommandSpec{Name: "npx", Args: append([]string{"--yes", "wrangler"}, args...), Dir: dir, Env: env, Stdin: stdin}
	var output string
	consume := func(chunk string) {
		if stdin != nil {
			return
		}
		output += chunk
		if len(output) > cfOutputLimit {
			output = output[len(output)-cfOutputLimit:]
		}
		if oauth {
			if u := cfOAuthURL.FindString(output); u != "" && u != r.Status().OAuthURL {
				r.progress(func(s *CFDeployStatus) { s.OAuthURL = u })
			}
		}
	}
	err := r.opts.Commands.Run(cmdCtx, spec, consume)
	if cmdCtx.Err() != nil {
		err = cmdCtx.Err()
	}
	return output, err
}

// Staged template files are Type 5 inputs consumed by wrangler. Status reads
// remain in memory; staging happens only for an explicit deployment.
func stageCFTemplate(dir, worker string) error {
	return fs.WalkDir(cfremoterelay.TemplateFS, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := cfremoterelay.TemplateFS.ReadFile(path)
		if err != nil {
			return err
		}
		if path == "wrangler.toml" {
			data = []byte(strings.Replace(string(data), `name = "ws-remote-relay"`, `name = "`+worker+`"`, 1))
		}
		return os.WriteFile(target, data, 0600)
	})
}

type cfCommandRunner struct{}

func (cfCommandRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

type cfOutputWriter struct{ consume func(string) }

func (w cfOutputWriter) Write(p []byte) (int, error) {
	if w.consume != nil {
		w.consume(string(p))
	}
	return len(p), nil
}

func (cfCommandRunner) Run(ctx context.Context, spec CommandSpec, consume func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd, err := newCFDeployCmd(ctx, spec.Name, spec.Args)
	if err != nil {
		return errors.New("could not start deploy command")
	}
	cmd.Dir, cmd.Stdin = spec.Dir, spec.Stdin
	cmd.Env = os.Environ()
	for _, overlay := range spec.Env {
		key, _, _ := strings.Cut(overlay, "=")
		for i := len(cmd.Env) - 1; i >= 0; i-- {
			if strings.HasPrefix(cmd.Env[i], key+"=") {
				cmd.Env = append(cmd.Env[:i], cmd.Env[i+1:]...)
			}
		}
		cmd.Env = append(cmd.Env, overlay)
	}
	writer := &cfOutputWriter{consume: consume}
	cmd.Stdout, cmd.Stderr = writer, writer
	configureCFDeployCmd(cmd)
	cmd.Cancel = func() error { killCFDeployProcessTree(cmd); return nil }
	// A process escaping its group cannot hold output pipe readers forever.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return errors.New("could not start deploy command")
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("wrangler command failed")
	}
	return nil
}
