package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// cutoverTerminateWait bounds the exit verification after a verified
// termination signal. It is a production bound, not a caller budget: a
// holder that does not exit inside it refuses the cutover stop.
const cutoverTerminateWait = 30 * time.Second

// TerminateVerifiedHolderProcess force-terminates the holder process named
// by record, but only under fresh OS proof bound to that exact record:
//
//   - the record validates against its own generation filename;
//   - the PID's current start identity matches the record (a dead or
//     reused PID is reclaimed without signalling anyone);
//   - the PID's current executable image hashes to the record BinaryHash.
//
// Termination is platform-bound: Windows holds one process handle across
// the identity, image, terminate and exit-wait steps, while POSIX
// re-verifies start+image identity immediately before signalling the
// verified session-leader process group. Any mismatch, query failure or
// unverifiable image refuses without sending a signal. After a signal the
// exit is positively verified (dead or reused identity) before the record
// is reclaimed through the existing lock-guarded dead-record unlink, and
// the record must be gone for success. The caller owns the consent and
// owner-death proof; this function never decides eligibility by itself.
func TerminateVerifiedHolderProcess(ctx context.Context, o DiscoveryOptions, record Record) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := record.Validate(record.Generation() + ".json"); err != nil {
		return fmt.Errorf("holderhub cutover terminate: record is invalid: %w", err)
	}
	if holderKind(record.Kind) != holderKind(o.Kind) {
		return fmt.Errorf("holderhub cutover terminate: record kind %q is outside the %q namespace", record.Kind, o.Kind)
	}
	dir, err := discoveryDirForKind(o.CacheDir, holderKind(o.Kind))
	if err != nil {
		return err
	}
	recordPath := filepath.Join(dir, record.Generation()+".json")

	dead, err := processDeadOrReused(record, o.Observe)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d identity is indeterminate: %w", record.PID, err)
	}
	if dead {
		reclaimDeadRecord(ctx, o, record)
		return requireCutoverRecordGone(recordPath, record)
	}
	if err := terminateVerifiedProcess(ctx, record, o.Observe); err != nil {
		return err
	}
	if err := waitVerifiedProcessExit(ctx, record, o.Observe); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	reclaimDeadRecord(ctx, o, record)
	return requireCutoverRecordGone(recordPath, record)
}

func requireCutoverRecordGone(recordPath string, record Record) error {
	if _, err := os.Lstat(recordPath); err == nil {
		return fmt.Errorf("holderhub cutover terminate: holder record for pid %d remains after verified termination", record.PID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("holderhub cutover terminate: holder record for pid %d is unreadable: %w", record.PID, err)
	}
	return nil
}

// checkVerifiedHolderIdentity re-verifies, at call time, that pid still
// names the process incarnation the record describes: start identity must
// match (not dead, not reused) and the current image must hash to the
// record BinaryHash. Any failure refuses; nothing is signalled here.
func checkVerifiedHolderIdentity(record Record, observe Observer) error {
	observe.emit("identity", "query_process")
	identity, err := queryProcessIdentity(record.PID)
	dead, classifyErr := classifyIdentity(record, identity, err, runtime.GOOS)
	if classifyErr != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d identity is indeterminate: %w", record.PID, classifyErr)
	}
	if dead {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d start identity does not match its record (dead or reused)", record.PID)
	}
	image, err := processImagePath(record.PID)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d image is unverifiable: %w", record.PID, err)
	}
	observed, err := HashExecutable(image, observe)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d image is unreadable: %w", record.PID, err)
	}
	if observed.Hash != record.BinaryHash {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d image hash does not match its record", record.PID)
	}
	return nil
}

// waitVerifiedProcessExit polls until the record's incarnation is
// positively gone (dead or reused), bounded by cutoverTerminateWait and
// the caller's context. An indeterminate identity query refuses.
func waitVerifiedProcessExit(ctx context.Context, record Record, observe Observer) error {
	wait := time.NewTimer(cutoverTerminateWait)
	defer wait.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		dead, err := processDeadOrReused(record, observe)
		if err != nil {
			return fmt.Errorf("holderhub cutover terminate: holder pid %d exit identity is indeterminate: %w", record.PID, err)
		}
		if dead {
			return nil
		}
		poll := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			return fmt.Errorf("holderhub cutover terminate: holder pid %d is still alive after verified termination", record.PID)
		case <-poll.C:
		}
	}
}
