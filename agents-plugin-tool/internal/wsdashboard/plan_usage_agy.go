package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	planUsageAgyCache        = "plan-usage-agy.json"
	planUsageAgyHistoryCache = "plan-usage-agy-history.json"
	agyUsageSource           = "via agy CLI"
	agyStatusSignInRequired  = "sign-in required"
	agyAuthRequiredMarker    = "Authentication required. Please visit the URL"
	agyDefaultDebounce       = 10 * time.Minute
	agyDefaultTimeout        = 30 * time.Second
	agyPrintTimeoutArg       = "20s"
	agyMaxOutputBytes        = 512 << 10
	maxJavaScriptDateMillis  = 8.64e15
	slotHarnessAgy           = "agy"
)

// isAgySlotHarness reports whether harness is the Antigravity account-slot
// harness. Common sign-in and plan-usage code routes through it so the harness
// name stays in this adapter-owned file.
func isAgySlotHarness(harness string) bool { return harness == slotHarnessAgy }

// unstampedSampleFitsSlot reports whether a history sample without a slot stamp
// belongs to wantSlot's view. Legacy unstamped samples of the swap-style
// harnesses belong to whichever slot is active, but the AgY default account is
// recorded unstamped (old binaries read that file) while each named slot is
// stamped, so an unstamped AgY sample is the default account's alone.
func unstampedSampleFitsSlot(harness, wantSlot string) bool {
	if !isAgySlotHarness(harness) {
		return true
	}
	return wscred.NormalizeAccountSlotID(wantSlot) == wscred.DefaultAccountSlotID
}

// resolveAgySlotLoginCmd resolves the agy CLI program and its leading args
// through the daemon's AgY command resolver, falling back to PATH.
func (d *Daemon) resolveAgySlotLoginCmd() (string, []string, error) {
	if binary := d.harnessBinary(slotHarnessAgy); binary != nil && binary.Launch != nil {
		return binary.Launch()
	}
	if d.planUsage != nil {
		d.planUsage.mu.Lock()
		resolve := d.planUsage.resolveAgy
		d.planUsage.mu.Unlock()
		if resolve != nil {
			prog, pre, err := resolve()
			return prog, pre, err
		}
	}
	exe, err := exec.LookPath(slotHarnessAgy)
	if err != nil {
		return "", nil, err
	}
	return exe, nil, nil
}

type agyGroupSpec struct {
	key   string
	label string
	order int
}

// Known agy model groups mapped to fixed ASCII keys and downstream-neutral
// labels. Raw subprocess group names never enter cache files or history.
var agyKnownGroups = map[string]agyGroupSpec{
	"gemini models":         {key: "gemini", label: "Gemini Models", order: 0},
	"claude and gpt models": {key: "claude_gpt", label: "Claude and GPT models", order: 1},
}

var agyGroupByKey = map[string]agyGroupSpec{
	"gemini":     {key: "gemini", label: "Gemini Models", order: 0},
	"claude_gpt": {key: "claude_gpt", label: "Claude and GPT models", order: 1},
}

var agyHistorySpec = planUsageHistorySpec{
	cacheName:    planUsageAgyHistoryCache,
	storeKey:     wsmeta.UsageHistoryAgy,
	valid:        validAgyPlanUsageSample,
	requiredKeys: []string{"harness", "group", "kind", "source", "resetsAt", "asOf", "percent"},
}

func validAgyPlanUsageSample(v planUsageSample) bool {
	if _, ok := agyGroupByKey[v.Group]; !ok {
		return false
	}
	kindOK := v.Kind == "five_hour" || v.Kind == "seven_day"
	return v.Harness == "agy" && v.Source == agyUsageSource && kindOK && v.AsOf > 0 && v.ResetsAt >= 0 && validUsage(v.Percent)
}

type planUsageAgyFile struct {
	SchemaVersion int              `json:"schema_version"`
	Groups        []planUsageEntry `json:"groups"`
}

func (s *planUsageStore) agyDebounceInterval() time.Duration {
	if s.agyDebounce > 0 {
		return s.agyDebounce
	}
	return agyDefaultDebounce
}

func (s *planUsageStore) agyProbeTimeout() time.Duration {
	if s.agyTimeout > 0 {
		return s.agyTimeout
	}
	return agyDefaultTimeout
}

func sanitizeAgyGroups(saved []planUsageEntry) []planUsageEntry {
	groups := make([]planUsageEntry, 0, len(saved))
	seen := map[string]bool{}
	for _, g := range saved {
		spec, ok := agyGroupByKey[g.Group]
		if !ok || seen[spec.key] {
			continue
		}
		windows := make([]planUsageWindow, 0, len(g.Windows))
		for _, w := range g.Windows {
			if (w.Kind != "five_hour" && w.Kind != "seven_day") || !validUsage(w.Percent) || w.ResetsAt < 0 {
				continue
			}
			windows = append(windows, planUsageWindow{
				Kind:     w.Kind,
				Percent:  w.Percent,
				ResetsAt: w.ResetsAt,
				AsOf:     w.AsOf,
				Disabled: w.Disabled,
			})
		}
		if len(windows) == 0 {
			continue
		}
		seen[spec.key] = true
		sortAgyWindows(windows)
		groups = append(groups, planUsageEntry{
			Harness: "agy",
			Group:   spec.key,
			Label:   spec.label,
			Source:  agyUsageSource,
			AsOf:    g.AsOf,
			Windows: windows,
		})
	}
	if len(groups) == 0 {
		return nil
	}
	sortAgyGroups(groups)
	return groups
}

