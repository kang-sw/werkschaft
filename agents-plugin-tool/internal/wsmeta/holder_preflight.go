package wsmeta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// VisitHolderRecords streams the authoritative agent records of dashboard
// directory dir to visit. It never opens the metadata store writable, applies
// schema, copies files, or creates sidecars or locks. When the metadata store
// exists its durable agent records are authoritative; when its import marker
// completed, its common agent records (snapshots with deltas and holder
// cursors applied) are authoritative and frozen legacy files are ignored.
// When the database is absent or the import marker is incomplete, legacy
// sessions/*/agent.json records are included, except where an authoritative
// durable record for the same reply-id exists. Any unreadable, incomplete,
// malformed, future-schema or unstable input fails closed without echoing
// record contents (which hold session credentials) in the error.
func VisitHolderRecords(ctx context.Context, dir string, visit func(replyID string, raw json.RawMessage) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if dir == "" {
		return fmt.Errorf("wsmeta: holder records: empty dashboard directory")
	}
	if visit == nil {
		return fmt.Errorf("wsmeta: holder records: nil visitor")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records: resolve directory: %w", err)
	}
	info, err := wsstate.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: not a directory", dir)
	}
	dbPath := filepath.Join(abs, DBName)
	dbStamp, err := statHolderRegular(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if !dbStamp.exists {
		present, err := holderSidecarPresent(dbPath)
		if err != nil {
			return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
		}
		if present {
			return fmt.Errorf("wsmeta: holder records in %s are uncertain: database sidecar exists without a database", dir)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return visitHolderIterator(ctx, &holderLegacyIter{dir: abs}, visit)
	}
	return visitHolderSQLite(ctx, abs, dbPath, visit)
}

type holderRecordIter interface {
	next(ctx context.Context) (replyID string, raw json.RawMessage, ok bool, err error)
}

func visitHolderIterator(ctx context.Context, iter holderRecordIter, visit func(string, json.RawMessage) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, raw, ok, err := iter.next(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if err := visit(id, raw); err != nil {
			return err
		}
	}
}

// mergeHolderIters streams two reply-id ordered sources. The durable source
// wins when both name the same reply-id; the other record is consumed without
// being visited.
func mergeHolderIters(ctx context.Context, visit func(string, json.RawMessage) error, durable, other holderRecordIter) error {
	var (
		dID, oID   string
		dRaw, oRaw json.RawMessage
		dOK, oOK   bool
		err        error
	)
	if dID, dRaw, dOK, err = durable.next(ctx); err != nil {
		return err
	}
	if oID, oRaw, oOK, err = other.next(ctx); err != nil {
		return err
	}
	for dOK || oOK {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch {
		case dOK && (!oOK || dID < oID):
			if err := visit(dID, dRaw); err != nil {
				return err
			}
			if dID, dRaw, dOK, err = durable.next(ctx); err != nil {
				return err
			}
		case oOK && (!dOK || oID < dID):
			if err := visit(oID, oRaw); err != nil {
				return err
			}
			if oID, oRaw, oOK, err = other.next(ctx); err != nil {
				return err
			}
		default:
			if err := visit(dID, dRaw); err != nil {
				return err
			}
			if dID, dRaw, dOK, err = durable.next(ctx); err != nil {
				return err
			}
			if oID, oRaw, oOK, err = other.next(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

type holderLegacyIter struct {
	dir     string
	loaded  bool
	entries []os.DirEntry
	idx     int
}

func (it *holderLegacyIter) load() error {
	if it.loaded {
		return nil
	}
	it.loaded = true
	entries, err := wsstate.ReadDir(filepath.Join(it.dir, sessionsDirName))
	if errors.Is(err, fs.ErrNotExist) {
		it.entries = nil
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsmeta: holder legacy sessions in %s are unreadable: %w", it.dir, err)
	}
	it.entries = entries
	return nil
}

func (it *holderLegacyIter) next(ctx context.Context) (string, json.RawMessage, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, false, err
	}
	if err := it.load(); err != nil {
		return "", nil, false, err
	}
	for it.idx < len(it.entries) {
		entry := it.entries[it.idx]
		it.idx++
		if !entry.IsDir() || !replyIDPattern.MatchString(entry.Name()) {
			continue
		}
		id := entry.Name()
		path := filepath.Join(it.dir, sessionsDirName, id, "agent.json")
		if _, err := wsstate.Lstat(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return "", nil, false, fmt.Errorf("wsmeta: holder legacy record %s is unreadable: %w", id, err)
		}
		before, err := wsstate.Stat(path)
		if err != nil {
			return "", nil, false, fmt.Errorf("wsmeta: holder legacy record %s is unreadable: %w", id, err)
		}
		raw, err := readRegularFile(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return "", nil, false, fmt.Errorf("wsmeta: holder legacy record %s is unstable: disappeared while reading", id)
			}
			return "", nil, false, fmt.Errorf("wsmeta: holder legacy record %s is unreadable: %w", id, err)
		}
		after, err := wsstate.Stat(path)
		if err != nil {
			return "", nil, false, fmt.Errorf("wsmeta: holder legacy record %s is unstable: %w", id, err)
		}
		if !wsstate.SameFileMetadata(before, after) {
			return "", nil, false, fmt.Errorf("wsmeta: holder legacy record %s is unstable: changed while reading", id)
		}
		if _, err := validateHolderRecord(id, raw); err != nil {
			return "", nil, false, err
		}
		return id, json.RawMessage(raw), true, nil
	}
	return "", nil, false, nil
}

// holderRecordShape covers the known top-level members whose types must hold
// for a well-formed agent record. Unknown members stay untouched in the raw
// JSON passed to the visitor.
type holderRecordShape struct {
	SchemaVersion            int                      `json:"schema_version"`
	ReplyID                  string                   `json:"reply_id"`
	WSKey                    string                   `json:"ws_session_key"`
	Root                     string                   `json:"root"`
	Profile                  string                   `json:"profile"`
	Backend                  string                   `json:"backend"`
	BackendSessionID         string                   `json:"backend_session_id"`
	Model                    string                   `json:"model"`
	Provider                 string                   `json:"provider"`
	Effort                   string                   `json:"effort"`
	CreatedAt                string                   `json:"created_at"`
	CreatedUnixNano          int64                    `json:"created_unix_nano"`
	NativeDiscardedAt        string                   `json:"native_discarded_at"`
	ClosedAt                 string                   `json:"closed_at"`
	HandedOffAt              string                   `json:"handed_off_at"`
	Lead                     bool                     `json:"lead"`
	WhiteboardOnly           bool                     `json:"whiteboard_only"`
	BoardSidecarEnabled      bool                     `json:"board_sidecar_enabled"`
	BoardSidecarKey          string                   `json:"board_sidecar_key"`
	BoardSidecarRequest      string                   `json:"board_sidecar_request"`
	BoardSidecarMark         uint64                   `json:"board_sidecar_mark"`
	BoardSidecarJSON         bool                     `json:"board_sidecar_json"`
	BoardSidecarInterruption string                   `json:"board_sidecar_interruption"`
	BoardSidecarAdmissionKey string                   `json:"board_sidecar_admission_key"`
	BoardSidecarQuota        bool                     `json:"board_sidecar_quota"`
	BoardSidecarResetAt      int64                    `json:"board_sidecar_reset_at"`
	ConvHistoryAccess        bool                     `json:"conv_history_access"`
	ComputerUseAccess        bool                     `json:"computer_use_access"`
	ExtChatAccess            []string                 `json:"ext_chat_access"`
	CompanionRole            string                   `json:"companion_role"`
	MiniOwnerReplyID         string                   `json:"mini_owner_reply_id"`
	CompanionSystemPrompt    string                   `json:"companion_system_prompt"`
	AccountSlotID            string                   `json:"account_slot_id"`
	PendingAccountSlotID     string                   `json:"pending_account_slot"`
	AccountSlotRev           uint64                   `json:"account_slot_rev"`
	PermissionMode           string                   `json:"permission_mode"`
	AgyBypass                bool                     `json:"agy_bypass"`
	DashboardControlAccess   bool                     `json:"dashboard_control_access"`
	PluginIsolation          string                   `json:"plugin_isolation"`
	PluginWarning            string                   `json:"plugin_warning"`
	Cwd                      string                   `json:"cwd"`
	SessionFile              string                   `json:"session_file"`
	HolderID                 string                   `json:"holder_id"`
	HostPID                  int                      `json:"host_pid"`
	HolderSeq                uint64                   `json:"holder_seq"`
	Answered                 []string                 `json:"answered"`
	Mail                     []string                 `json:"mail"`
	Queued                   []json.RawMessage        `json:"queued"`
	Parent                   *holderRecordParentShape `json:"parent"`
	Label                    string                   `json:"label"`
	InitialPrompt            string                   `json:"initial_prompt"`
	LatestInstruction        string                   `json:"latest_instruction"`
	SpawnerBackend           string                   `json:"spawner_backend"`
	TurnOpen                 bool                     `json:"turn_open"`
	DurableClosedTurnID      string                   `json:"durable_closed_turn_id"`
	DurableInboxClaims       []string                 `json:"durable_inbox_claims"`
	Tier                     string                   `json:"tier"`
	TierBundle               string                   `json:"tier_bundle"`
	TierBundleTier           string                   `json:"tier_bundle_tier"`
	Playbook                 string                   `json:"playbook"`
	Role                     string                   `json:"role"`
	SystemPrompt             bool                     `json:"system_prompt"`
	InjectedPromptBytes      int                      `json:"injected_prompt_bytes"`
	WebResearchOnly          bool                     `json:"web_research_only"`
	LastActiveAt             string                   `json:"last_active_at"`
	Reports                  []string                 `json:"reports"`
	CloseAfterReport         bool                     `json:"close_after_report"`
	Capability               string                   `json:"capability_secret"`
	Sends                    uint64                   `json:"sends"`
	OpenGen                  uint64                   `json:"open_gen"`
	AcceptedEvents           []string                 `json:"accepted_events"`
	ExecCutoverHolder        string                   `json:"exec_cutover_holder_id"`
	NativeReadsRemovedHolder string                   `json:"native_reads_removed_holder_id"`
	Drained                  uint64                   `json:"drained"`
	TurnMark                 uint64                   `json:"turn_mark"`
	TurnStartedAt            int64                    `json:"turn_started_at"`
	MCPToken                 string                   `json:"mcp_token_secret"`
	MCPURL                   string                   `json:"mcp_url"`
	MCPEnv                   map[string]string        `json:"mcp_env"`
	MCPHolder                string                   `json:"mcp_holder_id"`
	MCPExtChatAccess         []string                 `json:"mcp_ext_chat_access"`
	MCPComputerUseAccess     bool                     `json:"mcp_computer_use_access"`
	MCPConvHistoryAccess     bool                     `json:"mcp_conv_history_access"`
	MCPDashboardControl      bool                     `json:"mcp_dashboard_control"`
	MCPToolset               string                   `json:"mcp_toolset"`
	ActiveMs                 int64                    `json:"active_ms"`
	TurnStartSeq             uint64                   `json:"turn_start_seq"`
	Voided                   uint64                   `json:"voided"`
	SteerSeq                 int                      `json:"steer_seq"`
	SteerAnswers             int                      `json:"steer_answers"`
	SteerAnswerSeq           uint64                   `json:"steer_answer_seq"`
	RetiredNonRecoverable    bool                     `json:"retired_non_recoverable"`
	RedirectTo               string                   `json:"redirect_to"`
	CloneIncomplete          bool                     `json:"clone_incomplete"`
	RootLeadHarness          string                   `json:"root_lead_harness"`
}

type holderRecordParentShape struct {
	Kind    string `json:"kind"`
	ReplyID string `json:"reply_id"`
}

func holderMalformed(replyID string) error {
	return fmt.Errorf("wsmeta: holder record %s is malformed: not a JSON object or invalid member", replyID)
}

func holderFuture(replyID string, version int) error {
	return fmt.Errorf("wsmeta: holder record %s has future schema_version %d", replyID, version)
}

func holderIncomplete(replyID string) error {
	return fmt.Errorf("wsmeta: holder record %s is incomplete: not a complete agent record", replyID)
}

func parseHolderShape(replyID string, raw []byte) (holderRecordShape, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return holderRecordShape{}, holderMalformed(replyID)
	}
	var shape holderRecordShape
	if err := json.Unmarshal(trimmed, &shape); err != nil {
		return holderRecordShape{}, holderMalformed(replyID)
	}
	if shape.SchemaVersion > SchemaVersion {
		return holderRecordShape{}, holderFuture(replyID, shape.SchemaVersion)
	}
	if shape.SchemaVersion < 0 {
		return holderRecordShape{}, holderMalformed(replyID)
	}
	return shape, nil
}

func validateHolderPatch(replyID string, raw []byte) error {
	_, err := parseHolderShape(replyID, raw)
	return err
}

func validateHolderRecord(replyID string, raw []byte) (holderRecordShape, error) {
	shape, err := parseHolderShape(replyID, raw)
	if err != nil {
		return holderRecordShape{}, err
	}
	if shape.ReplyID != replyID || shape.WSKey == "" || shape.Root == "" {
		return holderRecordShape{}, holderIncomplete(replyID)
	}
	return shape, nil
}
