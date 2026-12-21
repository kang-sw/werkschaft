package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// CoreShardHost is the tenant adapter over a Hub's physical Core clients and
// attachment owners. Production Hubs require Core shards and route every
// LaunchShard/DrainShards/DrainShardProfile through this host; explicit test
// fixtures may still construct it directly without going through Hub routing.
type CoreShardHost struct{ *Hub }

var _ wsholder.ShardHost = (*CoreShardHost)(nil)

func (h *Hub) CoreShardHost() *CoreShardHost {
	h.mu.Lock()
	h.coreShards = true
	h.mu.Unlock()
	return &CoreShardHost{Hub: h}
}

// Match Core's bounded candidate replay window. Keep the oldest outstanding
// candidate within that window even when later callers finish first. Refuse
// excess admission instead of serializing sibling RPCs behind a slow tenant.
const coreShardCandidateWindow = 1024

type coreShardAdmission struct {
	key     wsholder.ShardKey
	drained bool
}

// Caller holds Hub.mu. Incarnations are never reused, including on errors and
// across physical Core replacements. The nonce is shared with the Hub boot.
func (h *Hub) beginCoreShardCandidateLocked(key wsholder.ShardKey) (uint64, string, *coreShardAdmission, error) {
	if h.coreShardSequence == ^uint64(0) {
		return 0, "", nil, errors.New("Core shard incarnation exhausted")
	}
	next := h.coreShardSequence + 1
	if h.coreShardOldest != 0 && next-h.coreShardOldest >= coreShardCandidateWindow {
		return 0, "", nil, &core.Error{Code: "capacity", Message: "Core shard candidate window is full", PreAdmission: true}
	}
	h.coreShardSequence = next
	if h.coreShardOldest == 0 {
		h.coreShardOldest = next
	}
	pending := &coreShardAdmission{key: key}
	h.coreShardPending[next%coreShardCandidateWindow] = pending
	return next, fmt.Sprintf("%s%016x", h.ensureShardBootLocked(), next), pending, nil
}

func (h *Hub) endCoreShardCandidate(sequence uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.coreShardPending[sequence%coreShardCandidateWindow] = nil
	if sequence != h.coreShardOldest {
		return
	}
	for h.coreShardOldest < h.coreShardSequence {
		h.coreShardOldest++
		if h.coreShardPending[h.coreShardOldest%coreShardCandidateWindow] != nil {
			return
		}
	}
	h.coreShardOldest = 0
}

// applyCoreShardFloors replays a changed floor snapshot before admission to a
// replacement Core. Successful generations pay no repeated floor RPCs. Both the
// remote floor and the local completion version only move forward.
func (h *Hub) applyCoreShardFloors(ctx context.Context, g *generation, c *core.Client) error {
	h.mu.Lock()
	version := h.coreShardFloorVersion
	if g.coreShardFloorVersion == version {
		h.mu.Unlock()
		return nil
	}
	boot := h.ensureShardBootLocked()
	floors := make(map[shardSlotKey]uint64, len(h.coreShardFloors))
	for slot, floor := range h.coreShardFloors {
		floors[slot] = floor
	}
	h.mu.Unlock()
	for slot, floor := range floors {
		if err := c.ShardDrain(ctx, core.ShardDrainOptions{
			DaemonBootNonce: boot, Harness: slot.harness, Slot: slot.slot, CredGen: floor,
		}); err != nil {
			return err
		}
	}
	h.mu.Lock()
	if version > g.coreShardFloorVersion {
		g.coreShardFloorVersion = version
	}
	h.mu.Unlock()
	return nil
}

