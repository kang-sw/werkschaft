package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// MiniResolvedTier is the canonical small-tier resolution, never a support
// fallback. A resolver must report unavailable/unconfigured harnesses as errors.
type MiniResolvedTier struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// MiniTierResolver resolves "small" using explicitHarness, else leadHarness,
// with the owning lead's scoped config. It must read resident config and cached
// availability only: State is a zero-file-operation metadata query.
type MiniTierResolver func(ctx context.Context, explicitHarness, leadHarness, leadSessionKey string) (MiniResolvedTier, error)

// MiniUnavailableError is an actionable refusal, without silently substituting
// a different harness. HTTP/MCP adapters can serialize its fields directly.
type MiniUnavailableError struct {
	Code    string `json:"code"`
	Harness string `json:"harness"`
	Message string `json:"message"`
	Cause   error  `json:"-"`
}

func (e *MiniUnavailableError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return e.Message
}

func (e *MiniUnavailableError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// MiniState contains only public session metadata; it never exposes a WSKey.
type MiniState struct {
	LeadReplyID      string                `json:"lead_reply_id"`
	MiniReplyID      string                `json:"mini_reply_id,omitempty"`
	Active           bool                  `json:"active"`
	Running          bool                  `json:"running"`
	ExplicitHarness  string                `json:"explicit_harness,omitempty"`
	ExplicitProvider string                `json:"explicit_provider,omitempty"`
	ExplicitModel    string                `json:"explicit_model,omitempty"`
	ExplicitEffort   string                `json:"explicit_effort,omitempty"`
	Resolved         MiniResolvedTier      `json:"resolved"`
	Unavailable      *MiniUnavailableError `json:"unavailable,omitempty"`
}

type miniEntry struct {
	mu          sync.Mutex
	rec         wsmeta.MiniAssistantRecord
	saved       wsmeta.MiniAssistantRecord
	recoveryErr error
	closing     int
	railClosing bool
}

// MiniManager owns type 2 mini metadata in memory, seeded once at startup.
// Only map lookup takes mu; runner/resolver/SQLite work holds the owning lead's
// entry lock, so unrelated leads can make progress independently.
type MiniManager struct {
	runner  *Runner
	store   *wsmeta.Store
	resolve MiniTierResolver
	mu      sync.Mutex
	leads   map[string]*miniEntry
}

func NewMiniManager(runner *Runner, store *wsmeta.Store, resolver MiniTierResolver) *MiniManager {
	return &MiniManager{runner: runner, store: store, resolve: resolver, leads: map[string]*miniEntry{}}
}

func (m *MiniManager) entry(id string) *miniEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.leads[id]
	if e == nil {
		e = &miniEntry{rec: wsmeta.MiniAssistantRecord{LeadReplyID: id}}
		m.leads[id] = e
	}
	return e
}

// LoadFromSnapshot runs after Runner.SetMeta and Runner.Start, before adapters
// admit requests. A record whose state-table write was interrupted is recovered
// by its trusted MiniOwnerReplyID. Bad mappings remain refusals, never adopted
// or overwritten; errors identify those entries while other leads stay usable.
// Recovery itself performs no writes; Ensure persists any recovered mapping.
func (m *MiniManager) LoadFromSnapshot(snap *wsmeta.Snapshot) error {
	if snap != nil {
		for lead, rec := range snap.MiniAssistants {
			e := m.entry(lead)
			e.mu.Lock()
			e.rec, e.saved = rec, rec
			if rec.LeadReplyID != lead {
				e.recoveryErr = badRequest("mini-assistant state has a mismatched lead")
			}
			e.mu.Unlock()
		}
	}
	for _, rec := range m.runner.CompanionSessions(CompanionRoleMiniAssistant) {
		if rec.MiniOwnerReplyID == "" {
			continue
		}
		e := m.entry(rec.MiniOwnerReplyID)
		e.mu.Lock()
		if e.rec.MiniReplyID == "" {
			e.rec.MiniReplyID = rec.ReplyID
		} else if e.rec.MiniReplyID != rec.ReplyID {
			e.recoveryErr = badRequest("multiple mini-assistants claim lead %s", rec.MiniOwnerReplyID)
		}
		e.mu.Unlock()
	}
	m.mu.Lock()
	entries := make([]*miniEntry, 0, len(m.leads))
	for _, e := range m.leads {
		entries = append(entries, e)
	}
	m.mu.Unlock()
	var errs []error
	for _, e := range entries {
		e.mu.Lock()
		_, err := m.validate(e, false)
		if err != nil {
			errs = append(errs, fmt.Errorf("mini-assistant %s: %w", e.rec.LeadReplyID, err))
		}
		e.mu.Unlock()
	}
	return errors.Join(errs...)
}

