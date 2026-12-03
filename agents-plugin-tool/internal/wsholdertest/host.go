// Package wsholdertest starts historical Python holders for regression fixtures.
// Production packages must never import it.
package wsholdertest

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// Host composes the production drain manager with explicit historical admission.
// Its id-addressed methods implement consumer test seams without production adapters.
type Host struct {
	*wsholder.Manager
	opts     wsholder.Options
	launchMu sync.Mutex
}

func New(opts wsholder.Options) *Host { return &Host{Manager: wsholder.New(opts), opts: opts} }
func (m *Host) Launch(session json.RawMessage) (string, error) {
	return m.LaunchWith(wsholder.LaunchSpec{Session: session})
}
func (m *Host) python() (string, error) {
	if m.opts.Python != "" {
		return m.opts.Python, nil
	}
	return exec.LookPath("python3")
}
func startTimeout() time.Duration {
	if ci := strings.ToLower(os.Getenv("CI")); ci != "" && ci != "0" && ci != "false" {
		return 60 * time.Second
	}
	return 20 * time.Second
}

// StageScript stages source bytes from the frozen production script file.
// The hash check prevents a copied or modified fixture from silently replacing it.
func StageScript(dir string) (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("historical script source location unavailable")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../wsholder/holder.py"))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	if hash != wsholder.ScriptHash() {
		return "", errors.New("historical script differs from embedded frozen bytes")
	}
	bin := filepath.Join(dir, "bin")
	if err = os.MkdirAll(bin, 0700); err != nil {
		return "", err
	}
	target := filepath.Join(bin, "holder-"+hash[:16]+".py")
	if prior, err := os.ReadFile(target); err == nil && bytes.Equal(prior, raw) {
		return target, nil
	}
	tmp, err := os.CreateTemp(bin, filepath.Base(target)+".*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		return "", err
	}
	return target, nil
}
func (m *Host) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	m.launchMu.Lock()
	defer m.launchMu.Unlock()
	session := spec.Session
	if len(session) == 0 {
		session = json.RawMessage("{}")
	}
	python, err := m.python()
	if err != nil {
		return "", err
	}
	scriptPath, err := StageScript(m.opts.Dir)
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
	args := []string{scriptPath, "--dir", dir, "--id", id, "--session", string(session)}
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
	// The holder runs in the holders directory, not its own, so it can
	// remove its own directory when it exits.
	cmd, err := startDetached(python, args, m.opts.Dir, breakawayApplies)
	if err != nil && breakawayApplies {
		// The starter's job forbids breakaway: the holder still starts,
		// inside the job, and records that it may end with it.
		cmd, err = startDetached(python, append(args, "--restart-unsafe"), m.opts.Dir, false)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("start the session holder with %s: %w", python, err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(startTimeout())
	var desc wsholder.Descriptor
	for {
		if desc, err = wsholder.ReadDescriptor(dir); err == nil {
			break
		}
		select {
		case waitErr := <-exited:
			detail := logTail(dir)
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("the session holder (%s) ended before it registered: %v%s", python, exitText(waitErr), detail)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			detail := logTail(dir)
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("the session holder (%s) wrote no descriptor within %s%s", python, startTimeout(), detail)
		}
	}
	m.Scan()
	if m.Client(desc.ID) == nil {
		err := errors.New("historical holder did not attach")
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
	raw, err := os.ReadFile(filepath.Join(dir, "holder.log"))
	if err != nil || len(raw) == 0 {
		return ""
	}
	if len(raw) > 1024 {
		raw = raw[len(raw)-1024:]
	}
	return ": " + strings.TrimSpace(string(raw))
}
