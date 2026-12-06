package wscomputeruse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Request struct {
	ConversationID, WorkDir, BinaryPath, CacheRoot, StateRoot string
	Args                                                      []string
	CodeMode                                                  bool
	// Authorize reads live authority after cancellation registration and again
	// after queue admission, closing the outer permission gate's revocation race.
	Authorize func() error
}
type Image struct {
	Data []byte
	MIME string
}
type Result struct {
	Text   string
	Images []Image
}
type Binary struct {
	Path, Version, Source string
	key                   binaryKey
}
type Status struct {
	Available     bool   `json:"available"`
	Path          string `json:"path,omitempty"`
	Version       string `json:"version,omitempty"`
	Source        string `json:"source,omitempty"`
	Error         string `json:"error,omitempty"`
	PinnedVersion string `json:"pinned_version"`
}
type call struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}
type diagnostic struct {
	text string
	at   time.Time
}

var errDisabled = errors.New("cancelled: Computer Use access was turned off")
var errClosed = errors.New("Computer Use conversation is closed")

// Manager owns one daemon's shared desktop. It must not be copied after use.
// Process/version/diagnostic state is memory-only; captures and downloaded
// executables are type-5 blobs read by other processes.
type Manager struct {
	once          sync.Once
	gate          chan struct{}
	mu            sync.Mutex
	calls         map[string]map[*call]struct{}
	closed        map[string]int
	versions      map[binaryKey]versionEntry
	diagnostics   map[binaryKey]diagnostic
	installErrors map[string]string
	resolveMu     sync.Mutex
	installMu     sync.Mutex
	hardKilled    bool          // accessed only while holding gate
	waitDelay     time.Duration // zero selects the production 5s grace
	probeTimeout  time.Duration // test-only budget; zero keeps the production 5s probe
	now           func() time.Time
	installer     *installer // test-only transport/platform/pin substitution
}

func (m *Manager) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func NewManager() *Manager { m := new(Manager); m.init(); return m }
func (m *Manager) init() {
	m.once.Do(func() {
		m.gate = make(chan struct{}, 1)
		m.calls = make(map[string]map[*call]struct{})
		m.closed = make(map[string]int)
		m.versions = make(map[binaryKey]versionEntry)
		m.diagnostics = make(map[binaryKey]diagnostic)
	})
}

func (m *Manager) register(ctx context.Context, id string) (context.Context, *call, error) {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed[id] != 0 {
		return nil, nil, errClosed
	}
	ctx, cancel := context.WithCancelCause(ctx)
	c := &call{cancel: cancel, done: make(chan struct{})}
	if m.calls[id] == nil {
		m.calls[id] = make(map[*call]struct{})
	}
	m.calls[id][c] = struct{}{}
	return ctx, c, nil
}
func (m *Manager) unregister(id string, c *call) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.calls[id], c)
	if len(m.calls[id]) == 0 {
		delete(m.calls, id)
	}
	close(c.done)
	c.cancel(nil)
}
func (m *Manager) Cancel(id string) {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	for c := range m.calls[id] {
		c.cancel(errDisabled)
	}
}

// CloseConversation waits for cancelled runs to release their capture handles,
// then removes captures. Live authority controls a subsequent reopen.
func (m *Manager) CloseConversation(id, stateRoot string) error {
	dir, err := conversationDir(stateRoot, id)
	if err != nil {
		return err
	}
	m.init()
	m.mu.Lock()
	m.closed[id]++
	var pending []chan struct{}
	for c := range m.calls[id] {
		c.cancel(errClosed)
		pending = append(pending, c.done)
	}
	m.mu.Unlock()
	for _, done := range pending {
		<-done
	}
	err = os.RemoveAll(dir)
	m.mu.Lock()
	m.closed[id]--
	if m.closed[id] == 0 {
		delete(m.closed, id)
	}
	m.mu.Unlock()
	return err
}

