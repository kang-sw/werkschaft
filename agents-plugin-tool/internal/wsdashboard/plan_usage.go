package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

const planUsageCache = "plan-usage.json"

// These values alone cross the viewer boundary and the private cache. Never
// retain auth documents, account identifiers, subprocess output, or errors here.
type planUsageWindow struct {
	Kind     string  `json:"kind"`
	Percent  float64 `json:"percent"`
	ResetsAt int64   `json:"resetsAt,omitempty"`
	AsOf     int64   `json:"asOf"`
	Disabled bool    `json:"disabled,omitempty"`
	// DailyBurnPct and DailyBurnWindowMs are response-only (GET /rail/usage)
	// projections for seven_day windows: the rolling daily burn rate in
	// percentage points per day (rounded to 0.1, never negative) and the
	// denominator span in milliseconds it was computed over (6h, the observed
	// span, or the 1h floor). Stored windows never set them, so the persisted
	// plan-usage.json shape stays unchanged (T0; ticket
	// 261224-feat-weekly-usage-probe-daily-burn-rate (7322)).
	DailyBurnPct      *float64 `json:"dailyBurnPct,omitempty"`
	DailyBurnWindowMs int64    `json:"dailyBurnWindowMs,omitempty"`
	// HourlyBurnPct and HourlyBurnWindowMs are the five_hour counterpart of
	// DailyBurn*: response-only (GET /rail/usage), the rolling burn rate in
	// percentage points per hour (rounded to 0.1, never negative) and the
	// denominator span in milliseconds (1h, the observed span, or the 10min
	// floor). Stored windows never set them (T0).
	HourlyBurnPct      *float64 `json:"hourlyBurnPct,omitempty"`
	HourlyBurnWindowMs int64    `json:"hourlyBurnWindowMs,omitempty"`
}

// Retained name check: the "werk" JSON member on planUsageEntry is part of the
// /rail/usage wire contract
// (TestPlanUsageCodexOpenAIExactWorkspaceMatchUnifiesAndDeduplicatesProbe).
type planUsageEntry struct {
	Harness      string               `json:"harness"`
	Group        string               `json:"group,omitempty"`
	Label        string               `json:"label,omitempty"`
	AccountLabel string               `json:"accountLabel,omitempty"`
	Pending      bool                 `json:"pending,omitempty"`
	Plan         string               `json:"plan,omitempty"`
	Source       string               `json:"source,omitempty"`
	Status       string               `json:"status,omitempty"`
	AsOf         int64                `json:"asOf,omitempty"`
	Windows      []planUsageWindow    `json:"windows"`
	OpenRouter   *openRouterUsageView `json:"openrouter,omitempty"`
	Werk         *werkUsageView       `json:"werk,omitempty"`
}

type slotKey struct {
	harness string
	slotID  string
}

