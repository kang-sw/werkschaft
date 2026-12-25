package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type ErrBinaryReplaced struct{ ExpectedHash, ObservedHash, ExpectedGeneration, ObservedGeneration string }

func (e *ErrBinaryReplaced) Error() string {
	return fmt.Sprintf("holder binary replaced: expected %s, observed %s", e.ExpectedGeneration, e.ObservedGeneration)
}
func binaryReplacementError(expected, observed string) *ErrBinaryReplaced {
	return binaryReplacementErrorForKind(expected, observed, holderCore)
}
func binaryReplacementErrorForKind(expected, observed string, kind holderType) *ErrBinaryReplaced {
	return &ErrBinaryReplaced{ExpectedHash: expected, ObservedHash: observed, ExpectedGeneration: (ExecutableIdentity{Hash: expected}).generation(kind), ObservedGeneration: (ExecutableIdentity{Hash: observed}).generation(kind)}
}

type ErrHolderDraining struct {
	HolderID          string
	RemainingChildIDs []string
}

func (e *ErrHolderDraining) Error() string {
	return fmt.Sprintf("holder %s is draining (%d remaining children)", e.HolderID, len(e.RemainingChildIDs))
}

// ShardAdapterFramed selects the opaque line-envelope adapter at bootstrap.
const ShardAdapterFramed = "framed"

type EnsureOptions struct {
	// InstanceID is the lowercase 32-hex holder ID for a shard only.
	InstanceID string
	// ShardAdapter selects an adapter for fresh launches only.
	ShardAdapter string
	// PrepareLaunch binds an optional mutable launch path until the child proves
	// its identity. Both Core and PTY go through this same bootstrap boundary.
	PrepareLaunch func(context.Context) (ExecutableIdentity, func(), error)
	// PrepareShardLaunch optionally shares a verified executable across
	// ShardManager instances. It must bind the image until identity proof
	// just like PrepareLaunch, which remains the fallback.
	PrepareShardLaunch                         func(context.Context) (ExecutableIdentity, func(), error)
	Kind                                       string
	CacheDir                                   string
	Executable                                 ExecutableIdentity
	IdleGrace, UnconsumedGrace, StartupTimeout time.Duration
	Observe                                    Observer
	// DrainOnly makes Ensure refuse before any directory, lock or process work:
	// the manager only discovers, reclaims and indexes an existing namespace
	// (for example, a pre-cutover holder directory being drained).
	DrainOnly bool
}

func validateStartup(idle, unconsumed, timeout time.Duration, e ExecutableIdentity) error {
	if idle < 0 || unconsumed < 0 || timeout < 0 {
		return bad("startup and grace durations must be positive")
	}
	if idle == 0 {
		idle = DefaultIdleGrace
	}
	if unconsumed != 0 && unconsumed < idle {
		return bad("unconsumed grace must be at least idle grace")
	}
	if e.Hash != "" && (!validHex(e.Hash, 64) || !filepath.IsAbs(e.Path)) {
		return bad("invalid executable identity")
	}
	if e.Hash == "" && e.Path != "" {
		return bad("executable path requires its captured hash")
	}
	return nil
}

// EnsureCoreHolder authenticates before returning. It never automatically
// replays child operations and never kills an authenticated existing service.
func EnsureCoreHolder(ctx context.Context, o EnsureOptions) (*Client, error) {
	o.Kind = "core"
	return EnsureHolder(ctx, o)
}

