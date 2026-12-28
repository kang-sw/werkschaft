package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// SupportRoutePrefix is where the daemon mounts the tracker support
// conversations: one ongoing runner conversation per tracker store, opened
// from the store's chat card.
//
//	GET  /support/choices               harnesses, their models and efforts, the last choice
//	GET  /support/stores/<store>        the store's conversation (or null) and the selection
//	POST /support/stores/<store>/send   {text}; opens the conversation first when none is open
//	POST /support/stores/<store>/new    closes the open conversation and opens a fresh one
//	POST /support/stores/<store>/select {harness?, model?, effort?}
//
// Every POST follows the runner routes' rule (writeAllowed): a JSON body,
// and no Origin or the daemon's own. An unknown store is 404.
const SupportRoutePrefix = wsdashboard.SupportRoutePrefix

// supportFileName is the support state file in the dashboard state
// directory: the last selection and the store-to-conversation mapping.
const supportFileName = "support.json"

const supportSchemaVersion = 1

// choicesTTL is how long a harness's listed choices are reused.
const choicesTTL = 5 * time.Minute

// choicesFailTTL is how long a failed listing is reused, so a harness whose
// listing hangs does not hold every choices request for choicesTimeout.
const choicesFailTTL = 30 * time.Second

// choicesTimeout bounds one harness's listing.
const choicesTimeout = 15 * time.Second