// LaunchShard reserves through Core's tenant registry, without a standalone
// fallback or replay of an ambiguous launch outcome.
func (a *CoreShardHost) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	h := a.Hub
	if len(spec.Session) == 0 {
		spec.Session = json.RawMessage(`{}`)
	}
	if len(spec.Session) > 16<<10 {
		return "", errors.New("session exceeds 16 KiB")
	}
	h.mu.Lock()
	if h.stopping || h.closed {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	h.selecting++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.selecting--
		h.drained.Broadcast()
		h.mu.Unlock()
	}()
	ctx, cancel := h.callContext()
	defer cancel()
	role := childRole("core", spec.Session)
	var g *generation
	var c *core.Client
	var sequence uint64
	var candidate string
	var pending *coreShardAdmission
	launchFailures := 0
	for {
		selected, ensureErr := h.ensureCoreShardGeneration(ctx)
		if errors.Is(ensureErr, errRetiringGenerationRetry) {
			next, waitErr := h.waitLaunchRetry(ctx, launchFailures, h.coreShardLaunchProgress(g))
			launchFailures = next
			if waitErr != nil {
				return "", waitErr
			}
			continue
		}
		if ensureErr != nil {
			return "", ensureErr
		}
		g = selected
		if h.launchSelected != nil {
			h.launchSelected(g)
		}
		h.mu.Lock()
		if h.stopping || h.closed {
			h.mu.Unlock()
			return "", wsholder.ErrStopping
		}
		if g.retiring || h.generations[g.record.ID] != g {
			h.mu.Unlock()
			next, waitErr := h.waitLaunchRetry(ctx, launchFailures, h.coreShardLaunchProgress(g))
			launchFailures = next
			if waitErr != nil {
				return "", waitErr
			}
			continue
		}
		g.inflight++
		h.mu.Unlock()

		// Revalidate after selection: a harness replacement or a census error
		// must not let an unverified client carry ShardLaunch.
		setup := h.beginSetup(g.record)
		h.mu.Lock()
		ready := setup == g && h.coreShardSelectionReadyLocked(g)
		h.mu.Unlock()
		var err error
		c = nil
		if ready {
			c, err = h.roleClient(ctx, setup, role)
			h.endSetup(setup)
			if err == nil {
				err = h.applyCoreShardFloors(ctx, g, c)
			}
			h.mu.Lock()
			ready = h.coreShardSelectionReadyLocked(g)
			h.mu.Unlock()
		} else {
			h.endSetup(setup)
		}
		if ready && err == nil {
			h.mu.Lock()
			if !h.coreShardSelectionReadyLocked(g) || !h.coreShardClientReadyLocked(g, role, c) {
				h.mu.Unlock()
				h.endAdmission(g)
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				h.mu.Lock()
				stopped := h.stopping || h.closed
				h.mu.Unlock()
				if stopped {
					return "", wsholder.ErrStopping
				}
				continue
			}
			if floor := h.coreShardFloors[shardSlotKey{harness: key.Harness, slot: key.Slot}]; floor > key.CredGen {
				key.CredGen = floor
			}
			sequence, candidate, pending, err = h.beginCoreShardCandidateLocked(key)
			h.mu.Unlock()
			if err != nil {
				h.endAdmission(g)
				return "", err
			}
			break
		}
		h.endAdmission(g)
		if err != nil {
			if ctx.Err() != nil {
				return "", err
			}
			h.mu.Lock()
			stopped := h.stopping || h.closed
			transient := g.retiring || h.generations[g.record.ID] != g
			stillReady := h.coreShardSelectionReadyLocked(g)
			roleCurrent := c != nil && h.coreShardClientReadyLocked(g, role, c)
			h.mu.Unlock()
			if stopped {
				return "", wsholder.ErrStopping
			}
			if transient {
				next, waitErr := h.waitLaunchRetry(ctx, launchFailures, h.coreShardLaunchProgress(g))
				launchFailures = next
				if waitErr != nil {
					return "", waitErr
				}
				continue
			}
			if stillReady && (c == nil || roleCurrent) {
				return "", err
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		h.mu.Lock()
		stopped := h.stopping || h.closed
		h.mu.Unlock()
		if stopped {
			return "", wsholder.ErrStopping
		}
	}
	defer h.endAdmission(g)
	defer h.endCoreShardCandidate(sequence)
	raw, err := c.ShardLaunch(ctx, core.ShardLaunchOptions{
		ShardKey:            core.ShardKey{Harness: key.Harness, Slot: key.Slot, Profile: key.Profile, CredGen: key.CredGen},
		CandidateInstanceID: candidate, Session: spec.Session,
		RingBytes: spec.RingBytes, RingCeilingBytes: spec.RingCeilingBytes,
		RingSkip: spec.RingSkip, RingPulse: spec.RingPulse, ExitCopy: spec.ExitCopy,
	})
	if err != nil {
		return "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping || h.closed || g.retiring || h.generations[g.record.ID] != g {
		return "", wsholder.ErrStopping
	}
	if pending.drained {
		// No Spawn was exposed. Leave the remote reservation to its ordinary
		// expiry, just as Hub.Stop does for an unspawned reservation.
		return "", &core.ErrHolderDraining{HolderID: candidate}
	}
	if h.rawIDs[raw] != "" || h.entries[mappedKind("shard", raw)] != nil {
		return "", errCoreShardInventory
	}
	// The authenticated launch reply supplies actual tenant membership.
	e := h.entryKindLocked(g, core.Status{ChildID: raw, State: "reserved", Session: spec.Session}, "shard")
	if e == nil {
		return "", errCoreShardInventory
	}
	e.launch = spec
	return e.id, nil
}

func (a *CoreShardHost) DrainShards(harness, slot string, credGen uint64) {
	a.drainCoreShards(harness, slot, credGen, nil)
}

func (a *CoreShardHost) DrainShardProfile(harness, slot, profile string) {
	a.drainCoreShards(harness, slot, 0, &profile)
}

func (a *CoreShardHost) drainCoreShards(harness, slot string, credGen uint64, profile *string) {
	h := a.Hub
	h.mu.Lock()
	if h.closed || h.stopping {
		h.mu.Unlock()
		return
	}
	sk := shardSlotKey{harness: harness, slot: slot}
	if credGen > h.coreShardFloors[sk] {
		if h.coreShardFloors == nil {
			h.coreShardFloors = make(map[shardSlotKey]uint64)
		}
		h.coreShardFloors[sk] = credGen
		h.coreShardFloorVersion++
	}
	floor := h.coreShardFloors[sk]
	for _, pending := range h.coreShardPending {
		if pending != nil && pending.key.Harness == harness && pending.key.Slot == slot &&
			(profile == nil || pending.key.Profile == *profile) &&
			(credGen == 0 || pending.key.CredGen < floor) {
			pending.drained = true
		}
	}
	boot := h.ensureShardBootLocked()
	var generations []*generation
	for _, g := range h.generations {
		if (g.record.Kind == "" || g.record.Kind == "core") && !g.retiring &&
			!h.drainOnly[g.record.ID] {
			g.inflight++
			generations = append(generations, g)
		}
	}
	h.mu.Unlock()
	// Each generation gets an independent call and budget. A stalled Core
	// cannot delay delivery of the fence to the remaining generations.
	var drained sync.WaitGroup
	for _, g := range generations {
		drained.Add(1)
		go func(g *generation) {
			defer drained.Done()
			a.drainCoreGeneration(g, core.ShardDrainOptions{
				DaemonBootNonce: boot, Harness: harness, Slot: slot, Profile: profile, CredGen: credGen,
			})
		}(g)
	}
	drained.Wait()
}

// Core inventory verification and in-flight state live on the Hub and its
// generations under Hub.mu, bounded by their object lifetimes. Only a complete
// authenticated Core census of the current harness client may make a
// generation selectable, and fast selection is refused while any Core
// inventory pass is in flight.
func (h *Hub) beginCoreInventory() {
	h.mu.Lock()
	h.coreInventoryInFlight++
	h.mu.Unlock()
}

func (h *Hub) endCoreInventory() {
	h.mu.Lock()
	if h.coreInventoryInFlight > 0 {
		h.coreInventoryInFlight--
	}
	h.mu.Unlock()
}

// Caller holds Hub.mu.
func (h *Hub) clearCoreGenerationVerifiedLocked(g *generation) {
	if g != nil {
		g.coreShardVerified = nil
	}
}

// Caller holds Hub.mu.
func (h *Hub) markCoreGenerationVerifiedLocked(g *generation, c *core.Client) {
	g.coreShardVerified = c
}

// Caller holds Hub.mu.
func (h *Hub) coreGenerationVerifiedLocked(g *generation) bool {
	if g == nil {
		return false
	}
	c := g.clients[harnessRole]
	return c != nil && g.coreShardVerified == c
}

// Caller holds Hub.mu.
func (h *Hub) setGenerationErrorLocked(g *generation, err error) {
	g.err = err
	g.errVersion++
}

// Caller holds Hub.mu. Clear only when this is the last complete Core
// inventory pass and no Core failure occurred since it started. Reports
// whether this pass established a cleared Core inventory.
func (h *Hub) maybeClearCoreUncertaintyLocked(failureVersion uint64) bool {
	if h.coreUncertainFailure == failureVersion && h.coreInventoryInFlight == 1 &&
		h.coreShardInventoryErrorLocked() == nil {
		h.coreUncertain = false
		return true
	}
	return false
}

// ensureCoreShardGeneration selects the physical Core generation for tenant
// admission. Production Core-required Hubs prefer an authenticated capable
// expected-hash generation, then a supported same-minor non-retiring capable
// generation, never a drain-only one. A cold empty root ensures/authenticates
// the expected Core first; discovery, authentication or inventory uncertainty
// refuses instead of falling back to standalone shards.
func (h *Hub) ensureCoreShardGeneration(ctx context.Context) (*generation, error) {
	if !h.opts.RequireCoreShards {
		return h.ensure(ctx)
	}
	manager := h.opts.Core
	if manager == nil {
		return nil, errors.New("core holder manager is unavailable")
	}
	expected, err := manager.ExpectedExecutable()
	if err != nil {
		return nil, err
	}
	if g := h.readyCoreShardGeneration(expected.Hash); g != nil {
		return g, nil
	}

	// Serialize the slow path so concurrent cold admissions share one
	// discovery, adoption and Ensure rather than attaching duplicate clients.
	h.ensureMu.Lock()
	defer h.ensureMu.Unlock()
	if g := h.readyCoreShardGeneration(expected.Hash); g != nil {
		return g, nil
	}
	h.beginCoreInventory()
	defer h.endCoreInventory()
	h.mu.Lock()
	// Keep fast selection closed across discovery/adoption/census. Only a
	// complete active and legacy verification below may clear uncertainty.
	h.coreUncertain = true
	failureVersion := h.coreUncertainFailure
	h.mu.Unlock()

	entries, err := manager.Discover(ctx)
	if err != nil {
		h.mu.Lock()
		h.markIncompleteLocked("core")
		h.mu.Unlock()
		return nil, err
	}
	if len(entries) > 0 {
		if err := h.adoptCoreEntries(ctx, entries); err != nil {
			return nil, err
		}
	}
	if h.opts.LegacyCore != nil {
		// Rediscovering only the active namespace cannot clear uncertainty
		// caused by an independent pre-cutover Core namespace.
		legacy, legacyErr := h.opts.LegacyCore.Discover(ctx)
		if legacyErr != nil {
			h.mu.Lock()
			h.markIncompleteLocked("core")
			h.mu.Unlock()
			return nil, legacyErr
		}
		h.mu.Lock()
		for _, d := range legacy {
			if d.Record.ID != "" {
				h.drainOnly[d.Record.ID] = true
			}
		}
		h.mu.Unlock()
		if len(legacy) > 0 {
			if err := h.adoptCoreEntries(ctx, legacy); err != nil {
				return nil, err
			}
		}
	}
	h.mu.Lock()
	if coreErr := h.coreShardInventoryErrorLocked(); coreErr != nil {
		h.mu.Unlock()
		return nil, coreErr
	}
	if g := h.pickCoreShardGenerationLocked(expected.Hash); g != nil {
		if !h.maybeClearCoreUncertaintyLocked(failureVersion) {
			h.mu.Unlock()
			return nil, errCoreShardInventory
		}
		h.mu.Unlock()
		return g, nil
	}
	// A newer failed discovery or overlapping census owns the inventory state;
	// do not start or ensure a replacement from a superseded pass.
	if h.coreUncertainFailure != failureVersion || h.coreInventoryInFlight != 1 {
		h.mu.Unlock()
		return nil, errCoreShardInventory
	}
	h.mu.Unlock()

	ensured, err := h.ensureManagerLocked(ctx, manager, "core")
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	if coreErr := h.coreShardInventoryErrorLocked(); coreErr != nil {
		h.mu.Unlock()
		return nil, coreErr
	}
	g := h.pickCoreShardGenerationLocked(expected.Hash)
	if g != nil {
		if !h.maybeClearCoreUncertaintyLocked(failureVersion) {
			h.mu.Unlock()
			return nil, errCoreShardInventory
		}
		h.mu.Unlock()
		return g, nil
	}
	if !h.maybeClearCoreUncertaintyLocked(failureVersion) {
		h.mu.Unlock()
		return nil, errCoreShardInventory
	}
	// Manager.Ensure may return the still-accepting cached generation that
	// pick just excluded solely for retiring. That retirement-only miss is
	// transient for LaunchShard (retirement may reset retiring, finish, or
	// be replaced by a fresh generation), so signal a paced retry instead of
	// unsupported_feature. Direct callers get the prompt internal signal;
	// this function never loops here. A replaced ensured pointer resolves to
	// its current map entry for the same check. Drain-only, incapable,
	// unverified or otherwise ineligible generations keep unsupported_feature.
	candidate := ensured
	if candidate != nil && h.generations[candidate.record.ID] != candidate {
		candidate = h.generations[candidate.record.ID]
	}
	retirementOnly := candidate != nil && candidate.retiring &&
		h.coreShardGenerationEligibleIgnoringRetiringLocked(candidate)
	h.mu.Unlock()
	if retirementOnly {
		return nil, errRetiringGenerationRetry
	}
	return nil, &core.Error{Code: "unsupported_feature", Message: "holder does not support " + core.FeatureMultiTenantShards, PreAdmission: true}
}

// Caller holds Hub.mu. Production Core-required admission requires a verified
// current harness client, no Core inventory error, and no unresolved
// uncertainty or overlapping inventory pass. Explicit standalone CoreShardHost
// fixtures keep their existing selection contract.
func (h *Hub) coreShardSelectionReadyLocked(g *generation) bool {
	if h.stopping || h.closed || g.retiring || h.generations[g.record.ID] != g {
		return false
	}
	if !h.opts.RequireCoreShards {
		return true
	}
	return !h.coreUncertain && h.coreInventoryInFlight == 0 &&
		h.coreShardGenerationEligibleLocked(g) && h.coreShardInventoryErrorLocked() == nil
}

// Caller holds Hub.mu. The local client obtained for the child's role must
// still own that slot and remain live at candidate linearization.
func (h *Hub) coreShardClientReadyLocked(g *generation, role connectionRole, c *core.Client) bool {
	return c != nil && c.Err() == nil && g.clients[role] == c
}

// Caller holds Hub.mu. Fast selection requires a complete verified Core census
// with no in-flight inventory pass or unresolved Core uncertainty.
func (h *Hub) readyCoreShardGeneration(expectedHash string) *generation {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.coreUncertain || h.coreInventoryInFlight > 0 || h.coreShardInventoryErrorLocked() != nil {
		return nil
	}
	return h.pickCoreShardGenerationLocked(expectedHash)
}

// adoptCoreEntries authenticates existing Core records for selection without
// spawning or starting retirement. Any unsupported or unauthenticated live
// record is uncertainty, never evidence that the root is empty.
func (h *Hub) adoptCoreEntries(ctx context.Context, entries []core.Discovered) error {
	for _, d := range entries {
		if d.Dead && !d.Authenticated {
			continue
		}
		if !d.Supported || !d.Authenticated {
			h.mu.Lock()
			h.markIncompleteLocked("core")
			h.mu.Unlock()
			if d.Err != nil {
				return d.Err
			}
			return errCoreShardInventory
		}
		if d.Record.Kind != "" && d.Record.Kind != "core" {
			h.mu.Lock()
			h.markIncompleteLocked("core")
			h.mu.Unlock()
			return errCoreShardInventory
		}
		g := h.beginSetup(d.Record)
		h.mu.Lock()
		c := g.clients[harnessRole]
		h.mu.Unlock()
		if c == nil || c.Err() != nil {
			var err error
			c, err = h.attachRecord(ctx, d.Record)
			if err != nil {
				h.endSetup(g)
				h.mu.Lock()
				h.setGenerationErrorLocked(g, err)
				h.markIncompleteLocked("core")
				h.mu.Unlock()
				return err
			}
			g = h.adopt(d.Record, c)
		}
		h.census(ctx, g, c)
		h.mu.Lock()
		censusErr := g.err
		h.mu.Unlock()
		h.endSetup(g)
		if censusErr != nil {
			return censusErr
		}
	}
	return nil
}

// Caller holds Hub.mu.
func (h *Hub) coreShardInventoryErrorLocked() error {
	for _, g := range h.generations {
		if (g.record.Kind == "" || g.record.Kind == "core") && g.err != nil {
			return g.err
		}
	}
	return nil
}

func (h *Hub) coreShardGenerationEligibleLocked(g *generation) bool {
	if g == nil || g.retiring {
		return false
	}
	return h.coreShardGenerationEligibleIgnoringRetiringLocked(g)
}

// coreShardGenerationEligibleIgnoringRetiringLocked is eligibility with only
// the retiring fence removed, used to distinguish a retirement-only
// selection miss from a real lack of support. Caller holds Hub.mu.
func (h *Hub) coreShardGenerationEligibleIgnoringRetiringLocked(g *generation) bool {
	if g == nil || h.generations[g.record.ID] != g || h.drainOnly[g.record.ID] {
		return false
	}
	if g.record.Kind != "" && g.record.Kind != "core" {
		return false
	}
	if g.err != nil {
		return false
	}
	if !h.coreGenerationVerifiedLocked(g) {
		return false
	}
	c := g.clients[harnessRole]
	return c != nil && c.Err() == nil && c.Endpoint().ID == g.record.ID && tenantCapable(c)
}

// coreShardLaunchProgress returns the in-memory recheck for paced LaunchShard
// retries: the previously selected generation healed, or (in Core-required
// mode) any eligible generation is now pickable — expected hash first via
// pick's own ordering, then any authenticated capable compatible generation.
// Checking this before a timed wait means an alternate generation that is
// already in memory is retried immediately instead of starving behind the
// timer; the next ensure fast path then picks it without Discover work. The
// returned closure takes mu itself and must be called with no lock held.
func (h *Hub) coreShardLaunchProgress(old *generation) func() bool {
	return func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.stopping || h.closed {
			return false
		}
		if old != nil && !old.retiring && h.generations[old.record.ID] == old &&
			h.coreShardSelectionReadyLocked(old) {
			return true
		}
		if h.opts.RequireCoreShards {
			return h.pickCoreShardGenerationLocked("") != nil
		}
		for _, cand := range h.generations {
			if cand.retiring || h.generations[cand.record.ID] != cand {
				continue
			}
			if cand.record.Kind != "" && cand.record.Kind != "core" {
				continue
			}
			if cand.liveClientLocked() != nil {
				return true
			}
		}
		return false
	}
}

