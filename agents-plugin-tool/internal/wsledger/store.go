package wsledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/gofrs/flock"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// DefaultPushDelay is the idle delay after the last write before own writes
// are pushed.
const DefaultPushDelay = 5 * time.Minute

// Clock is the time source of a Ledger; tests inject a fake one.
type Clock interface {
	Now() time.Time
	// AfterFunc runs f once d has passed on this clock.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a pending AfterFunc.
type Timer interface{ Stop() bool }

type systemClock struct{}

func (systemClock) Now() time.Time                            { return time.Now() }
func (systemClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Options configures one Ledger instance.
type Options struct {
	// Tools optionally shares successful tool discovery for a host lifetime.
	Tools *ToolCache
	// Dir is the store directory: journal, clone id, lock, and, unless
	// RepoDir is set, the bare repository at Dir/repo.git.
	Dir string
	// RepoDir overrides the bare repository location. Several writers (each
	// with its own Dir) may share one repository; tests use this to exercise
	// multi-writer verification without a remote.
	RepoDir string
	// Member is this writer's member id.
	Member string
	// Name is the display name Create and Join write.
	Name string
	// KeyDir holds the personal SSH key (id_ed25519), generated with
	// ssh-keygen when absent. Empty means ~/.ws/tracker/keys.
	KeyDir string
	// CloneID fixes the clone id; empty means one generated on first open
	// and kept in Dir.
	CloneID string
	// Clock is the time source; nil means the system clock.
	Clock Clock
	// PushDelay is the idle push delay; zero means DefaultPushDelay.
	PushDelay time.Duration
	// Veto is the optional domain veto hook for identity events.
	Veto VetoFunc
	// GenesisVeto builds a domain veto from verified genesis, before Veto.
	GenesisVeto func(json.RawMessage) VetoFunc
	// Runner runs git; nil means the bounded Git runner. A caller's
	// runner should set GitEnv too, or a partial clone may fetch a missing
	// attachment blob implicitly where only ReadAttachment should.
	Runner wsgit.Runner
	// Env is the environment ssh-keygen is looked up on and runs under;
	// nil means this process's. A caller whose Runner carries another
	// process's environment (a server the dashboard daemon hosts) sets it
	// too, so key generation follows the same PATH as its git.
	Env []string
	// ApplyGate, when set, runs every step in which Fetch, Sync (the idle
	// push included), or WikiSave reads or changes the store directory
	// under the store lock. Those calls talk to the remote between such
	// steps holding no lock a local read needs, so the directory can be
	// taken away meanwhile (a caller that unregisters stores); the gate is
	// where its owner checks that. The gate calls step at most once and
	// returns its error. A gate that does not call step returns an error:
	// the call stops there, and what its network phase fetched reaches no
	// local ref. The gate runs with the network lock held and may take
	// locks of its own, so its owner never calls Fetch, Sync, WikiSave,
	// Restore, MoveToFreshClone, or ReadAttachment holding one of them.
	// nil runs the step directly.
	ApplyGate func(step func() error) error
}

var (
	// ErrNoStore: the repository has no genesis ref.
	ErrNoStore = errors.New("ledger: no store in this repository (no genesis ref)")
	// ErrStoreExists: Create found a genesis ref.
	ErrStoreExists = errors.New("ledger: the repository already holds a store")
	// ErrIDTaken: another join claimed the member id first.
	ErrIDTaken = errors.New("ledger: the member id is already claimed by another join")
)

// Ledger is one writer's open store.
type Ledger struct {
	mu   sync.Mutex
	opts Options
	git  *gitRepo
	lock *flock.Flock
	// netMu and netLock are the network lock (withNet): a one-slot channel
	// rather than a mutex, so a waiter can give up.
	netMu   chan struct{}
	netLock *flock.Flock

	member, clone, stream string
	keyPath, pubKey, fp   string
	epoch                 string

	journal        *journal
	genesis        *genesisState
	veto           VetoFunc
	historyParents map[string][]string
	refs           map[string]*refState  // member ref -> parsed history
	claims         map[string]*commitRec // member id -> claim commit
	sigCache       map[string]sigInfo
	sigDiskDigest  string
	sigDisk        map[string]sigInfo
	sigDiskStale   int
	badRefs        []Warning

	// Attachments (attach.go).
	attach      map[string]*attachState // attachment ref -> parsed history
	attachIndex map[string][]attachLoc  // attachment oid -> verified copies, by ref name
	attachWarns []Warning
	// pendingWarns are one-shot warnings the next report carries (the
	// no-filter fallback, reported once per store per process).
	pendingWarns   []Warning
	noFilterWarned bool
	// wikiWarns are the anomalies the last wiki absorb found (wiki.go).
	wikiWarns []Warning
	// wikiPushWarns name the unpublished wikis, which every Fetch and Sync
	// re-derives from the refs (noteUnpublished), so every process sharing
	// the store, a fresh one included, reports a refused wiki until a push
	// of it lands from any of them. wikiPushErrs are this process's last
	// pushLocalWikis refusals, by ref: only the reason a warning gives.
	// A failed wiki fetch needs no such care: every fetch retries it and
	// reports it again (pendingWarns).
	wikiPushWarns []Warning
	wikiPushErrs  map[string]error

	view          *view
	pendingCommit *commitRec
	committedMax  int
	gen           uint64
	marks         map[EventID]mark
	received      int // events new to this view during the current call

	// Stamps (stamp.go): refsAt and journalAt are the refs and journal
	// stamps the last successful refresh read at, "" when it could not
	// vouch; refLists are the ref listings git gave at the refs stamp
	// refListsAt, by prefix.
	refsAt, journalAt string
	refLists          map[string]map[string]string
	refListsAt        string

	// Remote state (remote.go).
	remote        string // remote URL; "" when the store has none
	remoteChecked bool
	knownOwn      string // the own ref's last value known on the remote
	remoteWarns   []Warning
	foreign       bool // the remote copy of the own ref holds commits this clone did not write
	ownBlocked    bool // the own ref was deleted or rewound on the remote; only Restore pushes it
	timer         Timer
	closed        bool
	cloneFile     bool // the clone id lives in Dir/clone-id rather than Options
}

type mark struct {
	verdict Verdict
	reason  string
	pending bool
	gen     uint64
}

var _ Store = (*Ledger)(nil)

func (o Options) normalize() (Options, error) {
	if o.Dir == "" {
		return o, errors.New("ledger: Options.Dir required")
	}
	if !ValidID(o.Member) {
		return o, fmt.Errorf("ledger: member id %q is not valid (lowercase letters, digits, '_' and '-')", o.Member)
	}
	if o.CloneID != "" && !ValidID(o.CloneID) {
		return o, fmt.Errorf("ledger: clone id %q is not valid", o.CloneID)
	}
	if o.RepoDir == "" {
		o.RepoDir = filepath.Join(o.Dir, "repo.git")
	}
	if o.KeyDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return o, err
		}
		o.KeyDir = filepath.Join(home, ".ws", "tracker", "keys")
	}
	if o.Clock == nil {
		o.Clock = systemClock{}
	}
	if o.PushDelay <= 0 {
		o.PushDelay = DefaultPushDelay
	}
	if o.Runner == nil {
		o.Runner = ledgerRunner{wsgit.ExecRunner{Env: GitEnv, Output: gitbatch.RunOutput}}
	}
	return o, nil
}

