package wsproctree

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// CutoverScope selects the cache-root isolation policy for cutover
// census, force-stop, and stalled-starter operations.
type CutoverScope int

const (
	// ScopeCacheIsolated (zero value / default) applies three-way
	// cache-root attribution (Target / Other / Unknown):
	//   - Other processes are excluded and form a descendant subtree
	//     barrier (except positively attributed Target processes nested
	//     under Other, which remain independent Target roots).
	//   - Unknown processes are excluded on non-default cache roots and
	//     kept killable on the user's real default cache root,
	//     preserving (6730) upgrade safety while sparing Other trees.
	ScopeCacheIsolated CutoverScope = iota
	// ScopeGlobalSameUser sweeps all same-user ws-mcp-family and
	// verified holder trees regardless of cache root (for explicit
	// uninstall and locked-install recovery). The Other barrier,
	// kill-time Other refusal, and proven-Other retention do not apply,
	// while attribution evidence is still logged in audit events.
	ScopeGlobalSameUser
)

// String returns the stable machine-readable name of s.
func (s CutoverScope) String() string {
	switch s {
	case ScopeCacheIsolated:
		return "cache-isolated"
	case ScopeGlobalSameUser:
		return "global-same-user"
	default:
		return fmt.Sprintf("unknown(%d)", int(s))
	}
}

// CutoverOptions configures scope and structured audit emission for
// cutover operations. The zero value selects ScopeCacheIsolated with
// no audit sink.
type CutoverOptions struct {
	Scope  CutoverScope
	Action string
	Audit  func(CutoverAuditEvent)
}

// CutoverAuditEvent is one structured per-process cutover audit record.
// It intentionally excludes raw full argv, environment variables,
// session keys, and bearer tokens so no secrets can leak into logs.
type CutoverAuditEvent struct {
	Timestamp     string `json:"ts"`
	PID           int    `json:"pid"`
	PPID          int    `json:"ppid"`
	Image         string `json:"image"`
	ImagePath     string `json:"image_path"`
	Birth         string `json:"birth"`
	MatchReason   string `json:"match_reason"`
	CacheEvidence string `json:"cache_evidence"`
	Signal        string `json:"signal"`
	Outcome       string `json:"outcome"`
	Action        string `json:"action"`
	Scope         string `json:"scope"`
}

// Audit file naming and bounded rotation constants for durable
// stateDir/cutover-audit.log persistence.
const (
	CutoverAuditLogFileName    = "cutover-audit.log"
	CutoverAuditLogRotatedName = "cutover-audit.log.1"
	CutoverAuditMaxBytes       = 256 << 10 // 256 KiB per file (512 KiB max with .1)
)

type cutoverAuditContextValue struct {
	action string
	fn     func(CutoverAuditEvent)
}

type cutoverAuditContextKey struct{}

// WithCutoverAudit attaches an optional structured audit callback and
// caller action label to ctx for call sites that pass through
// signature-frozen hooks (such as wsdashboard's holderCutoverStartHooks).
// Scope is never carried in context: callers widen to ScopeGlobalSameUser
// only explicitly via CutoverOptions.
func WithCutoverAudit(ctx context.Context, action string, fn func(CutoverAuditEvent)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil && action == "" {
		return ctx
	}
	return context.WithValue(ctx, cutoverAuditContextKey{}, cutoverAuditContextValue{
		action: action,
		fn:     fn,
	})
}

func resolveCutoverOptions(ctx context.Context, opts CutoverOptions, defaultAction string) CutoverOptions {
	if ctx != nil {
		if cv, ok := ctx.Value(cutoverAuditContextKey{}).(cutoverAuditContextValue); ok {
			if opts.Audit == nil && cv.fn != nil {
				opts.Audit = cv.fn
			}
			if opts.Action == "" && cv.action != "" {
				opts.Action = cv.action
			}
		}
	}
	if opts.Action == "" {
		opts.Action = defaultAction
	}
	return opts
}

// FormatCutoverAuditEvent encodes ev as a single-line JSON object with
// defaults filled (UTC timestamp, signal="none" when empty).
func FormatCutoverAuditEvent(ev CutoverAuditEvent) string {
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if ev.Signal == "" {
		ev.Signal = "none"
	}
	if ev.Image == "" {
		ev.Image = "unknown"
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return fmt.Sprintf(`{"ts":%q,"pid":%d,"image":%q,"match_reason":%q,"signal":%q,"outcome":%q}`,
			ev.Timestamp, ev.PID, ev.Image, ev.MatchReason, ev.Signal, ev.Outcome)
	}
	return string(raw)
}

