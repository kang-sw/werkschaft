package wsholdergo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/childenv"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

// startBootstrapTransaction always drops the launcher's child-side copies.
// Failure additionally closes every parent pipe after all launch attempts.
func startBootstrapTransaction(start func() error, childEnds, allEnds func()) error {
	err := start()
	childEnds()
	if err != nil {
		allEnds()
	}
	return err
}

// holderLaunchAttempts bounds the opt-in PrepareLaunch self-heal: each attempt
// re-enters PrepareLaunch after the previous attempt released it.
const holderLaunchAttempts = 3

// holderLaunchRetry classifies one PrepareLaunch attempt whose image did not
// prove the expected identity. Only launchCore creates it, and only when the
// hook is set. err is the attempt failure; a nil err carries a forwarded
// preexisting record that the final attempt reports exactly as before.
type holderLaunchRetry struct {
	ready Record
	err   error
}

func (e *holderLaunchRetry) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return "holder bootstrap forwarded a replaced generation"
}
func (e *holderLaunchRetry) Unwrap() error { return e.err }

func launchCore(ctx context.Context, dir string, o EnsureOptions) (Record, error) {
	k := holderKind(o.Kind)
	gen, err := instanceGeneration(o.Executable, string(k), o.InstanceID)
	if err != nil {
		return Record{}, err
	}
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		return Record{}, err
	}
	controlRead, controlWrite, err := os.Pipe()
	if err != nil {
		readyRead.Close()
		readyWrite.Close()
		return Record{}, err
	}
	var childClosed, parentClosed sync.Once
	closeChild := func() { childClosed.Do(func() { readyWrite.Close(); controlRead.Close() }) }
	closeControl := sync.OnceFunc(func() { controlWrite.Close() })
	closeAll := func() {
		closeChild()
		parentClosed.Do(func() { readyRead.Close(); closeControl() })
	}
	defer closeAll()
	idle := o.IdleGrace
	if idle == 0 {
		idle = DefaultIdleGrace
	}
	unconsumed := o.UnconsumedGrace
	if unconsumed == 0 {
		unconsumed = max(DefaultUnconsumedGrace, idle)
	}
	// The CLI takes a cache ROOT, not its holders-go child directory.
	root := filepath.Dir(dir)
	if k.isPTY() || k.isShard() {
		root = filepath.Dir(root)
	}
	args := []string{"holder", "serve", "--kind=" + string(k), "--cache-dir=" + root, "--idle-grace=" + idle.String(), "--unconsumed-grace=" + unconsumed.String()}
	if k.isShard() {
		args = append(args, "--instance-id="+o.InstanceID)
		if o.ShardAdapter != "" {
			args = append(args, "--shard-adapter="+o.ShardAdapter)
		}
	}
	release := func() {}
	if o.PrepareLaunch != nil {
		identity, unlock, prepareErr := o.PrepareLaunch(ctx)
		if prepareErr != nil {
			return Record{}, prepareErr
		}
		release = sync.OnceFunc(unlock)
		defer release()
		if identity.Hash != o.Executable.Hash {
			return Record{}, fmt.Errorf("prepared holder hash does not match daemon")
		}
		o.Executable = identity
	}
	newCommand := func() *exec.Cmd {
		cmd := exec.Command(o.Executable.Path, args...)
		// Caller-owned *os.File handles survive a failed Start: os/exec only
		// closes descriptors it creates. Do not use Cmd.StdinPipe/StdoutPipe
		// here: Start closes those on failure, invalidating a fallback.
		cmd.Stdin = controlRead
		cmd.Stdout = readyWrite
		for _, e := range childenv.ScrubInheritedGoTmp(os.Environ(), runtime.GOOS == "windows") {
			k, _, _ := strings.Cut(e, "=")
			if strings.EqualFold(k, bootstrapEnvironment) || strings.EqualFold(k, bootstrapExpectedHash) || strings.EqualFold(k, bootstrapIdentityLine) || strings.EqualFold(k, wsexecidentity.ExpectedEnvironment) {
				continue
			}
			cmd.Env = append(cmd.Env, e)
		}
		cmd.Env = append(cmd.Env, bootstrapEnvironment+"=stdio-v1", bootstrapExpectedHash+"="+o.Executable.Hash)
		if o.PrepareLaunch != nil {
			cmd.Env = append(cmd.Env, bootstrapIdentityLine+"=1")
		}
		return cmd
	}
	var cmd *exec.Cmd
	if err = startBootstrapTransaction(func() error {
		o.Observe.emit("process", "start_service")
		cmd, err = startServiceCommand(newCommand)
		return err
	}, closeChild, closeAll); err != nil {
		return Record{}, err
	}
	// Exactly one waiter owns this process, including every startup failure.
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	joined := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(joined)
		closeControl()
		// A non-conforming image may keep readiness open after control EOF.
		readyRead.Close()
	})
	defer func() {
		if !stop() {
			<-joined
		}
	}()
	if o.PrepareLaunch != nil {
		if err := wsexecidentity.Await(ctx, readyRead, o.Executable.Hash); err != nil {
			closeAll()
			_ = cmd.Process.Kill()
			<-exited
			err = fmt.Errorf("verify holder child identity: %w", err)
			if ctx.Err() != nil {
				return Record{}, err
			}
			// The exec'd image did not prove the hash: an unlocked writer may
			// have replaced the published path after PrepareLaunch restored it.
			return Record{}, &holderLaunchRetry{err: err}
		}
		release()
	}
	var r Record
	err = json.NewDecoder(io.LimitReader(readyRead, 64<<10)).Decode(&r)
	if err == nil {
		err = r.Validate("")
	}
	if err == nil {
		fresh := r.PID == cmd.Process.Pid
		if !fresh {
			// A replacement image forwarded an already-running generation. It
			// owns no service; join it before its executable can be replaced or
			// removed on Windows. Control EOF releases its bootstrap cleanup.
			closeAll()
			select {
			case <-exited:
			case <-ctx.Done():
				return Record{}, ctx.Err()
			}
		}
		if k.isShard() && r.ID != o.InstanceID {
			return Record{}, refusal("identity", "bootstrap shard id does not match request")
		}
		if o.PrepareLaunch != nil && r.BinaryHash != o.Executable.Hash && holderKind(r.Kind) == k {
			if !fresh {
				// The forwarded generation predates this attempt and its
				// launcher has exited. Never signal or unlink it.
				return Record{}, &holderLaunchRetry{ready: r}
			}
			// Only this attempt's own child is killed, through its process
			// handle; the record PID merely proves the record is that child's.
			closeAll()
			_ = cmd.Process.Kill()
			<-exited
			replaced := &ErrBinaryReplaced{ExpectedHash: o.Executable.Hash, ObservedHash: r.BinaryHash, ExpectedGeneration: gen, ObservedGeneration: r.Generation()}
			if err := reclaimKilledReplacement(dir, r, o.Observe); err != nil {
				// The dead record stays for discovery reclamation; an
				// uncertain cleanup never feeds another launch.
				return Record{}, errors.Join(replaced, err)
			}
			return Record{}, &holderLaunchRetry{err: replaced}
		}
		// Publication won, even when cancellation raced readiness. Leave the
		// detached service intact; the caller handles hash mismatch or cancel.
		return r, nil
	}
	closeControl()
	// EOF is startup cancellation. The service reconciles it with publication
	// under its publication mutex before closing readiness. A valid published
	// record may survive a crash between rename and readiness; never kill it.
	select {
	case <-exited:
	case <-ctx.Done():
		// A renamed record can outlive a failed readiness write. Preserve any
		// published generation, including unreadable records we cannot disprove.
		if unpublishedCore(dir, o) {
			_ = cmd.Process.Kill()
			<-exited
		}
	}
	if ctx.Err() != nil {
		return Record{}, ctx.Err()
	}
	return Record{}, errors.New("holder startup ended without valid private readiness")
}