// LockFile, in a store directory, is the file lock every call that reads or
// moves the directory holds (withLock), for as long as one local step
// takes: never across a fetch or a push, save a wiki save's, a
// registration's, and a Restore's own.
const LockFile = "lock"

// NetLockFile, in a store directory, is the file lock a call holds while
// it talks to the remote (withNet), so two processes sharing the directory
// never run git fetch or push on it at once. A caller that only needs to
// know whether a fetch or push is in flight may probe it.
const NetLockFile = "net.lock"

// newLedger builds the Ledger of opts. create makes a missing store
// directory; without it a missing directory is an error and stays missing,
// so opening a store another process removed never leaves a stub behind.
func newLedger(ctx context.Context, opts Options, create bool) (*Ledger, error) {
	o, err := opts.normalize()
	if err != nil {
		return nil, err
	}
	if create {
		if err := os.MkdirAll(o.Dir, 0o700); err != nil {
			return nil, err
		}
	} else if _, err := os.Stat(o.Dir); err != nil {
		return nil, fmt.Errorf("ledger: store directory: %w", err)
	}
	keygen, err := o.Tools.check(ctx, o.Runner, o.Dir, o.Env, func(name string) (string, error) { return wsexec.LookPath(name, o.Env) })
	if err != nil {
		return nil, err
	}
	keyPath, pub, fp, err := ensureKeyAt(ctx, o.KeyDir, o.Env, keygen)
	if err != nil {
		return nil, err
	}
	return &Ledger{
		opts:     o,
		git:      &gitRepo{runner: o.Runner, dir: o.RepoDir, tmp: filepath.Join(o.Dir, "tmp")},
		lock:     flock.New(filepath.Join(o.Dir, LockFile)),
		netMu:    make(chan struct{}, 1),
		netLock:  flock.New(filepath.Join(o.Dir, NetLockFile)),
		member:   o.Member,
		keyPath:  keyPath,
		pubKey:   pub,
		fp:       fp,
		epoch:    randomID(),
		refs:     map[string]*refState{},
		claims:   map[string]*commitRec{},
		sigCache: map[string]sigInfo{},
		marks:    map[EventID]mark{},
		attach:   map[string]*attachState{},
	}, nil
}

