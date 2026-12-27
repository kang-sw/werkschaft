package wsagent

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// In-memory EphemeralPool call log bounds (zero disk I/O).
const (
	DefaultEphemeralLogCapacity     = 50
	DefaultEphemeralLogMaxBodyBytes = 8 << 20  // 8 MiB across completed entries
	DefaultEphemeralFieldCapBytes   = 64 << 10 // 64 KiB total (32 KiB head + 32 KiB tail)
)

// EphemeralAttribution identifies the caller that submitted an EphemeralRequest.
type EphemeralAttribution struct {
	Role    string // stable caller family, e.g. "tier-router", "companion-director", "supervisor-stage1", "supervisor-stage2", "compaction-summary"
	Tier    string // tier/role label shown in the matrix; "" renders as "—"
	Session string // owning session reply ID for the session filter; "" when none
}

// ephemeralRoleUserRouter is the only caller role whose completed calls keep
// a parsed router verdict.
const ephemeralRoleUserRouter = "user-message-router"

// EphemeralCallStatus is a call's lifecycle state in EphemeralPool.Execute.
type EphemeralCallStatus string

const (
	EphemeralStatusQueued    EphemeralCallStatus = "queued"
	EphemeralStatusStarting  EphemeralCallStatus = "starting"
	EphemeralStatusResetting EphemeralCallStatus = "resetting"
	EphemeralStatusRunning   EphemeralCallStatus = "running"
	EphemeralStatusSucceeded EphemeralCallStatus = "succeeded"
	EphemeralStatusFailed    EphemeralCallStatus = "failed"
	EphemeralStatusTimedOut  EphemeralCallStatus = "timed_out"
	EphemeralStatusCancelled EphemeralCallStatus = "cancelled"
)

// Stable terminal error codes emitted by EphemeralPool.Execute.
const (
	EphemeralErrInvalidSchema   = "invalid_schema"
	EphemeralErrUnknownHarness  = "unknown_harness"
	EphemeralErrPoolClosed      = "pool_closed"
	EphemeralErrStartFailed     = "start_failed"
	EphemeralErrTurnFailed      = "turn_failed"
	EphemeralErrInvalidJSON     = "invalid_json"
	EphemeralErrSchemaViolation = "schema_violation"
	EphemeralErrRejectedSummary = "rejected_summary"
	EphemeralErrTimeout         = "timeout"
	EphemeralErrCancelled       = "cancelled"
)

// EphemeralCallFlags summarizes redaction, truncation, and rejection flags.
type EphemeralCallFlags struct {
	Redacted  bool `json:"redacted"`
	Truncated bool `json:"truncated"`
	Rejected  bool `json:"rejected"`
}

// EphemeralCallUsage holds aggregate counters and an optional output
// breakdown. A reported zero in the breakdown differs from an unknown count.
type EphemeralCallUsage struct {
	Input               int64  `json:"input,omitempty"`
	Output              int64  `json:"output,omitempty"`
	CacheRead           int64  `json:"cache_read,omitempty"`
	CacheWrite          int64  `json:"cache_write,omitempty"`
	ThoughtTokens       *int64 `json:"thought_tokens,omitempty"`
	VisibleOutputTokens *int64 `json:"visible_output_tokens,omitempty"`
}

// EphemeralCallBody is one redacted and capped text body field.
type EphemeralCallBody struct {
	Text          string `json:"text"`
	OriginalBytes int    `json:"original_bytes"`
	Truncated     bool   `json:"truncated"`
	Redactions    int    `json:"redactions"`
}

// EphemeralFoldDiagnostics describes one attempted projection. FixedBytes
// includes repair space even on the first attempt. No prompt text is retained.
type EphemeralFoldDiagnostics struct {
	ObservedWindow  int    `json:"observed_window"`
	EffectiveWindow int    `json:"effective_window"`
	Source          string `json:"source"`
	FixedBytes      int    `json:"fixed_bytes"`
	DeltaBytes      int    `json:"delta_bytes"`
	DeltaBudget     int    `json:"delta_budget"`
	Pass            int    `json:"pass"`
	Attempt         int    `json:"attempt"`
	Validation      string `json:"validation,omitempty"`
}

