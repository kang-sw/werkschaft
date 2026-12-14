package wsrationalecache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// backfillTarget is one clone resolved for a backfill. h stays acquired
// until the caller releases it.
type backfillTarget struct {
	root, dir, head, fp string
	order               []string
	truncatedAt         int
	h                   *handle
}

// EnableLazyBackfill lets later queries that find a large gap start a
// detached backfill. The daemon calls it after its delayed warm-up.
func (m *Manager) EnableLazyBackfill() { m.lazy.Store(true) }

// Warm brings root's clone cache to completeness for root's HEAD in ctx,
// taking both backfill leases and committing resumable chunks. It returns nil
// at once when the cache is already complete for HEAD, without any lease.
//
// It returns ErrLeaseHeld when another owner holds either lease or when this
// Manager is already running a backfill (lazy or another Warm): Warm never
// waits for a sibling backfill, so a daemon warm-up loop simply moves on and
// retries the clone later. Close cancels a running Warm and waits for it.
func (m *Manager) Warm(ctx context.Context, runner wsgit.StdinStreamRunner, root string) error {
	if runner == nil {
		runner = wsgit.ExecRunner{}
	}
	ctx, done, err := m.track(ctx)
	if err != nil {
		return err
	}
	defer done()
	t, complete, err := m.prepare(ctx, runner, root)
	if err != nil {
		return err
	}
	defer m.release(t.h)
	if complete {
		return nil
	}
	if !m.claim() {
		return ErrLeaseHeld
	}
	defer m.unclaim()
	return m.fill(ctx, runner, t)
}

// track registers synchronous backfill work so Close cancels it and waits
// for it. The returned ctx is ctx also canceled by Close.
func (m *Manager) track(ctx context.Context) (context.Context, func(), error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, nil, ErrClosed
	}
	m.bgWG.Add(1)
	m.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.bgCtx, cancel)
	return ctx, func() {
		stop()
		cancel()
		m.bgWG.Done()
	}, nil
}

// claim takes this Manager's single backfill slot. Leases exclude other
// owners only; one Manager's backfills share an owner, so the slot is what
// keeps them to one at a time.
func (m *Manager) claim() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.backfilling {
		return false
	}
	m.backfilling = true
	return true
}

func (m *Manager) unclaim() {
	m.mu.Lock()
	m.backfilling = false
	m.mu.Unlock()
}

// backfillRunning reports whether the Manager's backfill slot is taken.
func (m *Manager) backfillRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.backfilling
}

// onIncomplete runs when a query finds more than DeltaLimit missing commits
// and answers through the bounded git scan instead. When lazy backfill is
// enabled it starts at most one detached backfill per Manager, bound to the
// Manager's lifetime; a trigger while one runs is dropped (a later query
// re-triggers). It never blocks the query.
func (m *Manager) onIncomplete(root string, runner wsgit.StdinStreamRunner) {
	if !m.lazy.Load() {
		return
	}
	m.mu.Lock()
	if m.closed || m.backfilling {
		m.mu.Unlock()
		return
	}
	m.backfilling = true
	m.bgWG.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.bgWG.Done()
		defer m.unclaim()
		if err := m.lazyBackfill(m.bgCtx, runner, root); err != nil && m.bgCtx.Err() == nil {
			fmt.Fprintf(m.opts.Log, "wsrationalecache: lazy backfill %s: %v\n", root, err)
		}
	}()
}

func (m *Manager) lazyBackfill(ctx context.Context, runner wsgit.StdinStreamRunner, root string) error {
	t, complete, err := m.prepare(ctx, runner, root)
	if err != nil {
		return err
	}
	defer m.release(t.h)
	if complete {
		return nil
	}
	return m.fill(ctx, runner, t)
}

// prepare resolves root's HEAD and shallow fingerprint and acquires its
// handle. complete reports the lease-free fast path: HEAD is a known-complete
// tip for the current fingerprint.
func (m *Manager) prepare(ctx context.Context, runner wsgit.StdinStreamRunner, root string) (backfillTarget, bool, error) {
	dir, err := wsstate.CloneProjectDir(m.opts.State, root)
	if err != nil {
		return backfillTarget{}, false, err
	}
	if m.oversized(dir) {
		return backfillTarget{}, false, ErrRepoTooLarge
	}
	head, shallowPath, err := resolveHead(ctx, runner, root)
	if err != nil {
		return backfillTarget{}, false, err
	}
	fp, err := shallowFingerprint(shallowPath)
	if err != nil {
		return backfillTarget{}, false, err
	}
	h, err := m.acquire(ctx, dir)
	if err != nil {
		return backfillTarget{}, false, err
	}
	order, truncatedAt, err := m.window(ctx, runner, root, head)
	if err != nil {
		m.release(h)
		return backfillTarget{}, false, err
	}
	t := backfillTarget{root: root, dir: dir, head: head, fp: fp, order: order, truncatedAt: truncatedAt, h: h}
	if truncatedAt > 0 {
		return t, false, nil
	}
	complete, err := h.st.tipComplete(ctx, head, fp)
	if err != nil {
		m.release(h)
		return backfillTarget{}, false, err
	}
	if complete && m.opts.MaxDBBytes > 0 {
		live, _, err := h.st.pageBytes(ctx)
		if err != nil {
			m.release(h)
			return backfillTarget{}, false, err
		}
		complete = live <= m.opts.MaxDBBytes
	}
	return t, complete, nil
}