// planUsageSlotPreview is the additive /rail/usage?history=1 slotPreviews
// payload for one inactive slot's cached usage and drawable history samples.
type planUsageSlotPreview struct {
	AsOf    int64                           `json:"asOf,omitempty"`
	Windows []planUsageWindow               `json:"windows,omitempty"`
	Samples []planUsageSample               `json:"samples,omitempty"`
	Groups  map[string]planUsageSlotPreview `json:"groups,omitempty"`
}
type planUsageStore struct {
	mu           sync.Mutex
	queryMu      sync.Mutex // Serializes Codex queries and reset reprobes. Take before mu.
	dir, home    string
	explicitHome string
	accountSlots *wscred.AccountSlotRegistry
	meta         *wsmeta.Store
	pricing      *wspricingcache.Manager
	pricingDone  chan struct{} // daily catalog service, separate from transient probes
	getenv       func(string) string
	claude, gpt  planUsageEntry
	lastQuery    time.Time // Completion time, guarded by mu alongside the cached entry.
	// lastSaved holds the last successfully written cache bytes (legacy JSON),
	// and lastClaudeJSON/lastGPTJSON track per-key SQLite writes so only the
	// changed entry is updated. Guarded by mu.
	lastSaved      []byte
	lastClaudeJSON []byte
	lastGPTJSON    []byte
	// probing marks the one background probe in flight; probes lets tests and
	// daemon shutdown wait for it. closed and lifetimeCtx/lifetimeCancel tie
	// background probes to the owning daemon's lifetime. Guarded by mu.
	probing                 bool
	probeForced             bool // The active worker may use the shorter Codex cadence.
	detectionRefreshPending bool
	detectGeneration        uint64
	probes                  sync.WaitGroup
	lifetimeCtx             context.Context
	lifetimeCancel          context.CancelFunc
	closed                  bool
	sealed                  bool
	hist                    planUsageHistoryMemo
	codexHist               planUsageHistoryMemo
	// Dedicated OpenRouter weekly-quota history state (embedded for
	// promoted-field compatibility; see openrouter_quota_retention.go).
	openRouterQuotaState
	// agy state is kept separate from Claude/Codex so plan-usage.json and
	// plan-usage-history.json stay byte-identical (T0). All fields below
	// except resolveAgy, agyDebounce, agyTimeout, agyEnv, and now are guarded by mu.
	resolveAgy func() (string, []string, error)
	// harnesses declares which harnesses push usage and keep a separate
	// five-hour history (DaemonOptions.Harnesses); set before use, read-only.
	harnesses    HarnessTraitSet
	agyGroups    []planUsageEntry
	agyLastSaved []byte
	agyLastProbe time.Time
	agyProbing   bool
	agyProbed    bool
	agyAuthHold  bool
	agyStatus    string
	// agyBilledLatch is per account slot (key: normalized slot id) so one
	// slot's billed probe never silences another slot. agySlotID/agySlotDir
	// track the active slot; agyGen bumps on every slot change so an in-flight
	// probe for the previous slot is ignored. All guarded by mu.
	agyBilledLatch map[string]bool
	// agyHealthyProbes holds producer-owned live-probe health evidence per
	// (slot, model group), stamped with the completion time and the account
	// generation that produced it. Cache loads and attempt timestamps never
	// populate it. Guarded by mu.
	agyHealthyProbes map[agyHealthyProbeKey]agyHealthyProbeEvidence
	agySlotID        string
	agySlotDir       string
	agySlotInit      bool
	agyGen           uint64
	agyProbeCancel   context.CancelFunc
	agySlotGroups    map[string][]planUsageEntry // per-slot in-memory cached AgY groups (key: normalized slot id)
	agyHist          planUsageHistoryMemo
	agyDebounce      time.Duration
	agyTimeout       time.Duration
	agyEnv           []string
	agyProbeMu       sync.Mutex
	onAgyChange      func()
	now              func() time.Time
	// Request dependencies are private test seams, not configuration knobs.
	// Production always uses the fixed HTTPS origin below.
	usageURL             string
	codexResetCreditsURL string
	codexResetConsumeURL string
	client               *http.Client
	codexResets          codexResetState
	// File-system seams for the history memo and detection reads; nil means
	// os.Stat/os.ReadFile.
	statFile func(string) (os.FileInfo, error)
	readFile func(string) ([]byte, error)
	// Write seam for all usage files; nil means writePrivateFile.
	writeFile func(dir, name string, data []byte) error
	// detected memoizes detect() by the credential files' stats and generation.
	// Guarded by mu.
	detected      usageDetectMemo
	gptSlotID     string
	claudeSlotID  string
	slotSnapshots map[slotKey]planUsageEntry
	lastSlotJSON  map[slotKey][]byte
	// Werk per-model usage aggregates (RAM cache + debounced wsmeta WAL deltas).
	// Guarded by mu.
	werkUsage         map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage
	werkPending       map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage
	werkBuckets       map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket
	werkBucketPending map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket
	werkFlushTimer    *time.Timer
	werkFlushDebounce time.Duration
	// Per-harness, per-model 1H UTC token usage buckets retained for 35 days
	// (RAM cache + debounced wsmeta WAL deltas). Guarded by mu.
	tokenBuckets       map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket
	tokenPending       map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket
	tokenFlushTimer    *time.Timer
	tokenFlushDebounce time.Duration
	// Session telemetry is Type 4 queried history; only bounded hot state lives here.
	sessionUsage    sessionUsageCache
	sessionPending  map[string]wsmeta.SessionTokenUsageTurn
	sessionWarmHook func(string)
	// Raw admitted Pi cost events stay keyed by stable identity across pending,
	// reservation and in-flight flushes so replay cannot cross the admission gap.
	// Pending values carry only the raw event and whether admission was deferred.
	costPending  map[string]pendingCostEvent
	costInFlight map[string]pendingCostEvent
	costReserved map[string]wsmeta.HarnessCostEvent
	// Daily history and workspace attribution are guarded by mu. Callbacks are
	// configured before use; flushes serialize commits and cache publication.
	usageFlushMu          sync.Mutex
	effectiveRetention    func() time.Duration
	resolveUsageWorkspace func(string) string
	harnessDaily          map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily
	harnessDailyPending   map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily
	werkDaily             map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily
	werkDailyPending      map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily
	usageWorkspaces       map[string]wsmeta.UsageProjectWorkspace
	// Optional credential store (*wscred.Store in production; fake in tests) for
	// OpenRouter and OpenAI SIWC usage probes. Set before use, read-only.
	credentials any
	// OpenRouter /key + /credits probe cache, 3h balance buckets, and 10m debounce. Guarded by mu.
	openRouterSnap      *wscred.OpenRouterUsageSnapshot
	openRouterStatus    string
	openRouterLastProbe time.Time
	openRouterProbing   bool
	openRouterGen       uint64
	openRouterDebounce  time.Duration
	openRouterBuckets   map[int64]wsmeta.OpenRouterBalanceBucket
	// Unified admitted OpenRouter ledger projection loaded from the wsmeta
	// snapshot and updated from accepted cost events in RAM. Guarded by mu.
	openRouterUsage       map[openRouterUsageKey]wsmeta.HarnessTokenUsageBucket
	openRouterPrevCredits float64
	openRouterHasPrevCred bool
	// Key-scoped OpenRouter probe cache, balances, and bounded Pi credential
	// discovery. Guarded by mu. Nil until the keyed store path is used.
	openRouterKeyed *openRouterKeyedState
	// Werk OpenAI SIWC conservative wham/usage probe cache and 10m debounce.
	// Guarded by mu.
	werkOpenAIClientID  string
	werkOpenAIProbe     *wscred.OpenAIPlanUsageResult
	werkOpenAILastProbe time.Time
	werkOpenAIProbing   bool
	werkOpenAIDebounce  time.Duration
}

