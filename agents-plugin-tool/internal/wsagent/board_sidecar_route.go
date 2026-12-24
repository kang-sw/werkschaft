package wsagent

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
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
	// rootBundle is the root-lead bundle stamp (Record.RootLeadTierBundle).
	rootBundle string
	bundle     bundleOrigin
}

func (t *harnessTarget) applyTier(rec *Record) {
	rec.Tier, rec.TierBundle, rec.TierBundleTier = "", "", ""
	if route := t.sidecar; route != nil {
		rec.Tier, rec.TierBundle, rec.TierBundleTier = route.tier, route.bundle.slug, route.bundle.slot
		rec.RootLeadHarness, rec.RootLeadTierBundle, rec.SpawnerBackend = route.root, route.rootBundle, route.spawner
	}
}

// Use the same role/overlay walk, dynamic bundle resolution and authenticated
// spawner as AgentSpawnPlaybook. An unchanged route needs no profile reload.
func (r *Runner) boardSidecarTarget(caller AgentCaller, rec Record, resolve func(func(string) (string, error)) error) (*harnessTarget, error) {
	route := &boardSidecarRoute{root: r.RootLeadHarness(caller), rootBundle: r.RootLeadTierBundle(caller), spawner: caller.VerifiedBackend}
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
	// The root-lead bundle stamp is a detached-ancestry fallback only (the
	// live root record wins), so a stale stamp alone never forces a reload.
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

// boardSidecarUnknownResetCooldown bounds a runtime usage-limit quarantine
// whose failure carried no reset timestamp. The anchor is LastActiveAt as
// stamped (RFC3339Nano) by the quota settlement in the same checkpoint that
// sets BoardSidecarQuota (see checkpointBoardSidecar); stageTurnSettlement
// in that checkpoint also stages LastActiveAt, so no new persisted field is
// needed. Invariant: admission checks never refresh the anchor, and a
// dispatched turn clears the quarantine at settlement, so repeated checks
// cannot slide the expiry. Ordinary activity writers do refresh
// LastActiveAt, but while quarantined no board dispatch is admitted, so the
// only writers that can run are a direct session send/mail, whose terminal
// settlement re-stamps or clears the state.
const boardSidecarUnknownResetCooldown = 5 * time.Minute

// boardSidecarQuotaAnchorMs resolves the failure-settlement anchor for an
// unknown-reset quarantine. Legacy records staged LastActiveAt at
// settlement in plain RFC3339; a missing or unparseable stamp falls back to
// CreatedAt (the record's documented empty-LastActiveAt meaning), which for
// a legacy quarantine is long past and therefore simply expires the bound.
func boardSidecarQuotaAnchorMs(rec Record) (int64, bool) {
	for _, s := range []string{rec.LastActiveAt, rec.CreatedAt} {
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UnixMilli(), true
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli(), true
		}
	}
	return 0, false
}

// sidecarRuntimeExhausted reports whether the persisted runtime quarantine
// is still active at nowMs. A known future reset is enforced as-is. An
// unknown reset is bounded by boardSidecarUnknownResetCooldown from the
// settlement anchor and clears early only on a qualifying fresh healthy
// probe (HealthyProbeAt strictly after the anchor, which the producer
// guarantees is for the same normalized slot/model group); a missing or
// stale probe never clears it, and the expiry itself never slides because
// checks are read-only.
func (r *Runner) sidecarRuntimeExhausted(rec Record, nowMs int64) (bool, int64) {
	if !rec.BoardSidecarQuota {
		return false, 0
	}
	if rec.BoardSidecarResetAt > 0 {
		return rec.BoardSidecarResetAt > nowMs, rec.BoardSidecarResetAt
	}
	anchor, ok := boardSidecarQuotaAnchorMs(rec)
	if !ok {
		return false, 0
	}
	end := anchor + boardSidecarUnknownResetCooldown.Milliseconds()
	if adm := r.quotaAdmission(rec.Backend, rec.AccountSlotID, rec.Model); adm.HealthyProbeAt > anchor {
		return false, end
	}
	return nowMs < end, end
}

func (r *Runner) sidecarExhausted(rec Record) bool {
	nowMs := r.now().UnixMilli()
	if adm := r.quotaAdmission(rec.Backend, rec.AccountSlotID, rec.Model); adm.Exhausted {
		return true
	}
	active, _ := r.sidecarRuntimeExhausted(rec, nowMs)
	return active
}