// CutoverAuditLineWriter returns an Audit callback that writes each
// formatted event as a single line (optionally prefixed) to w.
func CutoverAuditLineWriter(w io.Writer, prefix string) func(CutoverAuditEvent) {
	if w == nil {
		return nil
	}
	var mu sync.Mutex
	return func(ev CutoverAuditEvent) {
		line := FormatCutoverAuditEvent(ev)
		mu.Lock()
		defer mu.Unlock()
		if prefix != "" {
			_, _ = io.WriteString(w, prefix+line+"\n")
			return
		}
		_, _ = io.WriteString(w, line+"\n")
	}
}

var (
	cutoverAuditFileMu      sync.Mutex
	cutoverAuditReplaceFile = wsstate.ReplaceFileOnce
)

// AppendBoundedCutoverAuditLog appends one pre-formatted audit line to
// <stateDir>/cutover-audit.log with 0600 permissions and bounded single-
// backup rotation to cutover-audit.log.1. It never creates stateDir and
// refuses symlink targets so it cannot clobber unrelated files. Callers
// that preserve pristine-cache compatibility must gate calls on
// established daemon state (e.g., wsdashboard.HasEstablishedCutoverState).
func AppendBoundedCutoverAuditLog(stateDir string, maxBytes int64, line string) error {
	if strings.TrimSpace(stateDir) == "" {
		return errors.New("wsproctree: cutover audit log requires a state directory")
	}
	if maxBytes <= 0 {
		maxBytes = CutoverAuditMaxBytes
	}
	payload := strings.TrimRight(line, "\r\n") + "\n"
	path := filepath.Join(stateDir, CutoverAuditLogFileName)
	rotated := filepath.Join(stateDir, CutoverAuditLogRotatedName)

	cutoverAuditFileMu.Lock()
	defer cutoverAuditFileMu.Unlock()

	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			return errors.New("wsproctree: refusing non-regular cutover audit log target")
		}
		if info.Size() > 0 && info.Size()+int64(len(payload)) > maxBytes {
			if rinfo, rerr := os.Lstat(rotated); rerr == nil && (rinfo.Mode()&os.ModeSymlink != 0 || rinfo.IsDir()) {
				return errors.New("wsproctree: refusing non-regular rotated cutover audit log target")
			}
			if rerr := cutoverAuditReplaceFile(path, rotated); rerr != nil {
				return rerr
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, werr := io.WriteString(f, payload)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func cutoverSignalName(force bool) string {
	if runtime.GOOS == "windows" {
		return "TerminateProcess"
	}
	if force {
		return "SIGKILL"
	}
	return "SIGTERM"
}

type cutoverSkipKey struct {
	pid         int
	birth       string
	matchReason string
}

// cutoverAuditEmitter emits structured audit events for one operation,
// deduplicating skipped-process records by (pid, birth, match_reason)
// while emitting every termination attempt and outcome.
type cutoverAuditEmitter struct {
	fn        func(CutoverAuditEvent)
	action    string
	scope     string
	seenSkips map[cutoverSkipKey]bool
}

func newCutoverAuditEmitter(opts CutoverOptions) *cutoverAuditEmitter {
	if opts.Audit == nil {
		return nil
	}
	return &cutoverAuditEmitter{
		fn:        opts.Audit,
		action:    opts.Action,
		scope:     opts.Scope.String(),
		seenSkips: map[cutoverSkipKey]bool{},
	}
}

func (e *cutoverAuditEmitter) emitSkip(p ProcInfo, matchReason, cacheEvidence, outcome string) {
	if e == nil || e.fn == nil {
		return
	}
	key := cutoverSkipKey{pid: p.PID, birth: p.Birth, matchReason: matchReason}
	if e.seenSkips[key] {
		return
	}
	e.seenSkips[key] = true
	e.fn(CutoverAuditEvent{
		Timestamp:     time.Now().UTC().Format(time.RFC3339Nano),
		PID:           p.PID,
		PPID:          p.PPID,
		Image:         survivorImage(p),
		ImagePath:     p.ImagePath,
		Birth:         p.Birth,
		MatchReason:   matchReason,
		CacheEvidence: cacheEvidence,
		Signal:        "none",
		Outcome:       outcome,
		Action:        e.action,
		Scope:         e.scope,
	})
}

func (e *cutoverAuditEmitter) emitAttempt(p ProcInfo, matchReason, cacheEvidence, signal, outcome string) {
	if e == nil || e.fn == nil {
		return
	}
	if signal == "" {
		signal = "none"
	}
	e.fn(CutoverAuditEvent{
		Timestamp:     time.Now().UTC().Format(time.RFC3339Nano),
		PID:           p.PID,
		PPID:          p.PPID,
		Image:         survivorImage(p),
		ImagePath:     p.ImagePath,
		Birth:         p.Birth,
		MatchReason:   matchReason,
		CacheEvidence: cacheEvidence,
		Signal:        signal,
		Outcome:       outcome,
		Action:        e.action,
		Scope:         e.scope,
	})
}