func slotStorageKey(k slotKey) string {
	return k.harness + ":" + k.slotID
}

func (s *planUsageStore) classifyActiveSlotsLocked(active map[string]string) (claudeHarness, claudeActive, gptHarness, gptActive string) {
	if len(active) == 0 {
		return "", "", "", ""
	}
	harnesses := make([]string, 0, len(active))
	for h := range active {
		harnesses = append(harnesses, h)
	}
	sort.Strings(harnesses)
	for _, h := range harnesses {
		id := active[h]
		if s.harnesses.pushesClaudeUsage(h) {
			claudeHarness, claudeActive = h, id
		} else if s.harnesses.separateFiveHour(h) {
			gptHarness, gptActive = h, id
		}
	}
	if claudeActive == "" && s.claude.Harness != "" {
		if id, ok := active[s.claude.Harness]; ok && s.claude.Harness != gptHarness {
			claudeHarness, claudeActive = s.claude.Harness, id
		}
	}
	if gptActive == "" && s.gpt.Harness != "" {
		if id, ok := active[s.gpt.Harness]; ok && s.gpt.Harness != claudeHarness {
			gptHarness, gptActive = s.gpt.Harness, id
		}
	}
	if gptActive == "" {
		for _, h := range harnesses {
			if _, registered := s.harnesses[h]; registered && !s.harnesses.separateFiveHour(h) {
				continue
			}
			if !isAgySlotHarness(h) && !s.harnesses.pushesClaudeUsage(h) && h != claudeHarness && slices.Contains(wscred.SlotLoginHarnesses(), h) {
				gptHarness, gptActive = h, active[h]
				break
			}
		}
	}
	return claudeHarness, claudeActive, gptHarness, gptActive
}

