package wsremote

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// SharedCFWorkerName is deliberately independent of the local host identity.
const SharedCFWorkerName = "ws-remote-relay"

// BundledRelayVersion is pinned to the embedded Worker's health response by a test.
const BundledRelayVersion = 2

const (
	DeployProbe     DeployStep = "probe"
	DeployUpload    DeployStep = "upload"
	DeployBootstrap DeployStep = "bootstrap"
	DeployEnroll    DeployStep = "enroll"
)

var ErrSharedConfirmationRequired = errors.New("shared Worker deletion requires confirmation")

// StartShared shares the existing job gate, cancellation, staging, login and
// progress callbacks. Start remains the legacy per-host deployment entry.
func (r *CFDeployRunner) StartShared(accountID, hostLabel string, manager *AccountManager, finishSetup bool) (CFDeployStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.statusLocked(), ErrClosed
	}
	if r.done != nil {
		return r.statusLocked(), ErrDeployRunning
	}
	if manager == nil || r.opts.Store == nil {
		return r.statusLocked(), errors.New("wsremote: account manager is required")
	}
	if accountID == "" {
		accountID = r.sharedAccountID
		if accountID == "" {
			accountID = r.opts.Store.CFDeployMetadata().AccountID
		}
	}
	r.sharedAccountID = accountID
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return r.statusLocked(), errors.New("cannot generate deploy job ID")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	r.status = CFDeployStatus{JobID: hex.EncodeToString(id[:]), State: DeployRunning, Step: DeployPreflight, WorkerName: SharedCFWorkerName}
	initial := r.statusLocked()
	go r.run(ctx, func() *DeployStepError { return r.deployShared(ctx, accountID, hostLabel, manager, finishSetup) })
	return initial, nil
}

func sharedDeployFailure(step DeployStep, code, message string) *DeployStepError {
	return &DeployStepError{Step: step, Code: DeployErrorCode(code), Message: message}
}
func sharedProbeFailure(step DeployStep, h TransportHealth, fallback string) *DeployStepError {
	if h.Error != nil {
		probe := relayProbeError(h.Error)
		switch probe.Code {
		case "quota_exceeded", "store_error", "rate_limited":
			return sharedDeployFailure(step, probe.Code, probe.Message)
		}
	}
	return sharedDeployFailure(step, "shared_probe_failed", fallback)
}

func (r *CFDeployRunner) sharedAccountResult(step DeployStep, err error) *DeployStepError {
	if err == nil {
		return nil
	}
	return sharedDeployFailure(step, accountErrorCode(err), "The account operation failed. Check account status and retry.")
}

