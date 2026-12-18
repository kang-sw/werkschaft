package wsagent

import (
	"errors"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Display metadata alone must never select the private worker path.
func (rec *Record) isBoardSidecar() bool {
	cred := rec.PlaybookCredential
	return !rec.Lead && !rec.CloseAfterReport && rec.CompanionRole == "" && rec.Playbook == "whiteboard-executor" &&
		rec.Parent != nil && rec.Parent.Kind == ParentLead && cred != nil && cred.Parented &&
		cred.Scope == "lead" && cred.SpawnerKey != "" && wsmailbox.ReplyID(cred.SpawnerKey) == rec.Parent.ReplyID
}

// BoardSidecarFor verifies a child record's private lineage. The caller
// must independently validate its marker and the live lead binding.
func (rec Record) BoardSidecarFor(board, child string) bool {
	return rec.WSKey == child && rec.isBoardSidecar() && rec.PlaybookCredential.SpawnerKey == board &&
		!rec.handedOff() && !rec.CloneIncomplete
}

type boardSidecarRoute struct {
	tier, root, spawner string
	bundle              bundleOrigin
}

func (t *harnessTarget) applyTier(rec *Record) {
	rec.Tier, rec.TierBundle, rec.TierBundleTier = "", "", ""
	if route := t.sidecar; route != nil {
		rec.Tier, rec.TierBundle, rec.TierBundleTier = route.tier, route.bundle.slug, route.bundle.slot
		rec.RootLeadHarness, rec.SpawnerBackend = route.root, route.spawner
	}
}

// Use the same role/overlay walk, dynamic bundle resolution and authenticated
// spawner as AgentSpawnPlaybook. An unchanged route needs no profile reload.
func (r *Runner) boardSidecarTarget(caller AgentCaller, rec Record, resolve func(func(string) (string, error)) error) (*harnessTarget, error) {
	route := &boardSidecarRoute{root: r.RootLeadHarness(caller), spawner: caller.VerifiedBackend}
	var harness string
	var mapping wsconfig.AgentTier
	err := resolve(func(tier string) (string, error) {
		var err error
		harness, route.tier, mapping, route.bundle, err = r.resolveTierWithBundle(caller, tier)
		if err == nil {
			err = checkSpawnTier(caller, AgentSpawnPlaybookTool, route.tier)
		}
		return harness, err
	})
	if err != nil {
		return nil, err
	}
	if err := disabledHarnessError(caller.Config, harness); err != nil {
		return nil, err
	}
	profile := r.opts.Backends[harness].WorkerProfile
	if profile == "" {
		return nil, ErrHarnessUnsupported
	}
	unchanged := func() bool {
		return rec.Backend == harness && rec.Profile == profile && rec.Tier == route.tier &&
			rec.TierBundle == route.bundle.slug && rec.TierBundleTier == route.bundle.slot &&
			rec.RootLeadHarness == route.root && rec.SpawnerBackend == route.spawner &&
			rec.Model == mapping.Model && rec.Provider == mapping.Provider && rec.Effort == mapping.Effort
	}
	if unchanged() {
		return nil, nil
	}
	rp, err := r.resolve(profile, rec.Root)
	if err != nil {
		return nil, err
	}
	def := rp.Definition
	if def.Lead || def.Backend != harness {
		return nil, ErrHarnessUnsupported
	}
	if mapping.Model == "" {
		mapping.Model = def.Model
	}
	if mapping.Provider == "" {
		mapping.Provider = def.Provider
	}
	if mapping.Effort == "" {
		mapping.Effort = def.Effort
	}
	if mapping.Model != "" && !modelPattern.MatchString(mapping.Model) || mapping.Effort != "" && !effortPattern.MatchString(mapping.Effort) {
		return nil, badRequest("invalid whiteboard executor model or effort")
	}
	if why := r.workerStartProviderGap(harness, mapping.Provider); why != "" {
		return nil, badRequest("%s", why)
	}
	if unchanged() {
		return nil, nil
	}
	return &harnessTarget{profile: profile, backend: harness, model: mapping.Model, effort: mapping.Effort, provider: mapping.Provider, resolved: rp, sidecar: route}, nil
}

func (r *Runner) sidecarExhausted(rec Record) bool {
	now := r.now().UnixMilli()
	return rec.BoardSidecarQuota && (rec.BoardSidecarResetAt <= 0 || rec.BoardSidecarResetAt > now) ||
		r.quotaResetAt(rec.Backend, rec.AccountSlotID, rec.Model) > now
}

func (r *Runner) checkBoardSidecarReplacement(old *Record, backend, provider, model, slot string) error {
	// A tier alias or effort-only change cannot make a spent route usable.
	// Never accept a different account on the same backend as a fallback.
	sameBackend := old != nil && old.Backend == backend
	if sameBackend && (old.AccountSlotID != slot || old.Provider == provider && old.Model == model) ||
		r.quotaResetAt(backend, slot, model) > r.now().UnixMilli() {
		return conflict("whiteboard executor usage limit reached")
	}
	return nil
}

// Called only by private executor dispatch. Public harness switches still
// pass through prepareHarnessTarget's lead-only gate.
func (c *conv) rotateBoardSidecar(rec Record, target *harnessTarget) error {
	if c.r.durableProcess(rec.Backend) || c.r.durableProcess(target.backend) {
		if c.r.meta == nil {
			return ErrHarnessUnsupported
		}
		if c.r.durableStopping.Load() {
			return errDurableStopping
		}
	}
	if c.released() != "" || c.isForeign() {
		return errClosed
	}
	slot := rec.AccountSlotID
	if rec.Backend != target.backend {
		slot, _ = c.r.switchTargetSlot(target.backend)
	}
	if err := c.r.checkBoardSidecarReplacement(nil, target.backend, target.provider, target.model, slot); err != nil {
		return err
	}
	next := rec
	next.Backend, next.Profile = target.backend, target.profile
	target.applyTier(&next)
	level, _, err := c.r.childAdmission(next, target.resolved.Definition)
	if err != nil {
		return err
	}
	if level != PermissionReadOnly {
		return ErrHarnessUnsupported
	}
	return c.switchHarnessTarget(target)
}

// RetireBoardSidecar only cleans up a superseded child. The lead's durable
// binding, already transferred by CAS, is the sole authority change.
func (r *Runner) RetireBoardSidecar(board, child string) {
	id := wsmailbox.ReplyID(child)
	rec, ok := r.memoryRecordOf(id)
	if !ok || rec.ClosedAt != "" || !rec.BoardSidecarFor(board, child) {
		return
	}
	if _, err := r.CloseConversation(id); err != nil && !errors.Is(err, errClosed) {
		r.logf("agent %s: retire whiteboard executor: %v\n", id, err)
	}
}
