package wsagent

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// liveWriter keeps one conversation's wslive state and writes it to the
// session directory: ring entries as they finish, snapshots for recovery.
// A hosted slot receives every change; file-only writers keep disk heartbeats.
type liveWriter struct {
	dir string
	st  *wslive.State
	now func() time.Time
	log io.Writer
	// beforeSnapshot refreshes daemon-owned rows in this writer's loop.
	beforeSnapshot func()
	owner          func() (func(), bool)
	// ownerRAM is owner's in-memory fence for a publish that only reaches
	// the live slot (applyRAM); owner is used when it is unset.
	ownerRAM func() (func(), bool)
	wake     func()
	slotMu   sync.Mutex
	slot     wsdashboard.HostedSlot
	// stateRev increments whenever disk-visible snapshot state changes through
	// liveWriter mutators; diskRev records the stateRev of the latest
	// successful disk snapshot write (or matching startup seed).
	stateRev uint64
	diskRev  uint64
	// seedPrev* cache the last seedSpawnRows projection (loop-owned): the
	// projected evidence, the sorted AgentRows and stateRev they left.
	// Bounded by the kept selection's evidence budget; invalidated by
	// evictions and rev/row drift. seedPrevFromSpawn proves seedPrevEvidence
	// came from seedSpawnRows's SpawnAgentEvents emitter; seedBatchCache is
	// a bounded per-agent marshaled batch-JSON cache for pre-skip and
	// partial-change reuse.
	seedPrevEvidence  []seedEvidence
	seedPrevRows      []wslive.AgentRow
	seedPrevRev       uint64
	seedPrevValid     bool
	seedPrevFromSpawn bool
	seedBatchCache    seedBatchCache
	// lastDiskHost tracks the ForDisk-projected Host at diskRev so
	// memory-only BgExec* host updates do not dirty disk snapshots.
	lastDiskHost *wslive.Host
	lastDiskAt   time.Time
	// ringDirty is loop-owned: only an attempted ring append advances the replay fence.
	ringDirty bool
	// unwritten retains only uncommitted tools; non-tool entries stay best effort.
	unwritten []wslive.RingEntry
	// cancelRingRetry and unwritten are protected by the shared ring order fence.
	cancelRingRetry func()
	// writeSnapshotFile is the atomic writer, replaceable for deterministic IO counts.
	writeSnapshotFile func(string, []byte, os.FileMode) error
	// marshalSnapshot serializes the disk snapshot (json.Marshal when nil),
	// replaceable for deterministic serialization counts in tests.
	marshalSnapshot func(wslive.Snapshot) ([]byte, error)
	// appendRing is the ring appender (wslive.AppendRingN), replaceable so a
	// test can stall one session's ring I/O under its owner locks.
	appendRing  func(string, []wslive.RingEntry) (int, error)
	observedLog *wslive.ObservedLog
	// outputRates is a lazy held append handle; pendingOutputRate is persisted
	// only with an existing snapshot recovery flush, never in apply's hot path.
	outputRates       *wslive.OutputRateLog
	pendingOutputRate *wslive.OutputRate
	// Only an observed holder agent_start supplies this real identity.
	summarySource     string
	summaryNaturalEnd bool
	// observedSeeded reports that st seeded from the whole evidence
	// store (wsdashboard.ObservedFoldSlot).
	observedSeeded bool
	// restored is what the snapshot an earlier daemon left says of agy
	// native rows, for the first replay to end (takeRestored).
	restored restoredAgyNative
	// extra and extraDisk are the session's extra file (wslive.SnapshotExtra)
	// as last read or written, and its bytes; nil when the file is missing.
	// It is rewritten ahead of a recovery snapshot write only when the
	// content to write differs.
	extra     wslive.SnapshotExtra
	extraDisk []byte
	// coverage names the holder records the state applied, written into the
	// recovery file (wslive.Snapshot.HolderID, HolderSeq); unset writes none
	// (tests that build a bare writer).
	coverage func() (holderID string, seq uint64)
	// diskHold keeps the recovery file as an earlier daemon left it while
	// a rejoin's replay has not yet folded that file's evidence (its running
	// agy native rows, its holder coverage) into the state: a write before
	// then would replace the checkpoint a second interruption recovers
	// from with one that lacks it. Snapshots still reach the live slot.
	// Loop-owned; set before the conversation's first write and cleared
	// once the replay's rows are resolved (conv.finishAgyNativeReplay).
	diskHold bool
	// batch holds every snapshot publication and write back while a
	// rejoin's fold changes many rows (beginBatch, endBatch): readers see
	// only the folded, retained roster, never an intermediate uncapped one.
	// Ring and evidence appends still go out as they happen. batchChanged
	// records that a held change needs the closing write, batchWake that a
	// held ring append owes file-only readers a wake after it. Loop-owned.
	batch, batchChanged, batchWake bool
	// streamPending tracks a file-only streaming delta skipped by throttling;
	// streamTimer schedules its trailing flush at the end of the throttle window
	// (loop-owned).
	streamPending bool
	streamTimer   *time.Timer
	// runningNativeAgents mirrors the count of running host-native subagent
	// rows (AgentKind == "") currently in st for lock-free reads off the
	// conversation loop.
	runningNativeAgents atomic.Int32
}