// EnsureHolder authenticates and owns exactly one kind and generation.
func EnsureHolder(ctx context.Context, o EnsureOptions) (*Client, error) {
	if o.DrainOnly {
		return nil, refusal("drain_only", "holder namespace is drain-only")
	}
	o.Kind = string(holderKind(o.Kind))
	if !validKind(o.Kind) {
		return nil, bad("unsupported holder kind")
	}
	if err := validateStartup(o.IdleGrace, o.UnconsumedGrace, o.StartupTimeout, o.Executable); err != nil {
		return nil, err
	}
	if _, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID); err != nil {
		return nil, err
	}
	dir, err := discoveryDirForKind(o.CacheDir, holderKind(o.Kind))
	if err != nil {
		return nil, err
	}
	if o.StartupTimeout == 0 {
		o.StartupTimeout = DefaultStartupTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, o.StartupTimeout)
	defer cancel()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if o.Executable.Hash == "" {
		o.Executable, err = CurrentExecutableIdentity(o.Observe)
		if err != nil {
			return nil, err
		}
	}
	dir, err = initializeDir(dir, o.Observe)
	if err != nil {
		return nil, err
	}
	gen, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID)
	if err != nil {
		return nil, err
	}
	isShard := holderKind(o.Kind).isShard()
	for {
		start, err := acquireLock(ctx, filepath.Join(dir, gen+".start.lock"), true, o.Observe)
		if err != nil {
			return nil, err
		}
		c, waitOwner, cleanupShardLocks, waitErr := ensureLockedResult(ctx, dir, o)
		start.Close()
		if isShard && cleanupShardLocks {
			removeShardLocks(dir, gen, o.Observe)
		}
		if !waitOwner {
			return c, waitErr
		}
		// Retirement needs startup too. Release it BEFORE waiting for the
		// owner, then reacquire and reread once; never wait with both held.
		owner, err := acquireLock(ctx, filepath.Join(dir, gen+".owner.lock"), true, o.Observe)
		if err != nil {
			return nil, errors.Join(waitErr, err)
		}
		owner.Close()
	}
}
func ensureLocked(ctx context.Context, dir string, o EnsureOptions) (*Client, bool, error) {
	c, waitOwner, _, err := ensureLockedResult(ctx, dir, o)
	return c, waitOwner, err
}