func (m *MiniManager) lead(id string, allowClosed bool) (Record, error) {
	rec, ok := m.runner.memoryRecordOf(id)
	if !ok {
		return Record{}, errUnknown
	}
	if !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
		return Record{}, badRequest("mini-assistant owner must be an ordinary lead")
	}
	if !allowClosed && (rec.ClosedAt != "" || rec.handedOff()) {
		return Record{}, endedError(rec)
	}
	return rec, nil
}

func (m *MiniManager) validate(e *miniEntry, allowClosedLead bool) (Record, error) {
	lead, err := m.lead(e.rec.LeadReplyID, allowClosedLead)
	if err != nil {
		return Record{}, err
	}
	if !allowClosedLead && e.closing > 0 {
		return Record{}, errClosed
	}
	if e.recoveryErr != nil {
		return Record{}, e.recoveryErr
	}
	if e.rec.MiniReplyID != "" {
		if err := m.VerifyMiniOwnership(lead.ReplyID, e.rec.MiniReplyID); err != nil {
			return Record{}, err
		}
	}
	return lead, nil
}

func (m *MiniManager) resolved(ctx context.Context, lead Record, rec wsmeta.MiniAssistantRecord) (MiniResolvedTier, error) {
	if err := ctx.Err(); err != nil {
		return MiniResolvedTier{}, err
	}
	harness := rec.ExplicitHarness
	if harness == "" {
		harness = lead.Backend
	}
	unavailable := func(message string) (MiniResolvedTier, error) {
		return MiniResolvedTier{}, &MiniUnavailableError{Code: "mini_harness_unavailable", Harness: harness, Message: message}
	}
	if m.resolve == nil {
		return unavailable("small-tier resolver is not configured")
	}
	tier, err := m.resolve(ctx, rec.ExplicitHarness, lead.Backend, lead.WSKey)
	if err != nil {
		if ctx.Err() != nil {
			return MiniResolvedTier{}, ctx.Err()
		}
		var detail *MiniUnavailableError
		if errors.As(err, &detail) {
			cp := *detail
			if cp.Harness == "" {
				cp.Harness = harness
			}
			return MiniResolvedTier{}, &cp
		}
		return unavailable(err.Error())
	}
	if tier.Harness == "" || IsRetiredDirectTierHarness(tier.Harness) {
		return unavailable("small tier did not resolve to an available harness")
	}
	// Availability is the resolver's cached verdict. The companion admission
	// helper probes executables, so it belongs only on mutating launch paths.
	reg, ok := m.runner.opts.Backends[tier.Harness]
	if !ok || reg.Backend == nil || LeadProfileFor(tier.Harness, m.runner.opts.Backends) == "" {
		return unavailable("resolved harness cannot host a lead session")
	}
	if rec.ExplicitHarness != "" {
		if rec.ExplicitProvider != "" {
			tier.Provider = rec.ExplicitProvider
		}
		if rec.ExplicitModel != "" {
			tier.Model = rec.ExplicitModel
		}
		if rec.ExplicitEffort != "" {
			tier.Effort = rec.ExplicitEffort
		}
	}
	return tier, nil
}