// seedSlots initializes claudeSlotID and gptSlotID from the slot registry after
// harnesses traits have been wired, so post-restart stashes and history stamps
// target the real active slot rather than assuming "default".
func (s *planUsageStore) seedSlots() {
	if s == nil || s.accountSlots == nil {
		return
	}
	active := s.accountSlots.ActiveSlots()
	agyID, agyDir := s.agyActiveSlot()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncAgySlotLocked(agyID, agyDir)
	_, claudeActive, _, gptActive := s.classifyActiveSlotsLocked(active)
	if claudeActive != "" && s.claudeSlotID == "" {
		s.claudeSlotID = claudeActive
	}
	if gptActive != "" && s.gptSlotID == "" {
		s.gptSlotID = gptActive
	}
}

func (s *planUsageStore) stashSlotSnapshotLocked(k slotKey, entry planUsageEntry) {
	if k.harness == "" || k.slotID == "" {
		return
	}
	if entry.AsOf == 0 && len(entry.Windows) == 0 {
		return
	}
	if s.slotSnapshots == nil {
		s.slotSnapshots = map[slotKey]planUsageEntry{}
	}
	cloned := clonePlanUsageEntry(entry)
	s.slotSnapshots[k] = cloned
	if s.meta == nil {
		return
	}
	raw, err := json.Marshal(cloned)
	if err != nil {
		return
	}
	if s.lastSlotJSON == nil {
		s.lastSlotJSON = map[slotKey][]byte{}
	}
	if bytes.Equal(raw, s.lastSlotJSON[k]) {
		return
	}
	if s.meta.PutUsageLatestEntry(context.Background(), wsmeta.UsageSourcePlan, slotStorageKey(k), raw) == nil {
		s.lastSlotJSON[k] = raw
	}
}

func (s *planUsageStore) activeSlotForHarnessLocked(h string) string {
	if isAgySlotHarness(h) {
		return s.agySlotID
	}
	if s.harnesses.pushesClaudeUsage(h) {
		return s.claudeSlotID
	}
	if s.harnesses.separateFiveHour(h) {
		return s.gptSlotID
	}
	if s.claude.Harness == h && s.claudeSlotID != "" {
		return s.claudeSlotID
	}
	if s.gpt.Harness == h && s.gptSlotID != "" {
		return s.gptSlotID
	}
	return ""
}

