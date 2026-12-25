package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// SelectAnswer is a select's answer.
type SelectAnswer struct {
	Conversation *State    `json:"conversation"`
	Selection    Selection `json:"selection"`
}

// ChoicesAnswer is the choices route's answer.
type ChoicesAnswer struct {
	Harnesses []SupportHarness `json:"harnesses"`
	// DisabledHarnesses names the built-in harnesses disabled by the global
	// policy now; always present (empty slice when none) so browser choice
	// caches invalidate on toggle.
	DisabledHarnesses []string `json:"disabled_harnesses"`
	// Last is the selection a new conversation starts with.
	Last Selection `json:"last"`
	// Tiers are the agent.tier_routing named bundles the new-session dialog
	// offers as presets, resolved by the daemon (an exact legacy alias of
	// the same name wins, as it does for agent.spawn). Selecting one only
	// fills the dialog's harness, model, and effort; the launch still sends
	// those concrete fields. TiersError says why none can be listed.
	Tiers      []SupportTier `json:"tiers"`
	TiersError string        `json:"tiers_error,omitempty"`
	// Pickers are the harnesses that list models for a picker but run no
	// support conversation and no lead (a worker-only backend that lists
	// choices): the settings model picker reads them beside Harnesses, and the
	// support and lead dialogs, which offer only what they can open, do not.
	Pickers []SupportHarness `json:"pickers,omitempty"`
	// PickersPending says a picker's model list is still being fetched in the
	// background and is left out of Pickers; asking again later returns it.
	PickersPending bool `json:"pickers_pending,omitempty"`
}

// SupportTier group values: custom bundles are listed first in their
// routing order, then native harness.size tiers.
const (
	SupportTierGroupBundle = "bundle"
	SupportTierGroupNative = "native"
)

