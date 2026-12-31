package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// Core ws/prepare constants governing response budgets, client cap headroom,
// deterministic fallback bounds, and Phase 2 read-time memory limits.
const (
	// PrepareResponseByteCap caps the total JSON-encoded ws/prepare reply body
	// safely below ~10 KB host MCP tool-result truncation.
	PrepareResponseByteCap = 8192
	// PreparePartChunkByteCap caps any single rendered rule part or chunk so it
	// always fits inside PrepareResponseByteCap with room for the envelope and
	// schemas.
	PreparePartChunkByteCap = 5120
	// PrepareClientCapHeadroom reserves budget for deterministic-exhausted
	// fallback synthesis, ledger persistence, JSON serialization, and transport
	// overhead before a backend's hard client MCP tool-call cutoff.
	PrepareClientCapHeadroom = 10 * time.Second
	// PrepareFallbackMaxTools bounds the conservative tool subset unlocked in
	// deterministic ALLOW fallback mode.
	PrepareFallbackMaxTools = 8

	// Phase 2 read-time memory caps (matching wsnote ambient bounds & wsrationale ceiling).
	PrepareNoteByteCapLead     = 6144
	PrepareNoteByteCapWorker   = 4096
	PrepareRationaleMaxQueries = 2
	PrepareRationaleMaxThreads = 6
	PrepareRationaleByteCap    = 4096
	PrepareRationaleSubTimeout = 8 * time.Second

	PrepareModeOff     = "off"
	PrepareModeShadow  = "shadow"
	PrepareModeWarn    = "warn"
	PrepareModeEnforce = "enforce"

	PrepareIntentAllow    = "ALLOW"
	PrepareIntentBlock    = "BLOCK"
	PrepareIntentRedirect = "REDIRECT"

	PrepareFallbackNone      = "none"
	PrepareFallbackNoPool    = "deterministic-no-pool"
	PrepareFallbackExhausted = "deterministic-exhausted"
)

// ToolEligibility describes a tool under current session capabilities.
// Unlocks can never grant eligibility. A tool blocked inside do is only
// DirectOnly when policy explicitly requires a top-level call.
type ToolEligibility struct {
	Eligible     bool
	DirectOnly   bool
	InnerAllowed bool
	Reason       string
}

// prepareBaseline identifies tools usable without an unlock, subject to
// eligibility. A child with lead scope still uses its connection authority.
func prepareBaseline(name string, topLevelLead, readOnly bool) bool {
	if name == prepareTool || name == "do" || name == "fs.pipe" {
		return true
	}
	return !topLevelLead && (isFSReadTool(name) || !readOnly && isFSWriteTool(name))
}

// PrepareLedger is the server-owned per-session prepare state persisted in the
// nullable sessions.db prepare_state column (T0 additive, schema version 1).
// Scripts cannot write it directly.
type PrepareLedger struct {
	Epoch             int64             `json:"epoch"`
	UpdatedAt         string            `json:"updated_at"`
	UnlockedTools     []string          `json:"unlocked_tools"`
	DeliveredSections map[string]string `json:"delivered_sections"`
	DeliveredSchemas  map[string]string `json:"delivered_schemas"`
	DeliveredNotes    map[string]string `json:"delivered_notes,omitempty"`
	PendingRuleIDs    []string          `json:"pending_rule_ids,omitempty"`
	PendingTools      []string          `json:"pending_tools,omitempty"`
	// LastResetToken records the last compaction restore identity that advanced
	// Epoch so repeated send retries of the same compaction handoff are idempotent.
	LastResetToken string `json:"last_reset_token,omitempty"`
	// Epoch advances in every mode. Only an enforce mint or reset ends grace.
	EnforceConfirmed bool `json:"enforce_confirmed,omitempty"`
}

func newPrepareLedger(epoch int64, now string) PrepareLedger {
	return PrepareLedger{
		Epoch:             epoch,
		UpdatedAt:         now,
		UnlockedTools:     []string{},
		DeliveredSections: map[string]string{},
		DeliveredSchemas:  map[string]string{},
		DeliveredNotes:    map[string]string{},
	}
}