func (s *planUsageStore) setAgySlotGroupsLocked(slotID string, groups []planUsageEntry) {
	id := wscred.NormalizeAccountSlotID(slotID)
	if len(groups) == 0 {
		delete(s.agySlotGroups, id)
		return
	}
	if s.agySlotGroups == nil {
		s.agySlotGroups = map[string][]planUsageEntry{}
	}
	s.agySlotGroups[id] = clonePlanUsageEntries(groups)
}

func (s *planUsageStore) pruneAgySlotsLocked(validSlots map[string]map[string]bool) {
	known, managed := validSlots[slotHarnessAgy]
	if !managed {
		return
	}
	for id := range s.agySlotGroups {
		if id != wscred.DefaultAccountSlotID && !known[id] {
			delete(s.agySlotGroups, id)
		}
	}
	for id := range s.agyBilledLatch {
		if id != wscred.DefaultAccountSlotID && !known[id] {
			delete(s.agyBilledLatch, id)
		}
	}
	for key := range s.agyHealthyProbes {
		if key.slotID != wscred.DefaultAccountSlotID && !known[key.slotID] {
			delete(s.agyHealthyProbes, key)
		}
	}
}

func (s *planUsageStore) loadAgyLocked() {
	raw, err := os.ReadFile(filepath.Join(s.dir, planUsageAgyCache))
	if err != nil {
		return
	}
	var saved planUsageAgyFile
	if json.Unmarshal(raw, &saved) != nil || saved.SchemaVersion != 1 {
		return
	}
	groups := sanitizeAgyGroups(saved.Groups)
	if len(groups) == 0 {
		return
	}
	s.agyGroups = groups
	s.setAgySlotGroupsLocked(wscred.DefaultAccountSlotID, groups)
	if canonical, err := json.Marshal(planUsageAgyFile{SchemaVersion: 1, Groups: groups}); err == nil && bytes.Equal(canonical, raw) {
		s.agyLastSaved = canonical
	}
}

// agyActiveSlot resolves the active agy account slot from the registry (never
// call with mu held: the registry has its own lock). id is the normalized slot
// id; dir is the slot home, or "" for the default (Keychain) account.
func (s *planUsageStore) agyActiveSlot() (id, dir string) {
	id = wscred.DefaultAccountSlotID
	if s == nil || s.accountSlots == nil {
		return id, ""
	}
	active := wscred.NormalizeAccountSlotID(s.accountSlots.ActiveSlots()[slotHarnessAgy])
	if active == wscred.DefaultAccountSlotID {
		return id, ""
	}
	slot, ok := s.accountSlots.ResolveSlot(slotHarnessAgy, active)
	if !ok || strings.TrimSpace(slot.ConfigDir) == "" {
		return id, ""
	}
	return active, filepath.Clean(slot.ConfigDir)
}

// syncAgySlotLocked records the active agy slot and, when it differs from the
// previous one (id or home), stashes the outgoing slot's cached groups into
// agySlotGroups, cancels any in-flight probe, restores any cached groups for
// the incoming slot, and resets transient probe state so a stale probe never
// lands on the new slot. When the same slot ID moves to a different directory,
// its cached groups are invalidated instead of carried over.
// The very first sync only adopts a default slot, keeping the cache loaded at
// startup. Reports whether state was reset.
func (s *planUsageStore) syncAgySlotLocked(id, dir string) bool {
	if s.agySlotInit && s.agySlotID == id && s.agySlotDir == dir {
		return false
	}
	first := !s.agySlotInit
	prevID := s.agySlotID
	if first || prevID == "" {
		prevID = wscred.DefaultAccountSlotID
	}
	prevDir := s.agySlotDir
	s.agySlotInit = true
	s.agySlotID, s.agySlotDir = id, dir
	if first && id == wscred.DefaultAccountSlotID {
		if len(s.agyGroups) > 0 {
			s.setAgySlotGroupsLocked(wscred.DefaultAccountSlotID, s.agyGroups)
		}
		return false
	}
	if !first && prevID == id && prevDir != dir {
		// Same slot ID relocated to a new config dir: drop stale cached groups.
		delete(s.agySlotGroups, id)
	} else if len(s.agyGroups) > 0 {
		// Stash outgoing slot's groups so switching back restores them at once
		// and slot-scoped quota lookups still see them in memory.
		s.setAgySlotGroupsLocked(prevID, s.agyGroups)
	}
	s.agyGen++
	// A slot/home change starts a new account generation: health evidence
	// from the outgoing generation can never prove the incoming slot.
	s.agyHealthyProbes = nil
	if cancel := s.agyProbeCancel; cancel != nil {
		cancel()
		s.agyProbeCancel = nil
	}
	s.agyGroups = clonePlanUsageEntries(s.agySlotGroups[id])
	s.agyStatus = ""
	s.agyAuthHold = false
	s.agyLastProbe = time.Time{}
	s.agyProbing = false
	s.agyProbed = false
	return true
}

func (s *planUsageStore) agySlotKeyLocked() string {
	if s.agySlotID == "" {
		return wscred.DefaultAccountSlotID
	}
	return s.agySlotID
}

func (s *planUsageStore) agyBilledLocked() bool { return s.agyBilledLatch[s.agySlotKeyLocked()] }

// agyHealthyProbeKey scopes live-probe health evidence to one normalized
// account slot and one model quota group.
type agyHealthyProbeKey struct {
	slotID string
	group  string
}