// ModelChoice is one model a harness offers, as --model takes it.
type ModelChoice struct {
	ID          string `json:"id"`
	Provider    string `json:"provider,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	// Efforts is the optional provider/model-specific capability list.
	Efforts []string `json:"efforts,omitempty"`
	// Thinking reports whether the model takes a reasoning effort; absent
	// when the harness does not say.
	Thinking      *bool `json:"thinking,omitempty"`
	contextWindow int64
	// rawEfforts is the immutable per-model level list exactly as the
	// harness reported it (pi-rpc: the SDK's wsThinkingLevels for that
	// model). Efforts is the learned-constraint projection of it;
	// refreshModelEfforts always re-derives Efforts from rawEfforts so
	// an expired learned entry re-widens a cached listing on read.
	rawEfforts []string
	// rawEffortsKnown distinguishes "harness reported no levels" from
	// "reported an empty list"; unknown raw levels are never filtered.
	rawEffortsKnown bool
	// effortEndpoint is the model's own projected endpoint (pi-rpc:
	// the sanitized baseUrl). It stays unexported and never serializes.
	effortEndpoint string
	// effortProviderDefault is the dedicated provider-default endpoint
	// from the private probe (pi-rpc: wsOpenRouterBaseUrl), consulted
	// only for dynamically discovered OpenRouter models that carry no
	// endpoint of their own.
	effortProviderDefault string
	// effortDuplicateConflict records that a duplicate entry for the same
	// model conflicted on raw levels or endpoint (missing vs present
	// counts) at a dedup point that dropped the duplicate. It is set once
	// when the conflict is observed and never cleared, so a later
	// single-choice refresh cannot forget the ambiguity; conflicting
	// choices always retain their raw unfiltered levels.
	effortDuplicateConflict bool
	// effortDynamicOpenRouter marks a choice discovered dynamically from
	// the OpenRouter catalog rather than the host's bundled inventory.
	// Only dynamic choices may fall back to effortProviderDefault when
	// they carry no endpoint of their own; a bundled choice whose host
	// projection omitted the endpoint (credentialed/ambiguous) never does.
	effortDynamicOpenRouter bool
	// effortThinkingLevelMapPresent records that the host's
	// get_available_models projection actually carried a
	// thinkingLevelMap object for this model. Bundled-base inheritance
	// for dynamic models requires it, mirroring the host, which inherits
	// only from a base that has a map.
	effortThinkingLevelMapPresent bool
}

// ChoiceLister is a Backend that can tell what it offers: the executable
// its availability is checked against, and its models and effort levels. A
// backend without it is available whenever registered, with no choices.
type ChoiceLister interface {
	// Executable is empty for a harness that runs inside the daemon.
	Executable() string
	// Choices lists the models and the effort levels, lowest first. A
	// listing failure still returns the efforts it knows.
	Choices(ctx context.Context) ([]ModelChoice, []string, error)
}

// bundledRuntimeLister reports readiness for backends that require both
// a host and an entry script. A direct command override has no entry script.
type bundledRuntimeLister interface {
	bundledRuntime() (host, entry, reason string)
}

// observedChoiceLister preserves the original age of a persistent success.
// Failure ages still begin when the listing ends, as for any ChoiceLister.
type observedChoiceLister interface {
	choicesObserved(context.Context, func() time.Time) ([]ModelChoice, []string, time.Time, error)
}

// Selection is a harness, model, and effort choice; an empty model or
// effort is the profile's, else the harness's, default.
type Selection struct {
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}

// supportState is support.json.
type supportState struct {
	SchemaVersion int `json:"schema_version"`
	// Last is the machine-wide last selection, one across stores; nil until
	// one is made.
	Last *Selection `json:"last,omitempty"`
	// Stores maps a store id to its conversation's reply-id.
	Stores map[string]string `json:"stores"`
}

// SupportOptions configures a Support.
type SupportOptions struct {
	Runner *Runner
	// Dir is the dashboard state directory support.json lives in.
	Dir string
	// StoreRoot returns a tracker store's working root (its registry
	// entry's directory, which the tracker gate pins the conversation's
	// writes to). A store that is not registered answers an error wrapping
	// ErrStoreUnregistered; any other error means the registry could not be
	// read, which a request reports as an unknown store too, but which
	// never ends a conversation (CloseUnregistered).
	StoreRoot func(id string) (string, error)
	// Config is the base of the support profiles' resolution for the
	// harness list (global and builtin layers only); zero uses the
	// runner's.
	Config wsconfig.Options
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// DeferLoad skips reading support.json during NewSupport so the daemon can
	// load from the SQLite metadata snapshot (LoadFromMeta) or fall back to
	// legacy support.json (LoadLegacy) once cutover resolves.
	DeferLoad bool
}

// ErrStoreUnregistered is the SupportOptions.StoreRoot error of a store the
// registry does not hold.
var ErrStoreUnregistered = errors.New("tracker store is not registered")

// Support keeps one ongoing support conversation per tracker store over
// the runner, and the last harness, model, and effort selection.
type Support struct {
	opts SupportOptions

	// Each store's conversation operations (find, open, send, close) run
	// under that store's lock (lockStore), so a send cannot race a new
	// conversation or a harness switch closing the one it found, while
	// another store's operations never wait on them. storesMu guards
	// storeLocks.
	storesMu   sync.Mutex
	storeLocks map[string]*sync.Mutex

	// mu guards state, meta, and saves; it is never held across a runner call.
	mu           sync.Mutex
	meta         *wsmeta.Store
	state        supportState
	supportRefs  map[string]int // conversation ownership counts, guarded by mu
	supportKnown bool           // false until a complete, readable load

	// choicesMu guards cached results and per-harness listing flights. It is
	// never held while a lister performs I/O or waits for a subprocess.
	binarySeen uint64 // guarded by choicesMu
	choicesMu  sync.Mutex
	cache      map[string]cachedChoices
	listings   map[string]*supportChoiceFlight
	choiceRev  map[string]uint64

	refreshMu sync.Mutex
	refresh   map[string]*choiceRefresh
	warming   map[string]bool // guarded by choicesMu

	// pickerMu guards pickerCache and pickerBusy: the picker harnesses' listings
	// run in the background, never under choicesMu, so a slow public endpoint
	// holds no other harness's choices.
	pickerMu    sync.Mutex
	pickerCache map[string]cachedChoices
	pickerBusy  map[string]bool
	pickerDone  map[string]chan struct{}
}

type cachedChoices struct {
	slotContext      choiceCacheContext
	binaryGeneration uint64
	revision         uint64
	at               time.Time
	models           []ModelChoice
	efforts          []string
	// err is a failed listing's message; such an entry answers for
	// choicesFailTTL only.
	err string
}

// fresh reports whether c still answers at now.
func (c cachedChoices) fresh(now time.Time) bool {
	if c.err != "" {
		return now.Sub(c.at) < choicesFailTTL
	}
	return now.Sub(c.at) < choicesTTL
}

// NewSupport returns a Support over opts, loading support.json unless
// opts.DeferLoad is set; a missing or unreadable file starts empty.
func NewSupport(opts SupportOptions) *Support {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Config.CacheHome == "" && opts.Config.ConfigHome == "" && opts.Config.RepoRoot == "" && opts.Config.ProjectRoot == "" && opts.Config.Env == nil {
		opts.Config = opts.Runner.opts.Config
	}
	if opts.Runner != nil && opts.Config.ConfigHome == "" {
		opts.Config.ConfigHome = opts.Runner.opts.Config.ConfigHome
	}
	opts.Config.RepoRoot = ""
	s := &Support{
		opts:       opts,
		state:      supportState{Stores: map[string]string{}},
		cache:      map[string]cachedChoices{},
		storeLocks: map[string]*sync.Mutex{},
	}
	if !opts.DeferLoad {
		s.loadLegacyLocked()
	}
	opts.Runner.companionChoices.Store(s)
	return s
}

func (s *Support) loadLegacyLocked() {
	s.state = supportState{}
	raw, err := os.ReadFile(s.path())
	if err == nil {
		err = json.Unmarshal(raw, &s.state)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(s.opts.Runner.opts.Log, "support: ignore %s: %v\n", s.path(), err)
		s.state = supportState{}
	}
	s.supportKnown = err == nil || errors.Is(err, os.ErrNotExist)
	s.rebuildSupportRefsLocked()
	if s.state.Stores == nil {
		s.state.Stores = map[string]string{}
	}
}

// LoadLegacy reads legacy support.json after a deferred start falls back off
// SQLite.
func (s *Support) LoadLegacy() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meta = nil
	s.loadLegacyLocked()
}

// LoadFromMeta binds the daemon's SQLite metadata store and seeds state from
// snap without touching support.json.
func (s *Support) LoadFromMeta(store *wsmeta.Store, snap *wsmeta.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meta = store
	s.supportKnown = store != nil && snap != nil
	defer s.rebuildSupportRefsLocked()
	s.state = supportState{Stores: map[string]string{}}
	if snap == nil {
		return
	}
	if len(snap.Support.Last) > 0 {
		var last Selection
		if err := json.Unmarshal(snap.Support.Last, &last); err != nil {
			fmt.Fprintf(s.opts.Runner.opts.Log, "support: ignore sqlite last selection: %v\n", err)
		} else {
			s.state.Last = &last
		}
	}
	for storeID, convID := range snap.Support.Stores {
		s.state.Stores[storeID] = convID
	}
}

// ArchiveSupportMembership checks only requested candidates. An unknown result
// requires callers to veto GC until a complete readable load.
func (s *Support) ArchiveSupportMembership(ids []string) (map[string]bool, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.supportKnown {
		return nil, false
	}
	out := make(map[string]bool)
	for _, id := range ids {
		if s.supportRefs[id] > 0 {
			out[id] = true
		}
	}
	return out, true
}

func (s *Support) rebuildSupportRefsLocked() {
	s.supportRefs = make(map[string]int)
	for _, id := range s.state.Stores {
		if id != "" {
			s.supportRefs[id]++
		}
	}
}

func (s *Support) replaceSupportMappingLocked(store, id string) {
	if old := s.state.Stores[store]; old != "" {
		s.supportRefs[old]--
		if s.supportRefs[old] == 0 {
			delete(s.supportRefs, old)
		}
	}
	if id == "" {
		delete(s.state.Stores, store)
		return
	}
	if s.supportRefs == nil {
		s.supportRefs = make(map[string]int)
	}
	s.state.Stores[store] = id
	s.supportRefs[id]++
}

func (s *Support) setStoreMapping(store, convID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta != nil {
		if err := s.meta.SetSupportMapping(context.Background(), store, convID); err != nil {
			s.supportKnown = false
			return err
		}
		s.replaceSupportMappingLocked(store, convID)
		return nil
	}
	s.replaceSupportMappingLocked(store, convID)
	return s.save()
}

func (s *Support) deleteStoreMapping(store string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta != nil {
		if err := s.meta.DeleteSupportMapping(context.Background(), store); err != nil {
			s.supportKnown = false
			return err
		}
		s.replaceSupportMappingLocked(store, "")
		return nil
	}
	s.replaceSupportMappingLocked(store, "")
	return s.save()
}

func (s *Support) setLastSelection(sel Selection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta != nil {
		raw, err := json.Marshal(sel)
		if err != nil {
			return err
		}
		if err := s.meta.SetSupportLast(context.Background(), raw); err != nil {
			return err
		}
		cp := sel
		s.state.Last = &cp
		return nil
	}
	cp := sel
	s.state.Last = &cp
	return s.save()
}

func (s *Support) path() string { return filepath.Join(s.opts.Dir, supportFileName) }

// lockStore takes store's lock and returns its unlock.
func (s *Support) lockStore(store string) func() {
	s.storesMu.Lock()
	l := s.storeLocks[store]
	if l == nil {
		l = &sync.Mutex{}
		s.storeLocks[store] = l
	}
	s.storesMu.Unlock()
	l.Lock()
	return l.Unlock
}

// update changes state under mu and saves it.
func (s *Support) update(fn func(st *supportState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
	s.rebuildSupportRefsLocked()
	return s.save()
}

// save writes support.json; s.mu is held.
func (s *Support) save() error {
	s.state.SchemaVersion = supportSchemaVersion
	raw, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	err = writeFileAtomic(s.path(), append(raw, '\n'), 0o600)
	if err != nil {
		s.supportKnown = false
	}
	return err
}

// SupportHarness is one support harness: a support profile's resolved
// backend.
type SupportHarness struct {
	ApprovalCapabilities ApprovalCapabilities `json:"approval_capabilities,omitempty"`
	Harness              string               `json:"harness"`
	Profile              string               `json:"profile"`
	Available            bool                 `json:"available"`
	// Error is why the harness is unavailable, or why its model listing
	// failed.
	Error                 string        `json:"error,omitempty"`
	Models                []ModelChoice `json:"models"`
	Efforts               []string      `json:"efforts"`
	Lead                  bool          `json:"lead,omitempty"`
	PermissionModes       []string      `json:"permission_modes,omitempty"`
	DefaultPermissionMode string        `json:"default_permission_mode,omitempty"`
	ModelProviders        []string      `json:"model_providers,omitempty"`
	ModelNotice           string        `json:"model_notice,omitempty"`
	// PermissionLevels advertises lead/settings selection only, not workers.
	PermissionLevels []PermissionLevel `json:"permission_levels,omitempty"`
	// DashboardControl advertises support for per-session dashboard_control_access
	// opt-in on hosted leads (POST /agents/leads*, /agents/<id>/settings/dashboard-control).
	DashboardControl bool `json:"dashboard_control,omitempty"`
	// WhiteboardSidecar advertises support for create-time whiteboard_sidecar
	// and its live settings path on hosted leads. Additive T0.
	WhiteboardSidecar bool `json:"whiteboard_sidecar,omitempty"`
	// UserMessagePreRouter advertises both lead creation and live mode changes.
	UserMessagePreRouter bool `json:"user_message_pre_router,omitempty"`
	// WorkflowMode advertises support for optional per-session workflow_mode
	// selection on lead creation (POST /agents/leads and /agents/leads/permission). Additive T0.
	WorkflowMode bool `json:"workflow_mode,omitempty"`
	// WorkflowPreferSubagent advertises support for optional per-session
	// workflow_prefer_subagent ("on" | "off") on lead creation (POST
	// /agents/leads and /agents/leads/permission). Additive T0.
	WorkflowPreferSubagent bool `json:"workflow_prefer_subagent,omitempty"`
	// ComputerUseAccess advertises support for create-time computer_use_access
	// and its live settings path on top-level hosted leads. Additive T0.
	ComputerUseAccess bool `json:"computer_use_access,omitempty"`
	// ComputerUseRemoteAccess advertises create-time and live
	// computer_use_remote_access + computer_use_remote_profile on top-level
	// hosted leads; ComputerUseRemoteProfiles lists the configured
	// exec.lock_profiles entries as non-secret {name, host, os} only (empty:
	// the UI disables remote control with a setup hint). Additive T0.
	ComputerUseRemoteAccess   bool                   `json:"computer_use_remote_access,omitempty"`
	ComputerUseRemoteProfiles []RemoteProfileSummary `json:"computer_use_remote_profiles,omitempty"`
	// CurlSlots advertises create-time and live curl_slot_grants on top-level
	// hosted leads. Additive T0.
	CurlSlots bool `json:"curl_slots,omitempty"`
	// HarnessSwitch advertises whether this harness can participate in
	// cross-harness session switching (non-durable lead backend). Additive T0.
	HarnessSwitch bool `json:"harness_switch,omitempty"`
}

// harnesses resolves the support profiles into the harness list, in
// default order, without listing choices. Each profile is resolved through
// the global and builtin layers; one whose backend another already took is
// left out.
// Retained name check: old support selection and response notice (TestRetiredPiSupportSelectionFallsBackWithoutRewriting).
func (s *Support) harnesses() []SupportHarness {
	out := []SupportHarness{}
	seen := map[string]bool{}
	remoteProfiles := s.opts.Runner.computerUseRemoteProfileSummaries()
	for _, sp := range builtinSupportProfiles() {
		h := SupportHarness{Harness: sp.backend, Profile: sp.name, Models: []ModelChoice{}, Efforts: []string{}}
		rp, err := ResolveProfile(s.opts.Config, "", sp.name, s.opts.Runner.opts.Backends)
		if err == nil {
			h.Harness = rp.Definition.Backend
		}
		if s.harnessDisabled(h.Harness) || h.Harness == BackendPi || seen[h.Harness] {
			continue
		}
		seen[h.Harness] = true
		reg := s.opts.Runner.opts.Backends[h.Harness]
		h.Lead = reg.LeadProfile != ""
		h.DashboardControl = h.Lead
		h.WhiteboardSidecar = h.Lead
		h.UserMessagePreRouter = h.Lead
		h.WorkflowMode = h.Lead
		h.WorkflowPreferSubagent = h.Lead
		h.CurlSlots = h.Lead
		h.ComputerUseAccess = h.Lead
		h.ComputerUseRemoteAccess = h.Lead
		if h.Lead {
			h.ComputerUseRemoteProfiles = slices.Clone(remoteProfiles)
		}
		h.HarnessSwitch = h.Lead && s.opts.Runner.harnessSwitchSupported(h.Harness)
		h.ApprovalCapabilities = reg.ApprovalCapabilities
		h.PermissionModes = append([]string(nil), reg.PermissionModes...)
		h.PermissionLevels = s.leadPermissionLevels(h.Harness)
		if err != nil {
			h.Error = err.Error()
		} else {
			h.Available, h.Error = s.opts.Runner.supportBackendAvailability(h.Harness, reg.Backend)
		}
		out = append(out, h)
	}
	return out
}

// supportBackendAvailability checks registration and, for choice listers, the
// executable. Backends without a choice lister need only be registered.
func (r *Runner) supportBackendAvailability(name string, backend Backend) (bool, string) {
	if backend == nil {
		return false, fmt.Sprintf("backend %q is not available in this daemon", name)
	}
	if cl, ok := backend.(ChoiceLister); ok {
		if err := choiceExecutableErrorFor(cl, r.lookPathFn(), r.harnessResolver()); err != "" {
			return false, err
		}
	}
	if lead, ok := backend.(leadProviderAdmitter); ok {
		if why := lead.leadCredentialGap(); why != "" {
			return false, why
		}
	} else if setup, ok := backend.(workerSetup); ok {
		if why := setup.workerCredentialGap(); why != "" {
			return false, why
		}
	}
	return true, ""
}

func choiceExecutableError(lister ChoiceLister) string {
	return choiceExecutableErrorFor(lister, nil, nil)
}

func choiceExecutableErrorFor(lister ChoiceLister, lookup func(string) (string, error), resolver *wsexec.HarnessResolver) string {
	if bundled, ok := lister.(bundledRuntimeLister); ok {
		if _, entry, why := bundled.bundledRuntime(); why != "" || entry != "" {
			return why
		}
	}
	if lookup == nil {
		lookup = lookPath
	}
	if exe := lister.Executable(); exe != "" {
		var err error
		if registered, ok := lister.(interface {
			registration() (string, BackendRegistration)
		}); ok {
			name, reg := registered.registration()
			if reg.Binary != nil && exe == name {
				_, _, _, err = registeredHarnessCommandFor(exe, name, lookup, resolver)
			} else {
				_, err = lookup(exe)
			}
		} else {
			_, err = lookup(exe)
		}
		if err != nil {
			return fmt.Sprintf("%s is not installed: %v", exe, err)
		}
	}
	return ""
}

// listChoices fills available harnesses from session reports or a fresh cache.
// A cold caller performs its listing without choicesMu; concurrent callers see
// pending choices until that harness's flight finishes.
func (s *Support) listChoices(ctx context.Context, hs []SupportHarness) (pending bool) {
	for i := range hs {
		h := &hs[i]
		if s.harnessDisabled(h.Harness) {
			continue
		}
		backend := s.opts.Runner.opts.Backends[h.Harness].Backend
		if source, ok := backend.(leadProviderAdmitter); ok {
			h.ModelProviders, h.ModelNotice = source.leadProviders()
			c, ready := s.pickerListing(h.Harness, source)
			if !ready {
				pending = true
				continue
			}
			if c.models != nil {
				h.Models = c.models
			}
			if refresh, ok := backend.(interface {
				refreshModelEfforts([]ModelChoice) []ModelChoice
			}); ok {
				h.Models = refresh.refreshModelEfforts(h.Models)
			}
			h.Efforts = c.efforts
			if h.Error == "" {
				h.Error = c.err
			}
			continue
		}
		if !h.Available {
			continue
		}
		cl, ok := backend.(ChoiceLister)
		if !ok {
			continue
		}
		c, ready := s.harnessChoices(ctx, h.Harness, backend, cl, false)
		if !ready {
			pending = true
			continue
		}
		if c.models != nil {
			h.Models = c.models
		}
		if c.efforts != nil {
			h.Efforts = c.efforts
		}
		h.Error = c.err
	}
	return pending
}

// findHarness returns the harness named name in hs.
func findHarness(hs []SupportHarness, name string) (SupportHarness, bool) {
	for _, h := range hs {
		if h.Harness == name {
			return h, true
		}
	}
	return SupportHarness{}, false
}

// selection is the effective selection: the last one when its harness is
// available, else the first available harness with default model and
// effort, else the empty selection.
// Retained name check: old support selection and response notice (TestRetiredPiSupportSelectionFallsBackWithoutRewriting).
func (s *Support) selection(hs []SupportHarness) (Selection, bool) {
	s.mu.Lock()
	last := s.state.Last
	s.mu.Unlock()
	if last != nil {
		if h, ok := findHarness(hs, last.Harness); ok && h.Available && h.Profile != "" && !s.harnessDisabled(h.Harness) {
			return *last, false
		}
	}
	retiredPi := last != nil && last.Harness == BackendPi
	for _, h := range hs {
		if h.Available && h.Profile != "" && !s.harnessDisabled(h.Harness) {
			return Selection{Harness: h.Harness}, retiredPi
		}
	}
	return Selection{}, retiredPi
}

var errNoHarness = &requestError{status: http.StatusServiceUnavailable, msg: "no enabled support harness is installed and registered"}

// globalConfig keeps policy reads on the global config home even when a
// Support was assembled without NewSupport's runner fallback.
func (s *Support) globalConfig() wsconfig.Options {
	cfg := s.opts.Config
	if cfg.ConfigHome == "" && s.opts.Runner != nil {
		cfg.ConfigHome = s.opts.Runner.opts.Config.ConfigHome
	}
	return cfg
}

// harnessPolicy reads the global-only disabled harness list for one check.
func (s *Support) harnessPolicy() wsconfig.HarnessPolicy {
	return wsconfig.LoadHarnessPolicy(s.globalConfig())
}

// harnessDisabled reports whether a stored or concrete harness is disabled.
func (s *Support) harnessDisabled(harness string) bool {
	concrete := concretePolicyHarness(harness)
	if concrete == "" {
		return false
	}
	return s.harnessPolicy().Disabled(concrete)
}

// checkStoredSupportHarness refuses a stored selection or conversation target
// under the stored legacy Pi redirect.
func (s *Support) checkStoredSupportHarness(harness string) error {
	concrete := concretePolicyHarness(harness)
	if concrete == "" {
		return nil
	}
	return s.harnessPolicy().Check(concrete)
}

// checkExplicitSupportHarness refuses a fresh explicit selection under the
// direct Pi alias (pi -> pi-rpc).
func (s *Support) checkExplicitSupportHarness(harness string) error {
	concrete := explicitPolicyHarness(harness)
	if concrete == "" {
		return nil
	}
	return s.harnessPolicy().Check(concrete)
}

// openHarness resolves a support-profile open target before touching a
// conversation: disabled targets refuse as policy conflicts, and unavailable
// or non-support targets report no enabled support harness.
func (s *Support) openHarness(sel Selection, hs []SupportHarness) (SupportHarness, error) {
	if err := s.checkExplicitSupportHarness(sel.Harness); err != nil {
		return SupportHarness{}, err
	}
	if err := s.checkStoredSupportHarness(sel.Harness); err != nil {
		return SupportHarness{}, err
	}
	h, ok := findHarness(hs, sel.Harness)
	if !ok || !h.Available || h.Profile == "" || s.harnessDisabled(h.Harness) {
		return SupportHarness{}, errNoHarness
	}
	return h, nil
}

// current returns the store's open conversation, if any: the mapped one,
// still open, at root.
func (s *Support) current(store, root string) (State, bool) {
	s.mu.Lock()
	id := s.state.Stores[store]
	s.mu.Unlock()
	if id == "" {
		return State{}, false
	}
	st, err := s.opts.Runner.Get(id)
	if err != nil || st.Status == StatusClosed || st.Root != filepath.Clean(root) {
		return State{}, false
	}
	return st, true
}

// open creates a conversation at root with sel, maps it to store, and
// saves. The store's lock is held.
func (s *Support) open(store, root string, sel Selection, hs []SupportHarness) (State, error) {
	h, err := s.openHarness(sel, hs)
	if err != nil {
		return State{}, err
	}
	st, err := s.opts.Runner.Create(h.Profile, root)
	if err != nil {
		return State{}, err
	}
	var model, effort *string
	if sel.Model != "" {
		model = &sel.Model
	}
	if sel.Effort != "" {
		effort = &sel.Effort
	}
	if model != nil || effort != nil {
		// SetSettings answers State{} on error, so close by the created id.
		created := st.ID
		if st, err = s.opts.Runner.SetSettings(created, model, effort); err != nil {
			_, _ = s.opts.Runner.CloseConversation(created)
			return State{}, err
		}
	}
	if err := s.setStoreMapping(store, st.ID); err != nil {
		return State{}, err
	}
	return st, nil
}

// StoreAnswer is a store's support state.
// Retained name check: notice for an old stored support selection (TestRetiredPiSupportSelectionFallsBackWithoutRewriting).
type StoreAnswer struct {
	Store string `json:"store"`
	// Conversation is the store's open conversation; null when none is.
	Conversation *State    `json:"conversation"`
	Selection    Selection `json:"selection"`
	RetiredPi    bool      `json:"retired_pi,omitempty"`
}