// fill runs the lease-guarded chunked backfill of t. Lease order: the
// machine-wide lease first, then the per-clone row; release in reverse on
// every exit path. Both are renewed before each chunk and before
// destructive maintenance, and losing either stops with
// ErrLeaseHeld. Each chunk is one git process and one write
// transaction, so cancellation keeps every committed chunk (resumable) and
// at most one chunk of parsed commits is resident.
func (m *Manager) fill(ctx context.Context, runner wsgit.StdinStreamRunner, t backfillTarget) error {
	cacheRoot, err := wsstate.CacheRoot(m.opts.State)
	if err != nil {
		return err
	}
	owner, ttl := m.opts.Owner, m.opts.LeaseTTL
	machine := newMachineLease(cacheRoot)
	st := t.h.st

	ok, err := machine.acquire(ctx, owner, t.dir, m.opts.Now(), ttl)
	if err != nil {
		return err
	}
	if !ok {
		return ErrLeaseHeld
	}
	defer m.releaseLease("machine", func(ctx context.Context) error { return machine.release(ctx, owner) })
	if ok, err = st.acquireLease(ctx, cloneLeaseName, owner, m.opts.Now(), ttl); err != nil {
		return err
	}
	if !ok {
		return ErrLeaseHeld
	}
	defer m.releaseLease("clone", func(ctx context.Context) error { return st.releaseLease(ctx, cloneLeaseName, owner) })

	if err := st.syncShallow(ctx, t.fp); err != nil {
		return err
	}
	pos := orderIndex(t.order)
	// Checks run under both leases, including when a capped Warm inserts
	// nothing. An absent boundary cannot drive a stale-row trim yet.
	checkLimits := func() (bool, error) {
		if err := m.renewLeases(ctx, machine, st); err != nil {
			return false, err
		}
		live, _, err := st.pageBytes(ctx)
		if err != nil {
			return false, err
		}
		over := m.opts.MaxDBBytes > 0 && live > m.opts.MaxDBBytes
		boundary := ""
		if len(t.order) > 0 {
			boundary = t.order[len(t.order)-1]
		}
		stale := false
		if t.truncatedAt > 0 {
			stale, err = st.staleProbe(ctx, boundary, m.protectedCount(t.dir, t.root)+m.opts.TrimBatch)
			if err != nil {
				return false, err
			}
		}
		present := false
		if over {
			err = st.read(ctx, func(conn *sql.Conn) error {
				_, found, err := boundaryTime(ctx, conn, boundary)
				present = found
				return err
			})
			if err != nil {
				return false, err
			}
		}
		if stale || (over && present) {
			// Other live HEADs may need protection even when an older binary
			// populated this database with full history.
			if err := m.trim(ctx, runner, t, machine); err != nil {
				return false, err
			}
			live, _, err = st.pageBytes(ctx)
			if err != nil {
				return false, err
			}
		}
		if m.opts.MaxDBBytes <= 0 || live <= m.opts.MaxDBBytes {
			return false, nil
		}
		if err := m.renewLeases(ctx, machine, st); err != nil {
			return false, err
		}
		alreadyReset := m.wasReset(t.dir)
		if err := st.resetCache(ctx, t.fp); err != nil {
			return false, err
		}
		if alreadyReset {
			m.markOversized(t.dir)
			return false, ErrRepoTooLarge
		}
		m.markReset(t.dir)
		return true, nil
	}
refill:
	for {
		missing, err := st.missing(ctx, t.order, pos)
		if err != nil {
			return err
		}
		chunk := m.opts.ChunkSize
		for start := 0; ; start += chunk {
			if err := ctx.Err(); err != nil {
				return err
			}
			restart, err := checkLimits()
			if err != nil {
				return err
			}
			if restart {
				continue refill
			}
			if start >= len(missing) {
				break
			}
			end := min(start+chunk, len(missing))
			if err := st.fetchAndInsert(ctx, runner, t.root, t.fp, missing[start:end], chunk); err != nil {
				return err
			}
		}
		break
	}
	// Recheck from the database: the tip records completeness, so it must
	// never be written over a gap (for example a commit git log skipped).
	still, err := st.missing(ctx, t.order, pos)
	if err != nil {
		return err
	}
	if len(still) > 0 {
		return fmt.Errorf("wsrationalecache: %d commits still missing after backfill", len(still))
	}
	if t.truncatedAt > 0 {
		return nil
	}
	return st.recordTip(ctx, t.head, t.fp, pos, m.opts.Now())
}

// renewLeases extends both leases in acquisition order.
func (m *Manager) renewLeases(ctx context.Context, machine machineLease, st *store) error {
	owner, ttl := m.opts.Owner, m.opts.LeaseTTL
	ok, err := machine.renew(ctx, owner, m.opts.Now(), ttl)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w (machine lease lost)", ErrLeaseHeld)
	}
	ok, err = st.renewLease(ctx, cloneLeaseName, owner, m.opts.Now(), ttl)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w (clone lease lost)", ErrLeaseHeld)
	}
	return nil
}

// releaseLease releases with a short context independent of the backfill's,
// so a canceled backfill still frees its leases; failure only delays the
// next holder until expiry.
func (m *Manager) releaseLease(kind string, release func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), leaseReleaseTimeout)
	defer cancel()
	if err := release(ctx); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(m.opts.Log, "wsrationalecache: release %s lease: %v\n", kind, err)
	}
}