// invalidateSlots drops the memoized credential detection, stashes outgoing
// active-slot snapshots, restores any cached snapshot for the incoming slot,
// and prunes snapshots of removed slots (D13).
// Retained name check: persisted account-slot registry keys scope the provider reset cache.
func (s *planUsageStore) invalidateSlots() {
	if s == nil {
		return
	}
	var active map[string]string
	var validSlots map[string]map[string]bool
	if s.accountSlots != nil {
		active = s.accountSlots.ActiveSlots()
		validSlots = make(map[string]map[string]bool, len(active))
		for h := range active {
			views := s.accountSlots.Slots(h)
			set := make(map[string]bool, len(views))
			for _, v := range views {
				set[v.ID] = true
			}
			validSlots[h] = set
		}
	}
	slotValid := func(harness, slotID string) bool {
		if harness == "" || slotID == "" {
			return false
		}
		if len(validSlots) == 0 {
			return true
		}
		known, managed := validSlots[harness]
		return !managed || known[slotID]
	}

	agyID, agyDir := s.agyActiveSlot()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncAgySlotLocked(agyID, agyDir)
	claudeHarness, claudeActive, gptHarness, gptActive := s.classifyActiveSlotsLocked(active)
	s.detected = usageDetectMemo{}
	s.detectGeneration++
	s.openRouterLastProbe = time.Time{}
	s.resetWerkOpenAILocked()
	switched := false
	if claudeActive != "" {
		prev := s.claudeSlotID
		if prev == "" {
			prev = wscred.DefaultAccountSlotID
		}
		if claudeActive != prev {
			if slotValid(s.claude.Harness, prev) {
				s.stashSlotSnapshotLocked(slotKey{harness: s.claude.Harness, slotID: prev}, s.claude)
			}
			if restored, ok := s.slotSnapshots[slotKey{harness: claudeHarness, slotID: claudeActive}]; ok {
				s.claude = clonePlanUsageEntry(restored)
			} else {
				s.claude = planUsageEntry{}
			}
			switched = true
		}
		s.claudeSlotID = claudeActive
	}
	if gptActive != "" {
		prev := s.gptSlotID
		if prev == "" {
			prev = wscred.DefaultAccountSlotID
		}
		if gptActive != prev {
			if slotValid(s.gpt.Harness, prev) {
				s.stashSlotSnapshotLocked(slotKey{harness: s.gpt.Harness, slotID: prev}, s.gpt)
			}
			if restored, ok := s.slotSnapshots[slotKey{harness: gptHarness, slotID: gptActive}]; ok {
				s.gpt = clonePlanUsageEntry(restored)
			} else {
				s.gpt = planUsageEntry{}
			}
			s.lastQuery = time.Time{}
			switched = true
		}
		s.gptSlotID = gptActive
	}
	if len(validSlots) > 0 && len(s.slotSnapshots) > 0 {
		for k := range s.slotSnapshots {
			if known, managed := validSlots[k.harness]; managed && !known[k.slotID] {
				delete(s.slotSnapshots, k)
				delete(s.lastSlotJSON, k)
				if s.meta != nil {
					_ = s.meta.DeleteUsageLatestEntry(context.Background(), wsmeta.UsageSourcePlan, slotStorageKey(k))
				}
			}
		}
	}
	s.pruneAgySlotsLocked(validSlots)
	s.invalidateCodexResetsLocked(validSlots["codex"])
	if switched {
		s.saveLocked()
	}
}

// usageCredStat identifies one credential file version. Only the detected
// plan/mode/presence is memoized, never file contents.
type usageCredStat struct {
	path    string
	missing bool
	size    int64
	modTime int64
}
type usageDetectMemo struct {
	present         bool
	ok              bool
	generation      uint64
	stats           [2]usageCredStat
	plan            string
	codex           bool
	codexMatchToken string
}

func (s *planUsageStore) write(name string, data []byte) error {
	if s.writeFile != nil {
		return s.writeFile(s.dir, name, data)
	}
	return writePrivateFile(s.dir, name, data)
}

func newPlanUsageStore(dir, home string, getenv func(string) string) *planUsageStore {
	s := newPlanUsageStoreBase(dir, home, getenv)
	var saved struct {
		// Retained name check: the plan-usage file's member names are persisted bytes
		// (TestPlanUsageHistoryValidatorsKeepPersistedNames).
		Claude planUsageEntry `json:"claude"`
		GPT    planUsageEntry `json:"gpt"`
	}
	if raw, err := os.ReadFile(filepath.Join(dir, planUsageCache)); err == nil && json.Unmarshal(raw, &saved) == nil {
		s.claude, s.gpt = saved.Claude, saved.GPT
	}
	s.loadAgyLocked()
	return s
}

