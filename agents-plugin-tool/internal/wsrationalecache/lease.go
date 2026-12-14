package wsrationalecache

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const (
	// cloneLeaseName is the per-clone backfill lease row in the leases table.
	cloneLeaseName = "backfill"
	// MachineLeaseName is the machine-wide lease file under wsstate.CacheRoot;
	// its flock sibling is MachineLeaseName + ".lock".
	MachineLeaseName = "rationale-backfill.lease"

	// machineLockWait bounds how long one lease read-modify-write waits for
	// the short flock; holders keep it only for a tiny file read and write.
	machineLockWait = 2 * time.Second
	machineLockPoll = 10 * time.Millisecond
	// leaseReleaseTimeout bounds best-effort lease release on exit paths,
	// independent of the (possibly canceled) backfill context.
	leaseReleaseTimeout = 5 * time.Second
	// maxLeaseRecord bounds the lease file read.
	maxLeaseRecord = 4 << 10
)

// errMachineLockBusy reports that the machine lease flock stayed held past
// machineLockWait; callers treat it as a held lease.
var errMachineLockBusy = errors.New("wsrationalecache: machine lease lock busy")

// defaultOwner returns host:pid:random, unique per Manager even within one
// process, so two Managers never mistake each other's leases for their own.
func defaultOwner() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown-host"
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is fatal elsewhere; keep the owner distinct anyway.
		return fmt.Sprintf("%s:%d:%d", host, os.Getpid(), time.Now().UnixNano())
	}
	return fmt.Sprintf("%s:%d:%s", host, os.Getpid(), hex.EncodeToString(b[:]))
}

// acquireLease takes the per-clone lease row for owner when it is absent,
// expired (expires_at <= now), or already owner's. The check and the write
// share one BEGIN IMMEDIATE transaction, so the CAS is atomic across handles
// and processes.
func (s *store) acquireLease(ctx context.Context, name, owner string, now time.Time, ttl time.Duration) (bool, error) {
	var ok bool
	err := retryBusy(ctx, func() error {
		ok = false
		return s.write(ctx, func(conn *sql.Conn) error {
			var cur string
			var expires int64
			err := conn.QueryRowContext(ctx, "SELECT owner, expires_at FROM leases WHERE name = ?", name).Scan(&cur, &expires)
			switch {
			case errors.Is(err, sql.ErrNoRows):
			case err != nil:
				return err
			case cur != owner && expires > now.UnixMilli():
				return nil // held by a live foreign owner
			}
			if _, err := conn.ExecContext(ctx, "INSERT OR REPLACE INTO leases(name, owner, expires_at) VALUES(?, ?, ?)", name, owner, now.Add(ttl).UnixMilli()); err != nil {
				return err
			}
			ok = true
			return nil
		})
	})
	return ok, err
}

// renewLease extends owner's lease; it reports false when owner no longer
// holds the row (taken over after expiry, or released).
func (s *store) renewLease(ctx context.Context, name, owner string, now time.Time, ttl time.Duration) (bool, error) {
	var ok bool
	err := retryBusy(ctx, func() error {
		ok = false
		return s.write(ctx, func(conn *sql.Conn) error {
			res, err := conn.ExecContext(ctx, "UPDATE leases SET expires_at = ? WHERE name = ? AND owner = ?", now.Add(ttl).UnixMilli(), name, owner)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			ok = n == 1
			return err
		})
	})
	return ok, err
}

// releaseLease deletes the row only when owner holds it.
func (s *store) releaseLease(ctx context.Context, name, owner string) error {
	return retryBusy(ctx, func() error {
		return s.write(ctx, func(conn *sql.Conn) error {
			_, err := conn.ExecContext(ctx, "DELETE FROM leases WHERE name = ? AND owner = ?", name, owner)
			return err
		})
	})
}

// machineLease is the machine-wide backfill lease: a small JSON record in
// path, read and rewritten only while a short flock on lockPath is held. The
// flock is never held across a chunk; expiry plus owner identity carry the
// lease between operations. Owner comparison (not the flock) is what
// excludes two Managers in one process.
//
// Windows: the record is rewritten in place (truncate + write) under the
// flock instead of temp + rename, because MoveFileEx cannot replace a file
// another process (or an on-access scanner) holds open without
// FILE_SHARE_DELETE. Every reader reads under the same flock, so no reader
// sees a partial write; a record torn by a crash parses as corrupt, which is
// acquirable, the same as an expired lease. The flock lives on a sibling file
// so the byte-range lock never blocks the record's own reads and writes.
type machineLease struct {
	path     string
	lockPath string
}

type machineRecord struct {
	Owner     string `json:"owner"`
	Clone     string `json:"clone"`
	ExpiresAt int64  `json:"expires_at"` // unix milliseconds
}

func newMachineLease(cacheRoot string) machineLease {
	p := filepath.Join(cacheRoot, MachineLeaseName)
	return machineLease{path: p, lockPath: p + ".lock"}
}

// locked runs fn while holding the short flock, waiting at most
// machineLockWait for it.
func (l machineLease) locked(ctx context.Context, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	fl := flock.New(l.lockPath)
	wctx, cancel := context.WithTimeout(ctx, machineLockWait)
	defer cancel()
	got, err := fl.TryLockContext(wctx, machineLockPoll)
	if !got {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return errMachineLockBusy
	}
	defer func() { _ = fl.Unlock() }()
	return fn()
}

// read returns the current record; ok=false when absent, unreadable, or
// corrupt (all acquirable).
func (l machineLease) read() (machineRecord, bool) {
	f, err := os.Open(l.path)
	if err != nil {
		return machineRecord{}, false
	}
	defer f.Close()
	var rec machineRecord
	if err := json.NewDecoder(io.LimitReader(f, maxLeaseRecord)).Decode(&rec); err != nil || rec.Owner == "" {
		return machineRecord{}, false
	}
	return rec, true
}

func (l machineLease) write(rec machineRecord) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(raw, '\n'))
	cerr := f.Close()
	return errors.Join(werr, cerr)
}

// acquire takes the lease for owner (backfilling clone) when it is absent,
// expired, corrupt, or already owner's.
func (l machineLease) acquire(ctx context.Context, owner, clone string, now time.Time, ttl time.Duration) (bool, error) {
	var ok bool
	err := l.locked(ctx, func() error {
		if rec, found := l.read(); found && rec.Owner != owner && rec.ExpiresAt > now.UnixMilli() {
			return nil
		}
		if err := l.write(machineRecord{Owner: owner, Clone: clone, ExpiresAt: now.Add(ttl).UnixMilli()}); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if errors.Is(err, errMachineLockBusy) {
		return false, nil
	}
	return ok, err
}

// renew extends owner's lease; false when owner no longer holds it.
func (l machineLease) renew(ctx context.Context, owner string, now time.Time, ttl time.Duration) (bool, error) {
	var ok bool
	err := l.locked(ctx, func() error {
		rec, found := l.read()
		if !found || rec.Owner != owner {
			return nil
		}
		rec.ExpiresAt = now.Add(ttl).UnixMilli()
		if err := l.write(rec); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if errors.Is(err, errMachineLockBusy) {
		return false, nil
	}
	return ok, err
}

// release removes the record only when owner holds it. A failed remove
// (for example a scanner holding the file on Windows) falls back to an
// empty record, which reads as acquirable.
func (l machineLease) release(ctx context.Context, owner string) error {
	return l.locked(ctx, func() error {
		rec, found := l.read()
		if !found || rec.Owner != owner {
			return nil
		}
		if err := os.Remove(l.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return l.write(machineRecord{})
		}
		return nil
	})
}