func ensureLockedResult(ctx context.Context, dir string, o EnsureOptions) (*Client, bool, bool, error) {
	gen, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID)
	if err != nil {
		return nil, false, false, err
	}
	r, readErr := readRecord(filepath.Join(dir, gen+".json"), o.Observe)
	if readErr == nil && holderKind(r.Kind) != holderKind(o.Kind) {
		return nil, false, false, refusal("identity", "holder kind does not match namespace")
	}
	var attachErr error
	if readErr == nil {
		c, err := Attach(ctx, r)
		if err == nil {
			err = checkAccepting(ctx, c)
			if err == nil {
				return c, false, false, nil
			}
			c.Close()
			var draining *ErrHolderDraining
			if errors.As(err, &draining) && len(draining.RemainingChildIDs) == 0 {
				if holderKind(o.Kind).isShard() {
					return nil, false, false, err
				}
				return nil, true, false, nil
			}
			return nil, false, false, err
		}
		var wire *Error
		var replaced *ErrBinaryReplaced
		if errors.As(err, &replaced) {
			return nil, false, false, err
		}
		if errors.As(err, &wire) {
			return nil, false, false, err
		} // Authentication/identity uncertainty is never stale proof.
		attachErr = err
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return nil, false, false, readErr
	}
	owner, err := acquireLock(ctx, filepath.Join(dir, gen+".owner.lock"), false, o.Observe)
	if errors.Is(err, errLockBusy) {
		if attachErr != nil && !retryOwnerAttach(attachErr) {
			// Authentication, malformed replies and capacity EOFs are not
			// evidence of retirement. Preserve them for the caller.
			return nil, false, false, attachErr
		}
		if attachErr != nil && !errors.Is(attachErr, os.ErrNotExist) {
			// A live listener can transiently refuse connections. Retry sockets
			// against the retained record first; if a busy owner still refuses
			// after bounded retries (for example in an abnormal-exit or
			// listener-closed retirement window while Cleanup waits for
			// start.lock), release startup and wait for owner exit while
			// preserving the dial error if startup times out.
			c, err := retryBusyOwnerAttach(ctx, wallClock{}, attachErr, func() (*Client, error) { return Attach(ctx, r) })
			if err == nil {
				err = checkAccepting(ctx, c)
				if err != nil {
					c.Close()
					if holderKind(o.Kind).isShard() {
						return nil, false, false, err
					}
					return nil, emptyDraining(err), false, err
				}
				return c, false, false, nil
			}
			if ctx.Err() == nil && retryOwnerAttach(err) {
				if holderKind(o.Kind).isShard() {
					return nil, false, false, errors.Join(refusal("shard_exited", "shard holder has exited"), err)
				}
				return nil, true, false, err
			}
			return nil, false, false, err
		}
		return nil, true, false, nil
	}
	if err != nil {
		if errors.Is(readErr, os.ErrNotExist) && holderKind(o.Kind).isShard() && unpublishedShardSafe(dir, gen, o.Observe) {
			return nil, false, true, err
		}
		return nil, false, false, err
	}
	if readErr == nil {
		dead, identityErr := processDeadOrReused(r, o.Observe)
		if identityErr != nil {
			owner.Close()
			return nil, false, false, identityErr
		}
		if !dead {
			owner.Close()
			return nil, false, false, refusal("identity_uncertain", "recorded holder process is still alive; preserved")
		}
		if err = guardedUnlink(dir, r, o.Observe); err != nil {
			owner.Close()
			return nil, false, false, err
		}
		if holderKind(o.Kind).isShard() {
			owner.Close()
			return nil, false, true, refusal("shard_exited", "shard holder has exited")
		}
	}
	owner.Close()
	ready, err := launchCore(ctx, dir, o)
	// Only an opt-in PrepareLaunch attempt is classified retryable, after it
	// joined its own child and released the hook. Every other launch error,
	// including PrepareLaunch and start errors, fails on the first attempt.
	for attempt := 1; ; attempt++ {
		retry, ok := err.(*holderLaunchRetry)
		if !ok {
			break
		}
		if attempt >= holderLaunchAttempts || ctx.Err() != nil {
			ready, err = retry.ready, retry.err
			break
		}
		ready, err = launchCore(ctx, dir, o)
	}
	if err != nil {
		if holderKind(o.Kind).isShard() && unpublishedShardSafe(dir, gen, o.Observe) {
			return nil, false, true, err
		}
		return nil, false, false, err
	}
	if holderKind(ready.Kind) != holderKind(o.Kind) {
		return nil, false, false, refusal("identity", "bootstrap holder kind does not match request")
	}
	if holderKind(o.Kind).isShard() && ready.ID != o.InstanceID {
		return nil, false, false, refusal("identity", "bootstrap shard id does not match request")
	}
	if ready.BinaryHash != o.Executable.Hash {
		replaced := &ErrBinaryReplaced{ExpectedHash: o.Executable.Hash, ObservedHash: ready.BinaryHash, ExpectedGeneration: gen, ObservedGeneration: ready.Generation()}
		observed, authErr := Attach(ctx, ready)
		if observed != nil {
			observed.Close()
		}
		cleanup := holderKind(o.Kind).isShard() && unpublishedShardSafe(dir, gen, o.Observe)
		return nil, false, cleanup, errors.Join(replaced, authErr)
	}
	c, err := Attach(ctx, ready)
	if err == nil {
		err = checkAccepting(ctx, c)
		if err != nil {
			c.Close()
			c = nil
		}
	}
	return c, false, false, err
}

func unpublishedShardSafe(dir, gen string, observe Observer) bool {
	owner, err := acquireLock(context.Background(), filepath.Join(dir, gen+".owner.lock"), false, observe)
	if err != nil {
		return false
	}
	defer owner.Close()
	_, err = readRecord(filepath.Join(dir, gen+".json"), observe)
	return errors.Is(err, os.ErrNotExist)
}

// A bounded retry preserves the last dial error rather than hiding it behind
// the startup deadline. The clock and dial function keep timing deterministic.
func retryBusyOwnerAttach(ctx context.Context, clock Clock, err error, attach func() (*Client, error)) (*Client, error) {
	for range 3 {
		ready := make(chan struct{})
		timer := clock.AfterFunc(100*time.Millisecond, func() { close(ready) })
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, errors.Join(err, ctx.Err())
		case <-ready:
		}
		timer.Stop()
		var c *Client
		c, err = attach()
		if err == nil || !retryOwnerAttach(err) {
			return c, err
		}
	}
	return nil, err
}

// Retry only transport dial failures consistent with a disappearing listener.
// In particular, a hello EOF from a live owner at capacity must still fail fast.
func retryOwnerAttach(err error) bool {
	if errors.Is(err, os.ErrNotExist) || connectionRefused(err) {
		return true
	}
	var dial *net.OpError
	return errors.As(err, &dial) && dial.Op == "dial" && (dial.Timeout() || dial.Temporary())
}

