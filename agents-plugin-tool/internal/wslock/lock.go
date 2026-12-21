// Package wslock coordinates folder-queue locks in a per-lane directory.
// Records are type-5 interprocess protocol files published atomically as
// v1_<boot>_<ticket:020d>_<uuid>_<generation:020d>_<phase>, containing JSON
// {version:1, identity, capacity, priority, owner?, exclusive, yield_capable?,
// slot?, slots?}. Controllers cache peer identities and slot metadata.
// Unchanged generations never reopen.
// Use one Lock instance per attempt: a second Acquire while it owns an
// attempt returns ErrBusy by design.
package wslock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

var (
	ErrProtocol       = errors.New("wslock: incompatible or malformed protocol")
	ErrNamespace      = errors.New("wslock: foreign process namespace")
	ErrDomainNotEmpty = errors.New("wslock: domain is not proven empty")
	ErrAccessDenied   = errors.New("wslock: access denied while fencing domain")
	ErrBusy           = errors.New("wslock: controller already has an attempt")
	// ErrLeaseAbandoned reports ReleaseContext on a lease whose local
	// resources Abandon already closed; its lock record stays for reaping.
	ErrLeaseAbandoned = errors.New("wslock: lease abandoned without release")
	// ErrAttemptNotFound is the positive marker carried only by the explicit
	// absent-attempt return from Lock.Fence. It preserves
	// errors.Is(err, os.ErrNotExist) for existing callers, but a generic
	// ENOENT from a raced record load, a snapshot/list failure, or a domain
	// probe joined with ErrDomainNotEmpty never carries it.
	ErrAttemptNotFound = errors.New("wslock: attempt not found")
)

// attemptNotFoundError is the sole source of ErrAttemptNotFound. Its text
// matches the historical fmt.Errorf("wslock: attempt %s: %w", id,
// os.ErrNotExist) exactly, and Unwrap preserves os.ErrNotExist matching.
type attemptNotFoundError struct{ id string }

func (e attemptNotFoundError) Error() string {
	return fmt.Sprintf("wslock: attempt %s: %s", e.id, os.ErrNotExist)
}
func (e attemptNotFoundError) Is(target error) bool { return target == ErrAttemptNotFound }
func (e attemptNotFoundError) Unwrap() error        { return os.ErrNotExist }

// Workspace identifies an isolated remote workspace. Nil metadata means a legacy
// or local attempt whose workspace cannot safely be inferred by a pruner.
type Workspace struct {
	Project     string `json:"project"`
	WorktreeKey string `json:"worktree_key"`
	Lane        string `json:"lane"`
}

func copyWorkspace(w *Workspace) *Workspace {
	if w == nil {
		return nil
	}
	v := *w
	return &v
}

const (
	gateTimeout         = 10 * time.Second
	acquireDrainTimeout = 3 * time.Second
)

type Options struct {
	Workspace *Workspace
	// QueuedCancel publishes an optional atomic queued-cancellation gate.
	QueuedCancel bool
	Heartbeat    time.Duration
	Poll         time.Duration
	SuspectAfter time.Duration
	// Now is an awake monotonic clock, replaceable for deterministic suspicion tests.
	Now func() time.Duration
	// Event observes protocol boundaries synchronously; callbacks must not block.
	Event func(Event)
	// Clock returns wall time for acquired_at stamps, cooldown checks and host
	// samples; nil selects time.Now. Peers on one host share this clock.
	Clock func() time.Time
	// HostSampler opens the elastic admission sampler, lazily and at most once
	// per attempt (3293); nil selects wsostelemetry.NewHostSampler.
	HostSampler     func() wsostelemetry.Sampler
	elasticQoSTicks elasticQoSTicks
	// Tests can force a second scan and publish a peer between gates.
	beforeExtraGate func()
	// Each tentative held claim gets its own clock, independent of queue time.
	gateContext func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}
type Event struct {
	Kind, Attempt string
	Identity      Identity
}
type FileIO struct{ Opens, Reads, Writes, Renames, Unlinks, Stats, Listings, Touches, Closes, Mkdirs uint64 }

func (c FileIO) Total() uint64 {
	return c.Opens + c.Reads + c.Writes + c.Renames + c.Unlinks + c.Stats + c.Listings + c.Touches + c.Closes + c.Mkdirs
}

type counters struct{ opens, reads, writes, renames, unlinks, stats, listings, touches, closes, mkdirs atomic.Uint64 }

type Lock struct {
	dir       string
	directory *os.File
	boot      string
	namespace uint64
	options   Options
	io        counters
	peers     map[string]*peer
	mu        sync.Mutex
	peersMu   sync.Mutex
	scanMu    sync.Mutex
	scanSeq   atomic.Uint64
	busy      bool
}
type peer struct {
	suspicionMu sync.Mutex
	identity    Identity
	domain      Domain
	suspicion   suspicion
	epoch       uint64
	generation  uint64
	phase       string
	metaMu      sync.RWMutex
	slotMeta    slotMeta
	workspace   *Workspace
}