// sharedCFURL accepts only a workers.dev script URL, never a custom relay URL,
// and derives the account's stable shared script name from its subdomain.
func sharedCFURL(raw string) string {
	base, err := RelayHTTPBaseURL(raw)
	if err != nil {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Port() != "" {
		return ""
	}
	parts := strings.Split(u.Hostname(), ".")
	if len(parts) != 4 || parts[2] != "workers" || parts[3] != "dev" ||
		!cfWorkerNamePattern.MatchString(parts[0]) || !cfWorkerNamePattern.MatchString(parts[1]) {
		return ""
	}
	return "https://" + SharedCFWorkerName + "." + parts[1] + ".workers.dev"
}
func sharedHealthV2(h TransportHealth) bool {
	if !h.HealthOK || h.RelayVersion < 1 {
		return false
	}
	for _, p := range h.Protocols {
		if p == "ws-remote-relay/v2" {
			return true
		}
	}
	return false
}

// probeShared never uploads code. The fallback updates only triggers; the
// bundled template declares no cron triggers. Ambiguous errors fail closed.
func (r *CFDeployRunner) probeShared(ctx context.Context, dir, accountID string, manager *AccountManager) (string, TransportHealth, bool, *DeployStepError) {
	r.progress(func(s *CFDeployStatus) { s.Step = DeployProbe })
	meta := r.opts.Store.CFDeployMetadata()
	var candidates []string
	if accountID == "" || meta.AccountID == "" || accountID == meta.AccountID {
		candidates = []string{manager.Status().RelayURL, r.opts.Store.ServeConfig().RelayURL, meta.PendingRelayURL}
	}
	for _, raw := range candidates {
		candidate := sharedCFURL(raw)
		if candidate == "" {
			continue
		}
		h, err := CheckRelayHealth(ctx, r.opts.HTTPClient, candidate, "", "")
		if err == nil {
			if !sharedHealthV2(h) {
				return "", h, false, sharedDeployFailure(DeployProbe, "v2_required", "The shared relay must support account protocol v2. Use direct-URL setup to select the relay.")
			}
			return candidate, h, true, nil
		}
		break
	}
	output, err := r.command(ctx, dir, accountID, []string{"triggers", "deploy"}, nil, false)
	if err != nil {
		if isCFWorkerAbsentOutput(output) {
			return "", TransportHealth{}, false, nil
		}
		return "", TransportHealth{}, false, sharedDeployFailure(DeployProbe, "shared_probe_failed", "Could not locate the shared Worker without uploading. Use direct-URL join with its shared relay URL.")
	}
	relayURL := deployedCFURL(output, SharedCFWorkerName)
	if relayURL == "" {
		return "", TransportHealth{}, false, sharedDeployFailure(DeployProbe, "shared_probe_failed", "The discovery command returned no shared Worker URL. Use direct-URL join with its shared relay URL.")
	}
	h, err := CheckRelayHealth(ctx, r.opts.HTTPClient, relayURL, "", "")
	if err != nil || !sharedHealthV2(h) {
		return "", h, false, sharedProbeFailure(DeployProbe, h, "The discovered shared Worker did not answer v2 health. Use direct-URL join with its shared relay URL.")
	}
	return relayURL, h, true, nil
}

func (r *CFDeployRunner) deployShared(ctx context.Context, accountID, hostLabel string, manager *AccountManager, finishSetup bool) *DeployStepError {
	for _, name := range []string{"node", "npx"} {
		if _, err := r.opts.Commands.LookPath(name); err != nil {
			return sharedDeployFailure(DeployPreflight, string(DeployMissingNodeToolchain), "Install Node.js with npm, or use direct-URL join.")
		}
	}
	if r.opts.WorkDir == "" {
		return sharedDeployFailure(DeployPreflight, "deploy_failed", "A deployment working directory is required.")
	}
	if accountID == "" {
		accountID = r.opts.Store.CFDeployMetadata().AccountID
	}
	if hostLabel == "" {
		hostLabel = manager.opts.Store.HostIdentity().HostName
	}
	if hostLabel == "" {
		hostLabel = manager.opts.Store.HostIdentity().HostID
	}
	dir := filepath.Join(r.opts.WorkDir, SharedCFWorkerName)
	if err := stageCFTemplate(dir, SharedCFWorkerName); err != nil {
		return sharedDeployFailure(DeployPreflight, "deploy_failed", "Could not stage the bundled relay template.")
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployOAuth })
	output, err := r.command(ctx, dir, accountID, []string{"login"}, nil, true)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return sharedDeployFailure(DeployOAuth, "oauth_timeout", "Cloudflare sign-in timed out.")
		}
		return classifyCFError(DeployOAuth, output)
	}
	relayURL, h, exists, probeErr := r.probeShared(ctx, dir, accountID, manager)
	if probeErr != nil {
		return probeErr
	}
	if !exists || h.RelayVersion < BundledRelayVersion {
		r.progress(func(s *CFDeployStatus) { s.Step = DeployUpload })
		output, err = r.command(ctx, dir, accountID, []string{"deploy"}, nil, false)
		if err != nil {
			return classifyCFError(DeployUpload, output)
		}
		uploadedURL := deployedCFURL(output, SharedCFWorkerName)
		if uploadedURL == "" || (relayURL != "" && relayURL != uploadedURL) {
			return sharedDeployFailure(DeployUpload, "deploy_failed", "Wrangler did not return the expected shared Worker URL.")
		}
		relayURL = uploadedURL
		// Fresh Workers may not answer health until deployment propagation finishes.
		h, err = r.waitSharedHealth(ctx, relayURL)
		if err != nil {
			return sharedProbeFailure(DeployProbe, h, "The uploaded shared Worker did not answer v2 health.")
		}
	}
	r.progress(func(s *CFDeployStatus) { s.WorkerURL = relayURL })
	// Keep shared deployment metadata separate from legacy ownership and pending
	// credentials. Account state persists its URL; per-host metadata is untouched.
	a := manager.opts.Store.accountState()
	if a.RelayURL == relayURL && a.BootstrapToken != "" && a.BootstrapInstalled && (!h.AccountClaimed || a.RootPub != "") {
		r.progress(func(s *CFDeployStatus) { s.Step = DeployBootstrap })
		return r.sharedAccountResult(DeployBootstrap, manager.Bootstrap(ctx, relayURL, a.BootstrapToken, hostLabel))
	}
	if h.AccountClaimed {
		return r.sharedEnroll(ctx, relayURL, hostLabel, manager)
	}
	if exists && !finishSetup && a.BootstrapToken == "" {
		return r.sharedAccountResult(DeployBootstrap, manager.Enroll(ctx, relayURL, hostLabel))
	}
	// Check immediately before any secret write. No CLI call or network mutation
	// intervenes between this health decision and secret put.
	token := a.BootstrapToken
	if a.RelayURL != relayURL {
		token = ""
	}
	if token == "" {
		var tokenBytes [32]byte
		if _, err = rand.Read(tokenBytes[:]); err != nil {
			return sharedDeployFailure(DeploySecret, "deploy_failed", "Could not generate the bootstrap credential.")
		}
		token = base64.RawURLEncoding.EncodeToString(tokenBytes[:])
		if err = manager.stageSharedBootstrap(relayURL, token); err != nil {
			return r.sharedAccountResult(DeployBootstrap, err)
		}
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeploySecret })
	h, err = CheckRelayHealth(ctx, r.opts.HTTPClient, relayURL, "", "")
	if err != nil || !sharedHealthV2(h) {
		return sharedProbeFailure(DeploySecret, h, "Could not confirm that the account directory is unclaimed.")
	}
	if h.AccountClaimed {
		return r.sharedEnroll(ctx, relayURL, hostLabel, manager)
	}
	_, err = r.command(ctx, dir, accountID, []string{"secret", "put", "ACCOUNT_BOOTSTRAP_TOKEN"}, strings.NewReader(token+"\n"), false)
	if err != nil {
		return sharedDeployFailure(DeploySecret, "deploy_failed", "Could not set the bootstrap credential. Retry setup.")
	}
	if err = manager.markSharedBootstrapInstalled(token); err != nil {
		return r.sharedAccountResult(DeploySecret, err)
	}
	r.progress(func(s *CFDeployStatus) { s.Step = DeployBootstrap })
	return r.sharedAccountResult(DeployBootstrap, manager.Bootstrap(ctx, relayURL, token, hostLabel))
}
func (r *CFDeployRunner) waitSharedHealth(ctx context.Context, relayURL string) (TransportHealth, error) {
	verifyCtx, cancel := context.WithTimeout(ctx, r.opts.VerifyBudget)
	defer cancel()
	start := r.opts.Now()
	var health TransportHealth
	for attempts := 1; ; attempts++ {
		remaining := r.opts.VerifyBudget - r.opts.Now().Sub(start)
		if remaining <= 0 {
			return health, context.DeadlineExceeded
		}
		probe, stop := context.WithTimeout(verifyCtx, min(15*time.Second, remaining))
		h, err := CheckRelayHealth(probe, r.opts.HTTPClient, relayURL, "", "")
		stop()
		health = h
		if err == nil && sharedHealthV2(h) {
			return h, nil
		}
		if err = r.opts.Sleep(verifyCtx, min(relayPollDelay(err, time.Duration(min(attempts, 5))*time.Second), remaining)); err != nil {
			return h, err
		}
	}
}
func (r *CFDeployRunner) sharedEnroll(ctx context.Context, relayURL, label string, manager *AccountManager) *DeployStepError {
	r.progress(func(s *CFDeployStatus) { s.Step = DeployEnroll })
	status := manager.Status()
	if status.State == "member" && status.RelayURL == relayURL {
		return r.sharedAccountResult(DeployEnroll, manager.Sync(ctx))
	}
	return r.sharedAccountResult(DeployEnroll, manager.Enroll(ctx, relayURL, label))
}