func (m *Manager) Run(ctx context.Context, r Request) (res Result, err error) {
	p, err := validate(r.Args)
	if err != nil {
		return res, err
	}
	if _, err = conversationDir(r.StateRoot, r.ConversationID); err != nil {
		return res, err
	}
	ctx, c, err := m.register(ctx, r.ConversationID)
	if err != nil {
		return res, err
	}
	defer m.unregister(r.ConversationID, c)
	if r.Authorize != nil {
		if err = r.Authorize(); err != nil {
			return res, err
		}
	}
	started := m.clock()
	d, notice, err := timeoutAt(ctx, p, r.CodeMode, started)
	if err != nil {
		return res, err
	}
	callDeadline := started.Add(d)
	// Queue time consumes the same host deadline as execution.
	hostCtx, cancel := context.WithTimeout(ctx, d+10*time.Second)
	defer cancel()
	select {
	case m.gate <- struct{}{}:
	case <-hostCtx.Done():
		return Result{Text: context.Cause(hostCtx).Error()}, context.Cause(hostCtx)
	}
	defer func() { <-m.gate }()
	if err = context.Cause(hostCtx); err != nil {
		return Result{Text: err.Error()}, err
	}
	if r.Authorize != nil {
		if err = r.Authorize(); err != nil {
			return res, err
		}
	}
	b, err := m.Resolve(hostCtx, r.BinaryPath, r.CacheRoot)
	if err != nil {
		return res, err
	}
	// Re-evaluate deadline and code-mode budget after queueing and Resolve.
	afterNow := m.clock()
	d, notice, err = timeoutAt(ctx, p, r.CodeMode, afterNow)
	if err != nil {
		return res, err
	}
	rem := callDeadline.Sub(afterNow)
	if !r.CodeMode {
		if end, ok := ctx.Deadline(); ok {
			if ctxRem := end.Sub(afterNow) - 10*time.Second; ctxRem < rem {
				rem = ctxRem
			}
		}
	}
	if rem <= 0 {
		return res, fmt.Errorf("Computer Use deadline expired while queued")
	}
	if d > rem {
		d = rem
	}
	dir, err := newCaptureDir(r.StateRoot, r.ConversationID)
	if err != nil {
		return res, err
	}
	args := append([]string(nil), p.args...)
	if !p.standalone {
		args = append(args, "--out", dir, "--cancel-on-stdin-eof", "--timeout", fmt.Sprintf("%dms", d.Milliseconds()))
	}
	if err = context.Cause(hostCtx); err != nil {
		return Result{Text: err.Error()}, err
	}
	out := m.execute(hostCtx, b.Path, r.WorkDir, args)
	body := notice + out.text
	wasKilled := m.hardKilled
	if out.hardKilled {
		m.hardKilled = true
	} else if !strings.Contains(out.text, "E_INPUT") {
		m.hardKilled = false
	}
	if out.code == 4 && strings.Contains(out.text, "E_INPUT") && wasKilled {
		body += "\n[held-key warning] Keys may still be held after the previous hard-killed run. See --help for held-key release.\n"
	}
	if out.code == 4 && (strings.Contains(out.text, "E_SESSION") || strings.Contains(out.text, "E_PERMISSION")) && out.err == nil && context.Cause(hostCtx) == nil {
		body += m.readiness(hostCtx, b, r.WorkDir)
	}
	if cause := context.Cause(hostCtx); cause != nil {
		body = cause.Error() + "\n" + body
		err = cause
	}
	if out.err != nil {
		err = out.err
		body = "Computer Use host failure: " + out.err.Error() + "\n" + body
	}
	if out.hardKilled {
		err = fmt.Errorf("Computer Use hard-killed after stdin EOF grace")
		body = err.Error() + "\n" + body
	}
	res.Images = readImages(dir)
	res.Text = body + fmt.Sprintf("\n[exit %d]", out.code)
	return res, err
}

func (m *Manager) readiness(ctx context.Context, b Binary, workDir string) string {
	m.mu.Lock()
	cached, ok := m.diagnostics[b.key]
	m.mu.Unlock()
	if ok && time.Since(cached.at) < 30*time.Second {
		return cached.text
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := m.execute(ctx, b.Path, workDir, []string{"local", "qinfo", "--cancel-on-stdin-eof", "--timeout", "5s"})
	if out.hardKilled {
		m.hardKilled = true
	}
	text := "\n[readiness: local qinfo]\n" + out.text + fmt.Sprintf("\n[qinfo exit %d]\n", out.code)
	if out.err != nil {
		text += out.err.Error() + "\n"
	}
	if runtime.GOOS == "windows" {
		text += "See --help-windows.\n"
	} else {
		text += "See --help-macos; request permissions with ws/computer_use(args: [\"local\", \"--request-perms\"]).\n"
	}
	m.mu.Lock()
	if len(m.diagnostics) >= 32 {
		clear(m.diagnostics)
	}
	m.diagnostics[b.key] = diagnostic{text, time.Now()}
	m.mu.Unlock()
	return text
}

func (m *Manager) Status(ctx context.Context, binaryPath, cacheRoot string) Status {
	b, err := m.Resolve(ctx, binaryPath, cacheRoot)
	s := Status{Available: err == nil, Path: b.Path, Version: b.Version, Source: b.Source, PinnedVersion: PinnedVersion}
	if err != nil {
		s.Error = err.Error()
		m.mu.Lock()
		if installErr := m.installErrors[cacheRoot]; installErr != "" {
			s.Error += "; install: " + installErr
		}
		m.mu.Unlock()
	}
	return s
}
func conversationDir(root, id string) (string, error) {
	if root == "" || id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00:") {
		return "", fmt.Errorf("invalid Computer Use state root or conversation ID")
	}
	return filepath.Join(root, "computer-use", id), nil
}
