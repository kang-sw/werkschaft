//go:build darwin || linux

package wslock

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"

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
	spec     AnchorSpec
	mu       sync.Mutex
	pipe     *os.File
	admitted bool
	done     chan struct{}
	waitErr  error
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
		// Keep that thread alive through Wait; Darwin uses the same harmless path.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		d, notice, err := startDomainWithOptions(cmd, id, opts)
		_ = r.Close()
		ready <- started{d, notice, err}
		if cmd.Process != nil {
			a.waitErr = cmd.Wait()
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

func (a *unixAnchor) Admit(ctx context.Context, p StartGatePayload) error {
	if err := ctx.Err(); err != nil {
		_ = a.Abort()
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pipe == nil {
		return errors.New("wslock: anchor admission is closed")
	}
	// Validate the complete message before writing even its first byte.
	var message strings.Builder
	for _, entry := range a.spec.Env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || !validAnchorEnv(key, value) {
			continue
		}
		for overlay := range p.Env {
			if key != overlay && strings.EqualFold(key, overlay) {
				message.WriteString("U" + key + "\n")
				break
			}
		}
	}
	for k, v := range p.Env {
		if !validAnchorEnv(k, v) {
			_ = a.pipe.Close()
			a.pipe = nil
			return errors.New("wslock: invalid anchor environment")
		}
		message.WriteString("E" + k + "=" + v + "\n")
	}
	env := mergeGateEnv(append([]string{}, a.spec.Env...), p.Env)
	path, err := resolveAnchorPath(a.spec.Argv[0], a.spec.Dir, env)
	if err != nil {
		if a.spec.Stderr != nil {
			fmt.Fprintln(a.spec.Stderr, err)
		}
		_, _ = a.pipe.WriteString("N\n")
		_ = a.pipe.Close()
		a.pipe = nil
		return err
	}
	checkPath := path
	if !filepath.IsAbs(checkPath) {
		checkPath = filepath.Join(a.spec.Dir, checkPath)
	}
	if err := anchorExecutableFormat(checkPath); err != nil {
		if a.spec.Stderr != nil {
			fmt.Fprintln(a.spec.Stderr, err)
		}
		_, _ = a.pipe.WriteString("X\n")
		_ = a.pipe.Close()
		a.pipe = nil
		return &PayloadStartError{Err: err}
	}
	if strings.ContainsAny(path, "\x00\n") || strings.ContainsAny(anchorEnv(env, "line"), "\x00\n") {
		_ = a.pipe.Close()
		a.pipe = nil
		return errors.New("wslock: invalid anchor path")
	}
	if p.Nice != nil {
		pid := a.Identity().PID
		notice := applyProcessNice(*p.Nice, func() (int, error) { return anchorProcessNice(pid) }, func(n int) error { return unix.Setpriority(unix.PRIO_PROCESS, pid, n) })
		if notice != "" && a.spec.Stderr != nil {
			fmt.Fprintln(a.spec.Stderr, notice)
		}
	}
	message.WriteString("P" + path + "\n")
	// Restore the shell read variable from positional parameters after the last
	// read so valid caller environments may contain a variable named line.
	lineSet := false
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "line="); ok {
			message.WriteString("L" + value + "\n")
			lineSet = true
			break
		}
	}
	if !lineSet {
		message.WriteString("Z\n")
	}
	message.WriteString("G\n")
	_, err = a.pipe.WriteString(message.String())
	err = errors.Join(err, a.pipe.Close())
	a.pipe = nil
	if err == nil {
		a.admitted = true
	}
	return err
}

// PayloadPID returns the admitted payload PID after the final gate write+close
// succeeds, or 0 before admission or on Abort/pre-admission failure.
// Note: once "G\n" is written and closed without error, this returns the
// immutable identity PID even if the gate's subsequent exec "$@" fails at
// runtime (exit 126) after passing the pre-exec format check.
func (a *unixAnchor) PayloadPID() int {
	a.mu.Lock()
	admitted := a.admitted
	a.mu.Unlock()
	if !admitted {
		return 0
	}
	return a.Identity().PID
}

func (a *unixAnchor) Abort() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pipe == nil {
		return nil
	}
	err := a.pipe.Close()
	a.pipe = nil
	return err
}
func (a *unixAnchor) Wait() error  { <-a.done; return a.waitErr }
func (a *unixAnchor) Close() error { return errors.Join(a.Abort(), a.Domain.Close()) }

// Read only the kernel header: a shell exec otherwise interprets ENOEXEC text
// as shell source, unlike exec.Cmd.Start. Unknown Linux headers may belong to
// a registered binfmt handler (including WSL interop). An unreadable header
// (for example an execute-only binary) is left to the kernel's own exec check.
func anchorExecutableFormat(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	var header [4]byte
	n, readErr := io.ReadFull(f, header[:])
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
