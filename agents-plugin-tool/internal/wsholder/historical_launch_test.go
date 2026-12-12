package wsholder

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/pythonresolve"
)

const defaultStartTimeout = 20 * time.Second

// Historical launch fault fixtures. None of this code is built into the daemon.

// python resolves the interpreter a holder runs under.
func (m *Manager) pythonForOS(goos string) (string, []string, error) {
	if m.opts.Python != "" {
		return m.opts.Python, nil, nil
	}
	path, prefix, err := pythonresolve.Resolve(goos, os.Getenv, m.opts.lookPath, m.opts.pythonProbe)
	if err != nil {
		return "", nil, fmt.Errorf("no interpreter for the session holder: %w", err)
	}
	return path, prefix, nil
}

// Launch starts a new holder for session (a JSON object the holder records
// in its descriptor, nil for none), waits for its descriptor, and attaches.
// A failure is also kept for the listing.
func (m *Manager) historicalLaunch(session json.RawMessage) (string, error) {
	return m.historicalLaunchWith(LaunchSpec{Session: session})
}

// LaunchWith is Launch for a holder the spec tunes. A failure that comes
// with an id is a holder that registered but could not be attached: it runs
// (listed unattached), and stopping it is the caller's.
func (m *Manager) historicalLaunchWith(spec LaunchSpec) (string, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	id, err := m.historicalStart(spec)
	if err != nil {
		m.logf("holder start failed: %v", err)
		m.mu.Lock()
		m.failures = append(m.failures, StartFailure{At: time.Now().UnixMilli(), Message: err.Error(), Session: spec.Session})
		if len(m.failures) > maxFailures {
			m.failures = m.failures[len(m.failures)-maxFailures:]
		}
		m.mu.Unlock()
		return id, err
	}
	return id, nil
}

func (m *Manager) historicalStart(spec LaunchSpec) (string, error) {
	if m.opts.start == nil {
		m.opts.start = startDetached
	}
	if m.opts.breakaway == nil {
		b := breakawayApplies
		m.opts.breakaway = &b
	}
	if m.opts.startTimeout <= 0 {
		m.opts.startTimeout = defaultStartTimeout
	}
	if m.isClosed() {
		return "", errors.New("the holder manager is closed")
	}
	if m.isStopping() {
		return "", ErrStopping
	}
	session := spec.Session
	if len(session) == 0 {
		session = json.RawMessage("{}")
	}
	python, pythonArgs, err := m.pythonForOS(runtime.GOOS)
	if err != nil {
		return "", err
	}
	scriptPath, err := historicalStageScript(m.opts.Dir)
	if err != nil {
		return "", fmt.Errorf("stage the holder script: %w", err)
	}
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := "h" + hex.EncodeToString(raw)
	dir := filepath.Join(m.opts.Dir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	args := append(pythonArgs, scriptPath, "--dir", dir, "--id", id, "--session", string(session))
	ring := spec.RingBytes
	if ring <= 0 {
		ring = m.opts.RingBytes
	}
	if ring > 0 {
		args = append(args, "--ring-bytes", strconv.Itoa(ring))
	}
	if spec.RingCeilingBytes > 0 {
		args = append(args, "--ring-ceiling-bytes", strconv.Itoa(spec.RingCeilingBytes))
	}
	if spec.RingSkip != "" {
		args = append(args, "--ring-skip", spec.RingSkip)
	}
	if spec.RingPulse != "" {
		args = append(args, "--ring-pulse", spec.RingPulse)
	}
	if spec.ExitCopy != "" {
		args = append(args, "--exit-copy", spec.ExitCopy)
	}
	args = append(args, m.opts.holderArgs...)
	// The holder runs in the holders directory, not its own, so it can
	// remove its own directory when it exits.
	cmd, err := m.opts.start(python, args, m.opts.Dir, *m.opts.breakaway)
	if err != nil && *m.opts.breakaway {
		// The starter's job forbids breakaway: the holder still starts,
		// inside the job, and records that it may end with it.
		cmd, err = m.opts.start(python, append(args, "--restart-unsafe"), m.opts.Dir, false)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("start the session holder with %s: %w", python, err)
	}
	exited := make(chan error, 1)
	done := make(chan struct{})
	if value, ok := testHolderRuns.Load(m.opts.Dir); ok {
		runs := value.(*testHolderRunSet)
		started, startErr := processStartTime(cmd.Process.Pid)
		ticks, ticksErr := processStartTicks(cmd.Process.Pid)
		if ticksErr != nil {
			startErr = ticksErr
		}
		runs.mu.Lock()
		runs.runs = append(runs.runs, testHolderRun{pid: cmd.Process.Pid, started: started, ticks: ticks, startErr: startErr, done: done})
		runs.mu.Unlock()
	}
	go func() {
		exited <- cmd.Wait()
		close(done)
	}()
	deadline := time.Now().Add(m.opts.startTimeout)
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	var desc Descriptor
	for {
		if desc, err = ReadDescriptor(dir); err == nil {
			break
		}
		select {
		case waitErr := <-exited:
			detail := logTail(dir)
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("the session holder (%s) ended before it registered: %v%s", python, exitText(waitErr), detail)
		case <-poll.C:
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			detail := logTail(dir)
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("the session holder (%s) wrote no descriptor within %s%s", python, m.opts.startTimeout, detail)
		}
	}
	if err := m.attach(desc); err != nil {
		// The holder registered and runs: its id goes back with the error,
		// so the caller can stop it.
		return id, fmt.Errorf("attach to the new session holder %s: %w", id, err)
	}
	return id, nil
}

func exitText(err error) string {
	if err == nil {
		return "exit status 0"
	}
	return err.Error()
}

// logTail is the end of a holder's own log, for a start failure's message.
func logTail(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, logName))
	if err != nil || len(raw) == 0 {
		return ""
	}
	if len(raw) > 1024 {
		raw = raw[len(raw)-1024:]
	}
	return ": " + strings.TrimSpace(string(raw))
}

// StageScript writes the embedded holder script into holdersDir's script
// directory under a name taken from its content, reusing a copy already
// there, and returns its path. A running holder keeps the file it was
// started from, so an update never rewrites a script in use.
func historicalStageScript(holdersDir string) (string, error) {
	binDir := filepath.Join(holdersDir, scriptDirName)
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(binDir, stagedScriptName(ScriptHash()))
	if existing, err := os.ReadFile(target); err == nil && string(existing) == string(script) {
		return target, nil
	}
	tmp, err := os.CreateTemp(binDir, filepath.Base(target)+".*.tmp")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	if _, err := tmp.Write(script); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	if err := os.Rename(name, target); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return target, nil
}
