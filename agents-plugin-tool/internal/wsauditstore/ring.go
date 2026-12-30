package wsauditstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// RingSchemaVersion is the on-disk audit ring format version, written in
// every segment's header line. A store refuses to write a ring holding a
// newer version (Decision 4).
const RingSchemaVersion = 1

// ErrNewerFormat refuses a write to a ring a newer binary wrote.
var ErrNewerFormat = errors.New("wsauditstore: audit ring has a newer format")

var (
	segmentPattern    = regexp.MustCompile(`^seg-([0-9]{16})\.jsonl$`)
	literalDirPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

func segmentName(seq uint64) string { return fmt.Sprintf("seg-%016d.jsonl", seq) }

// sessionDirName maps a normalized session ID to its ring directory name: the
// ID itself when it is a short portable file name, otherwise "~" and a digest
// ('~' never appears in a literal name, so the two forms cannot collide).
func sessionDirName(session string) string {
	if literalDirPattern.MatchString(session) && session != "." && session != ".." {
		return session
	}
	sum := sha256.Sum256([]byte(session))
	return "~" + hex.EncodeToString(sum[:16])
}

// line is one JSONL record of a segment.
type line struct {
	T string `json:"t"`
	// Header ("h"): the format version, the session, and the recovery state
	// as of the segment's creation, so the oldest retained segment alone
	// seeds recovery after older ones were dropped.
	V       int          `json:"v,omitempty"`
	Session string       `json:"session,omitempty"`
	State   *headerState `json:"state,omitempty"`
	// Event ("e"): a retained envelope and, when it has one, its source
	// identity.
	Event *wsaudit.Envelope `json:"e,omitempty"`
	ID    *wsaudit.SourceID `json:"id,omitempty"`
	// Loss ("loss"): the source record ID finalized without being retained,
	// why, and the session's loss count with it (N), so replay takes the
	// count as a maximum and never counts a line twice — not even one whose
	// identity a later header no longer lists.
	Reason string `json:"reason,omitempty"`
	N      uint64 `json:"n,omitempty"`
	// Boundary ("fin"): a source's finalized boundary (Recovery.Boundary).
	Source string `json:"src,omitempty"`
	Seq    uint64 `json:"seq,omitempty"`
	At     string `json:"at,omitempty"`
}

const (
	lineHeader = "h"
	lineEvent  = "e"
	lineLoss   = "loss"
	lineFin    = "fin"
)

type headerState struct {
	WindowLost bool                 `json:"window_lost,omitempty"`
	Baselines  *compactionBaselines `json:"compaction_baselines,omitempty"`
	History    *historyEvidence     `json:"history,omitempty"`
	MaxSeq     uint64               `json:"max_seq,omitempty"`
	Boundaries map[string]uint64    `json:"boundaries,omitempty"`
	Loss       uint64               `json:"loss,omitempty"`
	// Lost lists the lost identities already counted in Loss, covered by a
	// boundary or not, so neither a replayed loss line nor a replayed record
	// counts one again once the segment holding its loss line is gone.
	Lost []wsaudit.SourceID `json:"lost,omitempty"`
	// LostFloor is, per source, the sequence at or below which every
	// sequenced identity not retained is already counted lost (see
	// ledger.floor).
	LostFloor map[string]uint64 `json:"lost_floor,omitempty"`
	LastSeen  string            `json:"last_seen,omitempty"`
}

// lostBudget bounds the encoded size of a header's Lost list; past it a
// contiguous accounted prefix folds into LostFloor, and what still does not
// fit is forgotten (see ledger.fold).
const lostBudget = 32 << 10

// sourceBudget bounds the encoded size of a header's per-source maps
// (Boundaries and LostFloor); past it the least recently finalized sources
// are dropped (see ledger.boundSources). With lostBudget and room for the
// session ID and scalars it keeps every header within HeaderBound.
const sourceBudget = int(HeaderBound) - lostBudget - 4<<10

// maxReasonBytes bounds a loss line's reason; a longer one is cut on a rune
// boundary, so a loss line always fits a segment beside its header.
const maxReasonBytes = 256

type segment struct {
	modified time.Time // generation identity from listing or rotation seal
	seq      uint64
	size     int64
	events   int // retained events that live in this segment
	// content distinguishes a header-only segment from one holding control
	// lines or events, without inspecting the file before a compaction cut.
	content bool
}

// ring is one session's audit segment ring with its in-memory index. The
// store's writer goroutine is its only mutator; readers snapshot offsets
// under view or take the ledger's mu for identities.
type ring struct {
	session string
	dir     string

	// Slice shape and sequence identities also hold view; other fields are writer-owned.
	segs        []segment
	file        *os.File         // newest segment, held open for appends
	appendIdle  appendIdleHandle // writer-owned append lifetime, independent of views
	seal        func(*segment)   // optional writer hook, called after closing the prior tail
	forceRotate bool
	readOnly    error
	// windowSeq is the segment of the latest indexed compaction, or zero
	// before the first retained cut. Keep it when trimming that segment:
	// every remaining seq >= windowSeq still belongs to the current window.
	// Partial recoverTail also accepts generation-validated window metadata.
	windowLost      bool                // loss since the latest compaction, guarded by view
	baselines       compactionBaselines // guarded by view; never seeded from archive
	windowSeq       uint64
	history         *historyEvidence // immutable snapshots, guarded by view
	historyAnchored bool             // writer: generation occurs in a landed RAW header

	// view guards events and ids, the in-memory index readers copy from. The
	// writer takes it only around in-memory changes, never across disk I/O.
	view            sync.RWMutex
	cacheSlots      *atomic.Int32 // store-wide limit, including pinned rings
	revision        uint64
	cached          *View  // bounded decoded snapshot, guarded by view
	invalidatePages func() // RAM-only Store result-cache invalidation, under view
	events          []eventIndex
	ids             []*wsaudit.SourceID // parallel to events; nil for an unsourced event
	// cut is set (under view) for actual segment loss. Recovery checks RAW
	// gaps against generation-bound freeze coverage before calling them lost.
	// A recreated RAW generation begins with its own recovery evidence.
	archived   bool // older RAW events moved to cold storage; guarded by view
	cut        bool
	readers    map[uint64]*segmentReader // lazy identities, guarded by view
	readerPool *segmentReaders
	unloaded   bool // a retired ring retries through the store
	// replayEvents is set only on a transient cold reader, never a resident ring.
	replayEvents *[]wsaudit.Envelope
	writeSeq     uint64
	writeOffset  int64
	writeN       int
	led          *ledger
	// Control lines written ahead of the next record, or when the writer
	// idles: loss lines in order, and the latest boundary per source.
	pendingLoss     [][]byte
	pendingFin      map[string]uint64
	inventoryNewest time.Time // mtime evidence from on-demand recovery
	lastSeen        time.Time
	bytes           int64
	// evictErr is the first segment deletion that failed since the store
	// last looked; the segment and its bytes stay accounted.
	evictErr error
}

func newRing(session, dir string) *ring {
	return &ring{session: session, dir: dir, baselines: compactionBaselines{Complete: true}, led: newLedger(), pendingFin: map[string]uint64{}, readers: map[uint64]*segmentReader{}, readerPool: &segmentReaders{now: time.Now}}
}