func checkAccepting(ctx context.Context, c *Client) error {
	var remaining []string
	after := ""
	for {
		v, err := c.List(ctx, ListOptions{After: after})
		if err != nil {
			return err
		}
		if v.State == "accepting" {
			return nil
		}
		for _, child := range v.Children {
			if child.State != "exited" {
				remaining = append(remaining, child.ChildID)
			}
		}
		if v.Next == "" {
			break
		}
		after = v.Next
	}
	return &ErrHolderDraining{HolderID: c.Endpoint().ID, RemainingChildIDs: remaining}
}

func emptyDraining(err error) bool {
	var draining *ErrHolderDraining
	return errors.As(err, &draining) && len(draining.RemainingChildIDs) == 0
}

// Manager lazily resolves identity/root and caches connected reuse. Construction
// does no hashing, file access, socket work or process creation. Close detaches.
type Manager struct {
	opts         EnsureOptions
	gate         chan struct{}
	mu           sync.Mutex
	client       *Client
	index        []Discovered
	closed       bool
	shardExited  bool
	identityOnce sync.Once
	identity     ExecutableIdentity
	identityErr  error
}

func NewManager(o EnsureOptions) (*Manager, error) {
	o.Kind = string(holderKind(o.Kind))
	if !validKind(o.Kind) {
		return nil, bad("unsupported holder kind")
	}
	if err := validateStartup(o.IdleGrace, o.UnconsumedGrace, o.StartupTimeout, o.Executable); err != nil {
		return nil, err
	}
	if o.CacheDir != "" && !filepath.IsAbs(o.CacheDir) {
		return nil, bad("cache directory must be absolute")
	}
	if !holderKind(o.Kind).isShard() || o.InstanceID != "" {
		if _, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID); err != nil {
			return nil, err
		}
	}
	return &Manager{opts: o, gate: make(chan struct{}, 1)}, nil
}

// ShardManager clones the manager's options for the shard namespace.
// An empty instance creates a discovery-only shard manager.
func (m *Manager) ShardManager(instance string) (*Manager, error) {
	return m.ShardManagerFor(instance, "")
}

// ShardManagerFor selects an adapter for fresh launches.
func (m *Manager) ShardManagerFor(instance, adapter string) (*Manager, error) {
	opts := m.opts
	opts.ShardAdapter = adapter
	opts.Kind = string(holderShard)
	opts.InstanceID = instance
	if opts.PrepareShardLaunch != nil {
		opts.PrepareLaunch = opts.PrepareShardLaunch
	}
	return NewManager(opts)
}

// ExpectedExecutable returns the launch identity without creating directories,
// connecting to holders or spawning. Ensure shares this immutable lazy cache.
func (m *Manager) ExpectedExecutable() (ExecutableIdentity, error) {
	m.identityOnce.Do(func() {
		m.identity = m.opts.Executable
		if m.identity.Hash == "" {
			m.identity, m.identityErr = CurrentExecutableIdentity(m.opts.Observe)
		}
	})
	return m.identity, m.identityErr
}

func isShardExited(err error) bool {
	var typed *Error
	return errors.As(err, &typed) && typed.Code == "shard_exited"
}