// EphemeralCallSummary is one row returned by List.
type EphemeralCallSummary struct {
	ID        string                    `json:"id"`
	Seq       uint64                    `json:"seq"`
	Status    EphemeralCallStatus       `json:"status"`
	Role      string                    `json:"role"`
	Tier      string                    `json:"tier"`
	Session   string                    `json:"session"`
	Harness   string                    `json:"harness"`
	Model     string                    `json:"model"`
	Effort    string                    `json:"effort"`
	Mode      string                    `json:"mode"`
	CreatedAt int64                     `json:"created_at"`
	StartedAt *int64                    `json:"started_at"`
	EndedAt   *int64                    `json:"ended_at"`
	Usage     *EphemeralCallUsage       `json:"usage"`
	Fold      *EphemeralFoldDiagnostics `json:"fold,omitempty"`
	ErrorCode *string                   `json:"error_code"`
	Flags     EphemeralCallFlags        `json:"flags"`
}

// RouterPreExecuteSummary shares the dashboard wire type. The router owns
// these counters independently of the execution log.
type RouterPreExecuteSummary = wsdashboard.RouterPreExecuteSummary

// EphemeralCallList is the snapshot returned by List.
type EphemeralCallList struct {
	Rev              uint64                   `json:"rev"`
	Capacity         int                      `json:"capacity"`
	OnCount          int                      `json:"on_count"`
	ErrCount         int                      `json:"err_count"`
	TotalRecorded    uint64                   `json:"total_recorded"`
	EvictedCount     uint64                   `json:"evicted_count"`
	Calls            []EphemeralCallSummary   `json:"calls"`
	RouterPreExecute *RouterPreExecuteSummary `json:"router_pre_execute,omitempty"`
}

// EphemeralCallDetail is the detail view returned by Get.
type EphemeralCallDetail struct {
	EphemeralCallSummary
	SystemPrompt  *EphemeralCallBody         `json:"system_prompt"`
	Prompt        *EphemeralCallBody         `json:"prompt"`
	Output        *EphemeralCallBody         `json:"output"`
	Error         *EphemeralCallBody         `json:"error"`
	RouterVerdict *wsdashboard.RouterVerdict `json:"router_verdict,omitempty"`
}

type ephemeralActiveEntry struct {
	summary         EphemeralCallSummary
	rawSystemPrompt string
	rawPrompt       string
}

type ephemeralCompletedEntry struct {
	detail    EphemeralCallDetail
	bodyBytes int
}

type ephemeralFinishSpec struct {
	status    EphemeralCallStatus
	errorCode string
	output    string
	errText   string
	hasError  bool
	usage     *EphemeralCallUsage
	rejected  bool
	// routerVerdict is the sanitized verdict of an accepted router reply.
	routerVerdict *wsdashboard.RouterVerdict
}

// EphemeralCallLog is an in-memory audit log of active and recently finished
// EphemeralPool.Execute calls. It performs zero disk I/O: active calls are held
// in a map and never evicted, while completed calls live in a bounded ring
// capped by both entry count (default 50) and total stored body bytes (default
// 8 MiB), always keeping at least the newest completed entry.
type EphemeralCallLog struct {
	capacity      int
	maxBodyBytes  int
	fieldCapBytes int64
	now           func() time.Time
	// liveTokens is set before the log is shared; nil masks by pattern only.
	liveTokens wsredact.LiveLookup

	mu                 sync.Mutex
	seq                uint64
	rev                uint64
	evictedCount       uint64
	active             map[string]*ephemeralActiveEntry
	completed          []*ephemeralCompletedEntry
	completedByID      map[string]*ephemeralCompletedEntry
	completedBodyBytes int
	wake               chan struct{}
	onTransition       func(id string, status EphemeralCallStatus)
}

// NewEphemeralCallLog creates an in-memory call log. Zero or negative bounds
// use the package defaults.
func NewEphemeralCallLog(capacity, maxBodyBytes int, now func() time.Time) *EphemeralCallLog {
	if capacity <= 0 {
		capacity = DefaultEphemeralLogCapacity
	}
	if maxBodyBytes <= 0 {
		maxBodyBytes = DefaultEphemeralLogMaxBodyBytes
	}
	if now == nil {
		now = time.Now
	}
	return &EphemeralCallLog{
		capacity:      capacity,
		maxBodyBytes:  maxBodyBytes,
		fieldCapBytes: DefaultEphemeralFieldCapBytes,
		now:           now,
		active:        make(map[string]*ephemeralActiveEntry),
		completedByID: make(map[string]*ephemeralCompletedEntry),
		wake:          make(chan struct{}),
	}
}

