//go:build darwin || linux

package wslock

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// No shell source contains caller input. Prefixes frame data separately from
// control lines; quoted export never evaluates shell metacharacters in values.
const anchorGateScript = `
while IFS= read -r line <&3; do
 case "$line" in
 E*) export "${line#E}" || exit 125 ;;
 U*) unset "${line#U}" ;;
 P*) set -- "${line#P}" "$@" ;;
 L*) set -- 1 "${line#L}" "$@" ;;
 Z) set -- 0 '' "$@" ;;
 N) exit 127 ;;
 X) exit 126 ;;
 G) [ "$#" -ge 3 ] || exit 125
    if [ "$1" = 1 ]; then export "line=$2"; else unset line; fi
    shift 2; exec 3<&-; exec "$@"; exit 126 ;;
 *) exit 125 ;;
 esac
done
exit 125
`

type unixAnchor struct {
	Domain
	spec    AnchorSpec
	mu      sync.Mutex
	pipe    *os.File
	state   gateState
	done    chan struct{}
	waitErr error

	// Per-anchor test barriers, set before Admit. onWouldBlock must
	// only signal readiness (the poller holds a descriptor reference).
	onWouldBlock func()
	beforeCommit func()
	afterCommit  func()
}

func startAnchor(id string, spec AnchorSpec, opts StartDomainOptions) (Anchor, string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, "", err
	}
	// Argv[0] is omitted: the gate execs the admission-resolved path as argv[0].
	args := append([]string{"-c", anchorGateScript, "ws-lock-gate"}, spec.Argv[1:]...)
	cmd := exec.Command("/bin/sh", args...)
	cmd.Dir = spec.Dir
	cmd.Env = append([]string{}, spec.Env...)
	if spec.Stdin != nil {
		cmd.Stdin = spec.Stdin
	}
	if spec.Stdout != nil {
		cmd.Stdout = spec.Stdout
	}
	if spec.Stderr != nil {
		cmd.Stderr = spec.Stderr
	}
	cmd.ExtraFiles = []*os.File{r}
	a := &unixAnchor{spec: spec, pipe: w, done: make(chan struct{})}
	type started struct {
		d      Domain
		notice string
		err    error
	}
	ready := make(chan started, 1)
	go func() {
		// Linux Pdeathsig belongs to the creating OS thread, not the Go process.
		// Keep that thread alive through the domain waiter's join below;
		// unlocking earlier could let the creating thread exit and SIGKILL a
		// still-running supervisor. Darwin uses the same harmless path.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		d, notice, err := startDomainWithOptions(cmd, id, opts)
		_ = r.Close()
		ready <- started{d, notice, err}
		if err != nil {
			// Failed starts own no waiter: the domain start paths already
			// reaped any process they started before returning the error.
			// Never Wait here (a second Wait would fail).
			close(a.done)
			return
		}
		if waiter, ok := d.(interface{ waitSupervisor() error }); ok {
			a.waitErr = waiter.waitSupervisor()
		}
		close(a.done)
	}()
	result := <-ready
	if result.err != nil {
		_ = w.Close()
		<-a.done
		return nil, result.notice, result.err
	}
	a.Domain = result.d
	return a, result.notice, nil
}