func newPlanUsageStoreBase(dir, home string, getenv func(string) string) *planUsageStore {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	return &planUsageStore{
		dir:                  dir,
		home:                 home,
		getenv:               getenv,
		lifetimeCtx:          lifeCtx,
		lifetimeCancel:       lifeCancel,
		usageURL:             "https://chatgpt.com/backend-api/wham/usage",
		codexResetCreditsURL: "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits",
		codexResetConsumeURL: "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits/consume",
		client:               &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// newPlanUsageStoreFromMeta initializes the usage store from the startup
// SQLite snapshot without reading legacy plan-usage*.json files.
//
// A daily-rollup reconciliation error is returned alongside a usable store:
// the failed transaction committed nothing, the in-memory daily maps still
// mirror SQLite, and the next startup retries the backfill while the source
// rows survive. Callers log it and keep serving; it never aborts startup.
func newPlanUsageStoreFromMeta(dir, home string, getenv func(string) string, store *wsmeta.Store, snap *wsmeta.Snapshot, options ...planUsageStoreOptions) (*planUsageStore, error) {
	s := newPlanUsageStoreBase(dir, home, getenv)
	s.meta = store
	if len(options) > 0 {
		s.effectiveRetention = options[0].retention
		s.resolveUsageWorkspace = options[0].workspace
		s.now = options[0].now
	}
	s.loadFromMetaLocked(snap)
	if err := s.reconcileUsageDaily(snap); err != nil {
		return s, err
	}
	return s, nil
}

func (s *planUsageStore) loadFromMetaLocked(snap *wsmeta.Snapshot) {
	if snap != nil {
		if latest, ok := snap.LatestUsage[wsmeta.UsageSourcePlan]; ok {
			// Retained name check: the plan-usage SQLite entry key "claude"
			// preserves the persisted plan-usage.json member name
			// (TestPlanUsageHistoryValidatorsKeepPersistedNames).
			for _, e := range latest.Entries {
				switch e.Key {
				case "claude":
					var c planUsageEntry
					if json.Unmarshal(e.Body, &c) == nil {
						s.claude = c
					}
				case "gpt":
					var g planUsageEntry
					if json.Unmarshal(e.Body, &g) == nil {
						s.gpt = g
					}
				default:
					if provider, slotID, ok := strings.Cut(e.Key, ":"); ok && provider != "" && slotID != "" {
						var entry planUsageEntry
						if json.Unmarshal(e.Body, &entry) == nil {
							if s.slotSnapshots == nil {
								s.slotSnapshots = map[slotKey]planUsageEntry{}
							}
							if s.lastSlotJSON == nil {
								s.lastSlotJSON = map[slotKey][]byte{}
							}
							k := slotKey{harness: provider, slotID: slotID}
							s.slotSnapshots[k] = entry
							if raw, err := json.Marshal(entry); err == nil {
								s.lastSlotJSON[k] = raw
							}
						}
					}
				}
			}
		}
		if agyLatest, ok := snap.LatestUsage[wsmeta.UsageSourceAgy]; ok {
			rawGroups := make([]planUsageEntry, 0, len(agyLatest.Entries))
			for _, e := range agyLatest.Entries {
				var g planUsageEntry
				if json.Unmarshal(e.Body, &g) == nil {
					rawGroups = append(rawGroups, g)
				}
			}
			if groups := sanitizeAgyGroups(rawGroups); len(groups) > 0 {
				s.agyGroups = groups
				s.setAgySlotGroupsLocked(wscred.DefaultAccountSlotID, groups)
				if canonical, err := json.Marshal(planUsageAgyFile{SchemaVersion: 1, Groups: groups}); err == nil {
					s.agyLastSaved = canonical
				}
			}
		}
	}
	s.lastClaudeJSON, _ = json.Marshal(s.claude)
	s.lastGPTJSON, _ = json.Marshal(s.gpt)
	s.loadHistoryFromMetaLocked(&s.hist, defaultHistorySpec, snap)
	s.loadHistoryFromMetaLocked(&s.codexHist, codexFiveHourHistorySpec, snap)
	s.loadHistoryFromMetaLocked(&s.agyHist, agyHistorySpec, snap)
	s.loadOpenRouterQuotaFromMetaLocked(snap)
	s.loadWerkUsageFromMetaLocked(snap)
	s.loadTokenUsageFromMetaLocked(snap)
	s.loadOpenRouterUsageFromMetaLocked(snap)
	s.loadUsageDailyFromMetaLocked(snap)
}

// beginClose stops background activity: it marks the store closed, cancels its
// daemon-lifetime context, and stops flush timers so no new probe starts,
// in-flight probes terminate, and no background flush is scheduled. It does not
// seal usage admission; finishClose seals after producers drain.
func (s *planUsageStore) beginClose() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.stopWerkFlushLocked()
	s.stopTokenFlushLocked()
	var listenerCancel func()
	if k := s.openRouterKeyed; k != nil {
		if k.workerStop != nil {
			close(k.workerStop)
			k.workerStop = nil
		}
		listenerCancel = k.listenerCancel
		k.listenerCancel = nil
	}
	cancel := s.lifetimeCancel
	s.mu.Unlock()
	if listenerCancel != nil {
		listenerCancel()
	}
	if cancel != nil {
		cancel()
	}
}

// joinBackground waits for probes, the Pi discovery worker and pricing.
// The worker outlives individual discovery passes tracked by probes.
func (s *planUsageStore) joinBackground() {
	s.mu.Lock()
	var workerDone <-chan struct{}
	if s.openRouterKeyed != nil {
		workerDone = s.openRouterKeyed.workerDone
	}
	s.mu.Unlock()
	s.probes.Wait()
	if workerDone != nil {
		<-workerDone
	}
	if s.pricingDone != nil {
		<-s.pricingDone
	}
}

// waitClose is a bounded join of in-flight background probes until they finish
// or ctx expires. It performs no flush. Call beginClose first so no new probe
// can join probes.
func (s *planUsageStore) waitClose(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	done := make(chan struct{})
	go func() {
		s.joinBackground()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// finishClose seals usage admission under mu, ensures background producers and
// pricing have joined even if an earlier bounded wait expired, and runs the
// authoritative final token/cost and werk flushes. Both flushes serialize
// through usageFlushMu one at a time and are attempted regardless of the other's
// error. Pending batches restored by a failed flush stay retryable.
func (s *planUsageStore) finishClose(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.sealed = true
	s.mu.Unlock()
	s.joinBackground()
	if ctx == nil {
		ctx = context.Background()
	}
	tokenErr := s.flushTokenUsage(ctx)
	werkErr := s.flushWerkUsage(ctx)
	return errors.Join(tokenErr, werkErr)
}

func (s *planUsageStore) close(ctx context.Context) {
	s.beginClose()
	s.waitClose(ctx)
	_ = s.finishClose(ctx)
}

func (s *planUsageStore) nowTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}
func (s *planUsageStore) saveLocked() {
	if s.meta != nil {
		if raw, err := json.Marshal(s.claude); err == nil && !bytes.Equal(raw, s.lastClaudeJSON) {
			if s.meta.PutUsageLatestEntry(context.Background(), wsmeta.UsageSourcePlan, "claude", raw) == nil {
				s.lastClaudeJSON = raw
			}
		}
		if raw, err := json.Marshal(s.gpt); err == nil && !bytes.Equal(raw, s.lastGPTJSON) {
			if s.meta.PutUsageLatestEntry(context.Background(), wsmeta.UsageSourcePlan, "gpt", raw) == nil {
				s.lastGPTJSON = raw
			}
		}
		return
	}
	// Retained name check: the plan-usage file's claude member is persisted bytes
	// (TestPlanUsageHistoryValidatorsKeepPersistedNames).
	raw, err := json.Marshal(struct {
		Claude planUsageEntry `json:"claude"`
		GPT    planUsageEntry `json:"gpt"`
	}{s.claude, s.gpt})
	if err == nil && !bytes.Equal(raw, s.lastSaved) {
		if s.write(planUsageCache, raw) == nil {
			s.lastSaved = raw
		}
	}
}
func validUsage(percent float64) bool {
	return !math.IsNaN(percent) && !math.IsInf(percent, 0) && percent >= 0 && percent <= 100
}

func (s *planUsageStore) pushClaude(snap *wslive.Snapshot) {
	// The push is the one pushed-usage provider's persisted shape (the
	// "claude" cache entry and the "Claude push" history source), kept under
	// its own name (1881); which snapshots may feed it is the harness's trait.
	if s == nil || snap == nil || !s.harnesses.pushesClaudeUsage(snap.Adapter) || snap.Usage == nil {
		return
	}
	// Legacy snapshots can contain limits without an observation time.
	// UpdatedAt tracks snapshot activity, including heartbeats for old limits.
	observedAt := snap.Usage.LimitsAsOf
	if observedAt <= 0 || len(snap.Usage.Limits) == 0 {
		return
	}
	// Invalid figures cannot safely establish which windows are absent.
	for _, v := range snap.Usage.Limits {
		if (v.Kind != wslive.LimitFiveHour && v.Kind != wslive.LimitSevenDay) || !validUsage(v.Percent) {
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || observedAt < s.claude.AsOf {
		return
	}
	// Sessions disagree near a window boundary: a stale one still reports the
	// expired five-hour window while a fresh one reports none. Taking either
	// as-is made the window flap on every refresh, and each flap rewrote the
	// whole history file. So an expired reported window is ignored, and a
	// report without a kind ends only a window that has already expired. Live
	// matches currentUsage: an unknown (zero) reset never expires.
	now := time.Now().UnixMilli()
	live := func(reset int64) bool { return reset == 0 || reset > now }
	changed := false
	present := make(map[string]bool, len(snap.Usage.Limits))
	for _, v := range snap.Usage.Limits {
		present[v.Kind] = true
	}
	kept := s.claude.Windows[:0]
	for _, old := range s.claude.Windows {
		if present[old.Kind] || live(old.ResetsAt) {
			kept = append(kept, old)
		} else {
			changed = true
		}
	}
	s.claude.Windows = kept
	var samples []planUsageSample
	for _, v := range snap.Usage.Limits {
		if !live(v.ResetsAt) {
			continue
		}
		next := planUsageWindow{Kind: v.Kind, Percent: v.Percent, ResetsAt: v.ResetsAt, AsOf: observedAt}
		i := 0
		for i < len(s.claude.Windows) && s.claude.Windows[i].Kind != v.Kind {
			i++
		}
		if i < len(s.claude.Windows) {
			old := s.claude.Windows[i]
			if next.AsOf < old.AsOf {
				continue
			}
			// Equal-time duplicate reports keep the old monotonic tie-breaker.
			// A strictly newer observation is authoritative even when an account
			// switch makes its reset earlier or its percentage lower.
			if next.AsOf == old.AsOf && (next.ResetsAt < old.ResetsAt || (next.ResetsAt == old.ResetsAt && next.Percent <= old.Percent)) {
				continue
			}
			s.claude.Windows[i] = next
		} else {
			s.claude.Windows = append(s.claude.Windows, next)
		}
		changed = true
		// Retained name check: the persisted history harness and source labels
		// (TestPlanUsageHistoryValidatorsKeepPersistedNames).
		samples = append(samples, planUsageSample{Harness: "claude", Kind: next.Kind, Source: "Claude push", SlotID: s.claudeSlotID, ResetsAt: next.ResetsAt, AsOf: next.AsOf, Percent: next.Percent})
		if next.AsOf > s.claude.AsOf {
			s.claude.AsOf = next.AsOf
		}
	}
	if changed {
		if observedAt > s.claude.AsOf {
			s.claude.AsOf = observedAt
		}
		s.claude.Harness = "claude"
		s.claude.Source = "Claude push"
		s.saveLocked()
		s.appendHistoryLocked(samples, now)
	}
}