func (m *MiniManager) state(ctx context.Context, e *miniEntry, lead Record) (MiniState, error) {
	rec := e.rec
	st := MiniState{LeadReplyID: rec.LeadReplyID, MiniReplyID: rec.MiniReplyID, ExplicitHarness: rec.ExplicitHarness, ExplicitProvider: rec.ExplicitProvider, ExplicitModel: rec.ExplicitModel, ExplicitEffort: rec.ExplicitEffort}
	if rec.MiniReplyID != "" {
		if meta, ok := m.runner.SessionMeta(rec.MiniReplyID); ok {
			st.Active, st.Running = meta.Active, meta.HasProcess
		}
	}
	tier, err := m.resolved(ctx, lead, rec)
	if err != nil {
		var detail *MiniUnavailableError
		if errors.As(err, &detail) {
			st.Unavailable = detail
			return st, nil
		}
		return st, err
	}
	st.Resolved = tier
	return st, nil
}

// State validates ownership and reports cached metadata; it never creates a
// session, probes a CLI, reads a transcript or touches SQLite.
func (m *MiniManager) State(ctx context.Context, leadReplyID string) (MiniState, error) {
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	lead, err := m.validate(e, false)
	if err != nil {
		return MiniState{}, err
	}
	return m.state(ctx, e, lead)
}

func miniSpec(t MiniResolvedTier) HarnessSwitchSpec {
	return HarnessSwitchSpec{Backend: t.Harness, Provider: t.Provider, Model: t.Model, Effort: t.Effort}
}

func (m *MiniManager) save(ctx context.Context, e *miniEntry) error {
	if m.store == nil {
		return errors.New("mini-assistant metadata store is not configured")
	}
	next := e.rec
	next.UpdatedAt = e.saved.UpdatedAt
	if next == e.saved {
		return nil
	}
	next.UpdatedAt = m.runner.opts.Now().UnixMilli()
	if err := m.store.PutMiniAssistant(ctx, next); err != nil {
		return err
	}
	e.rec, e.saved = next, next
	return nil
}

func miniSystemPrompt(leadReplyID string) string {
	return "You are the read-only lookup and digest assistant for your owning lead. Answer quick context lookups concisely. Never attempt mutating actions or send mail for a lookup. Only when the user explicitly requests sending a digest or summary to the lead, use mailbox.send with the sole recipient id:" + leadReplyID + ". Report confirmation only after it succeeds. Never message other recipients. Prefer compact <ws:view> blocks—<v:article>, <v:beat>, <v:card>, <v:kv>, <v:callout>, <v:compare>, <v:mermaid>, <v:chart>, or <v:deep>—for structured explanations, summaries, status breakdowns, diagrams, and charts (Vega-Lite JSON, inline data.values only) in the Ctrl+Space modal pane; keep brief 1–2 line answers plain text. Start <ws:view> at column 0 outside code fences, use no <script> or <iframe>, keep layouts readable, and call ws/convention.read(name: \"ws-view\") for full tag/state syntax."
}

func (r *Runner) refreshMiniPrompt(ctx context.Context, id, prompt string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := r.act(id, func(c *conv) error {
		rec := c.record()
		if rec.CompanionRole != CompanionRoleMiniAssistant || !rec.Lead || rec.Parent != nil {
			return badRequest("session is not a mini-assistant")
		}
		if rec.CompanionSystemPrompt == prompt {
			return nil
		}
		return c.update(func(rec *Record) { rec.CompanionSystemPrompt = prompt })
	})
	return err
}