// agyHealthyProbeEvidence is stamped only by a successfully completed,
// generation-valid live probe. Persisted cache loads (AsOf) and probe
// attempt timestamps never create evidence.
type agyHealthyProbeEvidence struct {
	at  int64
	gen uint64
}

func (s *planUsageStore) clearAgyHealthyProbesLocked(slotID string) {
	for key := range s.agyHealthyProbes {
		if key.slotID == slotID {
			delete(s.agyHealthyProbes, key)
		}
	}
}

// publishAgyProbeHealthLocked replaces one slot's health evidence with the
// outcome of a completed current-generation probe: every group that the
// probe did not prove healthy loses any older evidence, and only groups
// the strict parser marked healthy gain the probe completion time.
func (s *planUsageStore) publishAgyProbeHealthLocked(slotID string, gen uint64, at int64, healthy map[string]bool) {
	s.clearAgyHealthyProbesLocked(slotID)
	if at <= 0 || len(healthy) == 0 {
		return
	}
	if s.agyHealthyProbes == nil {
		s.agyHealthyProbes = map[agyHealthyProbeKey]agyHealthyProbeEvidence{}
	}
	for group, ok := range healthy {
		if ok {
			s.agyHealthyProbes[agyHealthyProbeKey{slotID: slotID, group: group}] = agyHealthyProbeEvidence{at: at, gen: gen}
		}
	}
}

// agyStampSlotLocked is the history SlotID stamp: "" for the default account
// (byte-identical to pre-slot samples), the slot id otherwise.
func (s *planUsageStore) agyStampSlotLocked() string {
	if id := s.agySlotKeyLocked(); id != wscred.DefaultAccountSlotID {
		return id
	}
	return ""
}

// agyProbeEnv layers the slot overrides on the agy command environment. A slot
// home doubles as a fake HOME/USERPROFILE: agy -p /usage rejects --gemini-dir,
// but reads <HOME>/.gemini, and the file token store is forced so the probe
// never touches the OS keychain. An empty slotHome leaves the env unchanged.
func agyProbeEnv(base []string, slotHome string, fold bool) []string {
	env := agyCommandEnv(base)
	if slotHome == "" {
		return env
	}
	return applyEnvContract(env, map[string]string{
		"HOME":                             slotHome,
		"USERPROFILE":                      slotHome,
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
	}, nil, fold)
}

func (s *planUsageStore) saveAgyLocked() {
	// Only the default account's groups are persisted: old binaries read this
	// cache as the single agy account, so a slot's rows must stay in memory.
	if s.agySlotKeyLocked() != wscred.DefaultAccountSlotID {
		return
	}
	raw, err := json.Marshal(planUsageAgyFile{SchemaVersion: 1, Groups: s.agyGroups})
	if err != nil || bytes.Equal(raw, s.agyLastSaved) {
		return
	}
	if s.meta != nil {
		entries := make([]wsmeta.UsageEntry, 0, len(s.agyGroups))
		for _, g := range s.agyGroups {
			body, err := json.Marshal(g)
			if err != nil {
				return
			}
			entries = append(entries, wsmeta.UsageEntry{Key: g.Group, Body: body})
		}
		if s.meta.SetUsageLatestEntries(context.Background(), wsmeta.UsageSourceAgy, entries) == nil {
			s.agyLastSaved = raw
		}
		return
	}
	if s.write(planUsageAgyCache, raw) == nil {
		s.agyLastSaved = raw
	}
}

func (s *planUsageStore) agyEntriesLocked(now int64) []planUsageEntry {
	return s.agyEntriesLockedCutoff(now, now)
}

func (s *planUsageStore) agyEntriesLockedCutoff(now, cutoff int64) []planUsageEntry {
	if len(s.agyGroups) > 0 {
		out := make([]planUsageEntry, 0, len(s.agyGroups))
		for _, g := range s.agyGroups {
			e := g
			e.Harness = "agy"
			if s.agyStatus != "" {
				e.Status = s.agyStatus
			}
			out = append(out, currentUsageCutoff(e, now, cutoff))
		}
		return out
	}
	if s.agyProbing {
		out := make([]planUsageEntry, 0, 2)
		for _, key := range []string{"gemini", "claude_gpt"} {
			spec := agyGroupByKey[key]
			out = append(out, planUsageEntry{
				Harness: "agy",
				Group:   spec.key,
				Label:   spec.label,
				Pending: true,
				Windows: []planUsageWindow{},
			})
		}
		return out
	}
	if s.agyProbed {
		status := s.agyStatus
		if status == "" {
			status = "usage unavailable"
		}
		return []planUsageEntry{{
			Harness: "agy",
			Source:  agyUsageSource,
			Status:  status,
			Windows: []planUsageWindow{},
		}}
	}
	return nil
}

// refreshAgy schedules at most one asynchronous agy CLI /usage probe on a
// popover refresh or agy activity, subject to the process-lifetime latches and
// ~10-minute debounce. Never blocks the HTTP handler.
func (s *planUsageStore) refreshAgy() {
	slotID, slotDir := s.agyActiveSlot()
	s.mu.Lock()
	if !s.closed {
		s.syncAgySlotLocked(slotID, slotDir)
	}
	if s.closed || s.resolveAgy == nil || s.agyProbing || s.agyBilledLocked() || s.agyAuthHold {
		s.mu.Unlock()
		return
	}
	if !s.agyLastProbe.IsZero() && s.nowTime().Sub(s.agyLastProbe) < s.agyDebounceInterval() {
		s.mu.Unlock()
		return
	}
	resolve := s.resolveAgy
	parentCtx := s.lifetimeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	s.agyProbing = true
	gen := s.agyGen
	s.probes.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.probes.Done()
		s.probeAgy(parentCtx, resolve, gen)
	}()
}