func validAnchorEnv(key, value string) bool {
	if key == "" || strings.ContainsAny(value, "\x00\n") {
		return false
	}
	for i, c := range []byte(key) {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// gateMessage reserves the final G within the 16 KiB start payload limit.
// Only lookup and format failures have a reply (N or X). Invalid or oversized
// input gets EOF without a single byte of the tentative message.
func (a *unixAnchor) gateMessage(ctx context.Context, overlay map[string]string) ([]byte, error) {
	remaining := maxStartPayload - len(gateCommit)
	var exports []byte
	// Only PATH and line need merged values. Track their overrides as we
	// encode E so a large inherited environment never needs copying.
	pathEnv := a.spec.Env
	var line string
	var lineSet bool
	keys := make(map[string]string)
	for key, value := range overlay {
		if len(key) > remaining-len("E=\n") || len(value) > remaining-len("E=\n")-len(key) {
			return nil, errGateTooLarge
		}
		if !validAnchorEnv(key, value) {
			return nil, errors.New("wslock: invalid anchor environment")
		}
		remaining -= len("E=\n") + len(key) + len(value)
		exports = append(exports, 'E')
		exports = append(exports, key...)
		exports = append(exports, '=')
		exports = append(exports, value...)
		exports = append(exports, '\n')

		fold := strings.ToUpper(key)
		if _, found := keys[fold]; found {
			keys[fold] = "" // Multiple spellings conflict with any inherited case.
		} else {
			keys[fold] = key
		}
		switch fold {
		case "PATH":
			pathEnv = nil
			if key == "PATH" {
				pathEnv = []string{"PATH=" + value}
			}
		case "LINE":
			line, lineSet = value, key == "line"
		}
	}

	var message []byte
	_, replacesLine := keys["LINE"]
	for _, entry := range a.spec.Env {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if !replacesLine && !lineSet && key == "line" {
			line, lineSet = value, true
		}
		// Only valid ASCII names can produce an unset line. A longer
		// key cannot match any validated overlay name.
		if len(keys) == 0 || len(key) > maxStartPayload || !validAnchorEnv(key, value) {
			continue
		}
		if replacement, found := keys[strings.ToUpper(key)]; found && key != replacement {
			if len(key) > remaining-len("U\n") {
				return nil, errGateTooLarge
			}
			remaining -= len("U\n") + len(key)
			message = append(message, 'U')
			message = append(message, key...)
			message = append(message, '\n')
		}
	}
	// Z and L have the same framing cost. A caller's line value may
	// appear twice, both in an export and in the shell read-variable reset.
	remaining -= len("Z\n") + len("P\n")
	if lineSet {
		if len(line) > remaining {
			return nil, errGateTooLarge
		}
		remaining -= len(line)
		if strings.ContainsAny(line, "\x00\n") {
			return nil, errors.New("wslock: invalid anchor line value")
		}
	}
	name := a.spec.Argv[0]
	if len(name) > remaining {
		return nil, errGateTooLarge
	}
	if strings.ContainsAny(name, "\x00\n") {
		return nil, errors.New("wslock: invalid anchor path")
	}
	path, err := resolveAnchorPath(name, a.spec.Dir, pathEnv)
	if err != nil {
		return []byte("N\n"), err
	}
	if len(path) > remaining {
		return nil, errGateTooLarge
	}
	if strings.ContainsAny(path, "\x00\n") {
		return nil, errors.New("wslock: invalid anchor path")
	}
	checkPath := path
	if !filepath.IsAbs(checkPath) {
		checkPath = filepath.Join(a.spec.Dir, checkPath)
	}
	if err := anchorExecutableFormat(checkPath); err != nil {
		return []byte("X\n"), &PayloadStartError{Err: err}
	}

	message = append(message, exports...)
	message = append(message, 'P')
	message = append(message, path...)
	message = append(message, '\n')
	if lineSet {
		message = append(message, 'L')
		message = append(message, line...)
		message = append(message, '\n')
	} else {
		message = append(message, 'Z', '\n')
	}
	return message, nil
}

func (a *unixAnchor) Admit(ctx context.Context, p StartGatePayload) error {
	if err := ctx.Err(); err != nil {
		_ = a.Abort()
		return err
	}
	a.mu.Lock()
	if a.state != gateWaiting || a.pipe == nil {
		a.mu.Unlock()
		return errors.New("wslock: anchor admission is closed")
	}
	a.state = gateAdmitting
	pipe := a.pipe
	a.mu.Unlock()

	// Direct callers also get a finite bound. Reuse a tighter controller
	// deadline so admission never extends the controller's budget.
	deadline, bounded := ctx.Deadline()
	if !bounded || time.Until(deadline) > gateWriteTimeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gateWriteTimeout)
		defer cancel()
		deadline, _ = ctx.Deadline()
	}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = a.Abort()
		close(stopped)
	})
	defer func() {
		if !stop() {
			<-stopped
		}
		_ = a.Abort()
	}()

	message, payloadErr := a.gateMessage(ctx, p.Env)
	if err := ctx.Err(); err != nil {
		return err
	}
	if message == nil {
		return payloadErr
	}
	if payloadErr != nil {
		a.gateDiagnostic(ctx, payloadErr.Error())
	} else if p.Nice != nil {
		// Keep Abort from releasing the gate PID during the priority calls.
		pid := a.Identity().PID
		a.mu.Lock()
		if a.state != gateAdmitting {
			a.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			return os.ErrClosed
		}
		notice := applyProcessNice(*p.Nice, func() (int, error) { return anchorProcessNice(pid) }, func(n int) error { return unix.Setpriority(unix.PRIO_PROCESS, pid, n) })
		a.mu.Unlock()
		if notice != "" {
			a.gateDiagnostic(ctx, notice)
		}
	}
	if err := a.sendGate(ctx, pipe, deadline, message, payloadErr == nil); err != nil {
		// An interrupted poll often reports a closed pipe. Remote hold
		// cleanup needs the original, unwrapped cancellation instead.
		if cause := ctx.Err(); cause != nil {
			return cause
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return err
	}
	return payloadErr
}