func (m *MiniManager) ensure(ctx context.Context, e *miniEntry) (Record, error) {
	lead, err := m.validate(e, false)
	if err != nil {
		return Record{}, err
	}
	tier, err := m.resolved(ctx, lead, e.rec)
	if err != nil {
		return Record{}, err
	}
	if m.store == nil {
		return Record{}, errors.New("mini-assistant metadata store is not configured")
	}
	if e.rec.MiniReplyID == "" {
		st, err := m.runner.CreateLead(tier.Harness, lead.workDir(), LeadOptions{miniCwd: lead.workDir(), CompanionRole: CompanionRoleMiniAssistant, MiniOwnerReplyID: lead.ReplyID, CompanionSystemPrompt: miniSystemPrompt(lead.ReplyID), Provider: tier.Provider, Model: tier.Model, Effort: tier.Effort})
		if err != nil {
			return Record{}, err
		}
		// Retain identity even if the mapping write fails: retry must reuse it.
		// Startup recovers the same identity from its trusted owner field.
		e.rec.MiniReplyID = st.ID
	} else {
		if _, err := m.runner.SwitchMiniBackend(ctx, e.rec.MiniReplyID, miniSpec(tier)); err != nil {
			return Record{}, err
		}
	}
	if err := m.runner.refreshMiniPrompt(ctx, e.rec.MiniReplyID, miniSystemPrompt(lead.ReplyID)); err != nil {
		return Record{}, err
	}
	if err := m.save(ctx, e); err != nil {
		return Record{}, err
	}
	if err := m.VerifyMiniOwnership(lead.ReplyID, e.rec.MiniReplyID); err != nil {
		return Record{}, err
	}
	return lead, nil
}

func (m *MiniManager) Ensure(ctx context.Context, leadReplyID string) (MiniState, error) {
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	lead, err := m.ensure(ctx, e)
	if err != nil {
		return MiniState{}, err
	}
	return m.state(ctx, e, lead)
}

// Send uses the ordinary hosted user-turn admission, ring, index and stream.
func (m *MiniManager) Send(ctx context.Context, leadReplyID, prompt string) (MiniState, error) {
	if strings.TrimSpace(prompt) == "" {
		return MiniState{}, badRequest("text is empty")
	}
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	lead, err := m.ensure(ctx, e)
	if err != nil {
		return MiniState{}, err
	}
	if err := ctx.Err(); err != nil {
		return MiniState{}, err
	}
	if _, err := m.runner.Send(e.rec.MiniReplyID, prompt); err != nil {
		return MiniState{}, err
	}
	return m.state(ctx, e, lead)
}

func (m *MiniManager) Stop(ctx context.Context, leadReplyID string) error {
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := m.validate(e, false); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.rec.MiniReplyID == "" {
		return nil
	}
	_, err := m.runner.Stop(e.rec.MiniReplyID)
	return err
}

// SetHarness validates before committing. Empty clears explicit overrides.
func (m *MiniManager) SetHarness(ctx context.Context, leadReplyID, harness, provider, model, effort string) (MiniState, error) {
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	lead, err := m.validate(e, false)
	if err != nil {
		return MiniState{}, err
	}
	next := e.rec
	next.ExplicitHarness = wsconfig.DirectTierHarness(strings.TrimSpace(harness))
	next.ExplicitProvider, next.ExplicitModel, next.ExplicitEffort = provider, model, effort
	if next.ExplicitHarness == "" {
		next.ExplicitProvider, next.ExplicitModel, next.ExplicitEffort = "", "", ""
	}
	if next.ExplicitHarness != "" {
		if err := m.runner.checkExplicitHarness(next.ExplicitHarness); err != nil {
			return MiniState{}, err
		}
	} else if err := m.runner.checkStoredHarness(lead.Backend); err != nil {
		return MiniState{}, err
	}
	tier, err := m.resolved(ctx, lead, next)
	if err != nil {
		return MiniState{}, err
	}
	if _, err := m.runner.miniTarget(lead, miniSpec(tier)); err != nil {
		return MiniState{}, err
	}
	prev := e.rec
	e.rec = next
	if err := m.save(ctx, e); err != nil {
		e.rec = prev
		return MiniState{}, err
	}
	if next.MiniReplyID != "" {
		if _, err := m.runner.SwitchMiniBackend(ctx, next.MiniReplyID, miniSpec(tier)); err != nil {
			return MiniState{}, err
		}
	}
	return m.state(ctx, e, lead)
}

