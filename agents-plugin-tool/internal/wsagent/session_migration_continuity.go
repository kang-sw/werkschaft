package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const migrationContinuityVersion = 2

// migrationContinuity is the durable, comparable evidence a Move may retire a
// source only when it is unchanged. It deliberately uses durable record fields,
// authoritative directory names/stamps for the immutable inbox directories,
// and a bounded ring name digest. It never reads inbox file bodies and never
// uses volatile pointers, counters or the memory-only wsinbox.Revision fence.
type migrationContinuity struct {
	Version       int                  `json:"version"`
	SourceReplyID string               `json:"source_reply_id"`
	SourceWSKey   string               `json:"source_ws_key"`
	SourceRoot    string               `json:"source_root"`
	RecordDigest  string               `json:"record_digest"`
	RingDigest    string               `json:"ring_digest,omitempty"`
	HeldInbox     migrationDirEvidence `json:"held_inbox"`
	DrainedInbox  migrationDirEvidence `json:"drained_inbox"`
	ClaimedInbox  migrationDirEvidence `json:"claimed_inbox"`
}

// migrationDirEvidence is the bounded metadata of one inbox directory. Entry
// files are immutable and directory metadata catches additions/removals, so
// the authoritative name digest plus the directory stamp is sufficient without
// reading entry contents.
type migrationDirEvidence struct {
	Present     bool             `json:"present,omitempty"`
	Stamp       wsstate.DirStamp `json:"stamp,omitempty"`
	NameCount   int              `json:"name_count,omitempty"`
	NamesDigest string           `json:"names_digest,omitempty"`
}

// migrationSourceEvidence is the stable slice of Record that describes source
// identity, input coverage, turns and compaction carry-forward. Transient
// members such as holder cursors, last-active timestamps and live pointers are
// excluded so a clean restart compares equal.
type migrationSourceEvidence struct {
	ReplyID               string             `json:"reply_id"`
	WSKey                 string             `json:"ws_key"`
	Root                  string             `json:"root"`
	Backend               string             `json:"backend"`
	SessionID             string             `json:"session_id,omitempty"`
	CreatedAt             string             `json:"created_at,omitempty"`
	ClosedAt              string             `json:"closed_at,omitempty"`
	OpenGen               uint64             `json:"open_gen,omitempty"`
	RetiredNonRecoverable bool               `json:"retired_non_recoverable,omitempty"`
	RedirectTo            string             `json:"redirect_to,omitempty"`
	HandedOffAt           string             `json:"handed_off_at,omitempty"`
	Lead                  bool               `json:"lead,omitempty"`
	Sends                 uint64             `json:"sends,omitempty"`
	Drained               uint64             `json:"drained,omitempty"`
	TurnMark              uint64             `json:"turn_mark,omitempty"`
	Voided                uint64             `json:"voided,omitempty"`
	TurnOpen              bool               `json:"turn_open,omitempty"`
	TurnStartedAt         int64              `json:"turn_started_at,omitempty"`
	ActivityStartedAt     int64              `json:"activity_started_at,omitempty"`
	ActiveMs              int64              `json:"active_ms,omitempty"`
	LastTurn              *lastTurn          `json:"last_turn,omitempty"`
	DurableTurn           *durableTurnInput  `json:"durable_turn,omitempty"`
	DurableInboxClaims    []string           `json:"durable_inbox_claims,omitempty"`
	Mail                  []string           `json:"mail,omitempty"`
	Queued                []QueuedInput      `json:"queued,omitempty"`
	Steered               []steeredReport    `json:"steered,omitempty"`
	DurableSteers         []durableSteer     `json:"durable_steers,omitempty"`
	Reports               []string           `json:"reports,omitempty"`
	AcceptedEvents        []string           `json:"accepted_events,omitempty"`
	PendingCompaction     *PendingCompaction `json:"pending_compaction,omitempty"`
	UnansweredInputs      *unansweredJournal `json:"unanswered_inputs,omitempty"`
	SteerSeq              int                `json:"steer_seq,omitempty"`
	SteerAnswers          int                `json:"steer_answers,omitempty"`
	SteerAnswerSeq        uint64             `json:"steer_answer_seq,omitempty"`
	SteerMarks            map[int]uint64     `json:"steer_marks,omitempty"`
}