// SupportTier is one named bundle or native harness.size tier: its trace and
// the binding it resolves to, or why it does not resolve. Availability is the
// harness's own. Group is SupportTierGroupBundle or SupportTierGroupNative;
// older clients ignore it.
type SupportTier struct {
	Group          string `json:"group,omitempty"`
	Bundle         string `json:"bundle,omitempty"`
	TierBundleTier string `json:"tier_bundle_tier,omitempty"`
	Name           string `json:"name"`
	Trace          string `json:"trace,omitempty"`
	Harness        string `json:"harness,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Error          string `json:"error,omitempty"`
}

// namedTiers resolves every named bundle of the effective routing graph (the
// project's value when it stores one, else the global one), tagged
// SupportTierGroupBundle, then one native "<harness>.<size>" tier per lead
// harness (in the given order) and wsconfig.TierSizes size, tagged
// SupportTierGroupNative. Native tiers carry no Bundle or TierBundleTier (a
// native pick sends no tier_bundle); a native tier that does not resolve
// carries Error. Harnesses that are present but unavailable are kept (the
// dashboard reads Available from the harness list). An unusable graph lists
// nothing and returns its error.
func (s *Support) namedTiers(leadHarnesses []string) ([]SupportTier, string) {
	out := []SupportTier{}
	caller := AgentCaller{Config: s.opts.Config}
	graph, err := s.opts.Runner.tierGraph(caller)
	if err != nil {
		return out, err.Error()
	}
	if err := graph.Err(); err != nil {
		return out, err.Error()
	}
	resolver := NewTierBindingResolver(caller.Config, s.opts.Runner.opts.Backends)
	for _, name := range graph.BundleTokens() {
		tier := SupportTier{Name: name, Group: SupportTierGroupBundle}
		res, err := graph.Resolve(name, "<caller>")
		if err != nil {
			tier.Error = err.Error()
			out = append(out, tier)
			continue
		}
		tier.Trace, tier.Harness, tier.Bundle = res.Trace(), TierRuntimeHarness(res.Harness), res.Bundle
		if s.harnessDisabled(tier.Harness) {
			continue
		}
		if res.Bundle != "" && graph.Routing().Bundles[res.Bundle].Slots != nil {
			tier.TierBundleTier = res.Size
		}
		if binding, err := resolver.Routed(res); err != nil {
			tier.Error = err.Error()
		} else if why := resolver.ProviderGap(tier.Harness, binding.Provider); why != "" {
			tier.Error = why
		} else {
			tier.Provider, tier.Model, tier.Effort = binding.Provider, binding.Model, binding.Effort
		}
		out = append(out, tier)
	}
	for _, harness := range leadHarnesses {
		if s.harnessDisabled(harness) {
			continue
		}
		for _, size := range wsconfig.TierSizes {
			token := harness + "." + size
			tier := SupportTier{Name: token, Group: SupportTierGroupNative}
			res, err := graph.Resolve(token, "<caller>")
			if err != nil {
				tier.Error = err.Error()
				out = append(out, tier)
				continue
			}
			tier.Trace, tier.Harness = res.Trace(), TierRuntimeHarness(res.Harness)
			if binding, err := resolver.Routed(res); err != nil {
				tier.Error = err.Error()
			} else if why := resolver.ProviderGap(tier.Harness, binding.Provider); why != "" {
				tier.Error = why
			} else {
				tier.Provider, tier.Model, tier.Effort = binding.Provider, binding.Model, binding.Effort
			}
			out = append(out, tier)
		}
	}
	return out, ""
}

func (s *Support) leadPermissionLevels(backend string) []PermissionLevel {
	var levels []PermissionLevel
	for _, level := range LeadPermissionLevels() {
		if s.opts.Runner.supportsLeadPermission(backend, level) {
			levels = append(levels, level)
		}
	}
	return levels
}

// Choices lists the harnesses with their models and efforts, and the
// selection a new conversation starts with.
func (s *Support) Choices(ctx context.Context) ChoicesAnswer {
	hs := s.harnesses()
	seen := map[string]bool{}
	for _, h := range hs {
		seen[h.Harness] = true
	}
	var names []string
	for name, reg := range s.opts.Runner.opts.Backends {
		if !seen[name] && reg.LeadProfile != "" && !s.harnessDisabled(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var remoteProfiles []RemoteProfileSummary
	if len(names) > 0 {
		remoteProfiles = s.opts.Runner.computerUseRemoteProfileSummaries()
	}
	for _, name := range names {
		reg := s.opts.Runner.opts.Backends[name]
		h := SupportHarness{Harness: name, Lead: true, DashboardControl: true, WhiteboardSidecar: true, UserMessagePreRouter: true, WorkflowMode: true, WorkflowPreferSubagent: true, CurlAccess: true, ComputerUseAccess: true, ComputerUseRemoteAccess: true, ComputerUseRemoteProfiles: slices.Clone(remoteProfiles), HarnessSwitch: s.opts.Runner.harnessSwitchSupported(name), PermissionModes: append([]string(nil), reg.PermissionModes...), Models: []ModelChoice{}, Efforts: []string{}}
		h.PermissionLevels = s.leadPermissionLevels(name)
		h.Available, h.Error = s.opts.Runner.supportBackendAvailability(name, reg.Backend)
		hs = append(hs, h)
	}
	for i := range hs {
		reg := s.opts.Runner.opts.Backends[hs[i].Harness]
		for _, profile := range reg.Profiles {
			if profile.Name == reg.LeadProfile {
				hs[i].DefaultPermissionMode = profile.Definition.PermissionMode
			}
		}
	}
	leadPending := s.listChoices(ctx, hs)
	pickers, pending := s.pickers(seen)
	var leads []string
	for _, h := range hs {
		if h.Lead {
			leads = append(leads, h.Harness)
		}
	}
	tiers, tiersErr := s.namedTiers(leads)
	last, _ := s.selection(hs)
	return ChoicesAnswer{Harnesses: hs, DisabledHarnesses: DisabledHarnessNames(s.globalConfig()), Last: last, Tiers: tiers, TiersError: tiersErr, Pickers: pickers, PickersPending: pending || leadPending}
}

// pickers lists the registered worker-only backends that list their choices
// (no lead, no support profile), which the harnesses above leave out. A
// listing needs only the executable: the models are public, so a harness that
// still lacks a setup step (a credential) lists them and says in Error why
// it is not available yet. skip names the harnesses already listed.
//
// The listing is a remote call, so it never runs in the request: a fresh or
// stale cached list answers at once (a stale one starts a refresh), and a
// harness never listed is left out and reported pending while a background
// fetch fills the cache. A choices request for the other harnesses therefore
// never waits on it.
func (s *Support) pickers(skip map[string]bool) (out []SupportHarness, pending bool) {
	var names []string
	for name, reg := range s.opts.Runner.opts.Backends {
		if _, ok := reg.Backend.(ChoiceLister); ok && reg.WorkerCapable && reg.LeadProfile == "" && !skip[name] && !s.harnessDisabled(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		reg := s.opts.Runner.opts.Backends[name]
		lister := reg.Backend.(ChoiceLister)
		h := SupportHarness{Harness: name, Available: true, Models: []ModelChoice{}, Efforts: []string{}}
		if err := choiceExecutableErrorFor(lister, s.opts.Runner.lookPathFn(), s.opts.Runner.harnessResolver()); err != "" {
			h.Available, h.Error = false, err
		}
		c, ok := s.pickerListing(name, lister)
		if !ok {
			pending = true
			continue
		}
		if c.models != nil {
			h.Models = c.models
		}
		if refresh, ok := reg.Backend.(interface {
			refreshModelEfforts([]ModelChoice) []ModelChoice
		}); ok {
			h.Models = refresh.refreshModelEfforts(h.Models)
		}
		if c.efforts != nil {
			h.Efforts = c.efforts
		}
		if c.err != "" {
			h.Error = c.err
		}
		// The listing is done; what the harness still lacks (a credential)
		// makes it unavailable, whatever the listing said.
		if ok, why := s.opts.Runner.supportBackendAvailability(name, reg.Backend); !ok {
			h.Available, h.Error = false, why
		}
		out = append(out, h)
	}
	return out, pending
}

// pickerListing returns the picker harness's cached listing and whether there
// is one; when it is missing or past its time it starts one background fetch
// (one at a time per harness), detached from any request, bounded by
// choicesTimeout.
func (s *Support) pickerListing(name string, lister ChoiceLister) (cachedChoices, bool) {
	c, have, _ := s.pickerListingFlight(name, lister)
	return c, have
}

func (s *Support) pickerListingFlight(name string, lister ChoiceLister) (cachedChoices, bool, <-chan struct{}) {
	s.pickerMu.Lock()
	defer s.pickerMu.Unlock()
	if s.pickerCache == nil {
		s.pickerCache = map[string]cachedChoices{}
		s.pickerBusy = map[string]bool{}
	}
	var revision uint64
	if source, ok := lister.(interface{ choiceRevision() uint64 }); ok {
		revision = source.choiceRevision()
	}
	generation := binaryGeneration.Load()
	c, have := s.pickerCache[name]
	have = have && c.revision == revision && c.binaryGeneration == generation
	if s.pickerDone == nil {
		s.pickerDone = map[string]chan struct{}{}
	}
	if (!have || !c.fresh(s.opts.Now())) && !s.pickerBusy[name] {
		s.pickerBusy[name] = true
		done := make(chan struct{})
		s.pickerDone[name] = done
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), choicesTimeout)
			models, efforts, err := lister.Choices(ctx)
			cancel()
			entry := cachedChoices{at: s.opts.Now(), models: models, efforts: efforts, revision: revision, binaryGeneration: generation}
			if err != nil {
				entry.err = err.Error()
			}
			s.pickerMu.Lock()
			s.pickerCache[name] = entry
			s.pickerBusy[name] = false
			delete(s.pickerDone, name)
			close(done)
			s.pickerMu.Unlock()
		}()
	}
	return c, have, s.pickerDone[name]
}

// Store reads the store's conversation and the current selection, without
// waiting on the store's conversation operations.
func (s *Support) Store(store string) (StoreAnswer, error) {
	root, err := s.root(store)
	if err != nil {
		return StoreAnswer{}, err
	}
	hs := s.harnesses()
	sel, retiredPi := s.selection(hs)
	ans := StoreAnswer{Store: store, Selection: sel, RetiredPi: retiredPi}
	if st, ok := s.current(store, root); ok {
		ans.Conversation = &st
	}
	return ans, nil
}

// Send sends text to the store's conversation, opening one with the
// current selection when none is open. It returns once the message is held
// (Runner.Send): the process starts in the conversation's loop.
func (s *Support) Send(store, text string) (State, error) {
	if strings.TrimSpace(text) == "" {
		return State{}, badRequest("text is empty")
	}
	root, err := s.root(store)
	if err != nil {
		return State{}, err
	}
	hs := s.harnesses()
	defer s.lockStore(store)()
	st, ok := s.current(store, root)
	if !ok {
		sel, _ := s.selection(hs)
		if st, err = s.open(store, root, sel, hs); err != nil {
			return State{}, err
		}
	}
	return s.opts.Runner.Send(st.ID, text)
}

// New closes the store's open conversation, if any, and opens a fresh one
// with the current selection; it sends nothing.
func (s *Support) New(store string) (State, error) {
	root, err := s.root(store)
	if err != nil {
		return State{}, err
	}
	hs := s.harnesses()
	defer s.lockStore(store)()
	sel, _ := s.selection(hs)
	// Refuse before closing a mapped conversation, so a disabled or unavailable
	// target preserves the existing conversation and mapping.
	if _, err := s.openHarness(sel, hs); err != nil {
		return State{}, err
	}
	if st, ok := s.current(store, root); ok {
		if _, err := s.opts.Runner.CloseConversation(st.ID); err != nil {
			return State{}, err
		}
		if err := s.deleteStoreMapping(store); err != nil {
			return State{}, err
		}
	}
	return s.open(store, root, sel, hs)
}

// CloseUnregistered closes the conversation of every mapped store that is
// no longer registered (StoreRoot answers ErrStoreUnregistered; a registry
// that could not be read closes nothing) and drops its mapping, so no agent
// keeps running in the directory an unregister deleted, and returns the
// stores it dropped. The daemon calls it after an unregister and on every
// tracker store change, which is how an unregister by another process
// arrives; with no store mapped it reads nothing. Each store is handled
// under its lock and checked again there, so a store registered again
// meanwhile keeps its conversation.
func (s *Support) CloseUnregistered() []string {
	s.mu.Lock()
	mapped := make([]string, 0, len(s.state.Stores))
	for store := range s.state.Stores {
		mapped = append(mapped, store)
	}
	s.mu.Unlock()
	var dropped []string
	for _, store := range mapped {
		if _, err := s.opts.StoreRoot(store); errors.Is(err, ErrStoreUnregistered) && s.closeUnregistered(store) {
			dropped = append(dropped, store)
		}
	}
	return dropped
}

// closeUnregistered closes and unmaps store's conversation when the store
// is still unregistered under its lock; it reports whether it dropped the
// mapping. A close or save failure is logged and leaves the mapping for the
// next call.
func (s *Support) closeUnregistered(store string) bool {
	defer s.lockStore(store)()
	if _, err := s.opts.StoreRoot(store); !errors.Is(err, ErrStoreUnregistered) {
		return false
	}
	s.mu.Lock()
	id := s.state.Stores[store]
	s.mu.Unlock()
	if id == "" {
		return false
	}
	if st, err := s.opts.Runner.Get(id); err == nil && st.Status != StatusClosed {
		if _, err := s.opts.Runner.CloseConversation(id); err != nil {
			fmt.Fprintf(s.opts.Runner.opts.Log, "support: close the conversation of unregistered store %q: %v\n", store, err)
			return false
		}
	}
	if err := s.deleteStoreMapping(store); err != nil {
		fmt.Fprintf(s.opts.Runner.opts.Log, "support: forget unregistered store %q: %v\n", store, err)
		return false
	}
	return true
}

type selectRequest struct {
	Harness *string `json:"harness"`
	Model   *string `json:"model"`
	Effort  *string `json:"effort"`
}

// Select saves a selection as the machine-wide last choice and applies it
// to the store's open conversation: a harness change replaces the
// conversation with one on the new harness's profile (model and effort
// reset unless given), and a model or effort change applies from its next
// message. With no open conversation only the choice is saved.
func (s *Support) Select(store string, req selectRequest) (SelectAnswer, error) {
	root, err := s.root(store)
	if err != nil {
		return SelectAnswer{}, err
	}
	if req.Model != nil && *req.Model != "" && !modelPattern.MatchString(*req.Model) {
		return SelectAnswer{}, badRequest("model %q must match %s", *req.Model, modelPattern.String())
	}
	if req.Effort != nil && *req.Effort != "" && !effortPattern.MatchString(*req.Effort) {
		return SelectAnswer{}, badRequest("effort %q must be a lowercase word", *req.Effort)
	}
	if req.Harness != nil {
		if err := s.checkExplicitSupportHarness(*req.Harness); err != nil {
			return SelectAnswer{}, err
		}
	}
	hs := s.harnesses()
	defer s.lockStore(store)()
	// The base is the open conversation's own settings, else the last
	// selection: "same harness" is the conversation's.
	st, open := s.current(store, root)
	s.mu.Lock()
	savedLast := s.state.Last
	s.mu.Unlock()
	cur, _ := s.selection(hs)
	if open {
		cur = Selection{Harness: st.Backend, Model: st.Model, Effort: st.Effort}
	}
	next := cur
	if req.Harness != nil {
		h, ok := findHarness(hs, *req.Harness)
		switch {
		case !ok:
			return SelectAnswer{}, badRequest("unknown support harness %q", *req.Harness)
		case !h.Available:
			return SelectAnswer{}, badRequest("support harness %q is not available: %s", h.Harness, h.Error)
		}
		if h.Harness != cur.Harness {
			next = Selection{Harness: h.Harness}
		}
	}
	if req.Model != nil {
		next.Model = *req.Model
	}
	if req.Effort != nil {
		next.Effort = *req.Effort
	}
	if req.Harness == nil && !open && next.Harness == "" {
		return SelectAnswer{}, errNoHarness
	}
	if err := s.checkStoredSupportHarness(next.Harness); err != nil {
		return SelectAnswer{}, err
	}
	ans := SelectAnswer{Selection: next}
	switch {
	case !open:
	case next.Harness != cur.Harness:
		fresh, err := s.open(store, root, next, hs)
		if err != nil {
			return SelectAnswer{}, err
		}
		if _, err := s.opts.Runner.CloseConversation(st.ID); err != nil {
			return SelectAnswer{}, err
		}
		ans.Conversation = &fresh
	case req.Model != nil || req.Effort != nil:
		changed, err := s.opts.Runner.SetSettings(st.ID, req.Model, req.Effort)
		if err != nil {
			return SelectAnswer{}, err
		}
		ans.Conversation = &changed
	default:
		ans.Conversation = &st
	}
	preserveSaved := !open && req.Harness == nil && savedLast != nil &&
		savedLast.Harness != next.Harness && s.harnessDisabled(savedLast.Harness)
	if !preserveSaved {
		if err := s.setLastSelection(next); err != nil {
			return SelectAnswer{}, err
		}
	}
	return ans, nil
}

// root returns the store's working root; an unknown store is 404.
func (s *Support) root(store string) (string, error) {
	root, err := s.opts.StoreRoot(store)
	if err != nil {
		return "", &requestError{status: http.StatusNotFound, msg: fmt.Sprintf("unknown tracker store %q: %v", store, err)}
	}
	return root, nil
}

// ServeHTTP serves SupportRoutePrefix and everything under it.
func (s *Support) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(req.URL.Path, SupportRoutePrefix), "/")
	parts := strings.Split(rest, "/")
	if req.Method == http.MethodPost && !writeAllowed(req) {
		http.Error(w, "support routes take a JSON body from this machine's clients or the dashboard's own pages", http.StatusForbidden)
		return
	}
	switch {
	case len(parts) == 2 && parts[0] == "choices" && parts[1] == "refresh":
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Harness string `json:"harness"`
		}
		if !decode(w, req, &body) {
			return
		}
		if body.Harness != "" {
			if s.opts.Runner == nil {
				http.Error(w, "unknown harness", http.StatusBadRequest)
				return
			}
			if _, ok := s.opts.Runner.opts.Backends[body.Harness]; !ok {
				http.Error(w, "unknown harness", http.StatusBadRequest)
				return
			}
		}
		ctx, cancel := context.WithTimeout(req.Context(), 4*choicesTimeout)
		defer cancel()
		if err := s.refreshChoices(ctx, body.Harness, true); err != nil {
			http.Error(w, "model refresh timed out", http.StatusGatewayTimeout)
			return
		}
		writeAnswer(w, http.StatusOK, map[string]bool{"ok": true}, nil)
	case len(parts) == 1 && parts[0] == "choices" && req.Method == http.MethodGet:
		writeAnswer(w, http.StatusOK, s.Choices(req.Context()), nil)
	case len(parts) < 2 || len(parts) > 3 || parts[0] != "stores" || parts[1] == "":
		http.Error(w, "unknown support route", http.StatusNotFound)
	case len(parts) == 2 && req.Method == http.MethodGet:
		ans, err := s.Store(parts[1])
		writeAnswer(w, http.StatusOK, ans, err)
	case len(parts) == 2 || req.Method != http.MethodPost:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case parts[2] == "send":
		var body sendRequest
		if !decode(w, req, &body) {
			return
		}
		st, err := s.Send(parts[1], body.Text)
		writeAnswer(w, http.StatusOK, st, err)
	case parts[2] == "new":
		var body struct{}
		if !decode(w, req, &body) {
			return
		}
		st, err := s.New(parts[1])
		writeAnswer(w, http.StatusOK, st, err)
	case parts[2] == "select":
		var body selectRequest
		if !decode(w, req, &body) {
			return
		}
		ans, err := s.Select(parts[1], body)
		writeAnswer(w, http.StatusOK, ans, err)
	default:
		http.Error(w, "unknown support route", http.StatusNotFound)
	}
}

// harnessSwitchSupported mirrors durable switch admission: a daemon metadata
// store is required to transfer runnable authority between record tables.
func (r *Runner) harnessSwitchSupported(backend string) bool {
	return r != nil && (!r.durableProcess(backend) || r.meta != nil)
}