// CloseForLead accepts a closed owner so owner teardown can close its mini.
// A foreign mapping is refused before closing, including on cleanup retries.
func (m *MiniManager) CloseForLead(ctx context.Context, leadReplyID string) error {
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	return m.closeForLeadLocked(ctx, e, leadReplyID)
}

// beginOwnerClose closes any owned mini and fences new mini admission until the
// returned release runs after the owner close finishes or aborts.
func (m *MiniManager) beginOwnerClose(ctx context.Context, leadReplyID string) (func(), error) {
	e := m.entry(leadReplyID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := m.closeForLeadLocked(ctx, e, leadReplyID); err != nil {
		return nil, err
	}
	e.closing++
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Lock()
			if e.closing > 0 {
				e.closing--
			}
			e.mu.Unlock()
		})
	}, nil
}

func (m *MiniManager) closeForLeadLocked(ctx context.Context, e *miniEntry, leadReplyID string) error {
	// A rail close already owns the mini teardown while holding resumeMu and
	// later takes e.mu in finish. Refuse legacy teardown here, under e.mu,
	// before it can wait on resumeMu and invert the lock order.
	if e.railClosing {
		return errMiniRailCloseInProgress
	}
	if _, err := m.lead(leadReplyID, true); err != nil {
		return err
	}
	if e.recoveryErr != nil {
		return e.recoveryErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.store == nil {
		return errors.New("mini-assistant metadata store is not configured")
	}
	if e.rec.MiniReplyID != "" {
		rec, ok := m.runner.memoryRecordOf(e.rec.MiniReplyID)
		if !ok {
			return errUnknown
		}
		if err := miniOwnedRecord(leadReplyID, rec); err != nil {
			return err
		}
		if rec.ClosedAt == "" {
			if _, err := m.runner.CloseConversation(e.rec.MiniReplyID); err != nil {
				return err
			}
		}
	}
	if err := m.store.DeleteMiniAssistant(ctx, leadReplyID); err != nil {
		return err
	}
	e.rec = wsmeta.MiniAssistantRecord{LeadReplyID: leadReplyID}
	e.saved = e.rec
	return nil
}

// IsMiniSession and MiniOwnerOf are metadata-only privacy guards. Closed minis
// remain private; pruning removes the runner record entirely.
func (m *MiniManager) IsMiniSession(idOrReplyID string) bool {
	rec, ok := m.runner.memoryRecordOf(strings.TrimPrefix(idOrReplyID, "id:"))
	return ok && rec.CompanionRole == CompanionRoleMiniAssistant
}
func (m *MiniManager) MiniOwnerOf(idOrReplyID string) (string, bool) {
	rec, ok := m.runner.memoryRecordOf(strings.TrimPrefix(idOrReplyID, "id:"))
	if !ok || rec.CompanionRole != CompanionRoleMiniAssistant || rec.MiniOwnerReplyID == "" {
		return "", false
	}
	return rec.MiniOwnerReplyID, true
}
func miniOwnedRecord(leadReplyID string, rec Record) error {
	if !rec.Lead || rec.Parent != nil || rec.CompanionRole != CompanionRoleMiniAssistant || rec.MiniOwnerReplyID != leadReplyID {
		return badRequest("mini-assistant ownership mismatch")
	}
	return nil
}
func (m *MiniManager) VerifyMiniOwnership(leadReplyID, miniReplyID string) error {
	if _, err := m.lead(leadReplyID, false); err != nil {
		return err
	}
	rec, ok := m.runner.memoryRecordOf(miniReplyID)
	if !ok {
		return errUnknown
	}
	if err := miniOwnedRecord(leadReplyID, rec); err != nil {
		return err
	}
	if rec.ClosedAt != "" || rec.handedOff() {
		return endedError(rec)
	}
	return nil
}