// PayloadPID retains the immutable identity PID once G has been delivered,
// including when the subsequent exec fails or cancellation races pipe close.
func (a *unixAnchor) PayloadPID() int {
	a.mu.Lock()
	admitted := a.state == gateAdmitted
	a.mu.Unlock()
	if !admitted {
		return 0
	}
	return a.Identity().PID
}

func (a *unixAnchor) Abort() error {
	a.mu.Lock()
	pipe := a.pipe
	if pipe == nil {
		a.mu.Unlock()
		return nil
	}
	a.pipe = nil
	a.state = gateAborted
	a.mu.Unlock()
	return pipe.Close()
}

func (a *unixAnchor) emptyContext(ctx context.Context) (bool, error) {
	return domainEmpty(ctx, a.Domain)
}

func (a *unixAnchor) Wait() error  { <-a.done; return a.waitErr }
func (a *unixAnchor) Close() error { return errors.Join(a.Abort(), a.Domain.Close()) }

// Read only the kernel header: a shell exec otherwise interprets ENOEXEC text
// as shell source, unlike exec.Cmd.Start. Unknown Linux headers may belong to
// a registered binfmt handler (including WSL interop). An unreadable header
// (for example an execute-only binary) is left to the kernel's own exec check.
func anchorExecutableFormat(path string) error {
	// A FIFO with execute permission must not stall admission waiting
	// for a writer. ReadAt also avoids waiting for a partial FIFO header.
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	var header [4]byte
	n, readErr := f.ReadAt(header[:], 0)
	defer f.Close()
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return readErr
	}
	if n >= 2 && string(header[:2]) == "#!" {
		return nil
	}
	if n == 4 {
		magic := binary.BigEndian.Uint32(header[:])
		if runtime.GOOS == "linux" && magic == 0x7f454c46 {
			return nil
		}
		if runtime.GOOS == "darwin" {
			switch magic {
			case 0xfeedface, 0xfeedfacf, 0xcefaedfe, 0xcffaedfe, 0xcafebabe, 0xcafebabf:
				return nil
			}
		}
	}
	if anchorBinfmtMatches("/proc/sys/fs/binfmt_misc", path, f) {
		return nil
	}
	return &os.PathError{Op: "exec", Path: path, Err: syscall.ENOEXEC}
}