// Caller holds Hub.mu. Prefer the expected binary hash, then any supported
// authenticated capable non-retiring generation (holder v1 has no separate
// daemon-minor field). Drain-only and retiring generations are never chosen.
func (h *Hub) pickCoreShardGenerationLocked(expectedHash string) *generation {
	var expected, others []*generation
	for _, g := range h.generations {
		if !h.coreShardGenerationEligibleLocked(g) {
			continue
		}
		if expectedHash != "" && g.record.BinaryHash == expectedHash {
			expected = append(expected, g)
		} else {
			others = append(others, g)
		}
	}
	pick := func(list []*generation) *generation {
		var best *generation
		for _, g := range list {
			if best == nil || g.record.StartedAt > best.record.StartedAt ||
				(g.record.StartedAt == best.record.StartedAt && g.record.ID < best.record.ID) {
				best = g
			}
		}
		return best
	}
	if g := pick(expected); g != nil {
		return g
	}
	return pick(others)
}

func (a *CoreShardHost) drainCoreGeneration(g *generation, o core.ShardDrainOptions) {
	h := a.Hub
	defer h.endAdmission(g)
	ctx, cancel := h.callContext()
	defer cancel()
	setup := h.beginSetup(g.record)
	c, err := h.roleClient(ctx, setup, harnessRole)
	h.endSetup(setup)
	if err == nil {
		err = c.ShardDrain(ctx, o)
	}
	if err != nil {
		h.logf("Core shard drain failed for %s: %v", g.record.ID, err)
	}
}
