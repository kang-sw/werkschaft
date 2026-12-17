package wsagent

import (
	"encoding/json"
	"reflect"
	"strings"
)

// Frozen from 521dce3afc internal/wsagent/record.go. Only the type name,
// comments and formatting differ. Compile the old field set and both codecs
// even in shallow checkouts where the original Git object is unavailable.
type preSidecarRecord struct {
	RootLeadHarness string `json:"root_lead_harness,omitempty"`

	SchemaVersion      int                 `json:"schema_version"`
	ReplyID            string              `json:"reply_id"`
	Profile            string              `json:"profile"`
	ResolvedDefinition *Profile            `json:"resolved_definition,omitempty"`
	Backend            string              `json:"backend"`
	Root               string              `json:"root"`
	SessionID          string              `json:"backend_session_id,omitempty"`
	Model              string              `json:"model,omitempty"`
	Provider           string              `json:"provider,omitempty"`
	Effort             string              `json:"effort,omitempty"`
	WSKey              string              `json:"ws_session_key"`
	PlaybookCredential *PlaybookCredential `json:"playbook_credential,omitempty"`
	Listed             bool                `json:"listed,omitempty"`
	CreatedAt          string              `json:"created_at"`
	CreatedUnixNano    int64               `json:"created_unix_nano,omitempty"`
	NativeDiscardedAt  string              `json:"native_discarded_at,omitempty"`
	ClosedAt           string              `json:"closed_at,omitempty"`
	DeadBindingClosure *deadBindingClosure `json:"dead_binding_closure,omitempty"`

	HandedOffAt string `json:"handed_off_at,omitempty"`

	Lead                   bool               `json:"lead,omitempty"`
	WhiteboardOnly         bool               `json:"whiteboard_only,omitempty"`
	ConvHistoryAccess      bool               `json:"conv_history_access,omitempty"`
	ComputerUseAccess      bool               `json:"computer_use_access,omitempty"`
	ExtChatAccess          []string           `json:"ext_chat_access,omitempty"`
	CompanionRole          string             `json:"companion_role,omitempty"`
	MiniOwnerReplyID       string             `json:"mini_owner_reply_id,omitempty"`
	CompanionSystemPrompt  string             `json:"companion_system_prompt,omitempty"`
	QuotaContinuation      *QuotaContinuation `json:"quota_continuation,omitempty"`
	PendingCompaction      *PendingCompaction `json:"pending_compaction,omitempty"`
	AccountSlotID          string             `json:"account_slot_id,omitempty"`
	PendingAccountSlotID   string             `json:"pending_account_slot,omitempty"`
	AccountSlotRev         uint64             `json:"account_slot_rev,omitempty"`
	AccountSlotStamp       *AccountSlotStamp  `json:"account_slot_stamp,omitempty"`
	PermissionMode         string             `json:"permission_mode,omitempty"`
	AgyBypass              bool               `json:"agy_bypass,omitempty"`
	DashboardControlAccess bool               `json:"dashboard_control_access,omitempty"`
	PluginIsolation        string             `json:"plugin_isolation,omitempty"`
	PluginWarning          string             `json:"plugin_warning,omitempty"`
	Cwd                    string             `json:"cwd,omitempty"`
	SessionFile            string             `json:"session_file,omitempty"`
	HolderID               string             `json:"holder_id,omitempty"`
	HostPID                int                `json:"host_pid,omitempty"`
	HolderSeq              uint64             `json:"holder_seq,omitempty"`
	Answered               []string           `json:"answered,omitempty"`
	Mail                   []string           `json:"mail,omitempty"`
	Queued                 []QueuedInput      `json:"queued,omitempty"`

	Parent                     *ParentRef                  `json:"parent,omitempty"`
	Label                      string                      `json:"label,omitempty"`
	InitialPrompt              string                      `json:"initial_prompt,omitempty"`
	LatestInstruction          string                      `json:"latest_instruction,omitempty"`
	SpawnerBackend             string                      `json:"spawner_backend,omitempty"`
	TurnOpen                   bool                        `json:"turn_open,omitempty"`
	DurableSteers              []durableSteer              `json:"durable_steers,omitempty"`
	DurableTurn                *durableTurnInput           `json:"durable_turn,omitempty"`
	DurableClosedTurnID        string                      `json:"durable_closed_turn_id,omitempty"`
	DurableInboxClaims         []string                    `json:"durable_inbox_claims,omitempty"`
	Tier                       string                      `json:"tier,omitempty"`
	TierBundle                 string                      `json:"tier_bundle,omitempty"`
	TierBundleTier             string                      `json:"tier_bundle_tier,omitempty"`
	Playbook                   string                      `json:"playbook,omitempty"`
	Role                       string                      `json:"role,omitempty"`
	SystemPrompt               bool                        `json:"system_prompt,omitempty"`
	InjectedPromptBytes        int                         `json:"injected_prompt_bytes,omitempty"`
	WebResearchOnly            bool                        `json:"web_research_only,omitempty"`
	HarnessInstructionsApplied *HarnessInstructionsApplied `json:"harness_instructions_applied,omitempty"`
	LastActiveAt               string                      `json:"last_active_at,omitempty"`
	Reports                    []string                    `json:"reports,omitempty"`
	LastTurn                   *lastTurn                   `json:"last_turn,omitempty"`
	CloseAfterReport           bool                        `json:"close_after_report,omitempty"`
	Capability                 string                      `json:"capability_secret,omitempty"`
	Sends                      uint64                      `json:"sends,omitempty"`
	OpenGen                    uint64                      `json:"open_gen,omitempty"`
	AcceptedEvents             []string                    `json:"accepted_events,omitempty"`
	ExecCutoverHolder          string                      `json:"exec_cutover_holder_id,omitempty"`
	NativeReadsRemovedHolder   string                      `json:"native_reads_removed_holder_id,omitempty"`
	Drained                    uint64                      `json:"drained,omitempty"`
	TurnMark                   uint64                      `json:"turn_mark,omitempty"`
	TurnStartedAt              int64                       `json:"turn_started_at,omitempty"`

	MCPToken             string            `json:"mcp_token_secret,omitempty"`
	MCPURL               string            `json:"mcp_url,omitempty"`
	MCPEnv               map[string]string `json:"mcp_env,omitempty"`
	MCPHolder            string            `json:"mcp_holder_id,omitempty"`
	MCPExtChatAccess     []string          `json:"mcp_ext_chat_access,omitempty"`
	MCPComputerUseAccess bool              `json:"mcp_computer_use_access,omitempty"`
	MCPConvHistoryAccess bool              `json:"mcp_conv_history_access,omitempty"`
	MCPDashboardControl  bool              `json:"mcp_dashboard_control,omitempty"`
	MCPToolset           string            `json:"mcp_toolset,omitempty"`

	ActiveMs       int64           `json:"active_ms,omitempty"`
	TurnStartSeq   uint64          `json:"turn_start_seq,omitempty"`
	Voided         uint64          `json:"voided,omitempty"`
	Steered        []steeredReport `json:"steered_reports,omitempty"`
	SteerMarks     map[int]uint64  `json:"steer_marks,omitempty"`
	SteerSeq       int             `json:"steer_seq,omitempty"`
	SteerAnswers   int             `json:"steer_answers,omitempty"`
	SteerAnswerSeq uint64          `json:"steer_answer_seq,omitempty"`

	RetiredNonRecoverable bool   `json:"retired_non_recoverable,omitempty"`
	RedirectTo            string `json:"redirect_to,omitempty"`
	CloneIncomplete       bool   `json:"clone_incomplete,omitempty"`
	cloneStaged           bool
	MigrationNotice       *MigrationNotice `json:"migration_notice,omitempty"`

	unknown map[string]json.RawMessage
}