func (s *planUsageStore) probeAgy(parentCtx context.Context, resolve func() (string, []string, error), gen uint64) {
	s.agyProbeMu.Lock()
	defer s.agyProbeMu.Unlock()
	defer func() {
		s.mu.Lock()
		// A slot change bumps agyGen and clears agyProbing for the new slot;
		// only the probe that still owns the current generation may clear it.
		if s.agyGen == gen {
			s.agyProbing = false
		}
		onChange := s.onAgyChange
		s.mu.Unlock()
		if onChange != nil {
			onChange()
		}
	}()
	if parentCtx.Err() != nil {
		return
	}
	prog, pre, err := resolve()
	if err != nil || strings.TrimSpace(prog) == "" {
		// Binary absent: skip silently with no entry and no debounce penalty.
		// A failed probe attempt still cannot prove health, so any older
		// evidence for the current generation is dropped.
		s.mu.Lock()
		if !s.closed && s.agyGen == gen {
			s.clearAgyHealthyProbesLocked(s.agySlotKeyLocked())
		}
		s.mu.Unlock()
		return
	}
	// The debounce window starts when the probe is spawned, regardless of outcome.
	s.mu.Lock()
	if s.closed || parentCtx.Err() != nil || s.agyGen != gen || s.agyBilledLocked() || s.agyAuthHold {
		s.mu.Unlock()
		return
	}
	s.agyLastProbe = s.nowTime()
	timeout := s.agyProbeTimeout()
	baseEnv := s.agyEnv
	slotDir := s.agySlotDir
	probeCtx, cancel := context.WithCancel(parentCtx)
	s.agyProbeCancel = cancel
	s.mu.Unlock()
	defer cancel()

	// Only managed homes use file tokens; the default account uses Keychain.
	if slotDir != "" && !wscred.SlotAuthReady(slotHarnessAgy, slotDir) {
		s.mu.Lock()
		if !s.closed && parentCtx.Err() == nil && s.agyGen == gen {
			s.agyProbeCancel = nil
			s.agyProbed = true
			s.clearAgyHealthyProbesLocked(s.agySlotKeyLocked())
			s.agyAuthHold = true
			s.agyStatus = agyStatusSignInRequired
		}
		s.mu.Unlock()
		return
	}

	probeEnv := agyProbeEnv(baseEnv, slotDir, envFoldDefault())
	if binary := s.harnesses[slotHarnessAgy].Binary; binary != nil && binary.Environment != nil {
		probeEnv = binary.Environment(probeEnv)
	}
	stdout, stderr, stdoutOverflow, stderrOverflow, cmdErr := runAgyUsageCommand(probeCtx, prog, pre, probeEnv, timeout)
	if probeCtx.Err() != nil {
		return
	}
	at := s.nowTime().UnixMilli()
	outcome, groups, healthyGroups := parseAgyUsageOutputWithHealth(stdout, stderr, stdoutOverflow, stderrOverflow, cmdErr, at)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || parentCtx.Err() != nil || s.agyGen != gen {
		return
	}
	s.agyProbeCancel = nil
	s.agyProbed = true
	// This completed current-generation result replaces the slot's health
	// evidence wholesale: failed, partial, malformed or exhausted results
	// clear older health instead of letting it linger, and only groups the
	// strict parser proved healthy gain this completion time.
	if outcome == agyOutcomeOK {
		s.publishAgyProbeHealthLocked(s.agySlotKeyLocked(), gen, at, healthyGroups)
	} else {
		s.clearAgyHealthyProbesLocked(s.agySlotKeyLocked())
	}
	switch outcome {
	case agyOutcomeOK:
		s.agyGroups = groups
		s.setAgySlotGroupsLocked(s.agySlotKeyLocked(), groups)
		s.agyStatus = ""
		s.agyAuthHold = false
		s.saveAgyLocked()
		stamp := s.agyStampSlotLocked()
		var samples []planUsageSample
		for _, g := range groups {
			samples = append(samples, usageSamplesWithSlot(g, stamp)...)
		}
		s.appendHistoryFileLocked(&s.agyHist, agyHistorySpec, samples, at)
	case agyOutcomeAuthHold:
		s.agyAuthHold = true
		s.agyStatus = agyStatusSignInRequired
	case agyOutcomeBilledLatch:
		if s.agyBilledLatch == nil {
			s.agyBilledLatch = map[string]bool{}
		}
		s.agyBilledLatch[s.agySlotKeyLocked()] = true
		s.agyStatus = "usage unavailable"
	default:
		s.agyStatus = "usage unavailable"
	}
}