func migrationRecordDigest(rec Record) (string, error) {
	// A lead never opens a union segment, so its activity pair stays zero
	// in the evidence; a child's pair rides alongside its turn identity.
	activityStartedAt, activeMs := int64(0), int64(0)
	if !rec.Lead {
		activityStartedAt, activeMs = rec.ActivityStartedAt, rec.ActiveMs
	}
	raw, err := json.Marshal(migrationSourceEvidence{
		ReplyID: rec.ReplyID, WSKey: rec.WSKey, Root: rec.Root, Backend: rec.Backend,
		SessionID: rec.SessionID, CreatedAt: rec.CreatedAt, ClosedAt: rec.ClosedAt,
		OpenGen: rec.OpenGen, RetiredNonRecoverable: rec.RetiredNonRecoverable,
		RedirectTo: rec.RedirectTo, HandedOffAt: rec.HandedOffAt, Lead: rec.Lead,
		Sends: rec.Sends, Drained: rec.Drained, TurnMark: rec.TurnMark, Voided: rec.Voided,
		TurnOpen: rec.TurnOpen, TurnStartedAt: rec.TurnStartedAt, ActivityStartedAt: activityStartedAt, ActiveMs: activeMs, LastTurn: rec.LastTurn,
		DurableTurn: rec.DurableTurn, DurableInboxClaims: rec.DurableInboxClaims,
		Mail: rec.Mail, Queued: rec.Queued, Steered: rec.Steered, DurableSteers: rec.DurableSteers,
		Reports: rec.Reports, AcceptedEvents: rec.AcceptedEvents,
		PendingCompaction: rec.PendingCompaction, UnansweredInputs: rec.UnansweredInputs,
		SteerSeq: rec.SteerSeq, SteerAnswers: rec.SteerAnswers, SteerAnswerSeq: rec.SteerAnswerSeq,
		SteerMarks: rec.SteerMarks,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// migrationNamesDigest hashes an already sorted authoritative name list. The
// serialized evidence keeps only the digest and count, so its size is bounded
// regardless of how many entries a directory holds.
func migrationNamesDigest(names []string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// migrationRingNamesDigest reads the ring's cheap bounded disk fingerprint.
// RingWatermarkFingerprint never opens ring files or reads entry bodies, and
// returns a restart-stable digest that changes on segment growth or legacy
// entry changes. Any read error fails closed instead of looking unchanged.
func migrationRingNamesDigest(dir string) (string, error) {
	digest, err := wslive.RingWatermarkFingerprint(wslive.RingDir(dir))
	if err != nil {
		return "", fmt.Errorf("migration continuity: fingerprint ring: %w", err)
	}
	return digest, nil
}

// migrationDirEvidenceAt captures a missing/present directory stamp and the
// digest of its authoritative entry names. A missing directory is a stable
// value; any other stat or list error fails closed.
func migrationDirEvidenceAt(dir string, list func(string) ([]string, error)) (migrationDirEvidence, error) {
	if dir == "" {
		return migrationDirEvidence{}, errors.New("migration continuity: directory path is empty")
	}
	info, err := wsstate.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return migrationDirEvidence{}, nil
	}
	if err != nil {
		return migrationDirEvidence{}, fmt.Errorf("migration continuity: stat %s: %w", dir, err)
	}
	if !info.IsDir() {
		return migrationDirEvidence{}, fmt.Errorf("migration continuity: %s is not a directory", dir)
	}
	stamp := wsstate.DirStampOf(info)
	if stamp.Identity == "" {
		return migrationDirEvidence{}, fmt.Errorf("migration continuity: directory identity unavailable for %s", dir)
	}
	names, err := list(dir)
	if err != nil {
		return migrationDirEvidence{}, fmt.Errorf("migration continuity: list %s: %w", dir, err)
	}
	sort.Strings(names)
	digest, err := migrationNamesDigest(names)
	if err != nil {
		return migrationDirEvidence{}, fmt.Errorf("migration continuity: digest names in %s: %w", dir, err)
	}
	return migrationDirEvidence{Present: true, Stamp: stamp, NameCount: len(names), NamesDigest: digest}, nil
}

func (e migrationDirEvidence) valid() bool {
	if !e.Present {
		return e.Stamp == (wsstate.DirStamp{}) && e.NameCount == 0 && e.NamesDigest == ""
	}
	if e.Stamp.Identity == "" || e.NameCount < 0 {
		return false
	}
	if e.NameCount == 0 {
		return e.NamesDigest == ""
	}
	return e.NamesDigest != ""
}

// captureMigrationContinuity reads the source record, authoritative inbox
// directory evidence and bounded ring evidence. It never mutates the source
// and never reads inbox entry bodies.
func (r *Runner) captureMigrationContinuity(c *conv) (migrationContinuity, []byte, error) {
	if c == nil || c.r == nil {
		return migrationContinuity{}, nil, errors.New("migration continuity: conversation is nil")
	}
	if strings.TrimSpace(c.dir) == "" {
		return migrationContinuity{}, nil, errors.New("migration continuity: conversation directory is empty")
	}
	rec := c.record()
	digest, err := migrationRecordDigest(rec)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	inbox := c.inbox
	if inbox == "" {
		inbox = wsinbox.Dir(c.dir)
	}
	held, err := migrationDirEvidenceAt(inbox, wsinbox.Names)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	drained, err := migrationDirEvidenceAt(wsinbox.DrainedDir(inbox), wsinbox.Names)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	claimed, err := migrationDirEvidenceAt(wsinbox.ClaimDir(inbox), wsinbox.Names)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	ringDigest, err := migrationRingNamesDigest(c.dir)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	continuity := migrationContinuity{
		Version:       migrationContinuityVersion,
		SourceReplyID: rec.ReplyID,
		SourceWSKey:   rec.WSKey,
		SourceRoot:    rec.Root,
		RecordDigest:  digest,
		RingDigest:    ringDigest,
		HeldInbox:     held,
		DrainedInbox:  drained,
		ClaimedInbox:  claimed,
	}
	raw, err := json.Marshal(continuity)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	return continuity, raw, nil
}

func (c migrationContinuity) validate() error {
	if c.Version != migrationContinuityVersion {
		return fmt.Errorf("unsupported migration continuity version %d", c.Version)
	}
	if strings.TrimSpace(c.SourceReplyID) == "" || strings.TrimSpace(c.SourceWSKey) == "" ||
		strings.TrimSpace(c.SourceRoot) == "" || strings.TrimSpace(c.RecordDigest) == "" {
		return errors.New("migration continuity is incomplete")
	}
	if !c.HeldInbox.valid() || !c.DrainedInbox.valid() || !c.ClaimedInbox.valid() {
		return errors.New("migration continuity inbox evidence is invalid")
	}
	return nil
}

func decodeMigrationContinuity(raw []byte) (migrationContinuity, error) {
	if len(raw) == 0 {
		return migrationContinuity{}, errors.New("migration continuity is empty")
	}
	var c migrationContinuity
	if err := json.Unmarshal(raw, &c); err != nil {
		return migrationContinuity{}, fmt.Errorf("decode migration continuity: %w", err)
	}
	if err := c.validate(); err != nil {
		return migrationContinuity{}, err
	}
	return c, nil
}

func (c migrationContinuity) equal(other migrationContinuity) bool {
	return c.Version == other.Version &&
		c.SourceReplyID == other.SourceReplyID &&
		c.SourceWSKey == other.SourceWSKey &&
		c.SourceRoot == other.SourceRoot &&
		c.RecordDigest == other.RecordDigest &&
		c.RingDigest == other.RingDigest &&
		c.HeldInbox == other.HeldInbox &&
		c.DrainedInbox == other.DrainedInbox &&
		c.ClaimedInbox == other.ClaimedInbox
}

// verifyMigrationContinuity compares the current source with the persisted
// evidence. An empty, corrupt, unreadable or changed source refuses retirement.
func (r *Runner) verifyMigrationContinuity(c *conv, raw []byte) error {
	expected, err := decodeMigrationContinuity(raw)
	if err != nil {
		return err
	}
	return r.verifyMigrationContinuityValue(c, expected)
}

// verifyMigrationContinuityValue compares a decoded persisted continuity value
// against the current source without marshaling it again.
func (r *Runner) verifyMigrationContinuityValue(c *conv, expected migrationContinuity) error {
	if err := expected.validate(); err != nil {
		return err
	}
	current, _, err := r.captureMigrationContinuity(c)
	if err != nil {
		return err
	}
	if !current.equal(expected) {
		return errors.New("source continuity changed since migration admission")
	}
	return nil
}

// verifyMigrationContinuityRecord is the minimal final guard for the source
// actor: it compares only the durable source record digest and performs no
// filesystem I/O.
func (r *Runner) verifyMigrationContinuityRecord(c *conv, expected migrationContinuity) error {
	if err := expected.validate(); err != nil {
		return err
	}
	if c == nil || c.r == nil {
		return errors.New("migration continuity: conversation is nil")
	}
	rec := c.record()
	if rec.ReplyID != expected.SourceReplyID || rec.WSKey != expected.SourceWSKey || rec.Root != expected.SourceRoot {
		return errors.New("source continuity identity changed since migration admission")
	}
	digest, err := migrationRecordDigest(rec)
	if err != nil {
		return err
	}
	if digest != expected.RecordDigest {
		return errors.New("source continuity changed since migration admission")
	}
	return nil
}

// migrationRingDigest is kept for callers that already have ring records.
func migrationRingDigest(ring []wslive.RingRecord) string {
	if len(ring) == 0 {
		return ""
	}
	raw, err := json.Marshal(ring)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func migrationContinuityMatchesFile(dir string) bool {
	_, err := os.Stat(dir)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}