func (l *PrepareLedger) ensureInitialized() {
	if l.UnlockedTools == nil {
		l.UnlockedTools = []string{}
	}
	if l.DeliveredSections == nil {
		l.DeliveredSections = map[string]string{}
	}
	if l.DeliveredSchemas == nil {
		l.DeliveredSchemas = map[string]string{}
	}
	if l.DeliveredNotes == nil {
		l.DeliveredNotes = map[string]string{}
	}
}

// ClearDelivered clears delivery dedup and pending queues for force_redeliver
// without bumping Epoch, clearing UnlockedTools, or resetting runner history.
func (l *PrepareLedger) ClearDelivered() {
	l.DeliveredSections = map[string]string{}
	l.DeliveredSchemas = map[string]string{}
	l.DeliveredNotes = map[string]string{}
	l.PendingRuleIDs = nil
	l.PendingTools = nil
}

// Clone returns a deep copy safe for independent mutation.
func (l PrepareLedger) Clone() PrepareLedger {
	cp := PrepareLedger{
		Epoch:             l.Epoch,
		UpdatedAt:         l.UpdatedAt,
		UnlockedTools:     slices.Clone(l.UnlockedTools),
		DeliveredSections: make(map[string]string, len(l.DeliveredSections)),
		DeliveredSchemas:  make(map[string]string, len(l.DeliveredSchemas)),
		DeliveredNotes:    make(map[string]string, len(l.DeliveredNotes)),
		PendingRuleIDs:    slices.Clone(l.PendingRuleIDs),
		PendingTools:      slices.Clone(l.PendingTools),
		LastResetToken:    l.LastResetToken,
		EnforceConfirmed:  l.EnforceConfirmed,
	}
	for k, v := range l.DeliveredSections {
		cp.DeliveredSections[k] = v
	}
	for k, v := range l.DeliveredSchemas {
		cp.DeliveredSchemas[k] = v
	}
	for k, v := range l.DeliveredNotes {
		cp.DeliveredNotes[k] = v
	}
	cp.ensureInitialized()
	return cp
}