// reclaimKilledReplacement unlinks the record that a killed and reaped fresh
// child published under its own observed generation. The caller holds the
// expected generation's startup lock, so the observed locks are only tried,
// never awaited (no cross-generation ABBA). guardedUnlink preserves any other
// incarnation; lock files are left in place.
func reclaimKilledReplacement(dir string, r Record, observe Observer) error {
	gen := r.Generation()
	start, err := acquireLock(context.Background(), filepath.Join(dir, gen+".start.lock"), false, observe)
	if err != nil {
		return err
	}
	defer start.Close()
	owner, err := acquireLock(context.Background(), filepath.Join(dir, gen+".owner.lock"), false, observe)
	if err != nil {
		return err
	}
	defer owner.Close()
	dead, err := processDeadOrReused(r, observe)
	if err != nil {
		return err
	}
	if !dead {
		return refusal("identity_uncertain", "replaced holder process is still alive; preserved")
	}
	return guardedUnlink(dir, r, observe)
}

// Only a missing generation record proves this failed startup is unpublished.
// Invalid or unreadable records remain available for explicit recovery.
func unpublishedCore(dir string, o EnsureOptions) bool {
	gen, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID)
	if err != nil {
		return false
	}
	_, err = readRecord(filepath.Join(dir, gen+".json"), o.Observe)
	return errors.Is(err, os.ErrNotExist)
}

// CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW, with breakaway on the first
// attempt. Some containing Jobs deny breakaway; their services remain usable
// but publish restart_safe=false after checking their actual ownership.
const windowsServiceFlags uint32 = 0x08000200
const windowsBreakawayFlag uint32 = 0x01000000

// The factory must return a fresh command for each attempt. Even a failed
// os/exec Start consumes command state; retrying that command is invalid.
func startWindowsServiceWith(newCommand func() *exec.Cmd, start func(*exec.Cmd, uint32) error, accessDenied func(error) bool) (*exec.Cmd, error) {
	cmd := newCommand()
	err := start(cmd, windowsServiceFlags|windowsBreakawayFlag)
	if err != nil && accessDenied(err) {
		cmd = newCommand()
		err = start(cmd, windowsServiceFlags)
	}
	if err != nil {
		return nil, err
	}
	return cmd, nil
}

func checkWindowsServiceOwnership(inJob func() (bool, error), detachConsole func() error) (bool, error) {
	owned, err := inJob()
	if err != nil {
		return false, refusal("startup_ownership", err.Error())
	}
	if err := detachConsole(); err != nil {
		return false, refusal("startup_ownership", err.Error())
	}
	return !owned, nil
}
