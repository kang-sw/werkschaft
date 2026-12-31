package wsagent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func (rec *Record) clearHolderIdle() {
	rec.HolderIdleSeq, rec.HolderIdleSends = 0, 0
}

func (rec *Record) setTurnStartSeq(seq uint64) {
	rec.TurnStartSeq, rec.TurnStartHolderID = seq, rec.HolderID
	rec.TurnPromptSeq = 0
	rec.WorkerTurn = nil
}

// markCodexPrompt records that the boundary just stamped is a Codex prompt
// still awaiting its turn start. Only prompt dispatch may call it: a turn
// already running at a stamp may have started before the boundary.
func (rec *Record) markCodexPrompt() {
	if identifiesWorkerTurns(rec.Backend) {
		rec.TurnPromptSeq = rec.TurnStartSeq
	}
}

// codexStartPending compares holder and sequence, so a marker an older writer
// left behind proves nothing.
func (rec Record) codexStartPending() bool {
	return rec.TurnPromptSeq != 0 && rec.TurnPromptSeq == rec.TurnStartSeq &&
		rec.HolderID != "" && rec.TurnStartHolderID == rec.HolderID
}

// codexWorkerTurn is a Codex turn id with the holder and turn boundary it was
// observed under. It is immutable once stored in a Record, since copies of the
// Record share it.
type codexWorkerTurn struct {
	ID       string `json:"id"`
	HolderID string `json:"holder_id"`
	StartSeq uint64 `json:"start_seq"`
	// Echoes is nil until something is recorded. Replace it with the turn.
	Echoes *codexEchoes `json:"echoes,omitempty"`
}

// bindCodexTurn binds id to the open worker turn, nil when the record has no
// such turn whose boundary belongs to the current holder.
func (rec Record) bindCodexTurn(id string) *codexWorkerTurn {
	turn := &codexWorkerTurn{ID: id, HolderID: rec.HolderID, StartSeq: rec.TurnStartSeq}
	if !rec.ownsCodexTurn(turn) {
		return nil
	}
	if settled := rec.settledSteers(); settled != 0 {
		return turn.withEchoes(codexEchoes{Settled: settled})
	}
	return turn
}

// ownsCodexTurn reports whether turn was bound to the worker turn open now.
// Boundary 0 is valid: it is normal for a holder's first turn.
func (rec Record) ownsCodexTurn(turn *codexWorkerTurn) bool {
	return turn != nil && turn.ID != "" && identifiesWorkerTurns(rec.Backend) &&
		!rec.Lead && rec.Parent != nil && rec.TurnOpen &&
		rec.HolderID != "" && rec.TurnStartHolderID == rec.HolderID &&
		turn.HolderID == rec.HolderID && turn.StartSeq == rec.TurnStartSeq
}

// codexWorkerTurnID is the Codex id of the open worker turn, "" when none is
// proven.
func (rec Record) codexWorkerTurnID() string {
	if !rec.ownsCodexTurn(rec.WorkerTurn) {
		return ""
	}
	return rec.WorkerTurn.ID
}

func (rec *Record) resetHolder(id string, pid int) {
	rec.HolderID, rec.HostPID, rec.HolderSeq = id, pid, 0
	rec.HolderNativeAutoID = ""
	rec.HolderNativeAutoAttestation = ""
	rec.TurnPromptSeq = 0
	rec.WorkerTurn = nil
	rec.clearHolderIdle()
}

// heldNativeAuto reports that the record's current holder runs a worker this
// daemon launched under native auto. An empty or stale HolderNativeAutoID
// (bound to another holder) never qualifies.
func (rec Record) heldNativeAuto() bool {
	return !rec.Lead && rec.HolderNativeAutoID != "" && rec.HolderNativeAutoID == rec.HolderID
}

// UnmarshalJSON keeps fields this daemon does not know without treating known
// optional fields as unknown when their next value is omitted.
func (rec *Record) UnmarshalJSON(data []byte) error {
	type plain Record
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	if decoded.UnansweredInputs != nil {
		if err := decoded.UnansweredInputs.restoreBodies(members); err != nil {
			return err
		}
	}
	// Older ParentLead writers persisted the result before invoking the callback.
	// Keep that body only until the outstanding report is migrated.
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
		// encoding/json accepts case-insensitive spellings of known names.
		for key := range members {
			if strings.EqualFold(key, name) {
				delete(members, key)
			}
		}
	}
	// The entire body namespace is reserved. An older writer can leave
	// orphaned bodies even when the journal is gone. Drop them on rewrite.
	for key := range members {
		if strings.HasPrefix(key, unansweredBodyPrefix) {
			delete(members, key)
		}
	}
	if len(legacyLast) > 0 {
		members["last_turn"] = legacyLast
	}
	*rec = Record(decoded)
	rec.unknown = members
	rec.restoreBoardSidecarQueue()
	rec.restoreStagedInputs()
	rec.restoreSessionRecoveryReceipt()
	rec.validateBoardActive()
	return nil
}

// recordPlain has the same fields and tags as Record without its JSON methods.
type recordPlain Record

// recordPlainFields is the shared pre-overlay projection. Keep derived queue,
// recovery and active stamps identical for the encoder and the no-op proof.
func recordPlainFields(rec Record) recordPlain {
	rec.BoardSidecarQueue = rec.boardSidecarQueue()
	rec.StagedInputs = rec.stagedInputs()
	rec.PendingSessionRecovery = rec.sessionRecoveryReceipt()
	rec.validateBoardActive()
	rec.UnansweredInputs = nil
	return recordPlain(rec)
}