func (rec *preSidecarRecord) UnmarshalJSON(data []byte) error {
	type plain preSidecarRecord
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	var legacyLast json.RawMessage
	var reportID, reportedID string
	json.Unmarshal(members[legacyKeyReportID], &reportID)
	json.Unmarshal(members[legacyKeyLastReportedTurn], &reportedID)
	if decoded.Parent != nil && decoded.Parent.Kind == ParentLead && reportID != "" && reportID != reportedID {
		legacyLast = append(json.RawMessage(nil), members["last_turn"]...)
	}
	fields := reflect.TypeOf(decoded)
	for i := 0; i < fields.NumField(); i++ {
		field := fields.Field(i)
		if !field.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		for key := range members {
			if strings.EqualFold(key, name) {
				delete(members, key)
			}
		}
	}
	if len(legacyLast) > 0 {
		members["last_turn"] = legacyLast
	}
	*rec = preSidecarRecord(decoded)
	rec.unknown = members
	return nil
}

func (rec preSidecarRecord) MarshalJSON() ([]byte, error) {
	type plain preSidecarRecord
	raw, err := json.Marshal(plain(rec))
	if err != nil || len(rec.unknown) == 0 {
		return raw, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	for key, value := range rec.unknown {
		if _, known := members[key]; !known || key == "last_turn" {
			members[key] = value
		}
	}
	return json.Marshal(members)
}
