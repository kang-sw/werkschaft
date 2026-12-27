package wscomputeruse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const streamLimit = 64 * 1024

type tailBuffer struct {
	mu      sync.Mutex
	data    []byte
	dropped int64
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	excess := len(t.data) + n - streamLimit
	if excess > 0 {
		t.dropped += int64(excess)
		if excess >= len(t.data) {
			p = p[excess-len(t.data):]
			t.data = t.data[:0]
		} else {
			copy(t.data, t.data[excess:])
			t.data = t.data[:len(t.data)-excess]
		}
	}
	t.data = append(t.data, p...)
	return n, nil
}
func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dropped > 0 {
		return fmt.Sprintf("[truncated %d bytes]\n", t.dropped) + string(t.data)
	}
	return string(t.data)
}

type processResult struct {
	text       string
	stdout     string // stdout tail alone, for remote outcome classification
	code       int
	hardKilled bool
	err        error
}

func (m *Manager) execute(ctx context.Context, path, workDir string, args []string) processResult {
	return m.executeNamed(ctx, "gotto-hando", path, workDir, args)
}

// executeNamed runs path with the stdin-EOF/grace/kill contract; name labels
// spawn failures ("gotto-hando" locally, "ssh" for remote calls).
func (m *Manager) executeNamed(ctx context.Context, name, path, workDir string, args []string) processResult {
	var stdout, stderr tailBuffer
	// Own the EOF/grace/kill ordering so forced termination is observable on
	// Windows too (TerminateProcess uses exit 1, also a normal CLI exit code).
	cmd := exec.CommandContext(context.WithoutCancel(ctx), path, args...)
	configureProcess(cmd)
	cmd.Dir = workDir
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GOTTO_HANDO_OUT=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	read, write, err := os.Pipe()
	if err != nil {
		return processResult{code: -1, err: err}
	}
	defer read.Close()
	defer write.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		return processResult{code: -1, err: err}
	}
	defer outR.Close()
	defer outW.Close()
	errR, errW, err := os.Pipe()
	if err != nil {
		return processResult{code: -1, err: err}
	}
	defer errR.Close()
	defer errW.Close()
	cmd.Stdin = read
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.Cancel = func() error { return write.Close() }
	grace := m.waitDelay
	if grace <= 0 {
		grace = 5 * time.Second
	}
	cmd.WaitDelay = grace
	if err = context.Cause(ctx); err != nil {
		return processResult{code: -1, err: err}
	}
	if err = cmd.Start(); err != nil {
		return processResult{code: -1, err: fmt.Errorf("spawn %s: %w", name, err)}
	}
	_ = read.Close()
	_ = outW.Close()
	_ = errW.Close()
	copied := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = io.Copy(&stdout, outR) }()
		go func() { defer wg.Done(); _, _ = io.Copy(&stderr, errR) }()
		wg.Wait()
		close(copied)
	}()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	killed := false
	drainExpired := false
	var timer *time.Timer
	var expiry <-chan time.Time
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	defer stopTimer()
	startTimer := func() {
		if timer == nil {
			timer = time.NewTimer(grace)
			expiry = timer.C
		}
	}
	select {
	case err = <-waited:
	case <-ctx.Done():
		_ = cmd.Cancel()
		startTimer()
		select {
		case err = <-waited:
		case <-expiry:
			// Never send SIGINT: it bypasses upstream's held-key cleanup.
			killed = cmd.Process.Kill() == nil
			drainExpired = true
			_ = outR.Close()
			_ = errR.Close()
			err = <-waited
		}
	}
	// A line command may have left a child holding stdout/stderr handles.
	// Bound draining by the same grace, closing our own pipes at expiry.
	startTimer()
	if drainExpired {
		<-copied
	} else {
		select {
		case <-copied:
		case <-expiry:
			_ = outR.Close()
			_ = errR.Close()
			<-copied
			if err == nil {
				err = exec.ErrWaitDelay
			}
		}
	}
	result := processResult{text: stdout.String(), code: cmd.ProcessState.ExitCode(), hardKilled: killed}
	result.stdout = result.text
	if s := stderr.String(); s != "" {
		result.text += "\n[stderr]\n" + s
	}
	var exitErr *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrWaitDelay):
		result.err = err
	case errors.As(err, &exitErr):
		if result.code < 0 && !killed {
			result.err = err
		}
	case err != nil:
		result.err = err
	}
	return result
}

// parseVersion accepts release output and development metadata for local
// gotto-hando (>=0.2.1) and refuses prereleases at the minimum version, whose
// cancellation contract is unproven.
func parseVersion(out string) (string, error) {
	return parseVersionAtLeast(out, 0, 2, 1)
}

func parseVersionAtLeast(out string, minMajor, minMinor, minPatch int) (string, error) {
	for _, field := range strings.Fields(out) {
		v := strings.TrimPrefix(field, "v")
		core := strings.SplitN(strings.SplitN(v, "+", 2)[0], "-", 2)
		var major, minor, patch int
		var tail string
		n, _ := fmt.Sscanf(core[0], "%d.%d.%d%s", &major, &minor, &patch, &tail)
		if n != 3 {
			continue
		}
		if major < 0 || minor < 0 || patch < 0 {
			continue
		}
		below := major < minMajor ||
			(major == minMajor && minor < minMinor) ||
			(major == minMajor && minor == minMinor && (patch < minPatch || (patch == minPatch && len(core) > 1)))
		if below {
			return "", fmt.Errorf("gotto-hando >=%d.%d.%d required; found %s", minMajor, minMinor, minPatch, v)
		}
		return v, nil
	}
	return "", fmt.Errorf("cannot parse gotto-hando --version: %s", bytes.TrimSpace([]byte(out)))
}