func (l *EphemeralCallLog) begin(req EphemeralRequest) string {
	if l == nil {
		return ""
	}
	role := strings.TrimSpace(req.Attribution.Role)
	if role == "" {
		role = "unattributed"
	}
	nowMs := l.now().UnixMilli()

	l.mu.Lock()
	l.seq++
	seq := l.seq
	id := l.nextIDLocked(seq, nowMs)
	entry := &ephemeralActiveEntry{
		summary: EphemeralCallSummary{
			ID:        id,
			Seq:       seq,
			Status:    EphemeralStatusQueued,
			Role:      role,
			Tier:      strings.TrimSpace(req.Attribution.Tier),
			Session:   strings.TrimSpace(req.Attribution.Session),
			Harness:   strings.TrimSpace(req.Acquire.Harness),
			Model:     strings.TrimSpace(req.Acquire.Model),
			Effort:    strings.TrimSpace(req.Acquire.Effort),
			Mode:      ephemeralModeString(req.Acquire.Mode),
			CreatedAt: nowMs,
			Fold:      cloneEphemeralValue(req.fold),
		},
		rawSystemPrompt: req.Acquire.SystemPrompt,
		rawPrompt:       req.Prompt,
	}
	l.active[id] = entry
	l.bumpRevLocked()
	hook := l.onTransition
	l.mu.Unlock()

	if hook != nil {
		hook(id, EphemeralStatusQueued)
	}
	return id
}

func (l *EphemeralCallLog) setStatus(id string, status EphemeralCallStatus) {
	if l == nil || id == "" {
		return
	}
	nowMs := l.now().UnixMilli()

	l.mu.Lock()
	entry, ok := l.active[id]
	if !ok {
		l.mu.Unlock()
		return
	}
	entry.summary.Status = status
	if status == EphemeralStatusRunning && entry.summary.StartedAt == nil {
		ts := nowMs
		entry.summary.StartedAt = &ts
	}
	l.bumpRevLocked()
	hook := l.onTransition
	l.mu.Unlock()

	if hook != nil {
		hook(id, status)
	}
}

func (l *EphemeralCallLog) finish(id string, spec ephemeralFinishSpec) {
	if l == nil || id == "" {
		return
	}
	l.mu.Lock()
	entry, ok := l.active[id]
	if !ok {
		l.mu.Unlock()
		return
	}
	rawSys := entry.rawSystemPrompt
	rawPrompt := entry.rawPrompt
	fieldCap := l.fieldCapBytes
	l.mu.Unlock()

	// Redact and cap outside the lock so concurrent transitions and readers
	// never contend on regex scanning.
	sysBody := prepareEphemeralBody(rawSys, fieldCap, l.liveTokens)
	promptBody := prepareEphemeralBody(rawPrompt, fieldCap, l.liveTokens)
	outputBody := prepareEphemeralBody(spec.output, fieldCap, l.liveTokens)
	var errBody *EphemeralCallBody
	if spec.hasError {
		eb := prepareEphemeralBody(spec.errText, fieldCap, l.liveTokens)
		errBody = &eb
	}

	flags := EphemeralCallFlags{
		Redacted:  sysBody.Redactions > 0 || promptBody.Redactions > 0 || outputBody.Redactions > 0 || (errBody != nil && errBody.Redactions > 0),
		Truncated: sysBody.Truncated || promptBody.Truncated || outputBody.Truncated || (errBody != nil && errBody.Truncated),
		Rejected:  spec.rejected,
	}
	bodyBytes := len(sysBody.Text) + len(promptBody.Text) + len(outputBody.Text)
	if errBody != nil {
		bodyBytes += len(errBody.Text)
	}
	verdict := cloneRouterVerdict(spec.routerVerdict)
	bodyBytes += routerVerdictBytes(verdict)

	endedMs := l.now().UnixMilli()
	var errCodePtr *string
	if spec.errorCode != "" {
		code := spec.errorCode
		errCodePtr = &code
	}

	l.mu.Lock()
	activeEntry, stillActive := l.active[id]
	if !stillActive {
		l.mu.Unlock()
		return
	}
	delete(l.active, id)
	summary := cloneEphemeralSummary(activeEntry.summary)
	summary.Status = spec.status
	ended := endedMs
	summary.EndedAt = &ended
	summary.Usage = cloneEphemeralUsage(spec.usage)
	summary.ErrorCode = errCodePtr
	summary.Flags = flags
	if summary.Fold != nil {
		switch {
		case spec.rejected:
			summary.Fold.Validation = "rejected"
		case spec.status == EphemeralStatusSucceeded:
			summary.Fold.Validation = "accepted"
		default:
			summary.Fold.Validation = "failed"
		}
	}

	completedEntry := &ephemeralCompletedEntry{
		detail: EphemeralCallDetail{
			EphemeralCallSummary: summary,
			SystemPrompt:         &sysBody,
			Prompt:               &promptBody,
			Output:               &outputBody,
			Error:                errBody,
			RouterVerdict:        verdict,
		},
		bodyBytes: bodyBytes,
	}
	l.completed = append(l.completed, completedEntry)
	l.completedByID[id] = completedEntry
	l.completedBodyBytes += bodyBytes

	// Evict oldest completed entries while over entry count or total body-byte
	// cap, always retaining at least the newest completed entry.
	for len(l.completed) > 1 && (len(l.completed) > l.capacity || l.completedBodyBytes > l.maxBodyBytes) {
		oldest := l.completed[0]
		l.completed[0] = nil
		l.completed = l.completed[1:]
		delete(l.completedByID, oldest.detail.ID)
		l.completedBodyBytes -= oldest.bodyBytes
		l.evictedCount++
	}
	if l.completedBodyBytes < 0 {
		l.completedBodyBytes = 0
	}

	l.bumpRevLocked()
	hook := l.onTransition
	l.mu.Unlock()

	if hook != nil {
		hook(id, spec.status)
	}
}

