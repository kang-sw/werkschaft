package wsholdergo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// startBootstrapTransaction always drops the launcher's child-side copies.
// Failure additionally closes every parent pipe. No restart-unsafe retry exists.
func startBootstrapTransaction(start func() error, childEnds, allEnds func()) error {
	err := start()
	childEnds()
	if err != nil {
		allEnds()
	}
	return err
}

func launchCore(ctx context.Context, dir string, o EnsureOptions) (Record, error) {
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
	closeChild := func() { readyWrite.Close(); controlRead.Close() }
	closeAll := func() { closeChild(); readyRead.Close(); controlWrite.Close() }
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
	args := []string{"holder", "serve", "--kind=core", "--cache-dir=" + filepath.Dir(dir), "--idle-grace=" + idle.String(), "--unconsumed-grace=" + unconsumed.String()}
	cmd := exec.Command(o.Executable.Path, args...)
	cmd.Stdin = controlRead
	cmd.Stdout = readyWrite
	cmd.Env = append(os.Environ(), bootstrapEnvironment+"=stdio-v1", bootstrapExpectedHash+"="+o.Executable.Hash)
	o.Observe.emit("process", "start_service")
	if err = startBootstrapTransaction(func() error { return startServiceCommand(cmd) }, closeChild, closeAll); err != nil {
		return Record{}, err
	}
	// Exactly one waiter owns this process, including every startup failure.
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	joined := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(joined); controlWrite.Close() })
	defer func() {
		if !stop() {
			<-joined
		}
	}()
	var r Record
	err = json.NewDecoder(io.LimitReader(readyRead, 64<<10)).Decode(&r)
	if err == nil {
		err = r.Validate("")
	}
	if err == nil {
		// Publication won, even when cancellation raced readiness. Leave the
		// detached service intact; the caller handles hash mismatch or cancel.
		return r, nil
	}
	controlWrite.Close()
	// EOF is startup cancellation. The service reconciles it with publication
	// under its publication mutex before closing readiness. A valid published
	// record may survive a crash between rename and readiness; never kill it.
	select {
	case <-exited:
	case <-ctx.Done():
		// A conforming service self-aborts before publication on pipe EOF.
		// Join its waiter instead of guessing from a transient missing record.
		<-exited
	}
	if ctx.Err() != nil {
		return Record{}, ctx.Err()
	}
	return Record{}, errors.New("holder startup ended without valid private readiness")
}

// Kept separate from grace defaults: helper tests can assert a single strict
// native start without relying on a Windows host or inheritable real handles.
// CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW | CREATE_BREAKAWAY_FROM_JOB.
// Shared with the native adapter so portable failure tests exercise its exact
// single strict attempt rather than a restart-unsafe fallback.
const windowsServiceFlags uint32 = 0x09000200

func startWindowsServiceWith(start func(uint32) error) error { return start(windowsServiceFlags) }

func checkWindowsServiceOwnership(inJob func() (bool, error), detachConsole func() error) error {
	owned, err := inJob()
	if err != nil {
		return err
	}
	if owned {
		return refusal("startup_ownership", "holder cannot publish while retained in a containing Windows Job")
	}
	return detachConsole()
}
