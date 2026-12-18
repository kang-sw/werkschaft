package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const migrationContinuityVersion = 1

// migrationContinuity is the durable, comparable evidence a Move may retire a
// source only when it is unchanged. It deliberately uses durable record fields
// and filesystem inbox/ring evidence, never volatile pointers, counters or the
// memory-only wsinbox.Revision fence.
type migrationContinuity struct {
	Version       int                      `json:"version"`
	SourceReplyID string                   `json:"source_reply_id"`
	SourceWSKey   string                   `json:"source_ws_key"`
	SourceRoot    string                   `json:"source_root"`
	RecordDigest  string                   `json:"record_digest"`
	RingDigest    string                   `json:"ring_digest,omitempty"`
	HeldInbox     []migrationInboxEvidence `json:"held_inbox,omitempty"`
	DrainedInbox  []migrationInboxEvidence `json:"drained_inbox,omitempty"`
	ClaimedInbox  []migrationInboxEvidence `json:"claimed_inbox,omitempty"`
}

type migrationInboxEvidence struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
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
	raw, err := json.Marshal(migrationSourceEvidence{
		ReplyID: rec.ReplyID, WSKey: rec.WSKey, Root: rec.Root, Backend: rec.Backend,
		SessionID: rec.SessionID, CreatedAt: rec.CreatedAt, ClosedAt: rec.ClosedAt,
		OpenGen: rec.OpenGen, RetiredNonRecoverable: rec.RetiredNonRecoverable,
		RedirectTo: rec.RedirectTo, HandedOffAt: rec.HandedOffAt, Lead: rec.Lead,
		Sends: rec.Sends, Drained: rec.Drained, TurnMark: rec.TurnMark, Voided: rec.Voided,
		TurnOpen: rec.TurnOpen, TurnStartedAt: rec.TurnStartedAt, LastTurn: rec.LastTurn,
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

func migrationInboxEvidenceAt(dir string) []migrationInboxEvidence {
	names, err := wsinbox.Names(dir)
	if err != nil || len(names) == 0 {
		return nil
	}
	out := make([]migrationInboxEvidence, 0, len(names))
	for _, name := range names {
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			out = append(out, migrationInboxEvidence{Name: name, Size: -1})
			continue
		}
		sum := sha256.Sum256(raw)
		out = append(out, migrationInboxEvidence{Name: name, Size: int64(len(raw)), Digest: hex.EncodeToString(sum[:])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// captureMigrationContinuity reads the source record and bounded filesystem
// inbox/ring evidence. It never mutates the source.
func (r *Runner) captureMigrationContinuity(c *conv) (migrationContinuity, []byte, error) {
	if c == nil || c.r == nil {
		return migrationContinuity{}, nil, errors.New("migration continuity: conversation is nil")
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
	continuity := migrationContinuity{
		Version:       migrationContinuityVersion,
		SourceReplyID: rec.ReplyID,
		SourceWSKey:   rec.WSKey,
		SourceRoot:    rec.Root,
		RecordDigest:  digest,
		RingDigest:    migrationRingDigest(readMigrationRing(c.dir)),
		HeldInbox:     migrationInboxEvidenceAt(inbox),
		DrainedInbox:  migrationInboxEvidenceAt(wsinbox.DrainedDir(inbox)),
		ClaimedInbox:  migrationInboxEvidenceAt(wsinbox.ClaimDir(inbox)),
	}
	raw, err := json.Marshal(continuity)
	if err != nil {
		return migrationContinuity{}, nil, err
	}
	return continuity, raw, nil
}

func decodeMigrationContinuity(raw []byte) (migrationContinuity, error) {
	if len(raw) == 0 {
		return migrationContinuity{}, errors.New("migration continuity is empty")
	}
	var c migrationContinuity
	if err := json.Unmarshal(raw, &c); err != nil {
		return migrationContinuity{}, fmt.Errorf("decode migration continuity: %w", err)
	}
	if c.Version != migrationContinuityVersion {
		return migrationContinuity{}, fmt.Errorf("unsupported migration continuity version %d", c.Version)
	}
	if strings.TrimSpace(c.SourceReplyID) == "" || strings.TrimSpace(c.SourceWSKey) == "" ||
		strings.TrimSpace(c.SourceRoot) == "" || strings.TrimSpace(c.RecordDigest) == "" {
		return migrationContinuity{}, errors.New("migration continuity is incomplete")
	}
	return c, nil
}

func migrationInboxEqual(a, b []migrationInboxEvidence) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (c migrationContinuity) equal(other migrationContinuity) bool {
	return c.Version == other.Version &&
		c.SourceReplyID == other.SourceReplyID &&
		c.SourceWSKey == other.SourceWSKey &&
		c.SourceRoot == other.SourceRoot &&
		c.RecordDigest == other.RecordDigest &&
		c.RingDigest == other.RingDigest &&
		migrationInboxEqual(c.HeldInbox, other.HeldInbox) &&
		migrationInboxEqual(c.DrainedInbox, other.DrainedInbox) &&
		migrationInboxEqual(c.ClaimedInbox, other.ClaimedInbox)
}

// verifyMigrationContinuity compares the current source with the persisted
// evidence. An empty, corrupt or changed record refuses retirement.
func (r *Runner) verifyMigrationContinuity(c *conv, raw []byte) error {
	expected, err := decodeMigrationContinuity(raw)
	if err != nil {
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

// verifyMigrationContinuityRecord is used before resumed Move inference when
// the caller has a decoded persisted continuity value.
func (r *Runner) verifyMigrationContinuityValue(c *conv, expected migrationContinuity) error {
	raw, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	return r.verifyMigrationContinuity(c, raw)
}

func migrationContinuityMatchesFile(dir string) bool {
	_, err := os.Stat(dir)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}