// List returns call summaries with active calls first, then completed calls,
// each group ordered newest first. When session is non-empty, only calls whose
// Session matches are returned; all top-level counts remain global.
func (l *EphemeralCallLog) List(session string) EphemeralCallList {
	if l == nil {
		return EphemeralCallList{Capacity: DefaultEphemeralLogCapacity, Calls: []EphemeralCallSummary{}}
	}
	session = strings.TrimSpace(session)

	l.mu.Lock()
	active := make([]EphemeralCallSummary, 0, len(l.active))
	for _, entry := range l.active {
		if session == "" || entry.summary.Session == session {
			active = append(active, cloneEphemeralSummary(entry.summary))
		}
	}
	sort.Slice(active, func(i, j int) bool {
		return active[i].Seq > active[j].Seq
	})

	calls := make([]EphemeralCallSummary, 0, len(active)+len(l.completed))
	calls = append(calls, active...)
	for i := len(l.completed) - 1; i >= 0; i-- {
		s := l.completed[i].detail.EphemeralCallSummary
		if session == "" || s.Session == session {
			calls = append(calls, cloneEphemeralSummary(s))
		}
	}

	out := EphemeralCallList{
		Rev:           l.rev,
		Capacity:      l.capacity,
		OnCount:       len(l.active),
		ErrCount:      l.errCountLocked(),
		TotalRecorded: l.seq,
		EvictedCount:  l.evictedCount,
		Calls:         calls,
	}
	l.mu.Unlock()
	return out
}

// Get returns the full redacted and capped detail for call id. For active
// calls, system_prompt and prompt are redacted and capped on demand at read
// time (never served raw), while output and error are nil. Returns false when
// id is unknown or has been evicted.
func (l *EphemeralCallLog) Get(id string) (EphemeralCallDetail, bool) {
	if l == nil || id == "" {
		return EphemeralCallDetail{}, false
	}
	l.mu.Lock()
	if comp, ok := l.completedByID[id]; ok {
		detail := cloneEphemeralDetail(comp.detail)
		l.mu.Unlock()
		return detail, true
	}
	activeEntry, ok := l.active[id]
	if !ok {
		l.mu.Unlock()
		return EphemeralCallDetail{}, false
	}
	summary := cloneEphemeralSummary(activeEntry.summary)
	rawSys := activeEntry.rawSystemPrompt
	rawPrompt := activeEntry.rawPrompt
	fieldCap := l.fieldCapBytes
	l.mu.Unlock()

	sysBody := prepareEphemeralBody(rawSys, fieldCap, l.liveTokens)
	promptBody := prepareEphemeralBody(rawPrompt, fieldCap, l.liveTokens)
	summary.Flags.Redacted = sysBody.Redactions > 0 || promptBody.Redactions > 0
	summary.Flags.Truncated = sysBody.Truncated || promptBody.Truncated
	return EphemeralCallDetail{
		EphemeralCallSummary: summary,
		SystemPrompt:         &sysBody,
		Prompt:               &promptBody,
		Output:               nil,
		Error:                nil,
	}, true
}