func (p *peer) metadata() slotMeta {
	p.metaMu.RLock()
	defer p.metaMu.RUnlock()
	return p.slotMeta
}

// A rename can leave loadPeer with an older record, and a concurrent
// snapshot can refresh it. Retain its demand but only trust yield support
// for the waiting generation we actually listed.
func (p *peer) waiterMetadata(e entry) slotMeta {
	p.metaMu.RLock()
	defer p.metaMu.RUnlock()
	meta := p.slotMeta
	if p.generation != e.generation || p.phase != e.phase {
		meta.YieldCapable = false
	}
	return meta
}

func (p *peer) workspaceIdentity() *Workspace {
	p.metaMu.RLock()
	defer p.metaMu.RUnlock()
	return copyWorkspace(p.workspace)
}

type record struct {
	Workspace *Workspace `json:"workspace,omitempty"`
	Version   int        `json:"version"`
	Identity  Identity   `json:"identity"`
	Capacity  int        `json:"capacity"`
	Priority  string     `json:"priority"`
	Owner     string     `json:"owner,omitempty"`
	Exclusive bool       `json:"exclusive"`
	Slot      int        `json:"slot,omitempty"`
	Slots     []int      `json:"slots,omitempty"`
	// YieldCapable is advertised on every phase. Older leases omit it.
	YieldCapable bool `json:"yield_capable,omitempty"`
	// AcquiredAt (Unix ms) and Tier are written with every held phase; old
	// binaries ignore them. Absent acquired_at means past cooldown and oldest
	// in FIFO rank (3284).
	AcquiredAt int64  `json:"acquired_at,omitempty"`
	Tier       string `json:"tier,omitempty"`
}
type entry struct {
	boot, id, phase, name string
	ticket, generation    uint64
}

func (e entry) less(other entry) bool {
	return e.ticket < other.ticket || e.ticket == other.ticket && e.id < other.id
}
func (e entry) filename() string {
	return fmt.Sprintf("v1_%s_%020d_%s_%020d_%s", e.boot, e.ticket, e.id, e.generation, e.phase)
}

func parseEntry(name string) (entry, error) {
	parts := strings.Split(name, "_")
	if len(parts) != 6 || parts[0] != "v1" {
		return entry{}, fmt.Errorf("%w: %s", ErrProtocol, name)
	}
	ticket, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || len(parts[2]) != 20 {
		return entry{}, ErrProtocol
	}
	generation, err := strconv.ParseUint(parts[4], 10, 64)
	if err != nil || len(parts[4]) != 20 {
		return entry{}, ErrProtocol
	}
	if _, err := uuid.Parse(parts[3]); err != nil || parts[1] == "" || parts[5] == "" {
		return entry{}, ErrProtocol
	}
	return entry{boot: parts[1], ticket: ticket, id: parts[3], generation: generation, phase: parts[5], name: name}, nil
}