func boardSidecarQuotaMessage(cause string, adm wslive.QuotaAdmission, resetMs, cooldownEndMs, nowMs int64) string {
	var b strings.Builder
	b.WriteString("whiteboard executor usage limit reached: ")
	b.WriteString(cause)
	var details []string
	if adm.PercentKnown {
		details = append(details, "observed usage "+strconv.FormatFloat(adm.Percent, 'f', -1, 64)+"%")
	}
	if resetMs > nowMs {
		details = append(details, "resets at "+time.UnixMilli(resetMs).UTC().Format(time.RFC3339))
	} else if resetMs <= 0 && cooldownEndMs > nowMs {
		details = append(details, "reset time unknown; temporary cooldown ends at "+time.UnixMilli(cooldownEndMs).UTC().Format(time.RFC3339))
	}
	if len(details) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(details, ", "))
	}
	return b.String()
}

// boardSidecarQuotaError describes why rec is exhausted: a runtime
// usage-limit quarantine versus cached confirmed exhaustion, with the
// observed percent and future reset when known.
func (r *Runner) boardSidecarQuotaError(rec Record) error {
	nowMs := r.now().UnixMilli()
	adm := r.quotaAdmission(rec.Backend, rec.AccountSlotID, rec.Model)
	if active, end := r.sidecarRuntimeExhausted(rec, nowMs); active {
		return conflict("%s", boardSidecarQuotaMessage("runtime usage-limit quarantine", adm, rec.BoardSidecarResetAt, end, nowMs))
	}
	return conflict("%s", boardSidecarQuotaMessage("cached quota exhaustion confirmed", adm, adm.ResetsAt, 0, nowMs))
}

func (r *Runner) checkBoardSidecarReplacement(old *Record, backend, provider, model, slot string) error {
	// The candidate itself must never be confirmed-exhausted (strict cached
	// evidence only; the legacy >=90% backfill is post-429-only and must not
	// admit-block here). Creation still runs the ordinary authenticated
	// slot checks for the selected slot.
	nowMs := r.now().UnixMilli()
	if adm := r.quotaAdmission(backend, slot, model); adm.Exhausted {
		return conflict("%s", boardSidecarQuotaMessage("cached quota exhaustion confirmed", adm, adm.ResetsAt, 0, nowMs))
	}
	// An exhausted old sidecar rejects only the unchanged route
	// (backend + normalized slot + provider + model). A different slot on
	// the same backend is the manual-rotation case: the user switched the
	// global active slot, fresh creation selects that slot, and routing
	// here never mutates AccountSlots. A different model on the same slot
	// is a different quota group and likewise is not the unchanged route.
	if old != nil && old.Backend == backend && old.Provider == provider && old.Model == model &&
		wscred.NormalizeAccountSlotID(old.AccountSlotID) == wscred.NormalizeAccountSlotID(slot) {
		if r.sidecarExhausted(*old) {
			return r.boardSidecarQuotaError(*old)
		}
	}
	return nil
}

// boardSidecarManualSlotDiffers reports whether the global active slot for
// rec's backend (the slot fresh normal creation would select) differs from
// rec's slot. It is read-only: routing never mutates AccountSlots.
func (r *Runner) boardSidecarManualSlotDiffers(rec Record) bool {
	if r == nil || r.opts.AccountSlots == nil || !wscred.SupportedSlotHarness(rec.Backend) {
		return false
	}
	active := storedAccountSlotID(r.selectCreateSlot(rec.Backend, nil, nil).id)
	return active != storedAccountSlotID(rec.AccountSlotID)
}

// boardSidecarExhaustedAction decides a continue against an exhausted
// sidecar. A route change already yields replacement; an unchanged route
// yields replacement only when the user manually rotated the global active
// slot to a different one (fresh creation then selects and re-checks that
// slot, including its confirmed exhaustion and login state). Otherwise the
// same child stays and the caller gets the enriched quota error.
func (r *Runner) boardSidecarExhaustedAction(rec Record, target *harnessTarget) error {
	if target != nil && !(target.backend == rec.Backend && target.provider == rec.Provider && target.model == rec.Model) {
		return ErrBoardSidecarUnavailable
	}
	if r.boardSidecarManualSlotDiffers(rec) {
		return ErrBoardSidecarUnavailable
	}
	return r.boardSidecarQuotaError(rec)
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
// Never close the child the lead currently binds (a stale retire racing
// a bind-back); absent a resident lead there is nothing to consult.
func (r *Runner) RetireBoardSidecar(board, child string) {
	id := wsmailbox.ReplyID(child)
	rec, ok := r.memoryRecordOf(id)
	if !ok || rec.ClosedAt != "" || !rec.BoardSidecarFor(board, child) {
		return
	}
	if lead := r.resident(wsmailbox.ReplyID(board)); lead != nil && lead.record().BoardSidecarKey == child {
		return
	}
	if _, err := r.CloseConversation(id); err != nil && !errors.Is(err, errClosed) {
		r.logf("agent %s: retire whiteboard executor: %v\n", id, err)
	}
}