// Status returns the current revision, active count, retained error count, and
// a wake channel that closes on the next transition or eviction.
func (l *EphemeralCallLog) Status() (rev uint64, on int, errCount int, wake <-chan struct{}) {
	if l == nil {
		return 0, 0, 0, nil
	}
	l.mu.Lock()
	rev = l.rev
	on = len(l.active)
	errCount = l.errCountLocked()
	wake = l.wake
	l.mu.Unlock()
	return rev, on, errCount, wake
}

func (l *EphemeralCallLog) errCountLocked() int {
	n := 0
	for _, entry := range l.completed {
		st := entry.detail.Status
		if st == EphemeralStatusFailed || st == EphemeralStatusTimedOut {
			n++
		}
	}
	return n
}

func (l *EphemeralCallLog) bumpRevLocked() {
	l.rev++
	close(l.wake)
	l.wake = make(chan struct{})
}

func (l *EphemeralCallLog) nextIDLocked(seq uint64, nowMs int64) string {
	var raw [8]byte
	for attempt := 0; attempt < 4; attempt++ {
		if _, err := rand.Read(raw[:]); err == nil {
			cand := "ep_" + hex.EncodeToString(raw[:])
			if _, dupActive := l.active[cand]; !dupActive {
				if _, dupComp := l.completedByID[cand]; !dupComp {
					return cand
				}
			}
		}
	}
	return fmt.Sprintf("ep_%d_%d", seq, nowMs)
}

func prepareEphemeralBody(body string, capBytes int64, live wsredact.LiveLookup) EphemeralCallBody {
	if body == "" {
		return EphemeralCallBody{
			Text:          "",
			OriginalBytes: 0,
			Truncated:     false,
			Redactions:    0,
		}
	}
	masked, matches := live.Redact(body)
	redactions := 0
	for _, m := range matches {
		if m.Length > 0 {
			redactions++
		}
	}
	stored, trunc := wsredact.CapBody(masked, capBytes)
	return EphemeralCallBody{
		Text:          stored,
		OriginalBytes: len(masked),
		Truncated:     trunc != nil,
		Redactions:    redactions,
	}
}

func ephemeralModeString(mode AcquireMode) string {
	switch mode {
	case BoundedRotation:
		return "bounded_rotation"
	default:
		return "pure_one_shot"
	}
}

func cloneEphemeralValue[T any](v *T) *T {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneEphemeralUsage(u *EphemeralCallUsage) *EphemeralCallUsage {
	if u == nil {
		return nil
	}
	cp := *u
	cp.ThoughtTokens = cloneEphemeralValue(u.ThoughtTokens)
	cp.VisibleOutputTokens = cloneEphemeralValue(u.VisibleOutputTokens)
	return &cp
}

func cloneEphemeralSummary(s EphemeralCallSummary) EphemeralCallSummary {
	s.StartedAt = cloneEphemeralValue(s.StartedAt)
	s.EndedAt = cloneEphemeralValue(s.EndedAt)
	s.Usage = cloneEphemeralUsage(s.Usage)
	s.Fold = cloneEphemeralValue(s.Fold)
	s.ErrorCode = cloneEphemeralValue(s.ErrorCode)
	return s
}

func cloneEphemeralDetail(d EphemeralCallDetail) EphemeralCallDetail {
	d.EphemeralCallSummary = cloneEphemeralSummary(d.EphemeralCallSummary)
	d.SystemPrompt = cloneEphemeralValue(d.SystemPrompt)
	d.Prompt = cloneEphemeralValue(d.Prompt)
	d.Output = cloneEphemeralValue(d.Output)
	d.Error = cloneEphemeralValue(d.Error)
	d.RouterVerdict = cloneRouterVerdict(d.RouterVerdict)
	return d
}

func cloneRouterVerdict(v *wsdashboard.RouterVerdict) *wsdashboard.RouterVerdict {
	cp := cloneEphemeralValue(v)
	if cp != nil {
		cp.OverrideReason = append([]string(nil), v.OverrideReason...)
	}
	return cp
}

// routerVerdictBytes is a retained verdict's share of the body-byte cap: the
// text of every string field plus one byte for Mixed.
func routerVerdictBytes(v *wsdashboard.RouterVerdict) int {
	if v == nil {
		return 0
	}
	n := len(v.Route) + len(v.Confidence) + len(v.RouteReason) + 1
	for _, code := range v.OverrideReason {
		n += len(code)
	}
	return n
}
