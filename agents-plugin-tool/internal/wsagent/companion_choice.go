package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var ErrCompanionChoiceStale = &requestError{status: http.StatusConflict, msg: "companion choice requires the current Brain"}

// CompanionWorkChoiceSource serializes a choice with Brain ensure before the
// runner enters its conversation loop. Implementations must not call back into
// the choice routes from apply. save runs only after admission and record commit.
type CompanionWorkChoiceSource interface {
	WithCompanionWorkChoice(id string, apply func(save func(string, *wsconfig.CompanionModelChoice) error) (State, error)) (State, error)
}

// companionChoiceAct leaves isolated runners and ordinary conversations on
// their existing path. The optional runtime owns the active Brain identity.
func (r *Runner) companionChoiceAct(ctx context.Context, id string, changing bool, fn func(*conv, func(string, *wsconfig.CompanionModelChoice) error) error) (State, error) {
	run := func() (State, error) {
		apply := func(save func(string, *wsconfig.CompanionModelChoice) error) (State, error) {
			return r.act(id, func(c *conv) error { return fn(c, save) })
		}
		if changing {
			if rec, ok := r.memoryRecordOf(id); ok && rec.CompanionRole == companionRoleWork {
				if source, ok := r.companionPromptSource().(CompanionWorkChoiceSource); ok {
					return source.WithCompanionWorkChoice(id, apply)
				}
			}
		}
		return apply(nil)
	}
	st, err := run()
	var miss *companionEffortMiss
	if !errors.As(err, &miss) {
		return st, err
	}
	// The first attempt has left both the lifecycle lock and conversation loop.
	// Retry the entire request once, including identity and permission admission.
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	if support := r.companionChoices.Load(); support != nil {
		backend := r.opts.Backends[miss.harness].Backend
		if lister, ok := backend.(ChoiceLister); ok {
			if _, provider := backend.(leadProviderAdmitter); provider {
				support.waitPickerListing(ctx, miss.harness, lister)
			} else {
				support.waitCompanionHarnessChoices(ctx, miss.harness, backend, lister)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	return run()
}

// A typed cache miss allows explicit requests to discover capabilities after
// leaving locks. The exported validator only returns it and remains cache-only.
type companionEffortMiss struct {
	error
	harness string
}

func (e *companionEffortMiss) Unwrap() error { return e.error }

// ValidateCompanionModelChoice is safe within a config transaction: cached
// capability reads and lead admission only, with no model discovery or config
// writes. Backend availability may cold-check its executable.
func (r *Runner) ValidateCompanionModelChoice(choice wsconfig.CompanionModelChoice) error {
	choice.Harness = wsconfig.DirectTierHarness(choice.Harness)
	if err := wsconfig.ValidateCompanionModelChoice(choice); err != nil {
		return badRequest("%v", err)
	}
	return r.validateCompanionChoiceFor(r.opts.Config, choice, true)
}

func (r *Runner) validateCompanionChoice(choice wsconfig.CompanionModelChoice, requireEffort bool) error {
	return r.validateCompanionChoiceFor(r.opts.Config, choice, requireEffort)
}

func (r *Runner) validateCompanionChoiceFor(cfg wsconfig.Options, choice wsconfig.CompanionModelChoice, requireEffort bool) error {
	if err := disabledHarnessError(cfg, choice.Harness); err != nil {
		return err
	}
	if why := r.companionHarnessGap(choice.Harness); why != "" {
		return badRequest("%s", why)
	}
	backend := r.opts.Backends[choice.Harness].Backend
	if admitter, ok := backend.(leadProviderAdmitter); ok {
		if err := admitter.admitLeadProvider(choice.Provider, choice.Model); err != nil {
			return badRequest("%v", err)
		}
	} else if choice.Provider != "" {
		return badRequest("this harness does not take a provider selection")
	}
	known, supported := r.companionEffortSupported(choice)
	if choice.Effort != "" {
		if !known && requireEffort {
			return &companionEffortMiss{error: badRequest("supported efforts unavailable; refresh this harness's model choices"), harness: choice.Harness}
		}
		if known && !supported {
			return badRequest("effort %q is not supported for %s/%s", choice.Effort, choice.Harness, choice.Model)
		}
	}
	return nil
}

func (r *Runner) companionEffortSupported(choice wsconfig.CompanionModelChoice) (bool, bool) {
	if choice.Effort == "" {
		return true, true
	}
	models, efforts, known := r.companionCachedChoices(choice.Harness)
	// A selected model can have learned capabilities even when a failed or
	// partial listing omits its row. Refresh exactly that provider/model.
	selected := ModelChoice{ID: choice.Model, Provider: choice.Provider}
	defaultProvider := r.opts.Backends[choice.Harness].capabilityDefaultProvider
	provider := choice.Provider
	if provider == "" {
		provider = defaultProvider
	}
	for _, model := range models {
		modelProvider := model.Provider
		if modelProvider == "" {
			modelProvider = defaultProvider
		}
		if model.ID == choice.Model && modelProvider == provider {
			selected = model
			break
		}
	}
	if refresh, ok := r.opts.Backends[choice.Harness].Backend.(interface {
		refreshModelEfforts([]ModelChoice) []ModelChoice
	}); ok {
		selected = refresh.refreshModelEfforts([]ModelChoice{selected})[0]
	}
	if selected.Thinking != nil && !*selected.Thinking {
		efforts, known = nil, true
	} else if selected.Efforts != nil {
		efforts, known = selected.Efforts, true
	}
	return known, choice.Effort == "" || slices.Contains(efforts, choice.Effort)
}

func (r *Runner) companionCachedChoices(harness string) ([]ModelChoice, []string, bool) {
	backend := r.opts.Backends[harness].Backend
	support := r.companionChoices.Load()
	if _, provider := backend.(leadProviderAdmitter); provider {
		// Match Support.listChoices: provider listings have their own revision
		// and generation. Generic listings and session reports cannot substitute
		// for this authority, even while its current listing is unavailable.
		if support == nil {
			return nil, nil, false
		}
		var revision uint64
		if source, ok := backend.(interface{ choiceRevision() uint64 }); ok {
			revision = source.choiceRevision()
		}
		support.pickerMu.Lock()
		entry, ok := support.pickerCache[harness]
		valid := ok && entry.revision == revision && entry.binaryGeneration == binaryGeneration.Load()
		support.pickerMu.Unlock()
		if valid {
			return entry.models, entry.efforts, entry.efforts != nil
		}
		return nil, nil, false
	}
	var reportedEfforts []string
	if src, ok := backend.(sessionChoiceLister); ok {
		models, efforts := src.sessionChoices()
		if len(models) != 0 {
			return models, efforts, efforts != nil
		}
		reportedEfforts = efforts
	}
	if support != nil {
		support.choicesMu.Lock()
		entry, ok := support.cache[harness]
		valid := ok && entry.slotContext == support.choiceContext(harness, backend) &&
			entry.revision == support.choiceRev[harness] && entry.binaryGeneration == binaryGeneration.Load()
		support.choicesMu.Unlock()
		if valid {
			// Effort-only reports are a fallback, not model-specific evidence.
			// The matching cached row still supplies its Efforts or Thinking.
			efforts := entry.efforts
			if reportedEfforts != nil {
				efforts = reportedEfforts
			}
			return entry.models, efforts, efforts != nil
		}
	}
	if reportedEfforts != nil {
		return nil, reportedEfforts, true
	}
	// Claude's vocabulary is static and performs no I/O.
	if b, ok := backend.(ClaudeBackend); ok {
		models, efforts, _ := b.Choices(context.Background())
		return models, efforts, true
	}
	return nil, nil, false
}

// prepareCompanionSettings validates before a mixed request changes independent
// session fields. Ordinary sessions retain their existing settings semantics.
func (c *conv) prepareCompanionSettings(model, effort *string, save func(string, *wsconfig.CompanionModelChoice) error) (func() error, error) {
	if save == nil || (model == nil && effort == nil) {
		if err := c.checkModelSetting(model); err != nil {
			return nil, err
		}
		return func() error { return c.setSettings(model, effort) }, nil
	}
	rec := c.record()
	choice := wsconfig.CompanionModelChoice{Harness: rec.Backend, Provider: rec.Provider, Model: rec.Model, Effort: rec.Effort}
	if model != nil {
		choice.Model = *model
	}
	if effort != nil {
		choice.Effort = *effort
	}
	if model != nil && choice.Model != rec.Model && effort == nil {
		if known, supported := c.r.companionEffortSupported(choice); known && !supported {
			choice.Effort = ""
		}
	}
	return c.prepareCompanionChoice(context.Background(), "", choice, save, true)
}

func (c *conv) prepareCompanionChoice(ctx context.Context, preset string, choice wsconfig.CompanionModelChoice, save func(string, *wsconfig.CompanionModelChoice) error, user bool) (func() error, error) {
	return c.prepareCompanionChoiceTarget(ctx, preset, choice, save, user, nil)
}

func (c *conv) prepareCompanionChoiceTarget(ctx context.Context, preset string, choice wsconfig.CompanionModelChoice, save func(string, *wsconfig.CompanionModelChoice) error, user bool, target *harnessTarget) (func() error, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	rec := c.record()
	if rec.CompanionRole != companionRoleWork || !rec.Lead || c.r.isChildRecord(rec) {
		return nil, badRequest("companion choice requires the active Brain")
	}
	if c.switchBusy(rec) {
		return nil, ErrConversationBusy
	}
	if c.isForeign() || rec.handedOff() {
		return nil, errHandedOff
	}
	if choice.Harness != rec.Backend && target == nil {
		// Syntax, target admission and permission denial precede discovery.
		if err := wsconfig.ValidateCompanionModelChoice(choice); err != nil {
			return nil, badRequest("%v", err)
		}
		var err error
		target, err = c.prepareHarnessTarget(ctx, HarnessSwitchSpec{Backend: choice.Harness, Model: choice.Model, Effort: choice.Effort, Provider: choice.Provider}, user, true)
		if err != nil {
			return nil, err
		}
	}
	if preset == "" {
		if err := c.r.ValidateCompanionModelChoice(choice); err != nil {
			return nil, err
		}
	} else if err := c.r.validateCompanionChoice(choice, false); err != nil {
		return nil, err
	}
	persist := func() error {
		if preset != "" {
			return save(preset, nil)
		}
		return save("", &choice)
	}
	if choice.Harness != rec.Backend {
		target.model, target.effort, target.provider = choice.Model, choice.Effort, choice.Provider
		target.commitChoice = persist
		return func() error { return c.switchHarnessTarget(target) }, nil
	}
	return func() error {
		dirtyModel, dirtyEffort := c.dirtyModel, c.dirtyEffort
		c.wmu.Lock()
		rec := c.record()
		target := rec
		target.Model, target.Effort, target.Provider = choice.Model, choice.Effort, choice.Provider
		target.Tier, target.TierBundle, target.TierBundleTier = "", "", ""
		err := c.writeRecord(target)
		wrote := err == nil
		if err == nil {
			err = persist()
		}
		if err != nil {
			if wrote {
				restoreErr := c.writeRecord(rec)
				c.recordDirty = restoreErr != nil
				err = errors.Join(err, restoreErr)
			}
			c.wmu.Unlock()
			return err
		}
		// Publish only after both durable writes succeed. GET state continues
		// to show the previous accepted selection while save is blocked.
		c.mu.Lock()
		c.rec.Model, c.rec.Effort, c.rec.Provider = target.Model, target.Effort, target.Provider
		c.rec.Tier, c.rec.TierBundle, c.rec.TierBundleTier = target.Tier, target.TierBundle, target.TierBundleTier
		c.syncStateLocked()
		c.mu.Unlock()
		c.recordDirty = false
		c.wmu.Unlock()
		c.dirtyModel = dirtyModel || rec.Model != choice.Model || rec.Provider != choice.Provider
		c.dirtyEffort = dirtyEffort || rec.Effort != choice.Effort
		if rec.Provider != choice.Provider {
			c.stopProcess("")
		}
		c.applySettings()
		c.changed(false)
		return nil
	}, nil
}

// companionChoiceRequest deliberately distinguishes absent and empty fields.
type companionChoiceRequest struct {
	Preset   *string `json:"preset"`
	Harness  *string `json:"harness"`
	Provider *string `json:"provider"`
	Model    *string `json:"model"`
	Effort   *string `json:"effort"`
}

func (r *Runner) setCompanionChoice(ctx context.Context, id string, req companionChoiceRequest, user bool) (State, error) {
	if r.IsChild(id) {
		return State{}, &requestError{status: http.StatusForbidden, msg: "child session settings are fixed at spawn"}
	}
	preset := ""
	var choice wsconfig.CompanionModelChoice
	if req.Preset != nil {
		if req.Harness != nil || req.Provider != nil || req.Model != nil || req.Effort != nil || *req.Preset == "" {
			return State{}, badRequest("choose either preset or harness/model/effort")
		}
		if wsconfig.IsCompanionWorkMarker(*req.Preset) || !companionTierValue.MatchString(*req.Preset) {
			return State{}, badRequest("invalid companion preset")
		}
		preset = wsconfig.DirectTierToken(*req.Preset)
	} else {
		if req.Harness == nil || req.Model == nil {
			return State{}, badRequest("harness and model are required")
		}
		choice.Harness, choice.Model = wsconfig.DirectTierHarness(*req.Harness), *req.Model
		if req.Provider != nil {
			choice.Provider = *req.Provider
		}
		if req.Effort != nil {
			choice.Effort = *req.Effort
		}
	}
	return r.companionChoiceAct(ctx, id, true, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
		if save == nil {
			return badRequest("companion choice requires the active Brain runtime")
		}
		if preset != "" {
			cfg := r.opts.Config
			cfg.RepoRoot, cfg.ProjectRoot = "", ""
			res := r.ResolveCompanionTier(cfg, preset, "medium")
			if !res.Available || res.FallbackReason != "" {
				return badRequest("unavailable companion preset %q", preset)
			}
			choice = wsconfig.CompanionModelChoice{Harness: res.Harness, Model: res.Model, Effort: res.Effort, Provider: res.Provider}
		}
		commit, err := c.prepareCompanionChoice(ctx, preset, choice, save, user)
		if err != nil {
			return err
		}
		return commit()
	})
}

// checkCompanionPermission preflights mixed Brain requests before the choice
// commit. Ordinary requests continue through the existing setters unchanged.
func (c *conv) checkCompanionPermission(body settingsRequest, level PermissionLevel, strategy ApprovalStrategy, ack, common, user bool) error {
	rec := c.record()
	if common {
		if strategy == ApprovalStrategyNativeAuto {
			// A Brain is never a plain hosted lead. Reuse the setter's
			// pre-mutation refusal so mixed requests retain its status/order.
			return c.setPermissionSelection(level, strategy, user, ack)
		}
		if !c.r.supportsLeadPermission(rec.Backend, level) {
			return badRequest("permission_level %q is not supported on %s", level, rec.Backend)
		}
		current, _, err := c.r.leadPermission(rec, c.dir)
		if err != nil {
			return err
		}
		return authorizePermission(current, level, user, ack)
	}
	if body.PermissionMode == nil {
		return nil
	}
	mode := *body.PermissionMode
	if admitter, ok := c.r.opts.Backends[rec.Backend].Backend.(nativeModeAdmitter); ok {
		if err := admitter.admitNativeMode(rec, mode, user); err != nil {
			return err
		}
	}
	if c.r.supportsLeadPermission(rec.Backend, PermissionReadOnly) {
		current, source, err := c.r.leadPermission(rec, c.dir)
		if err != nil {
			return err
		}
		next := c.r.permissionPolicy(rec.Backend).legacyLevelForRole(mode, rec.CompanionRole)
		if next == "" {
			return badRequest("native permission mode has no common intent mapping")
		}
		if source == "explicit" && next != current {
			return authorizePermission(current, next, user, false)
		}
	}
	return nil
}

// decodeCompanionChoice requires exact, unique string fields. This endpoint
// cannot accept ambiguous JSON that different clients interpret differently.
func decodeCompanionChoice(w http.ResponseWriter, req *http.Request, out *companionChoiceRequest) bool {
	var raw json.RawMessage
	if !decode(w, req, &raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		http.Error(w, "request requires a JSON object", http.StatusBadRequest)
		return false
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			http.Error(w, "duplicate or invalid choice field", http.StatusBadRequest)
			return false
		}
		seen[key] = true
		var value any
		if err := dec.Decode(&value); err != nil {
			http.Error(w, "invalid choice field", http.StatusBadRequest)
			return false
		}
		str, ok := value.(string)
		if !ok {
			http.Error(w, "choice fields must be strings", http.StatusBadRequest)
			return false
		}
		switch key {
		case "preset":
			out.Preset = &str
		case "harness":
			out.Harness = &str
		case "provider":
			out.Provider = &str
		case "model":
			out.Model = &str
		case "effort":
			out.Effort = &str
		default:
			http.Error(w, "unknown choice field: "+key, http.StatusBadRequest)
			return false
		}
	}
	return true
}