func (w *liveWriter) syncRunningNativeAgents() {
	if w == nil || w.st == nil {
		return
	}
	// It runs after every agent event, replays and spawn-row seeding
	// included: a whole Snapshot here (activity views, batch and model
	// copies) was the daemon's hottest allocation path.
	w.runningNativeAgents.Store(int32(w.st.RunningNativeAgents()))
}

func (w *liveWriter) hasRunningNativeAgents() bool {
	return w != nil && w.runningNativeAgents.Load() > 0
}

// beginBatch starts holding the writer's publications (batch).
func (w *liveWriter) beginBatch() {
	w.batch, w.batchChanged, w.batchWake = true, false, false
}

// endBatch ends a batch with one snapshot write of the state it left, when
// anything changed or force asks for it, then the ring wake a held append
// owed (as write orders them: snapshot first). It reports whether it wrote.
func (w *liveWriter) endBatch(force bool) bool {
	changed, wake := w.batchChanged, w.batchWake
	w.batch, w.batchChanged, w.batchWake = false, false, false
	if !changed && !force {
		return false
	}
	wrote := w.writeSnapshot()
	if changed && w.wake != nil && (wake || (w.currentSlot() == nil && wrote)) {
		w.wake()
	}
	return true
}

// restoredAgyNative is what a restored snapshot says of agy native rows: the
// rows it lists (any status), those it lists running (as listed), its write
// time, and the holder records it covers (covered, with holderID and
// coveredSeq; unset from a writer that predates them). readable is false
// when no snapshot of this session could be read. erased is set when the
// snapshot lacks coverage although a daemon that records it wrote this
// session before (wslive.SnapshotExtra.Coverage): an older writer replaced
// the file and dropped the rows it does not seed, so the file's absences
// say nothing of retention.
type restoredAgyNative struct {
	readable   bool
	updatedAt  int64
	listed     map[string]bool
	running    map[string]wslive.Agent
	covered    bool
	erased     bool
	holderID   string
	coveredSeq uint64
}

// evicted reports whether a row a replay rebuilt from records the previous
// daemon applied alone, first seen at holder record startSeq of holderID,
// was evicted by retention: the snapshot is readable and does not list it,
// and its start is one the snapshot covers. Without the snapshot's coverage
// (a writer that predates it) an unlisted row counts as evicted, unless an
// older writer replaced a file that had it (erased): that writer removes rows
// itself, so the row is rebuilt from the holder's retained records, which
// retention then bounds like any rebuilt roster. Coverage
// of another holder covers none of this one's records, a known empty
// coverage (seq 0) none of any, and a snapshot written with no holder
// (seq 0, no holder ID) none either.
func (r restoredAgyNative) evicted(id, holderID string, startSeq uint64) bool {
	if !r.readable || r.listed[id] {
		return false
	}
	if !r.covered {
		return !r.erased
	}
	return r.holderID != "" && r.holderID == holderID && startSeq <= r.coveredSeq
}

// restoredAgyNativeOf reads prev, a snapshot of session replyID.
func restoredAgyNativeOf(prev wslive.Snapshot, replyID string) restoredAgyNative {
	if prev.ReplyID != replyID {
		return restoredAgyNative{}
	}
	r := restoredAgyNative{readable: true, updatedAt: prev.UpdatedAt, listed: map[string]bool{}, running: map[string]wslive.Agent{}}
	if prev.HolderSeq != nil {
		r.covered, r.holderID, r.coveredSeq = true, prev.HolderID, *prev.HolderSeq
	}
	for _, a := range prev.Agents {
		if !strings.HasPrefix(a.ID, wslive.NativeAgyPrefix) {
			continue
		}
		r.listed[a.ID] = true
		if a.Status == wslive.StatusRunning {
			r.running[a.ID] = a
		}
	}
	return r
}

// takeRestored returns what the restored snapshot said, once: after the
// first replay ended, the writer's own state is the record a later one
// would rebuild against, readable and with nothing restored running.
func (w *liveWriter) takeRestored() restoredAgyNative {
	r := w.restored
	w.restored = restoredAgyNative{readable: true}
	return r
}

// apply applies ev and writes what it changed; it reports whether anything
// was written.
func (w *liveWriter) apply(ev wslive.Event) bool {
	return w.applyMode(ev, false)
}

// applyCoalesced publishes ev in RAM but leaves its recovery write to the
// immediately following TurnEnd snapshot.
func (w *liveWriter) applyCoalesced(ev wslive.Event) bool {
	return w.applyMode(ev, true)
}