func (m *Manager) Ensure(ctx context.Context) (*Client, error) {
	if m.opts.DrainOnly {
		return nil, refusal("drain_only", "holder namespace is drain-only")
	}
	if _, err := instanceGeneration(m.opts.Executable, m.opts.Kind, m.opts.InstanceID); err != nil {
		return nil, err
	}
	select {
	case m.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-m.gate }()
	isShard := holderKind(m.opts.Kind).isShard()
	m.mu.Lock()
	closed, shardExited, c := m.closed, m.shardExited, m.client
	m.mu.Unlock()
	if closed {
		return nil, refusal("closed", "holder manager closed")
	}
	if isShard && shardExited {
		return nil, refusal("shard_exited", "shard holder has exited")
	}
	if c != nil && c.Err() == nil {
		err := checkAccepting(ctx, c)
		if err == nil {
			return c, nil
		}
		if !emptyDraining(err) {
			return nil, err
		}
		c.Close()
		c = nil // Empty retirement follows the cold wait-and-relaunch path.
		if isShard {
			m.mu.Lock()
			m.client = nil
			m.shardExited = true
			m.mu.Unlock()
			return nil, err
		}
	}
	if c != nil {
		// Lost transport does not imply lost endpoint. Redial the retained
		// immutable identity before paying for any recovery census or locks.
		redial, dialErr := Dial(ctx, c.Endpoint())
		if dialErr == nil {
			if err := checkAccepting(ctx, redial); err != nil {
				redial.Close()
				if !emptyDraining(err) {
					return nil, err
				}
				if isShard {
					c.Close()
					m.mu.Lock()
					m.client = nil
					m.shardExited = true
					m.mu.Unlock()
					return nil, err
				}
			} else {
				m.mu.Lock()
				if m.closed {
					m.mu.Unlock()
					redial.Close()
					return nil, refusal("closed", "holder manager closed")
				}
				m.client = redial
				m.mu.Unlock()
				c.Close()
				return redial, nil
			}
		}
		c.Close()
		if isShard {
			if ctx.Err() != nil {
				return nil, dialErr
			}
			m.mu.Lock()
			m.client = nil
			m.shardExited = true
			m.mu.Unlock()
			return nil, errors.Join(refusal("shard_exited", "shard holder has exited"), dialErr)
		}
	}
	opts := m.opts
	var err error
	opts.Executable, err = m.ExpectedExecutable()
	if err != nil {
		return nil, err
	}
	c, err = EnsureHolder(ctx, opts)
	if err != nil {
		if isShard && ctx.Err() == nil && (emptyDraining(err) || isShardExited(err)) {
			m.mu.Lock()
			m.shardExited = true
			m.mu.Unlock()
		}
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		c.Close()
		return nil, refusal("closed", "holder manager closed")
	}
	m.client = c
	m.mu.Unlock()
	if isShard {
		// Instance-scoped shard Ensure indexes only its own authenticated
		// generation record instead of scanning or dialing sibling slots.
		m.indexShardRecord(ctx, c)
	} else {
		// One census per cold manager start/recovery indexes older generations too.
		// Connected reuse above performs no file operations.
		_, _ = m.Discover(ctx)
	}
	return c, nil
}
func (m *Manager) indexShardRecord(ctx context.Context, c *Client) {
	if ctx == nil || ctx.Err() != nil || c == nil {
		return
	}
	ep := c.Endpoint()
	if !holderKind(ep.Kind).isShard() || ep.ID != m.opts.InstanceID {
		return
	}
	dir, err := discoveryDirForKind(m.opts.CacheDir, holderShard)
	if err != nil {
		return
	}
	name := (Record{
		Kind:            ep.Kind,
		ProtocolVersion: ep.ProtocolVersion,
		BinaryHash:      ep.BinaryHash,
		ID:              ep.ID,
	}).Generation() + ".json"
	r, err := readRecord(filepath.Join(dir, name), m.opts.Observe)
	if err != nil {
		return
	}
	recEndpoint, err := r.Endpoint()
	if err != nil || recEndpoint != ep {
		return
	}
	m.mu.Lock()
	if !m.closed && m.client == c {
		m.index = []Discovered{{
			Name:          name,
			Record:        r,
			Supported:     true,
			Authenticated: true,
		}}
	}
	m.mu.Unlock()
}

