package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// ComputerUseAccessRefusal checks the live capability and common permission
// intent, including external hosted leads that have no CurrentAuthority.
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
	if !rec.ComputerUseAccess {
		return "computer_use requires Computer Use access to be turned on"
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

// RunComputerUse uses the daemon's single manager for both direct and Code Mode
// calls. Authorize rechecks after cancellation registration and queue admission.
func (r *Runner) RunComputerUse(ctx context.Context, id string, args []string, codeMode bool) (wscomputeruse.Result, error) {
	authorize := func() error {
		if refusal := r.ComputerUseAccessRefusal(id); refusal != "" {
			return errors.New(refusal)
		}
		return nil
	}
	if err := authorize(); err != nil {
		return wscomputeruse.Result{}, err
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		return wscomputeruse.Result{}, errors.New("computer_use conversation is unavailable")
	}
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
	cfg := wsconfig.Options{ConfigHome: r.opts.Config.ConfigHome, CacheHome: r.opts.Config.CacheHome, Env: r.opts.Config.Env}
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

// SetComputerUseAccess changes desired state without restarting a process.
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
			c.r.computerUse.Cancel(rec.ReplyID)
		}
		return nil
	}
	if err := c.update(func(rec *Record) {
		rec.ComputerUseAccess = enabled
		// Revoke immediately after the in-memory flag changes, before recovery
		// persistence can block or fail. Manager cancellation never calls Authorize.
		if !enabled {
			c.r.computerUse.Cancel(rec.ReplyID)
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

func leadComputerUseAccess(rec Record, attach, durable bool) bool {
	if !rec.Lead || rec.Parent != nil {
		return false
	}
	if attach && !durable {
		return rec.MCPToken != "" && rec.MCPHolder == rec.HolderID && rec.MCPComputerUseAccess
	}
	return rec.ComputerUseAccess
}

func (r *Runner) markMCPComputerUseAccess(id string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.mcpTokens[r.mcpTokenOf[id]]; t != nil {
		t.computerUseAccess = enabled
	}
}

// computerUseAmbient is computed on the conversation loop for each turn.
// The three-line hint stays out of steering and all cached ambient text.
func (c *conv) computerUseAmbient() string {
	if !c.rec.Lead || c.rec.Parent != nil || !c.rec.ComputerUseAccess {
		return ""
	}
	if c.computerUseAccessEffective {
		return "Desktop control is enabled via ws/computer_use(args: [...]).\n" +
			"On first use call ws/computer_use(args: [\"--help\"]).\n" +
			"Batch multi-step GUI actions into one-line calls."
	}
	return "Desktop control is enabled via ws/do: ws.computer_use({args: [...]}).\n" +
		"On first use call ws.computer_use({args: [\"--help\"]}) through ws/do.\n" +
		"Batch multi-step GUI actions into one-line calls; ws/do has a shorter execution budget."
}