// PrepareRationaleQuery is one bounded rationale lookup requested by the Selector.
type PrepareRationaleQuery struct {
	Query   string   `json:"query,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	Site    string   `json:"site,omitempty"`
	Pickaxe string   `json:"pickaxe,omitempty"`
}

// PrepareSelectorOutput is the strict structured JSON output contract produced
// by the small-model Selector and consumed by the Go Verbatim Injector.
type PrepareSelectorOutput struct {
	IntentStatus     string                  `json:"intent_status"`
	FlowOverview     string                  `json:"flow_overview,omitempty"`
	CurrentStep      string                  `json:"current_step,omitempty"`
	RuleIDs          []string                `json:"rule_ids"`
	StepBundleIDs    []string                `json:"step_bundle_ids,omitempty"`
	UnlockTools      []string                `json:"unlock_tools"`
	NoteKeys         []string                `json:"note_keys,omitempty"`
	RationaleQueries []PrepareRationaleQuery `json:"rationale_queries,omitempty"`
	SituationalNote  string                  `json:"situational_note"`
}

// PrepareRuleVerbatim is one post-pipeline rendered verbatim rule part or chunk.
type PrepareRuleVerbatim struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// PrepareSchemaVerbatim pairs an unlocked tool name with its verbatim TypeScript signature.
type PrepareSchemaVerbatim struct {
	Tool string `json:"tool"`
	DTS  string `json:"dts"`
}

// PrepareNoteItem is one authorized visible note returned by ws/prepare (Phase 2).
type PrepareNoteItem struct {
	Key   string `json:"key"`
	Layer string `json:"layer"`
	Value string `json:"value"`
}

// PrepareRationaleItem is one compact commit/ticket rationale summary (Phase 2).
type PrepareRationaleItem struct {
	Commit  string `json:"commit"`
	Summary string `json:"summary"`
}

// PrepareResponse is the caller-facing wire response of direct Tier-0 ws/prepare.
type PrepareResponse struct {
	IntentStatus        string                  `json:"intent_status"`
	UnlockedTools       []string                `json:"unlocked_tools"`
	ActiveUnlockedTools []string                `json:"active_unlocked_tools"`
	FlowOverview        string                  `json:"flow_overview,omitempty"`
	SituationalNote     string                  `json:"situational_note"`
	RulesVerbatim       []PrepareRuleVerbatim   `json:"rules_verbatim"`
	SchemasVerbatim     []PrepareSchemaVerbatim `json:"schemas_verbatim"`
	DeferredRuleIDs     []string                `json:"deferred_rule_ids,omitempty"`
	DeferredTools       []string                `json:"deferred_tools,omitempty"`
	Truncated           bool                    `json:"truncated,omitempty"`
	Notes               []PrepareNoteItem       `json:"notes"`
	Rationale           []PrepareRationaleItem  `json:"rationale,omitempty"`
	Epoch               int64                   `json:"epoch"`
	FallbackMode        string                  `json:"fallback_mode,omitempty"`
	PayloadPath         string                  `json:"payload_path,omitempty"`
	PayloadBytes        int                     `json:"payload_bytes,omitempty"`
	PayloadLines        int                     `json:"payload_lines,omitempty"`
	PayloadSections     []string                `json:"payload_sections,omitempty"`
}

// PreparePart is one addressable post-pipeline rendered manual/playbook part or chunk.
type PreparePart struct {
	ID       string
	ParentID string
	Text     string
	Hash     string
	ByteLen  int
}

// PrepareToolEntry is one mode-authorized tool and its verbatim TS declaration.
type PrepareToolEntry struct {
	Name string
	DTS  string
	Hash string
}

// PrepareNoteIndexEntry is one authorized, visible note available for Phase 2 selection.
type PrepareNoteIndexEntry struct {
	Key             string
	Layer           string
	Priority        int
	Summary         string
	Value           string
	Hash            string
	ExposeToWorkers bool
	WrittenAt       string
}

// PrepareStepBundle maps a workflow step bundle ID to rendered rule parts and tools.
type PrepareStepBundle struct {
	ID           string
	Description  string
	RuleIDs      []string
	UnlockTools  []string
	FlowOverview string
}

// PrepareKeywordRule maps operational keywords/phrases to candidate rules/bundles/tools,
// or (for a narrow shipped-workflow prohibited-action subset) to a deterministic BLOCK.
type PrepareKeywordRule struct {
	ID            string
	Keywords      []string
	Phrases       []string
	RuleIDs       []string
	StepBundleIDs []string
	UnlockTools   []string
	Block         bool
	BlockReason   string
}

// PreparePalette is the calling session's dynamically scoped universe of
// selectable rule parts, step bundles, tools, and authorized visible notes.
type PreparePalette struct {
	Mode         string
	IsLead       bool
	Authority    string
	Parts        map[string]PreparePart
	PartOrder    []string
	ParentChunks map[string][]string
	Bundles      map[string]PrepareStepBundle
	BundleOrder  []string
	Tools        map[string]PrepareToolEntry
	ToolOrder    []string
	Notes        []PrepareNoteIndexEntry
}

// PrepareAttemptRequest carries one Selector attempt into PrepareAttemptExecutor.
type PrepareAttemptRequest struct {
	SessionKey   string
	Epoch        int64
	Candidate    PrepareCandidate
	Lane         string // the pool lane this call holds; see PrepareRunner
	SystemPrompt string
	Prompt       string
	Schema       json.RawMessage
	Remaining    time.Duration
	MarkStarted  func()
}

// PrepareAttemptExecutor runs one Selector model attempt. Production routes it
// through Server.ephemeralPool; tests may inject a deterministic executor.
type PrepareAttemptExecutor func(ctx context.Context, req PrepareAttemptRequest) (string, error)

func prepareContentHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