// applyRAM applies ev and publishes it to the live slot alone, under the
// in-memory ownership fence (ownerRAM): no file is read or written. What it
// changed reaches disk with the next snapshot write.
func (w *liveWriter) applyRAM(ev wslive.Event) bool {
	// Process-local ordering precedes registration/generation/slot ownership.
	// Cover even RAM events: an unexpected ring-producing result is safe too.
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.Apply(ev, w.now().UnixMilli())
	if err != nil {
		fmt.Fprintf(w.log, "agent %s: drop %s event: %v\n", w.st.ReplyID(), ev.Kind, err)
		return false
	}
	if ev.Kind == wslive.KindAgent {
		w.syncRunningNativeAgents()
	}
	if len(res.Ring) > 0 || len(res.Observed) > 0 || res.OutputRate != nil {
		// Not a RAM-only change after all: take the file-fenced path.
		return w.write(res, nil, ev.Kind, true)
	}
	if !res.Changed {
		return false
	}
	w.stateRev++
	if w.batch {
		w.batchChanged = true
		return true
	}
	slot := w.currentSlot()
	if slot == nil {
		return true
	}
	fence := w.ownerRAM
	if fence == nil {
		fence = w.owner
	}
	if fence != nil {
		release, ok := fence()
		if !ok {
			return true
		}
		defer release()
	}
	slot.Publish(w.st.Snapshot(w.now().UnixMilli()))
	return true
}

func (w *liveWriter) applyMode(ev wslive.Event, coalesceTurnEnd bool) bool {
	// Process-local ordering precedes registration/generation/slot ownership.
	// Cover even RAM events: an unexpected ring-producing result is safe too.
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	var res wslive.Result
	var err error
	if ev.ReasoningSummary != nil || (ev.Kind == wslive.KindTurnEnd && w.st.Snapshot(w.now().UnixMilli()).Lead.ReasoningSummary != nil) {
		res, err = w.applySummary(ev)
	} else {
		res, err = w.st.Apply(ev, w.now().UnixMilli())
	}
	if err == nil && ev.Kind == wslive.KindAgent {
		w.syncRunningNativeAgents()
	}
	// A backend may attach a stable native identity to a finished reply.
	// Keep it in the existing ring source member, in the same write as the
	// text, so lost-holder-ring recovery can distinguish persisted output
	// from a genuinely missed reply without a second checkpoint file.
	if ev.Kind == wslive.KindReply && ev.Final && ev.Source != "" {
		for i := range res.Ring {
			if res.Ring[i].Kind == wslive.RingReply {
				res.Ring[i].Source = ev.Source
			}
		}
	}
	changed := w.writeWithStream(res, err, ev.Kind, coalesceTurnEnd, streamSnapshotEvent(ev))
	if w.owner != nil {
		w.retrySummaries()
	}
	return changed
}

func (w *liveWriter) clearReplayedCompaction() {
	if w.st.ClearReplayedCompaction(w.now().UnixMilli()) {
		w.stateRev++
	}
}

// applyQuiet applies a replayed event to the state alone: its ring entries
// were written under an earlier daemon, and the snapshot is written once
// the replay ends.
func (w *liveWriter) applyQuiet(ev wslive.Event) {
	res, err := w.st.Apply(ev, w.now().UnixMilli())
	if err == nil {
		if res.Changed {
			w.stateRev++
		}
		if ev.Kind == wslive.KindAgent {
			w.syncRunningNativeAgents()
		}
		w.writeObserved(res.Observed)
		w.holdOutputRate(res.OutputRate)
	}
}

// card applies a tracker card reference the lead showed, as apply does.
func (w *liveWriter) card(ref wslive.CardRef) bool {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.Card(ref, w.now().UnixMilli())
	return w.write(res, err, wslive.RingCard, false)
}

// ui applies a dashboard UI command the lead sent, as apply does.
func (w *liveWriter) ui(cmd wslive.UICommand) bool {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.UI(cmd, w.now().UnixMilli())
	return w.write(res, err, wslive.RingUI, false)
}

// notice writes a typed failure line, as apply does.
func (w *liveWriter) notice(n wslive.Notice) bool {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	defer releaseOrder()
	res, err := w.st.Notice(n, w.now().UnixMilli())
	return w.write(res, err, wslive.RingNotice, false)
}

// setHost replaces the snapshot's host state and, unless quiet, writes the
// snapshot when it changed, which it reports.
func (w *liveWriter) setHost(h *wslive.Host, quiet bool) bool {
	if !w.st.SetHost(h) {
		return false
	}
	if w.stateRev != w.diskRev || !reflect.DeepEqual(diskHostCopy(h), w.lastDiskHost) {
		w.stateRev++
	}
	if !quiet {
		w.writeSnapshot()
	}
	return true
}

func diskHostCopy(h *wslive.Host) *wslive.Host {
	if h == nil {
		return nil
	}
	c := *h
	c.BgExecCount, c.BgExecSelf, c.BgExecDesc = 0, 0, 0
	if reflect.DeepEqual(c, wslive.Host{}) {
		return nil
	}
	return &c
}