// agyAuthState returns an in-memory snapshot of agy's single-account auth and
// probe latches without performing any disk or subprocess I/O (D17).
func (s *planUsageStore) agyAuthState() harnessAuthSnapshot {
	if s == nil {
		return harnessAuthSnapshot{Harness: "agy", Label: "Antigravity", SingleSlot: true}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return harnessAuthSnapshot{
		Harness:      "agy",
		Label:        "Antigravity",
		SingleSlot:   true,
		SlotID:       s.agySlotKeyLocked(),
		Available:    s.resolveAgy != nil,
		Probed:       s.agyProbed,
		Probing:      s.agyProbing,
		AuthRequired: s.agyAuthHold || s.agyStatus == agyStatusSignInRequired,
		BilledLatch:  s.agyBilledLocked(),
		Status:       s.agyStatus,
	}
}

// clearAgyAuthHoldAndReverify clears the daemon-lifetime agyAuthHold latch
// without requiring a daemon restart (D17, superseding 261119 D13 in part)
// and clears the ACTIVE slot's agyBilledLatch so the explicit reverify can
// run a fresh /usage probe; other slots' latches are preserved. The active
// slot is synchronized before clearing so a stale tracked slot can never
// receive (or retain) the active slot's latch state. The probe itself stays
// serialized through refreshAgy/probeAgy.
func (s *planUsageStore) clearAgyAuthHoldAndReverify() bool {
	if s == nil {
		return false
	}
	// Resolve the active slot without mu held (registry has its own lock),
	// then sync under mu before touching any latch.
	slotID, slotDir := s.agyActiveSlot()
	s.mu.Lock()
	if s.closed || s.resolveAgy == nil {
		s.mu.Unlock()
		return false
	}
	if !s.closed {
		s.syncAgySlotLocked(slotID, slotDir)
	}
	s.agyAuthHold = false
	if s.agyStatus == agyStatusSignInRequired {
		s.agyStatus = ""
	}
	if s.agyBilledLatch != nil {
		delete(s.agyBilledLatch, s.agySlotKeyLocked())
	}
	// Reset debounce only for this explicit user-initiated re-verify.
	s.agyLastProbe = time.Time{}
	s.mu.Unlock()
	s.refreshAgy()
	return true
}

// refreshAgySerialized runs a sequence of agy probe actions strictly one at a
// time under agyProbeMu so multi-target probes never fan out concurrently
// while honoring the store's debounce and timeout bounds (Phase 3 D15).
func (s *planUsageStore) refreshAgySerialized(ctx context.Context, steps ...func(context.Context)) {
	if s == nil || len(steps) == 0 {
		return
	}
	if ctx == nil {
		ctx = s.lifetimeCtx
		if ctx == nil {
			ctx = context.Background()
		}
	}
	s.agyProbeMu.Lock()
	defer s.agyProbeMu.Unlock()
	for _, step := range steps {
		if ctx.Err() != nil {
			return
		}
		if step != nil {
			step(ctx)
		}
	}
}

func (s *planUsageStore) harnessAuthProviders() []harnessAuthProvider {
	if s == nil {
		return nil
	}
	return []harnessAuthProvider{{
		harness: "agy",
		label:   "Antigravity",
		state:   s.agyAuthState,
		// The agy default login is the browser-only /usage probe; mode is
		// validated against wscred.SlotLoginModes before this is called.
		opensAuthorizeURL: true,
		resolveCmd: func(wscred.SlotLoginMode) (string, []string, []string, error) {
			s.mu.Lock()
			resolve := s.resolveAgy
			baseEnv := s.agyEnv
			s.mu.Unlock()
			if resolve == nil {
				return "", nil, nil, errHarnessAuthCLIUnavailable
			}
			prog, pre, err := resolve()
			if err != nil || strings.TrimSpace(prog) == "" {
				return "", nil, nil, errHarnessAuthCLIUnavailable
			}
			args := append(slices.Clone(pre), "-p", "/usage", "--output-format", "json")
			return prog, args, agyCommandEnv(baseEnv), nil
		},
		clearHoldAndReverify: s.clearAgyAuthHoldAndReverify,
		signInBlocked:        s.agySignInBlocked,
	}}
}

// agySignInBlocked reports that a named slot is active: the CLI login signs in
// the default Keychain account, which would not be the account being probed.
func (s *planUsageStore) agySignInBlocked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agySlotKeyLocked() != wscred.DefaultAccountSlotID
}

type agyProbeOutcome int

const (
	agyOutcomeUnavailable agyProbeOutcome = iota
	agyOutcomeOK
	agyOutcomeAuthHold
	agyOutcomeBilledLatch
)

type agyUsageEnvelope struct {
	Status         string           `json:"status"`
	NumTurns       int              `json:"num_turns"`
	ConversationID string           `json:"conversation_id"`
	Command        *agyUsageCommand `json:"command"`
}

type agyUsageCommand struct {
	Name string        `json:"name"`
	Data *agyUsageData `json:"data"`
}

type agyUsageData struct {
	Groups []json.RawMessage `json:"groups"`
}

type agyUsageGroup struct {
	Name    string            `json:"name"`
	Buckets []json.RawMessage `json:"buckets"`
}

func agyUsageAuthRequired(stderr []byte) bool {
	text := strings.ToLower(string(stderr))
	return strings.Contains(text, strings.ToLower(agyAuthRequiredMarker)) ||
		strings.Contains(text, "please sign in to view account usage")
}

func parseAgyUsageOutput(stdout, stderr []byte, stdoutOverflow, stderrOverflow bool, cmdErr error, at int64) (agyProbeOutcome, []planUsageEntry) {
	outcome, groups, _ := parseAgyUsageOutputWithHealth(stdout, stderr, stdoutOverflow, stderrOverflow, cmdErr, at)
	return outcome, groups
}

