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

func (e *DeployStepError) Error() string { return string(e.Code) + ": " + e.Message }

type CFDeployStatus struct {
	JobID      string           `json:"job_id"`
	State      DeployState      `json:"state"`
	Step       DeployStep       `json:"step"`
	WorkerName string           `json:"worker_name,omitempty"`
	OAuthURL   string           `json:"oauth_url,omitempty"`
	WorkerURL  string           `json:"worker_url,omitempty"`
	Error      *DeployStepError `json:"error,omitempty"`
}

var ErrDeployRunning = errors.New("Cloudflare deploy already running")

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
	}
	WorkDir        string
	Commands       CommandRunner
	HTTPClient     *http.Client
	OAuthTimeout   time.Duration
	CommandTimeout time.Duration
	// Verification timing hooks allow deterministic propagation tests.
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error
	// Callbacks run on the deploy goroutine and must return promptly. They must
	// not call the joining Cancel or Close methods.
	OnProgress func(CFDeployStatus)
	OnConnect  func(context.Context, ServeConfig) error
}

type CFDeployRunner struct {
	mu     sync.Mutex
	opts   CFDeployOptions
	status CFDeployStatus
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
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
	return &CFDeployRunner{opts: opts, status: CFDeployStatus{State: DeployIdle}}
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
	return cloneDeployStatus(r.status)
}

func (r *CFDeployRunner) Start(accountID string) (CFDeployStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return cloneDeployStatus(r.status), ErrClosed
	}
	if r.done != nil {
		return cloneDeployStatus(r.status), ErrDeployRunning
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return cloneDeployStatus(r.status), errors.New("cannot generate deploy job ID")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	r.status = CFDeployStatus{JobID: hex.EncodeToString(id[:]), State: DeployRunning, Step: DeployPreflight}
	initial := r.status
	go r.run(ctx, accountID)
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
	s := cloneDeployStatus(r.status)
	r.mu.Unlock()
	if r.opts.OnProgress != nil {
		r.opts.OnProgress(s)
	}
}

func (r *CFDeployRunner) run(ctx context.Context, accountID string) {
	err := r.deploy(ctx, accountID)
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
	r.done, r.cancel = nil, nil
	s := cloneDeployStatus(r.status)
	// Publish completion only after every subprocess and store operation joins.
	close(done)
	r.mu.Unlock()
	if r.opts.OnProgress != nil {
		r.opts.OnProgress(s)
	}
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
	const budget = 45 * time.Second
	verifyCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	started := r.opts.Now()
	var health TransportHealth
	var err error
	attempts := 0
	for {
		if verifyCtx.Err() != nil {
			break
		}
		attempts++
		health, err = CheckRelayHealth(verifyCtx, r.opts.HTTPClient, workerURL, hostID, token)
		if err == nil && health.HealthOK && health.AuthOK {
			return ""
		}
		remaining := budget - r.opts.Now().Sub(started)
		if remaining <= 0 || verifyCtx.Err() != nil {
			break
		}
		delay := time.Duration(min(attempts, 5)) * time.Second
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
		case "unconfigured", "unauthorized", "forbidden", "not_found", "rate_limited", "invalid_relay_protocol":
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
	return fmt.Sprintf("Relay verification failed after %d attempts (health %s; auth %s). Check the Cloudflare Worker deployment and HOST_TOKEN secret configuration, then retry deployment.", attempts, healthSummary, authSummary)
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
	e := &DeployStepError{Step: step, Code: DeployErrorFailed, Message: "Cloudflare deployment failed. Retry sign-in or use a direct relay URL."}
	lower := strings.ToLower(output)
	if strings.Contains(lower, "subdomain") && (strings.Contains(lower, "register") || strings.Contains(lower, "required") || strings.Contains(lower, "set up") || strings.Contains(lower, "workers.dev")) {
		e.Code, e.Message = DeploySubdomainRequired, "Activate your workers.dev subdomain at https://dash.cloudflare.com/ then retry deployment."
		return e
	}
	if strings.Contains(lower, "multiple accounts") || strings.Contains(lower, "more than one account") || strings.Contains(lower, "account_id") && strings.Contains(lower, "account") {
		e.Code, e.Message = DeployMultipleAccountsSelect, "Select a Cloudflare account and retry deployment with its account_id."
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
	}
	return e
}

func (r *CFDeployRunner) command(ctx context.Context, dir, accountID string, args []string, stdin io.Reader, oauth bool) (string, error) {
	timeout := r.opts.CommandTimeout
	if oauth {
		timeout = r.opts.OAuthTimeout
	}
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