// New opens one held directory handle. An empty path selects the OS user root;
// explicit paths select a lane directory (see LaneDir).
func New(dir string, options Options) (*Lock, error) {
	if dir == "" {
		var err error
		dir, err = Root()
		if err != nil {
			return nil, err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if options.Heartbeat <= 0 {
		options.Heartbeat = 5 * time.Second
	}
	if options.Poll <= 0 {
		options.Poll = 50 * time.Millisecond
	}
	if options.SuspectAfter <= 0 {
		options.SuspectAfter = 15 * time.Second
	}
	if options.Now == nil {
		options.Now = monotonicNow
	}
	if options.Clock == nil {
		options.Clock = time.Now
	}
	if options.HostSampler == nil {
		options.HostSampler = wsostelemetry.NewHostSampler
	}
	if options.gateContext == nil {
		options.gateContext = context.WithTimeout
	}
	options.Workspace = copyWorkspace(options.Workspace)
	l := &Lock{dir: dir, options: options, peers: make(map[string]*peer)}
	l.io.mkdirs.Add(1)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err = localFilesystem(dir); err != nil {
		return nil, err
	}
	l.io.mkdirs.Add(1)
	if err = os.MkdirAll(filepath.Join(dir, ".tmp"), 0700); err != nil {
		return nil, err
	}
	l.boot, l.namespace, err = bootIdentity()
	if err != nil {
		return nil, err
	}
	l.io.opens.Add(1)
	l.directory, err = os.Open(dir)
	if err != nil {
		return nil, err
	}
	return l, nil
}
func (l *Lock) CountFileIO() FileIO {
	c := &l.io
	return FileIO{c.opens.Load(), c.reads.Load(), c.writes.Load(), c.renames.Load(), c.unlinks.Load(), c.stats.Load(), c.listings.Load(), c.touches.Load(), c.closes.Load(), c.mkdirs.Load()}
}
func (l *Lock) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy {
		return ErrBusy
	}
	l.peersMu.Lock()
	peers := make([]Domain, 0, len(l.peers))
	for id, p := range l.peers {
		if p.domain != nil {
			peers = append(peers, p.domain)
		}
		delete(l.peers, id)
	}
	l.peersMu.Unlock()
	for _, d := range peers {
		_ = d.Close()
	}
	l.io.closes.Add(1)
	return l.directory.Close()
}
func (l *Lock) event(kind, id string, identity Identity) {
	if l.options.Event != nil {
		l.options.Event(Event{kind, id, identity})
	}
}
func (l *Lock) remove(name string) error {
	l.io.unlinks.Add(1)
	err := removeFile(filepath.Join(l.dir, name))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (l *Lock) namesSeq() ([]string, uint64, error) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	l.io.listings.Add(1)
	seq := l.scanSeq.Add(1)
	names, err := directoryNames(l.directory)
	if err != nil {
		return nil, 0, err
	}
	return names, seq, nil
}
func (l *Lock) names() ([]string, error) {
	names, _, err := l.namesSeq()
	return names, err
}
func (l *Lock) list() ([]entry, error) {
	return l.listContext(context.Background())
}
func (l *Lock) listContext(ctx context.Context) ([]entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	names, seq, err := l.namesSeq()
	if err != nil {
		return nil, err
	}
	latest := make(map[string]entry)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name == ".tmp" {
			continue
		}
		e, err := parseEntry(name)
		if err != nil {
			return nil, err
		}
		// Foreign boots and done records cannot execute; G4 does not open them.
		if e.boot != l.boot || e.phase == "done" {
			l.discardPeer(e.id)
			if err = l.remove(name); err != nil {
				return nil, err
			}
			continue
		}
		prior, ok := latest[e.id]
		if !ok || e.generation > prior.generation {
			latest[e.id] = e
		}
	}
	l.reconcilePeers(latest, seq)
	entries := make([]entry, 0, len(latest))
	for _, e := range latest {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].less(entries[j]) })
	return entries, nil
}
func (l *Lock) loadPeer(e entry) (*peer, error) {
	l.peersMu.Lock()
	defer l.peersMu.Unlock()
	p := l.peers[e.id]
	if p != nil && p.generation == e.generation {
		return p, nil
	}
	loadSeq := l.scanSeq.Add(1)
	l.io.opens.Add(1)
	f, err := openReadFile(filepath.Join(l.dir, e.name))
	if err != nil {
		// A rename raced enumeration. Keep the previous identity, held handle,
		// suspicion and slots until the next successful generation refresh.
		if os.IsNotExist(err) && p != nil {
			return p, nil
		}
		return nil, err
	}
	l.io.reads.Add(1)
	var r record
	err = json.NewDecoder(f).Decode(&r)
	l.io.closes.Add(1)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	if r.Version != 1 || r.Identity.Boot != e.boot || r.Identity.PID <= 0 || r.Identity.Start == 0 || r.Identity.Domain != e.id {
		return nil, ErrProtocol
	}
	if r.Identity.Namespace != l.namespace {
		return nil, ErrNamespace
	}
	if p != nil && p.identity != r.Identity {
		// A domain UUID identifies one immutable OS identity. Reusing it would
		// invalidate handles held by concurrent Snapshot/Fence readers.
		return nil, ErrProtocol
	}
	if p == nil {
		d, err := openDomain(r.Identity)
		if err != nil {
			return nil, err
		}
		p = &peer{identity: r.Identity, domain: d}
		l.peers[e.id] = p
	}
	p.metaMu.Lock()
	p.workspace = copyWorkspace(r.Workspace)
	p.slotMeta = slotMeta{Legacy: r.Capacity <= 0, Slot: r.Slot, Slots: r.Slots,
		Exclusive: r.Exclusive, Priority: r.Priority, Owner: r.Owner, Capacity: r.Capacity,
		AcquiredAt: r.AcquiredAt, Tier: r.Tier, YieldCapable: r.YieldCapable}
	p.generation, p.phase, p.epoch = e.generation, e.phase, loadSeq
	p.metaMu.Unlock()
	return p, nil
}
func (l *Lock) discardPeer(id string) {
	l.peersMu.Lock()
	p := l.peers[id]
	if p != nil {
		delete(l.peers, id)
	}
	l.peersMu.Unlock()
	if p != nil && p.domain != nil {
		_ = p.domain.Close()
	}
}
func (l *Lock) reconcilePeers(latest map[string]entry, seq uint64) {
	var stale []Domain
	l.peersMu.Lock()
	for id, p := range l.peers {
		if _, ok := latest[id]; ok {
			if seq > p.epoch {
				p.epoch = seq
			}
			continue
		}
		// Preserve peers loaded concurrently after this directory scan started.
		if p.epoch > seq {
			continue
		}
		if p.domain != nil {
			stale = append(stale, p.domain)
		}
		delete(l.peers, id)
	}
	l.peersMu.Unlock()
	for _, d := range stale {
		_ = d.Close()
	}
}
func (l *Lock) cleanup(id string) error {
	return l.cleanupContext(context.Background(), id)
}
func (l *Lock) cleanupContext(ctx context.Context, id string) error {
	// Only callers with a prior emptiness proof may invoke this G3 path.
	names, err := l.names()
	if err != nil {
		return err
	}
	// Take the cancellable gate before unlinking the record. An interrupted
	// Windows retry must leave the peer discoverable for a later reap.
	return withQueueGate(ctx, l.dir, id, func() error {
		for _, name := range names {
			e, parseErr := parseEntry(name)
			if parseErr == nil && e.id == id {
				if err := l.remove(name); err != nil {
					return err
				}
			}
		}
		return l.removeQueueMarkers(id)
	})
}
func (l *Lock) inspect(ctx context.Context, e entry) (suspected, removed bool, err error) {
	p, err := l.loadPeer(e)
	if os.IsNotExist(err) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	switch p.domain.Probe() {
	case Dead:
		// A dead supervisor can leave live descendants. Fence and drain before G3.
		if err = p.domain.Fence(ctx); err != nil {
			return false, false, err
		}
		empty, err := domainEmpty(ctx, p.domain)
		if err != nil || !empty {
			return false, false, errors.Join(ErrDomainNotEmpty, err)
		}
		if err = l.cleanupContext(ctx, e.id); err != nil {
			return false, false, err
		}
		l.discardPeer(e.id)
		l.event("Reaped", e.id, p.identity)
		return false, true, nil
	case Unknown:
		return false, false, nil
	}
	l.io.stats.Add(1)
	info, err := statFile(filepath.Join(l.dir, e.name))
	if os.IsNotExist(err) {
		// The already loaded peer may be in a generation rename; retain its demand.
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	p.suspicionMu.Lock()
	suspected = p.suspicion.sample(l.options.Now(), info.ModTime().UnixNano(), l.options.SuspectAfter)
	p.suspicionMu.Unlock()
	if suspected && e.phase != "waiting" {
		l.event("SuspectedAlive", e.id, p.identity)
	}
	return suspected, false, nil
}

// suspicion measures consecutive observations in awake time. A pause discards
// evidence; stale wall-clock mtime alone never authorizes killing an alive peer.
type suspicion struct {
	initialized     bool
	last, unchanged time.Duration
	mtime           int64
}

func (s *suspicion) sample(now time.Duration, mtime int64, threshold time.Duration) bool {
	if !s.initialized || now < s.last || now-s.last > 3*time.Second || mtime != s.mtime {
		s.initialized = true
		s.unchanged = now
		s.mtime = mtime
	}
	s.last = now
	return now-s.unchanged >= threshold
}

type Lease struct {
	Slot      int
	Slots     []int
	Capacity  int
	Exclusive bool
	Priority  string
	Owner     string
	// BaseSlots is the guaranteed base capacity (Capacity on static lanes).
	BaseSlots int
	// AcquiredAt (Unix ms) and Tier describe the held claim; both are zero
	// while waiting.
	AcquiredAt int64
	Tier       string
	lock       *Lock
	domain     Domain
	entry      entry
	file       *os.File
	stop       chan struct{}
	stopped    chan struct{}
	stopOnce   sync.Once
	fileMu     sync.Mutex
	released   bool
	abandoned  bool
	elastic    *EffectiveElastic
	guardPath  bool
	// Reused by the Windows held QoS monitor after admission.
	sampler          wsostelemetry.Sampler
	qosStop, qosDone chan struct{}
	qosStopOnce      sync.Once
}

func (a *Lease) publish(phase string) error {
	next := a.entry
	next.generation++
	next.phase = phase
	next.name = next.filename()
	if phase == "waiting" {
		a.guardPath = false
		a.Slots = nil
		a.Slot = 0
		a.AcquiredAt = 0
		a.Tier = ""
	}
	data, err := json.Marshal(record{Version: 1, Identity: a.domain.Identity(), Workspace: a.lock.options.Workspace,
		Capacity: a.Capacity, Priority: a.Priority, Owner: a.Owner, Exclusive: a.Exclusive,
		Slot: a.Slot, Slots: a.Slots, AcquiredAt: a.AcquiredAt, Tier: a.Tier, YieldCapable: true})
	if err != nil {
		return err
	}
	temp := filepath.Join(a.lock.dir, ".tmp", next.id+"-"+strconv.FormatUint(next.generation, 10))
	a.lock.io.opens.Add(1)
	f, err := createPublication(temp)
	if err != nil {
		return err
	}
	a.lock.io.writes.Add(1)
	_, err = f.Write(data)
	if err == nil {
		a.lock.io.renames.Add(1)
		err = publishFile(f, filepath.Join(a.lock.dir, next.name))
	}
	if err != nil {
		a.lock.io.closes.Add(1)
		_ = f.Close()
		_ = os.Remove(temp)
		return err
	}
	a.lock.event("Published:"+phase, next.id, a.domain.Identity())
	a.fileMu.Lock()
	prior := a.file
	a.file = f
	a.fileMu.Unlock()
	// G1: n+1 is visible before n is removed.
	old := a.entry
	a.entry = next
	if prior != nil {
		a.lock.io.closes.Add(1)
		_ = prior.Close()
		if err = a.lock.remove(old.name); err != nil {
			return err
		}
	}
	a.lock.event(phase, next.id, a.domain.Identity())
	return nil
}

// stopHeartbeat stops the heartbeat goroutine once and joins it, so release,
// a failed acquisition and Abandon never double-close a.stop.
func (a *Lease) stopHeartbeat() {
	a.stopOnce.Do(func() { close(a.stop) })
	<-a.stopped
}
func (a *Lease) heartbeat() {
	defer close(a.stopped)
	ticker := time.NewTicker(a.lock.options.Heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-ticker.C:
			a.fileMu.Lock()
			if a.file != nil {
				a.lock.io.touches.Add(1)
				_ = touchFile(a.file)
			}
			a.fileMu.Unlock()
		}
	}
}
func (a *Lease) pause(ctx context.Context) error {
	timer := time.NewTimer(a.lock.options.Poll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

const peerChurnCooldownMax = time.Second

type peerChurnState struct {
	next   time.Duration
	delay  time.Duration
	latest *ProofChurnError
}

func nextPeerChurnDelay(prev, poll time.Duration) time.Duration {
	base := prev
	if base <= 0 {
		base = poll
	}
	if base <= 0 {
		return 0
	}
	// Cap before doubling so large Poll or previous delays cannot overflow time.Duration.
	if base >= peerChurnCooldownMax/2 {
		return peerChurnCooldownMax
	}
	return base * 2
}

func nextPeerChurnAt(now, delay time.Duration) time.Duration {
	if delay <= 0 {
		return now
	}
	if now > math.MaxInt64-delay {
		return math.MaxInt64
	}
	return now + delay
}

func prunePeerChurn(churning map[string]peerChurnState, entries []entry) {
	if len(churning) == 0 {
		return
	}
	present := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		present[e.id] = struct{}{}
	}
	for id := range churning {
		if _, ok := present[id]; !ok {
			delete(churning, id)
		}
	}
}

// joinPeerChurnOnDeadline joins active peer *ProofChurnError values onto waitErr
// only on an actual context.DeadlineExceeded exit. User cancellation must
// keep ctx.Err() free of peer churn so callers checking clean cancellation
// (such as lockCanceledCleanly in cmd/ws-mcp/lock.go) do not misclassify stop
// exits as protocol failures. Use the context governing the current wait,
// including the tentative claim deadline when armed.
func joinPeerChurnOnDeadline(waitErr error, ctx context.Context, churning map[string]peerChurnState) error {
	if waitErr == nil || len(churning) == 0 {
		return waitErr
	}
	if !errors.Is(waitErr, context.DeadlineExceeded) || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return waitErr
	}
	ids := make([]string, 0, len(churning))
	for id, st := range churning {
		if st.latest != nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return waitErr
	}
	sort.Strings(ids)
	errs := make([]error, 0, 1+len(ids))
	errs = append(errs, waitErr)
	for _, id := range ids {
		errs = append(errs, churning[id].latest)
	}
	return errors.Join(errs...)
}