// ShardRetired reports whether a previously indexed shard record has retired on
// disk without directory scans, dialing, or record reclamation. It fails closed
// (false) on invalid, unknown, mismatched, unreadable, or still-live state.
func (m *Manager) ShardRetired(ctx context.Context, record Record) bool {
	if m == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return false
	}
	if !holderKind(m.opts.Kind).isShard() || !holderKind(record.Kind).isShard() {
		return false
	}
	if m.opts.InstanceID != "" && m.opts.InstanceID != record.ID {
		return false
	}
	name := record.Generation() + ".json"
	if err := record.Validate(name); err != nil {
		return false
	}
	dir, err := discoveryDirForKind(m.opts.CacheDir, holderShard)
	if err != nil {
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	onDisk, err := readRecord(filepath.Join(dir, name), m.opts.Observe)
	if errors.Is(err, os.ErrNotExist) {
		return ctx.Err() == nil
	}
	if err != nil {
		return false
	}
	if !sameRecordIdentity(onDisk, record) {
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	dead, err := processDeadOrReused(onDisk, m.opts.Observe)
	if err != nil || ctx.Err() != nil {
		return false
	}
	return dead
}

func sameRecordIdentity(a, b Record) bool {
	sameSafety := a.IsRestartSafe() == b.IsRestartSafe()
	a.RestartSafe, b.RestartSafe = nil, nil
	return a == b && sameSafety
}
func (m *Manager) Discover(ctx context.Context) ([]Discovered, error) {
	entries, err := Discover(ctx, DiscoveryOptions{Kind: m.opts.Kind, CacheDir: m.opts.CacheDir, Observe: m.opts.Observe})
	for _, entry := range entries {
		if entry.Dead {
			if holderKind(m.opts.Kind).isShard() && m.opts.InstanceID != "" && entry.Record.ID == m.opts.InstanceID {
				m.mu.Lock()
				m.shardExited = true
				m.mu.Unlock()
			}
			m.reclaimDead(ctx, entry.Record)
		}
	}
	if err == nil {
		m.mu.Lock()
		m.index = append([]Discovered(nil), entries...)
		m.mu.Unlock()
	}
	return entries, err
}
func (m *Manager) Index() []Discovered {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Discovered(nil), m.index...)
}

// Recover first redials the cached immutable endpoint. Only a lost endpoint
// triggers an explicit directory census; this method never spawns a service.
func (m *Manager) Recover(ctx context.Context) ([]Discovered, error) {
	m.mu.Lock()
	c := m.client
	m.mu.Unlock()
	if c != nil {
		redial, err := Dial(ctx, c.Endpoint())
		if err == nil {
			redial.Close()
			return m.Index(), nil
		}
	}
	return m.Discover(ctx)
}
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	c := m.client
	m.client = nil
	m.mu.Unlock()
	if c != nil {
		return c.Close()
	}
	return nil
}

// DiscoverAndReclaimDead performs one explicit census and, after a
// successful discovery, reclaims only records already proven dead. It is
// stateless: it constructs no manager and has no launch capability, so a
// caller that only drains an existing namespace never gains spawn authority.
func DiscoverAndReclaimDead(ctx context.Context, o DiscoveryOptions) ([]Discovered, error) {
	entries, err := Discover(ctx, o)
	if err != nil {
		return entries, err
	}
	for _, entry := range entries {
		if entry.Dead {
			reclaimDeadRecord(ctx, o, entry.Record)
		}
	}
	return entries, nil
}

func (m *Manager) reclaimDead(ctx context.Context, r Record) {
	reclaimDeadRecord(ctx, DiscoveryOptions{Kind: m.opts.Kind, CacheDir: m.opts.CacheDir, Observe: m.opts.Observe}, r)
}

// reclaimDeadRecord is best effort and never waits for startup or ownership.
// Both locks exclude publication/retirement; guardedUnlink preserves a
// replacement incarnation, including malformed or future records published
// since discovery.
func reclaimDeadRecord(ctx context.Context, o DiscoveryOptions, r Record) {
	dir, err := discoveryDirForKind(o.CacheDir, holderKind(o.Kind))
	if err != nil {
		return
	}
	// Match the canonical lock paths used by Ensure and the service.
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return
	}
	gen := r.Generation()
	var unlinkedShard bool
	if holderKind(o.Kind).isShard() && holderKind(r.Kind).isShard() {
		defer func() {
			if unlinkedShard {
				removeShardLocks(dir, gen, o.Observe)
			}
		}()
	}
	start, err := acquireLock(ctx, filepath.Join(dir, gen+".start.lock"), false, o.Observe)
	if err != nil {
		return
	}
	defer start.Close()
	owner, err := acquireLock(ctx, filepath.Join(dir, gen+".owner.lock"), false, o.Observe)
	if err != nil {
		return
	}
	defer owner.Close()
	if dead, err := processDeadOrReused(r, o.Observe); err == nil && dead {
		if err := guardedUnlink(dir, r, o.Observe); err == nil {
			unlinkedShard = true
		}
	}
}