// parseAgyUsageOutputWithHealth additionally reports, per model group,
// whether the raw result proves health under the strict admission rules:
// exactly the five-hour and seven-day windows, each present once, parsed
// from an in-range remaining fraction (display clamping of out-of-range
// values does not qualify), non-disabled, valid and below 100%, with a
// future reset. Any malformed, duplicate, disabled or exhausted bucket in
// the group disqualifies it. Display groups stay permissive as before.
func parseAgyUsageOutputWithHealth(stdout, stderr []byte, stdoutOverflow, stderrOverflow bool, cmdErr error, at int64) (agyProbeOutcome, []planUsageEntry, map[string]bool) {
	if agyUsageAuthRequired(stderr) {
		return agyOutcomeAuthHold, nil, nil
	}
	if stdoutOverflow {
		// Truncated stdout cannot prove the turn was unbilled; latch conservatively.
		return agyOutcomeBilledLatch, nil, nil
	}
	var env agyUsageEnvelope
	parsed := len(bytes.TrimSpace(stdout)) > 0 && json.Unmarshal(stdout, &env) == nil
	if parsed && (env.NumTurns > 0 || strings.TrimSpace(env.ConversationID) != "") {
		return agyOutcomeBilledLatch, nil, nil
	}
	if stderrOverflow || cmdErr != nil || !parsed {
		return agyOutcomeUnavailable, nil, nil
	}
	if env.Status != "" && env.Status != "SUCCESS" {
		return agyOutcomeUnavailable, nil, nil
	}
	if env.Command == nil || env.Command.Name != "usage" || env.Command.Data == nil || len(env.Command.Data.Groups) == 0 {
		return agyOutcomeUnavailable, nil, nil
	}
	groups := make([]planUsageEntry, 0, len(env.Command.Data.Groups))
	seenGroup := map[string]bool{}
	healthGroupCount := map[string]int{}
	healthyGroups := map[string]bool{}
	for _, rawGroup := range env.Command.Data.Groups {
		var g agyUsageGroup
		if json.Unmarshal(rawGroup, &g) != nil {
			continue
		}
		spec, ok := agyKnownGroups[strings.ToLower(strings.TrimSpace(g.Name))]
		if !ok {
			continue
		}
		healthGroupCount[spec.key]++
		duplicateGroup := healthGroupCount[spec.key] > 1
		if seenGroup[spec.key] {
			// A repeated group makes coverage ambiguous: it cannot prove health.
			healthyGroups[spec.key] = false
			continue
		}
		windows := make([]planUsageWindow, 0, len(g.Buckets))
		groupHealthy := true
		kinds := map[string]int{}
		for _, rawBucket := range g.Buckets {
			w, displayOK, rawValid := parseAgyBucketRaw(rawBucket, at)
			if !displayOK {
				groupHealthy = false
				continue
			}
			windows = append(windows, w)
			kinds[w.Kind]++
			if !rawValid || w.Disabled || !validUsage(w.Percent) || w.Percent >= 100 || w.ResetsAt <= at {
				groupHealthy = false
			}
		}
		if len(windows) == 0 {
			continue
		}
		if duplicateGroup {
			// Count known groups independently from display acceptance: an empty
			// or malformed first group must still disqualify a clean duplicate.
			groupHealthy = false
		}
		if kinds["five_hour"] != 1 || kinds["seven_day"] != 1 {
			groupHealthy = false
		}
		healthyGroups[spec.key] = groupHealthy
		seenGroup[spec.key] = true
		sortAgyWindows(windows)
		groups = append(groups, planUsageEntry{
			Harness: "agy",
			Group:   spec.key,
			Label:   spec.label,
			Source:  agyUsageSource,
			AsOf:    at,
			Windows: windows,
		})
	}
	if len(groups) == 0 {
		return agyOutcomeUnavailable, nil, nil
	}
	sortAgyGroups(groups)
	return agyOutcomeOK, groups, healthyGroups
}

func parseAgyBucket(raw json.RawMessage, at int64) (planUsageWindow, bool) {
	w, ok, _ := parseAgyBucketRaw(raw, at)
	return w, ok
}

// parseAgyBucketRaw additionally reports whether the raw remaining fraction
// was in range. Display parsing clamps out-of-range fractions into
// [0,100] percent (permissive); health proof must not: a clamped reading
// is not a valid raw value.
func parseAgyBucketRaw(raw json.RawMessage, at int64) (planUsageWindow, bool, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return planUsageWindow{}, false, false
	}
	var window string
	if json.Unmarshal(fields["window"], &window) != nil {
		return planUsageWindow{}, false, false
	}
	var kind string
	switch window {
	case "5h":
		kind = "five_hour"
	case "weekly":
		kind = "seven_day"
	default:
		return planUsageWindow{}, false, false
	}
	rawFrac, ok := fields["remaining_fraction"]
	if !ok || string(bytes.TrimSpace(rawFrac)) == "null" {
		return planUsageWindow{}, false, false
	}
	var frac float64
	if json.Unmarshal(rawFrac, &frac) != nil || math.IsNaN(frac) || math.IsInf(frac, 0) {
		return planUsageWindow{}, false, false
	}
	pct := (1 - frac) * 100
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	pct = math.Round(pct*1e6) / 1e6
	resetsAt, ok := parseAgyResetTime(fields["reset_time"])
	if !ok {
		return planUsageWindow{}, false, false
	}
	var disabled bool
	if rawDisabled, has := fields["disabled"]; has && string(bytes.TrimSpace(rawDisabled)) != "null" {
		if json.Unmarshal(rawDisabled, &disabled) != nil {
			return planUsageWindow{}, false, false
		}
	}
	rawValid := frac >= 0 && frac <= 1
	return planUsageWindow{
		Kind:     kind,
		Percent:  pct,
		ResetsAt: resetsAt,
		AsOf:     at,
		Disabled: disabled,
	}, true, rawValid
}