// Acquire's supplied domain must already exist and must not start critical
// work until Acquire returns. The controller does not belong to that domain.
func (l *Lock) Acquire(ctx context.Context, d Domain) (*Lease, error) {
	return l.AcquireWithOptions(ctx, d, AcquireOptions{})
}

// AcquireWithOptions admits a slot claim, publishing before gate verification.
func (l *Lock) AcquireWithOptions(ctx context.Context, d Domain, opts AcquireOptions) (lease *Lease, err error) {
	opts, err = opts.normalized()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	if l.busy {
		l.mu.Unlock()
		return nil, ErrBusy
	}
	l.busy = true
	l.mu.Unlock()
	// After publication only ReleaseContext or Abandon clears busy. Clearing
	// it twice could race the next acquisition on this Lock.
	published := false
	defer func() {
		if err != nil && !published {
			l.mu.Lock()
			l.busy = false
			l.mu.Unlock()
		}
	}()
	identity := d.Identity()
	if identity.Boot != l.boot || identity.Namespace != l.namespace {
		return nil, ErrNamespace
	}
	if _, parseErr := uuid.Parse(identity.Domain); parseErr != nil {
		return nil, fmt.Errorf("wslock: invalid domain UUID: %w", parseErr)
	}
	if d.Probe() != Alive {
		return nil, errors.New("wslock: supervisor must be alive before publication")
	}
	entries, err := l.list()
	if err != nil {
		return nil, err
	}
	var ticket, maxUser uint64
	for _, e := range entries {
		if e.ticket > ticket {
			ticket = e.ticket
		}
		if e.ticket < normalTicketBase && e.ticket > maxUser {
			maxUser = e.ticket
		}
	}
	if opts.Priority == PriorityUser && maxUser+1 < normalTicketBase {
		ticket = maxUser
	} else if opts.Priority == PriorityNormal && ticket < normalTicketBase-1 {
		ticket = normalTicketBase - 1
	}
	if ticket == math.MaxUint64 {
		return nil, errors.New("wslock: ticket overflow")
	}
	a := &Lease{BaseSlots: opts.BaseSlots, elastic: opts.Elastic, Capacity: opts.Capacity, Exclusive: opts.Exclusive,
		Priority: opts.Priority, Owner: opts.Owner, lock: l, domain: d,
		entry: entry{boot: l.boot, ticket: ticket + 1, id: identity.Domain}, stop: make(chan struct{}), stopped: make(chan struct{})}
	defer func() {
		if err != nil || !keepSamplerWhileHeld(a) {
			a.closeSampler()
		}
	}()
	var window elasticWindow
	if err = a.prepareQueueGate(ctx); err != nil {
		return nil, err
	}
	if err = a.publish("waiting"); err != nil {
		if l.options.QueuedCancel {
			err = errors.Join(err, l.removeQueueGate(identity.Domain))
		}
		return nil, err
	}
	published = true
	go a.heartbeat()
	var churning map[string]peerChurnState
	waitCtx := ctx
	var cancelGate context.CancelFunc
	disarmGate := func() {
		if cancelGate != nil {
			cancelGate()
			waitCtx, cancelGate = ctx, nil
		}
	}
	returnToQueue := func() error {
		if err := waitCtx.Err(); err != nil {
			return err
		}
		disarmGate()
		return a.publish("waiting")
	}
	defer func() {
		err = joinPeerChurnOnDeadline(err, waitCtx, churning)
		disarmGate()
		if err != nil {
			err = errors.Join(err, a.withdrawAcquisition())
		}
	}()
	for {
		if ctxErr := waitCtx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if d.Probe() != Alive {
			return nil, errors.New("wslock: own supervisor died")
		}
		entries, err = l.listContext(waitCtx)
		if err != nil {
			return nil, err
		}
		prunePeerChurn(churning, entries)
		var occupancy laneOccupancy
		var queue ownerQueue
		for _, other := range entries {
			if err = waitCtx.Err(); err != nil {
				return nil, err
			}
			if other.id == a.entry.id {
				continue
			}
			st, hasChurn := churning[other.id]
			var suspected, removed bool
			if !hasChurn || l.options.Now() >= st.next {
				var inspectErr error
				suspected, removed, inspectErr = l.inspect(waitCtx, other)
				if inspectErr != nil {
					var churn *ProofChurnError
					if !errors.As(inspectErr, &churn) || churn == nil {
						return nil, inspectErr
					}
					// Keep the unverified dead-holder record intact and count
					// its slots/queue demand while backing off re-proofs.
					if churning == nil {
						churning = make(map[string]peerChurnState)
					}
					delay := nextPeerChurnDelay(st.delay, l.options.Poll)
					churning[other.id] = peerChurnState{
						next:   nextPeerChurnAt(l.options.Now(), delay),
						delay:  delay,
						latest: churn,
					}
					suspected, removed = false, false
				} else {
					delete(churning, other.id)
				}
			}
			if removed {
				continue
			}
			p, loadErr := l.loadPeer(other)
			if os.IsNotExist(loadErr) {
				delete(churning, other.id)
				continue
			}
			if loadErr != nil {
				return nil, loadErr
			}
			if other.phase != "waiting" {
				meta := p.metadata()
				occupancy.addHeld(meta, a.Capacity, other.less(a.entry))
				if a.entry.phase == "waiting" {
					queue.addHeld(other, meta)
				}
			} else if a.entry.phase == "waiting" && !suspected {
				queue.addWaiter(other, p.waiterMetadata(other))
			}
		}
		blocked := occupancy.conflicts(a.Slots, a.Capacity, a.Exclusive)
		withdraw := a.entry.phase == "held" && occupancy.conflictsWithSmaller(a.Slots, a.Capacity, a.Exclusive)
		cooldownWithdrawal := a.entry.phase == "held" && a.cooldownConflict(occupancy)
		withdraw = withdraw || cooldownWithdrawal
		if a.entry.phase == "waiting" {
			// Full occupancy blocks every admission path without ranking.
			if occupancy.count < a.Capacity {
				occupancy.ahead = queue.ahead(a)
			}
			blocked = occupancy.count+occupancy.ahead >= a.Capacity
			if a.Exclusive {
				blocked = occupancy.count != 0 || occupancy.ahead != 0
			} else if a.elastic != nil {
				a.guardPath = false
				blocked = occupancy.count+occupancy.ahead >= a.BaseSlots
				if blocked && occupancy.ahead == 0 && occupancy.count < a.Capacity {
					blocked = !a.elasticGuard(&window, occupancy.maxAcquiredAt)
					a.guardPath = !blocked
				}
			}
		}
		// A cooldown loser must wait for a new scan, never re-claim using the
		// pre-withdrawal occupancy in this iteration.
		if cooldownWithdrawal {
			blocked = true
		}
		if blocked {
			l.event("Blocked", a.entry.id, identity)
		}
		if withdraw {
			if err = returnToQueue(); err != nil {
				return nil, err
			}
		}
		if !blocked {
			if ctxErr := waitCtx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if a.entry.phase == "waiting" {
				if a.Exclusive {
					a.Slots = make([]int, a.Capacity)
					for i := range a.Slots {
						a.Slots[i] = i
					}
				} else {
					for i := 0; i < a.Capacity; i++ {
						if occupancy.mask&(uint64(1)<<uint(i)) == 0 {
							a.Slots = []int{i}
							break
						}
					}
				}
				a.Slot = a.Slots[0]
				a.AcquiredAt = l.options.Clock().UnixMilli()
				if a.elastic != nil {
					a.Tier = TierBase
					if !a.Exclusive && a.Slot >= a.BaseSlots {
						a.Tier = TierElastic
					}
				}
				waitCtx, cancelGate = l.options.gateContext(ctx, gateTimeout)
				if err = a.publish("held"); err != nil {
					return nil, err
				}
				continue
			}
			// R2: Darwin performs a second fresh directory enumeration at the gate.
			clean := true
			scans := gateScans()
			if l.options.beforeExtraGate != nil {
				scans = max(scans, 2)
			}
			for n := 1; n < scans; n++ {
				if l.options.beforeExtraGate != nil {
					l.options.beforeExtraGate()
				}
				extra, scanErr := l.listContext(waitCtx)
				if scanErr != nil {
					return nil, scanErr
				}
				prunePeerChurn(churning, extra)
				var extraOccupancy laneOccupancy
				for _, other := range extra {
					if err = waitCtx.Err(); err != nil {
						return nil, err
					}
					if other.id != a.entry.id && other.phase != "waiting" {
						p, loadErr := l.loadPeer(other)
						if os.IsNotExist(loadErr) {
							delete(churning, other.id)
							clean = false
							continue
						}
						if loadErr != nil {
							return nil, loadErr
						}
						extraOccupancy.addHeld(p.metadata(), a.Capacity, other.less(a.entry))
					}
				}
				if a.cooldownConflict(extraOccupancy) {
					clean = false
					l.event("Blocked", a.entry.id, identity)
					if err = returnToQueue(); err != nil {
						return nil, err
					}
					break
				}
				if extraOccupancy.conflicts(a.Slots, a.Capacity, a.Exclusive) {
					clean = false
				}
			}
			if clean {
				if ctxErr := waitCtx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				if d.Probe() != Alive {
					return nil, errors.New("wslock: own supervisor died at gate")
				}
				if err = a.claimQueueGate(waitCtx); err != nil {
					if errors.Is(err, errQueueCancelled) {
						// Dequeue won. Drop the tentative held phase, then let
						// the caller mark its user stop before we exit. The
						// consumed token prevents any subsequent admission.
						disarmGate()
						if err = a.publish("waiting"); err != nil {
							return nil, err
						}
						l.event("QueueCancelled", a.entry.id, identity)
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return nil, err
				}
				if err = waitCtx.Err(); err != nil {
					return nil, err
				}
				l.event("Acquired", a.entry.id, identity)
				if err = waitCtx.Err(); err != nil {
					return nil, err
				}
				// QoS belongs to the caller. Its synchronous setup still
				// precedes the final handoff of this tentative lease.
				a.startElasticQoS(ctx)
				if err = waitCtx.Err(); err != nil {
					return nil, err
				}
				return a, nil
			}
		}
		if ctxErr := waitCtx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err = a.pause(waitCtx); err != nil {
			return nil, err
		}
	}
}

// A failed acquisition has no caller to release the lease. Fence independently
// of the failed wait, then let ReleaseContext prove emptiness and finish.
// Even a partial finish can leave a live record handle for Abandon to close.
func (a *Lease) withdrawAcquisition() error {
	a.stopElasticQoS()
	a.stopHeartbeat()
	fenceCtx, cancelFence := context.WithTimeout(context.Background(), acquireDrainTimeout)
	err := a.domain.Fence(fenceCtx)
	cancelFence()
	if err != nil {
		return errors.Join(ErrDomainNotEmpty, err, a.Abandon())
	}
	releaseCtx, cancelRelease := context.WithTimeout(context.Background(), acquireDrainTimeout)
	defer cancelRelease()
	if err := a.ReleaseContext(releaseCtx); err != nil {
		return errors.Join(err, a.Abandon())
	}
	return nil
}

func (a *Lease) finish() error {
	defer a.closeSampler()
	if err := a.publish("done"); err != nil {
		return err
	}
	// Remove all obsolete generations, including leftovers of a failed unlink.
	names, err := a.lock.names()
	if err != nil {
		return err
	}
	for _, name := range names {
		e, parseErr := parseEntry(name)
		if parseErr == nil && e.id == a.entry.id && name != a.entry.name {
			if err = a.lock.remove(name); err != nil {
				return err
			}
		}
	}
	a.fileMu.Lock()
	a.lock.io.closes.Add(1)
	err = a.file.Close()
	a.file = nil
	a.fileMu.Unlock()
	if err != nil {
		return err
	}
	if err = a.lock.remove(a.entry.name); err != nil {
		return err
	}
	if a.lock.options.QueuedCancel {
		return a.lock.removeQueueGate(a.entry.id)
	}
	return nil
}
func (a *Lease) Release() error { return a.ReleaseContext(context.Background()) }

// ReleaseContext releases the lease after its domain's empty check, which
// reuses a successful fence proof and otherwise is bounded by ctx. On failure
// the lease and its lock record stay held for dead-holder reaping, and the
// error joins ErrDomainNotEmpty with the cause (possibly *ProofChurnError).
func (a *Lease) ReleaseContext(ctx context.Context) error {
	// Join before Empty/finish: the monitor owns the sampler and touches the domain.
	a.stopElasticQoS()
	if a.released {
		return nil
	}
	if a.abandoned {
		return ErrLeaseAbandoned
	}
	empty, err := domainEmpty(ctx, a.domain)
	if err != nil || !empty {
		return errors.Join(ErrDomainNotEmpty, err)
	}
	a.stopHeartbeat()
	if err = a.finish(); err != nil {
		return err
	}
	a.released = true
	a.lock.mu.Lock()
	a.lock.busy = false
	a.lock.mu.Unlock()
	return nil
}

// Abandon closes an unreleased lease's local resources without releasing its
// slot: it joins the elastic QoS monitor and heartbeat, closes the sampler and
// held record handle, and clears the Lock's busy state so Lock.Close can close
// the directory. It never proves the domain empty or removes the lock record
// or queue gate; they stay on disk for dead-holder reaping, which requires the
// domain proven-dead branch (a stale heartbeat never authorizes it). Abandon
// is idempotent and a no-op on a released lease; a later ReleaseContext
// returns ErrLeaseAbandoned. Like ReleaseContext, it must not race other
// calls on the same lease.
func (a *Lease) Abandon() error {
	// Join before closing the sampler: the monitor owns it while running.
	a.stopElasticQoS()
	if a.released || a.abandoned {
		return nil
	}
	a.stopHeartbeat()
	a.closeSampler()
	var err error
	a.fileMu.Lock()
	if a.file != nil {
		a.lock.io.closes.Add(1)
		err = a.file.Close()
		a.file = nil
	}
	a.fileMu.Unlock()
	a.abandoned = true
	a.lock.mu.Lock()
	a.lock.busy = false
	a.lock.mu.Unlock()
	return err
}

// Fence is explicit operator authority. Automatic fencing uses inspect's
// proven-dead branch exclusively; a stale heartbeat is insufficient.
func (l *Lock) Fence(ctx context.Context, id string) (result error) {
	defer func() { result = classifyAccessDenied(result) }()
	l.peersMu.Lock()
	p := l.peers[id]
	l.peersMu.Unlock()
	if p == nil {
		if _, err := l.Snapshot(ctx); err != nil {
			return err
		}
		l.peersMu.Lock()
		p = l.peers[id]
		l.peersMu.Unlock()
		if p == nil {
			// Snapshot may retain an unreadable attempt as Unknown. Do not
			// misreport that attempt as absent or fence an unverified identity.
			entries, err := l.list()
			if err != nil {
				return err
			}
			for _, e := range entries {
				if e.id == id {
					p, err = l.loadPeer(e)
					if err != nil {
						return classifyAccessDenied(err)
					}
					break
				}
			}
			if p == nil {
				return attemptNotFoundError{id: id}
			}
		}
	}
	if err := p.domain.Fence(ctx); err != nil {
		return classifyAccessDenied(err)
	}
	empty, err := p.domain.Empty()
	if err != nil || !empty {
		return errors.Join(ErrDomainNotEmpty, err)
	}
	if err := l.cleanup(id); err != nil {
		return err
	}
	l.discardPeer(id)
	return nil
}