// stageSharedBootstrap is Type 2 small mutable state on the existing held
// bridge-store connection, not a new file or store. Status is still memory-only.
func (m *AccountManager) stageSharedBootstrap(relayURL, token string) error {
	m.op.Lock()
	defer m.op.Unlock()
	a := m.opts.Store.accountState()
	if a.State == "member" || a.State == "enrolling" || (a.RelayURL != "" && a.RelayURL != relayURL) {
		return &account.Error{Code: "account_mismatch"}
	}
	a.State, a.RelayURL, a.BootstrapToken = "unclaimed", relayURL, token
	err := m.save(a, nil)
	m.publish(err)
	return err
}

// DeleteSharedWorker is the sole deletion path for the account-wide script.
// Explicit confirmation is checked before obtaining the gate or invoking CLI.
func (r *CFDeployRunner) DeleteSharedWorker(ctx context.Context, accountID, confirm string) error {
	if confirm != SharedCFWorkerName {
		return ErrSharedConfirmationRequired
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	if r.done != nil {
		r.mu.Unlock()
		return ErrDeployRunning
	}
	if r.opts.WorkDir == "" {
		r.mu.Unlock()
		return sharedDeployFailure(DeployPreflight, "teardown_failed", "A deployment working directory is required.")
	}
	if accountID == "" {
		accountID = r.sharedAccountID
	}
	opCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	r.mu.Unlock()
	defer func() { cancel(); r.mu.Lock(); r.cancel, r.done = nil, nil; close(done); r.mu.Unlock() }()
	dir := filepath.Join(r.opts.WorkDir, SharedCFWorkerName)
	if err := stageCFTemplate(dir, SharedCFWorkerName); err != nil {
		return sharedDeployFailure(DeployPreflight, "teardown_failed", "Could not stage the shared Worker configuration.")
	}
	output, err := r.commandWithTimeout(opCtx, dir, accountID, []string{"delete", "--force", "--name", SharedCFWorkerName}, nil, false, r.opts.TeardownTimeout)
	if opCtx.Err() != nil {
		return sharedDeployFailure(DeployWorker, "cancelled", "Shared Worker deletion cancelled.")
	}
	if err != nil && !isCFWorkerAbsentOutput(output) {
		return sharedDeployFailure(DeployWorker, "teardown_failed", "Could not delete the shared Worker. Check Cloudflare sign-in and retry.")
	}
	return nil
}

func (b *Bridge) StartSharedCFDeploy(accountID, hostLabel string) (CFDeployStatus, error) {
	return b.startSharedCFDeploy(accountID, hostLabel, false)
}
func (b *Bridge) FinishSharedCFSetup(accountID, hostLabel string) (CFDeployStatus, error) {
	return b.startSharedCFDeploy(accountID, hostLabel, true)
}
func (b *Bridge) startSharedCFDeploy(accountID, hostLabel string, finish bool) (CFDeployStatus, error) {
	b.mu.RLock()
	ready := b.started && !b.closed
	b.mu.RUnlock()
	if !ready {
		return CFDeployStatus{}, ErrClosed
	}
	return b.deploy.StartShared(accountID, hostLabel, b.account, finish)
}
func (b *Bridge) SharedCFDeployStatus() CFDeployStatus {
	s := b.deploy.Status()
	if s.WorkerName != SharedCFWorkerName {
		return CFDeployStatus{State: DeployIdle, WorkerName: SharedCFWorkerName}
	}
	return s
}
func (b *Bridge) DeleteSharedWorker(ctx context.Context, confirm string) error {
	return b.deploy.DeleteSharedWorker(ctx, "", confirm)
}
func (b *Bridge) leaveSharedCF(ctx context.Context, force bool) (ServeStatusView, error) {
	release, err := b.deploy.TryBeginOperation()
	if err != nil {
		return b.ServeStatus(), err
	}
	defer release()
	_, err = b.account.Leave(ctx, force)
	return b.ServeStatus(), err
}