func parseAgyResetTime(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) != nil || text == "" {
			return 0, false
		}
		t, err := time.Parse(time.RFC3339Nano, text)
		if err != nil || t.UnixMilli() <= 0 {
			return 0, false
		}
		return t.UnixMilli(), true
	}
	var num float64
	if json.Unmarshal(trimmed, &num) == nil && num > 0 && !math.IsNaN(num) && !math.IsInf(num, 0) {
		if num < 1e12 {
			num *= 1000
		}
		if num > maxJavaScriptDateMillis || num > math.MaxInt64 {
			return 0, false
		}
		return int64(num), true
	}
	return 0, false
}

func sortAgyGroups(groups []planUsageEntry) {
	sort.SliceStable(groups, func(i, j int) bool {
		return agyGroupByKey[groups[i].Group].order < agyGroupByKey[groups[j].Group].order
	})
}

func sortAgyWindows(windows []planUsageWindow) {
	order := func(kind string) int {
		if kind == "five_hour" {
			return 0
		}
		return 1
	}
	sort.SliceStable(windows, func(i, j int) bool {
		return order(windows[i].Kind) < order(windows[j].Kind)
	})
}

// cappedBuffer enforces a per-stream byte cap, cancelling the subprocess as
// soon as that stream exceeds its budget while retaining bytes read up to the
// cap for auth-marker and latch inspection.
type cappedBuffer struct {
	mu         sync.Mutex
	remaining  int
	overflowed bool
	onOverflow func()
	buf        bytes.Buffer
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.overflowed {
		w.mu.Unlock()
		return len(p), nil
	}
	if len(p) > w.remaining {
		if w.remaining > 0 {
			_, _ = w.buf.Write(p[:w.remaining])
			w.remaining = 0
		}
		w.overflowed = true
		cb := w.onOverflow
		w.mu.Unlock()
		if cb != nil {
			cb()
		}
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	w.remaining -= len(p)
	w.mu.Unlock()
	return len(p), nil
}

func (w *cappedBuffer) snapshot() ([]byte, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.buf.Bytes()), w.overflowed
}

func agyCommandEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	const key = "AGY_CLI_DISABLE_AUTO_UPDATE"
	const harnessKey = "WS_MCP_HARNESS"
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		name, _, ok := strings.Cut(entry, "=")
		if ok && (name == key || name == harnessKey ||
			runtime.GOOS == "windows" && (strings.EqualFold(name, key) || strings.EqualFold(name, harnessKey))) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, key+"=true")
}

func runAgyUsageCommand(parentCtx context.Context, prog string, pre, baseEnv []string, timeout time.Duration) (stdout, stderr []byte, stdoutOverflow, stderrOverflow bool, err error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	run := func(tail ...string) ([]byte, []byte, bool, bool, error) {
		args := append(slices.Clone(pre), tail...)
		cmd := exec.CommandContext(ctx, prog, args...)
		cmd.Stdin = nil
		// Keep browser suppression local to background probes, including old CLIs.
		cmd.Env = applyEnvContract(agyCommandEnv(baseEnv), map[string]string{
			"SSH_CONNECTION": "1", "SSH_TTY": "1",
		}, nil, envFoldDefault())
		configureAgyUsageCmd(cmd)
		cmd.Cancel = func() error {
			if cmd.Process != nil {
				return execjob.KillTree(cmd.Process.Pid)
			}
			return nil
		}
		cmd.WaitDelay = 2 * time.Second
		outBuf := &cappedBuffer{remaining: agyMaxOutputBytes, onOverflow: cancel}
		errBuf := &cappedBuffer{remaining: agyMaxOutputBytes, onOverflow: cancel}
		cmd.Stdout, cmd.Stderr = outBuf, errBuf
		err := cmd.Run()
		stdout, stdoutOverflow := outBuf.snapshot()
		stderr, stderrOverflow := errBuf.snapshot()
		return stdout, stderr, stdoutOverflow, stderrOverflow, err
	}
	stdout, stderr, stdoutOverflow, stderrOverflow, err = run("usage", "--json")
	text := strings.ToLower(string(stderr))
	// Retry only unsupported CLI syntax, never an auth failure or partial output.
	if err != nil && ctx.Err() == nil && !stdoutOverflow && !stderrOverflow &&
		len(bytes.TrimSpace(stdout)) == 0 && !agyUsageAuthRequired(stderr) &&
		!strings.Contains(text, "auth") && !strings.Contains(text, "sign in") &&
		!strings.Contains(text, "sign-in") && !strings.Contains(text, "login") &&
		(strings.Contains(text, "unknown command") || strings.Contains(text, "unknown flag") ||
			strings.Contains(text, "unrecognized command") || strings.Contains(text, "unrecognized flag") ||
			strings.Contains(text, "unrecognized option")) {
		return run("-p", "/usage", "--output-format", "json", "--print-timeout", agyPrintTimeoutArg)
	}
	return stdout, stderr, stdoutOverflow, stderrOverflow, err
}

// agyHistory returns the full pruned agy usage history.
func (s *planUsageStore) agyHistory(now int64) planUsageHistoryProjection {
	if s == nil {
		return planUsageHistoryProjection{SchemaVersion: 1, Status: "empty", Samples: []planUsageSample{}}
	}
	return s.historyFile(&s.agyHist, agyHistorySpec, now)
}