// Create makes a new store in an empty repository (one with no genesis
// ref): the genesis roles.json lists the creator as sole admin and a root,
// and the creator's member.join and claim ref are written with it.
func Create(ctx context.Context, opts Options) (*Ledger, error) {
	l, err := newLedger(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	err = l.withLock(ctx, func() error {
		if err := l.git.initBare(ctx); err != nil {
			return err
		}
		if err := l.initClone(); err != nil {
			return err
		}
		refs, err := l.git.listRefs(ctx, refPrefix)
		if err != nil {
			return err
		}
		if _, ok := refs[genesisRef]; ok {
			return ErrStoreExists
		}
		if err := l.writeGenesis(ctx); err != nil {
			return err
		}
		if err := l.refresh(ctx); err != nil {
			return err
		}
		if err := l.joinLocked(ctx, true); err != nil {
			return err
		}
		return l.afterOpen(ctx)
	})
	if err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Join opens a store and joins it as a new member: a member.join in this
// clone's own ref plus the create-once claim ref of the member id. When the
// identity state already holds this key for the member id, it writes
// nothing and just opens. ErrIDTaken means another join claimed the id.
func Join(ctx context.Context, opts Options) (*Ledger, error) {
	l, err := newLedger(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	err = l.withLock(ctx, func() error {
		if err := l.initClone(); err != nil {
			return err
		}
		if err := l.refresh(ctx); err != nil {
			return err
		}
		if err := l.joinLocked(ctx, false); err != nil {
			return err
		}
		return l.afterOpen(ctx)
	})
	if err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Open opens an existing store. When the repository lives in the store
// directory (no Options.RepoDir), a missing directory holds no store: that
// is an error, and the directory is not created. A writer given a shared
// repository gets its own new directory as before.
func Open(ctx context.Context, opts Options) (*Ledger, error) {
	l, err := newLedger(ctx, opts, opts.RepoDir != "")
	if err != nil {
		return nil, err
	}
	err = l.withLock(ctx, func() error {
		if err := l.initClone(); err != nil {
			return err
		}
		if err := l.refresh(ctx); err != nil {
			return err
		}
		return l.afterOpen(ctx)
	})
	if err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// afterOpen restarts the push delay when a journal was left unpushed: the
// deadline becomes the later of the persisted one and this open plus the
// delay.
func (l *Ledger) afterOpen(ctx context.Context) error {
	if !l.hasRemote(ctx) {
		return nil
	}
	if err := l.loadKnownOwn(ctx, ""); err != nil {
		return err
	}
	if l.pendingLocked().Count > 0 {
		return l.extendDeadline(l.now())
	}
	return nil
}

// Close stops the push-delay timer. The journal is durable; unpushed writes
// restart the delay when the store is next opened.
func (l *Ledger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	return nil
}

// MemberID returns this writer's member id.
func (l *Ledger) MemberID() string { return l.member }

// CloneID returns this clone's id.
func (l *Ledger) CloneID() string { return l.clone }

// withLock serializes against this instance and, through a file lock in
// the store directory, against every other process using the directory.
func (l *Ledger) withLock(ctx context.Context, fn func() error) error {
	lockCtx := ctx
	wait, bounded := ctx.Value(storeLockWaitKey{}).(time.Duration)
	if bounded {
		var cancel context.CancelFunc
		lockCtx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	gaveUp := func() error {
		if bounded && ctx.Err() == nil {
			return ErrBusy
		}
		return fmt.Errorf("ledger: store lock: %w", lockCtx.Err())
	}
	if !l.mu.TryLock() {
		retry := time.NewTicker(20 * time.Millisecond)
		defer retry.Stop()
		for {
			select {
			case <-lockCtx.Done():
				return gaveUp()
			case <-retry.C:
			}
			if l.mu.TryLock() {
				break
			}
		}
	}
	defer l.mu.Unlock()
	locked, err := l.lock.TryLockContext(lockCtx, 20*time.Millisecond)
	if !locked && lockCtx.Err() != nil {
		return gaveUp()
	}
	if err != nil {
		return fmt.Errorf("ledger: store lock: %w", err)
	}
	if !locked {
		return errors.New("ledger: store lock not acquired")
	}
	defer l.lock.Unlock() //nolint:errcheck
	l.received = 0
	return fn()
}

type storeLockWaitKey struct{}

// WithStoreLockWait bounds acquisition of the instance and store file locks.
// Expiring only this bound returns ErrBusy. Once acquired, local work retains
// the caller's full context and timeout.
func WithStoreLockWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, storeLockWaitKey{}, d)
}

type netWaitKey struct{}

// WithNetWait returns ctx bounding how long a call run with it waits for
// the store's network lock, which another fetch or push of the store (in
// this or another process) holds for up to its whole network time: a call
// that waited d fails with ErrBusy, having fetched and pushed nothing. A
// call whose context carries no bound waits as long as ctx allows.
func WithNetWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, netWaitKey{}, d)
}

// withNet runs fn holding the store's network lock: against this instance
// and, through a second file lock in the store directory (NetLockFile),
// against every other process using the directory. Every call that talks
// to the remote runs inside it, and so does MoveToFreshClone, which must
// not run under a push. The network lock is always taken before the store
// lock, never while holding it; inside it a call takes the store lock
// (withLock) only for its local steps, so a fetch or push in flight keeps
// no local read waiting.
func (l *Ledger) withNet(ctx context.Context, fn func() error) error {
	lockCtx := ctx
	wait, bounded := ctx.Value(netWaitKey{}).(time.Duration)
	if bounded {
		var cancel context.CancelFunc
		lockCtx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	// gaveUp is the error of a wait that ended without the lock: ErrBusy
	// when only the bound ran out.
	gaveUp := func() error {
		if bounded && ctx.Err() == nil {
			return ErrBusy
		}
		return fmt.Errorf("ledger: network lock: %w", lockCtx.Err())
	}
	select {
	case l.netMu <- struct{}{}:
	case <-lockCtx.Done():
		return gaveUp()
	}
	defer func() { <-l.netMu }()
	locked, err := l.netLock.TryLockContext(lockCtx, 20*time.Millisecond)
	switch {
	case locked:
	case lockCtx.Err() != nil:
		return gaveUp()
	case err != nil:
		return fmt.Errorf("ledger: network lock: %w", err)
	default:
		return errors.New("ledger: network lock not acquired")
	}
	defer l.netLock.Unlock() //nolint:errcheck
	return fn()
}

// withNetAndLock runs fn holding the network lock and, inside it, the
// store lock: a call whose network phases are not split from its local
// steps.
func (l *Ledger) withNetAndLock(ctx context.Context, fn func() error) error {
	return l.withNet(ctx, func() error { return l.withLock(ctx, fn) })
}

// stepFn runs one local step of a call that talks to the remote: the part
// that reads or changes the store directory, between two network phases.
type stepFn func(fn func(context.Context) error) error

// held is the stepFn of a caller that holds the store lock across its
// whole call, network included (Register, Restore, WikiSave).
func heldAt(ctx context.Context) stepFn {
	return func(fn func(context.Context) error) error { return fn(ctx) }
}

// gated runs fn through Options.ApplyGate.
func (l *Ledger) gated(fn func() error) error {
	if gate := l.opts.ApplyGate; gate != nil {
		return gate(fn)
	}
	return fn()
}

// stepper returns the stepFn of a call that holds the store lock only for
// its local steps (Fetch, Sync): each step runs through the gate and under
// the store lock, and what it received is counted into rep. Between two
// steps any process may append, reload, or close a batch, so a step that
// writes from this instance's view refreshes first.
func (l *Ledger) stepper(parent context.Context, rep *SyncReport) stepFn {
	return func(fn func(context.Context) error) error {
		budget := phaseBudgets(parent).local
		ctx, cancel := context.WithTimeout(parent, budget)
		defer cancel()
		started := time.Now()
		err := l.gated(func() error {
			return l.withLock(ctx, func() error {
				defer func() { rep.Received += l.received }()
				ctx, err := l.refSnapshot(ctx)
				if err != nil {
					return err
				}
				return fn(ctx)
			})
		})
		return stageError("sync/local", started, budget, err)
	}
}

// ErrBusy: Exclusive gave up waiting for the store lock, or a call bounded
// by WithNetWait for the network lock.
var ErrBusy = errors.New("ledger: the store is busy")

// Unpushed is what a clone holds that its remote does not (Exclusive).
type Unpushed struct {
	Pending PendingReport
	// Wikis names, sorted, the wikis whose tip the remote is not known to
	// hold; always empty with no remote.
	Wikis []string
}

// Exclusive runs fn under the store lock with what this clone has not
// pushed, read from the store directory as it is now (Reload's re-read, so
// another process's appends are counted). Until fn returns, no other call
// on this Ledger and no other process's Append or Reload, and no local
// step of a Sync, Fetch, or idle push, runs on the directory, which is
// what a caller about to remove the directory needs: fn may rename it
// away, except on Windows, which refuses to rename a directory while the
// lock file in it is open; there the rename follows Exclusive. A fetch or
// push already talking to the remote is not waited for: it holds the
// network lock, not this one, and writes only objects and remote-tracking
// refs meanwhile; the step that would apply its result comes after fn,
// and Options.ApplyGate is where the caller refuses it.
// Exclusive waits at most wait for the lock, this Ledger's own running
// step included, and then fails with ErrBusy, having run nothing.
func (l *Ledger) Exclusive(ctx context.Context, wait time.Duration, fn func(Unpushed) error) error {
	deadline := time.Now().Add(wait)
	for !l.mu.TryLock() {
		if !time.Now().Before(deadline) {
			return ErrBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer l.mu.Unlock()
	locked, err := l.lock.TryLock()
	if err == nil && !locked {
		lockCtx, cancel := context.WithDeadline(ctx, deadline)
		locked, err = l.lock.TryLockContext(lockCtx, 20*time.Millisecond)
		cancel()
		if !locked && ctx.Err() == nil && (err == nil || errors.Is(err, context.DeadlineExceeded)) {
			return ErrBusy
		}
	}
	if err != nil {
		return fmt.Errorf("ledger: store lock: %w", err)
	}
	defer l.lock.Unlock() //nolint:errcheck
	l.received = 0
	if err := l.refresh(ctx); err != nil {
		return err
	}
	u := Unpushed{}
	if l.hasRemote(ctx) {
		if err := l.loadKnownOwn(ctx, ""); err != nil {
			return err
		}
		local, _, known, err := l.wikiRefs(ctx)
		if err != nil {
			return err
		}
		for ref, tip := range local {
			if name, ok := wikiNameOf(ref); ok && known[ref] != tip {
				u.Wikis = append(u.Wikis, name)
			}
		}
		sort.Strings(u.Wikis)
	}
	u.Pending = l.pendingLocked()
	return fn(u)
}