// MarshalJSON overlays the current known fields without changing the retained
// unknown members (other copies of this Record may still use them).
func (rec Record) MarshalJSON() ([]byte, error) {
	journal := rec.UnansweredInputs
	raw, err := json.Marshal(recordPlainFields(rec))
	if err != nil || journal == nil && len(rec.unknown) == 0 {
		return raw, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	for key, value := range rec.unknown {
		// A failed startup migration must not replace the retained body with
		// the current status-only stamp on the next write.
		if _, known := members[key]; !known || key == "last_turn" {
			members[key] = value
		}
	}
	if journal != nil {
		return journal.marshalRecord(members)
	}
	return json.Marshal(members)
}

// Workflow mode bindings and intents are immutable after publication so
// snapshots can safely share them across Record copies.
type workflowModeBinding struct {
	ReplyID     string `json:"reply_id"`
	Backend     string `json:"backend"`
	HolderID    string `json:"holder_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	SessionFile string `json:"session_file,omitempty"`
}

type workflowModeIntent struct {
	Target      wsflowmode.ModeID `json:"target"`
	ForceRotate bool              `json:"force_rotate"`
	TriggerPath string            `json:"trigger_path"`
}

// AccountSlotStamp records the harness and slot binding captured when
// Record.AccountSlotRev was written. It is immutable once created.
type AccountSlotStamp struct {
	Harness string `json:"harness,omitempty"`
	SlotID  string `json:"slot_id,omitempty"`
	Pending string `json:"pending,omitempty"`
}

type lastTurn struct {
	Mark   uint64     `json:"mark"`
	Result turnStatus `json:"result"`
}

type turnStatus struct {
	Status string `json:"status"`
}

func turnStamp(mark uint64, status string) *lastTurn {
	return &lastTurn{Mark: mark, Result: turnStatus{Status: status}}
}

// Parent kinds a ParentRef names.
const (
	// ParentLead is a lead session, reached through its mailbox reply-id:
	// its child's turn reports arrive as mail.
	ParentLead = "lead"
	// ParentConversation is a spawned worker reached through its mailbox.
	ParentConversation = "conversation"
)

// ParentRef names the session that spawned a conversation. It holds the
// parent's reply-id, never its ws session key, so no credential of the
// parent's lands in the child's record; Kind says how the parent is
// reached (ParentLead, ParentConversation).
type ParentRef struct {
	Kind    string `json:"kind"`
	ReplyID string `json:"reply_id"`
}

// workDir is the directory the conversation's process runs in.
func (rec Record) workDir() string {
	if rec.Cwd != "" {
		return rec.Cwd
	}
	return rec.Root
}

func recordPath(sessionDir string) string { return filepath.Join(sessionDir, recordFileName) }

// ReadRecord reads the conversation record of reply-id replyID from the
// dashboard state directory dir. ws-mcp reads it to recognise a
// conversation's own key (its tracker gate); the record is the daemon's,
// written only by the runner.
func ReadRecord(dir, replyID string) (Record, error) {
	if !wsdashboard.ValidReplyID(replyID) {
		return Record{}, fmt.Errorf("invalid reply-id %q", replyID)
	}
	return readRecord(wsdashboard.SessionDir(dir, replyID))
}

// WriteRecordForTest writes rec as reply-id rec.ReplyID's conversation
// record under dir, as the runner does. It exists for other packages' tests
// of ReadRecord callers; production code never writes a record outside the
// runner.
func WriteRecordForTest(dir string, rec Record) error {
	return writeRecord(wsdashboard.SessionDir(dir, rec.ReplyID), rec)
}

func readRecord(sessionDir string) (Record, error) {
	raw, err := readRecordFile(sessionDir)
	if err != nil {
		return Record{}, err
	}
	return decodeRecord(recordPath(sessionDir), filepath.Base(sessionDir), raw)
}

// decodeRecord is readRecord's decode of the agent.json at path in the
// session directory of replyID.
func decodeRecord(path, replyID string, raw []byte) (Record, error) {
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if rec.ReplyID != replyID || rec.WSKey == "" || rec.Root == "" {
		return Record{}, fmt.Errorf("%s is not a complete agent record", path)
	}
	return rec, nil
}

// ValidateLegacyRecord reports whether readRecord would accept raw as the
// agent.json of replyID's session directory. The daemon metadata import uses
// it as its agent_record validator (wsmeta.LegacyValidator: rel, the
// capture's dashboard-relative path, is not needed), so a record the legacy
// reader rejects stays out of the live store.
func ValidateLegacyRecord(_, replyID string, raw []byte) error {
	_, err := decodeRecord(recordFileName, replyID, raw)
	return err
}

func writeRecord(sessionDir string, rec Record) error {
	if rec.cloneStaged || rec.silent != nil {
		return nil
	}
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = recordSchemaVersion
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(recordPath(sessionDir), append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if observe := recordWritten.Load(); observe != nil {
		(*observe)(sessionDir, rec)
	}
	return nil
}

// recordWritten, when set by a test, observes every record written, so a
// test can restart from the record as it stood after any one write.
var recordWritten atomic.Pointer[func(sessionDir string, rec Record)]