// entriesWithoutAgy is the entries the shared history projection covers: agy
// keeps its own grouped history (agyHistoryView).
func entriesWithoutAgy(entries []planUsageEntry) []planUsageEntry {
	var filtered []planUsageEntry
	for _, e := range entries {
		if e.Harness != "agy" {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

// addAgyHistory sets the ?history=1 response's agy member when an agy entry
// exists.
func (s *planUsageStore) addAgyHistory(body map[string]any, entries []planUsageEntry, now int64) {
	if agy, ok := s.agyHistoryMember(entries, now); ok {
		body["agyHistory"] = agy
	}
}

// agyHistoryMember is the ?history=1 member for agy entries and reports
// whether one exists; a response without an agy entry carries no member.
func (s *planUsageStore) agyHistoryMember(entries []planUsageEntry, now int64) (json.RawMessage, bool) {
	for _, e := range entries {
		if e.Harness == "agy" {
			return s.agyHistoryView(entries, now), true
		}
	}
	return nil, false
}

// agyHistoryView returns the projected ?history=1 member for agy entries.
func (s *planUsageStore) agyHistoryView(entries []planUsageEntry, now int64) json.RawMessage {
	if s == nil {
		raw, _ := json.Marshal(planUsageHistoryProjection{SchemaVersion: 1, Status: "empty", Samples: []planUsageSample{}})
		return raw
	}
	var filtered []planUsageEntry
	for _, e := range entries {
		if e.Harness == "agy" {
			filtered = append(filtered, e)
		}
	}
	return s.historyFileView(&s.agyHist, agyHistorySpec, filtered, now)
}

// agyQuotaAdmissionForSlotLocked is the strict admission snapshot for the
// active or a named agy slot's model group. It shares the cached groups
// with the post-429 reset lookup but never the >=90% backfill: only a live
// >=100% or disabled window exhausts. HealthyProbeAt comes solely from
// generation-valid live-probe evidence for the same slot and group.
func (s *planUsageStore) agyQuotaAdmissionForSlotLocked(backend, slotID, model string, now int64) (wslive.QuotaAdmission, bool) {
	if backend != "agy" {
		return wslive.QuotaAdmission{}, false
	}
	active := s.agySlotKeyLocked()
	slot := slotID
	if slot == "" {
		slot = active
	}
	var groups []planUsageEntry
	if slot == active {
		groups = s.agyGroups
	} else {
		groups = s.agySlotGroups[slot]
	}
	group := agyModelGroupKey(model)
	for _, g := range groups {
		if g.Group != group {
			continue
		}
		adm := strictAdmissionDiagnostics(g.Windows, now)
		if ev, ok := s.agyHealthyProbes[agyHealthyProbeKey{slotID: slot, group: group}]; ok && ev.gen == s.agyGen {
			adm.HealthyProbeAt = ev.at
		}
		return adm, true
	}
	return wslive.QuotaAdmission{}, true
}

func (s *planUsageStore) agyQuotaResetAtForSlotLocked(backend, slotID, model string, now int64) (int64, bool) {
	if backend != "agy" {
		return 0, false
	}
	active := s.agySlotKeyLocked()
	var groups []planUsageEntry
	if slotID == "" || slotID == active {
		groups = s.agyGroups
	} else {
		groups = s.agySlotGroups[slotID]
	}
	group := agyModelGroupKey(model)
	for _, g := range groups {
		if g.Group != group {
			continue
		}
		if at := maxPlanReset(g.Windows, now, 100); at > 0 {
			return at, true
		}
		// plan-usage-agy.json is debounced (10m) and may lag live exhaustion;
		// accept a near-saturated bucket (>= 90%) from the active model group.
		return maxPlanReset(g.Windows, now, 90), true
	}
	return 0, true
}

func agyModelGroupKey(model string) string {
	lower := strings.ToLower(strings.TrimSpace(model))
	if strings.Contains(lower, "claude") || strings.Contains(lower, "gpt") ||
		strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4") {
		return "claude_gpt"
	}
	return "gemini"
}

// agySlotPreviewsLocked projects cached inactive accounts without consulting
// the slot registry: registry access under mu would invert the slot lock order.
func (s *planUsageStore) agySlotPreviewsLocked(now int64) map[string]planUsageSlotPreview {
	active := s.agySlotKeyLocked()
	if active == "" {
		active = "default"
	}
	var pruned []planUsageHistoryRecord
	if s.agyHist.ok && s.agyHist.err == nil {
		pruned = prunePlanUsageHistory(s.agyHist.file.Records, now)
	}
	var out map[string]planUsageSlotPreview
	for slotID, groups := range s.agySlotGroups {
		if slotID == "" {
			slotID = "default"
		}
		if slotID == active {
			continue
		}
		preview := planUsageSlotPreview{}
		for _, g := range groups {
			if _, known := agyGroupByKey[g.Group]; !known {
				continue
			}
			cur := currentUsage(g, now)
			if len(cur.Windows) == 0 {
				continue
			}
			if preview.Groups == nil {
				preview.Groups = map[string]planUsageSlotPreview{}
			}
			preview.Groups[cur.Group] = planUsageSlotPreview{
				AsOf:    cur.AsOf,
				Windows: cur.Windows,
				Samples: projectPlanUsageHistoryForSlots(pruned, []planUsageEntry{cur}, map[string]string{"agy": slotID}, false),
			}
			if cur.AsOf > preview.AsOf {
				preview.AsOf = cur.AsOf
			}
		}
		if len(preview.Groups) > 0 {
			if out == nil {
				out = map[string]planUsageSlotPreview{}
			}
			out[slotID] = preview
		}
	}
	return out
}
