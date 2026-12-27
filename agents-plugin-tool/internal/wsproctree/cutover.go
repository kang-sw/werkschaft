// Cutover process census and force stop for the consented dashboard
// upgrade path: enumerate the ws-mcp / ws-mcp-dashboard / holder
// process trees in scope and, on request, terminate them with fresh
// identity proof per process. Consent and minor-version gating are the
// caller's job; this file only enumerates and terminates what it can
// prove is in scope.
//
// Scope is an explicit CutoverOptions choice. ScopeCacheIsolated (the
// default) covers the target cache root only: processes attributed to
// another cache root (Other) are spared together with their subtrees,
// and processes without a readable cache-root marker (Unknown) are in
// scope only on the user's real default cache root.
// ScopeGlobalSameUser sweeps every same-user tree regardless of cache
// root, for uninstall and locked-install recovery. See
// cutover_attribution.go for the evidence rules.
//
// Roots are proven from OS-reported identity only (canonical
// executable basename, Go holder launch argv, strict legacy Python
// holder argv). Endpoint and holder record files never nominate a
// process: they can only attribute an already proven, otherwise
// Unknown image to the target, and their corruption never blocks the
// census. A process proven to belong to a different user is excluded
// outright: it is never signalled and never blocks cleanup of owned
// processes. Unprovable same-user candidates (unknown owner or birth,
// truncated image name without a canonical basename, incomplete
// self-ancestry chain) are reported named with ErrIncompleteProof
// instead of a silent zero, unless they are proven Other.
//
// Process access is behind an injectable backend. The production backend
// is used only when no backend was installed and this is not a go test
// binary; see InstallCutoverBackend. Tests in any package must install a
// synthetic backend before calling Census or ForceStop: a downstream
// *_test.go never runs this package's own test init, so the binary guard
// in resolveCutoverBackend is the protection that travels with the code.
package wsproctree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Survivor is one in-scope process that is still alive. It is the only
// shape Census and ForceStop report to callers.
type Survivor struct {
	PID   int    `json:"pid"`
	Image string `json:"image"`
}

var (
	// ErrGoTestGuard refuses real process access from a go test binary
	// that has no synthetic backend installed.
	ErrGoTestGuard = errors.New("wsproctree: refusing real process access under go test without an injected backend")
	// ErrIncompleteProof means a candidate process could not be proven
	// same-user, birth-verified, or otherwise in scope, so a zero-survivor
	// claim would be a silent gap.
	ErrIncompleteProof = errors.New("wsproctree: cutover census proof is incomplete")
	// ErrSurvivorsRemain means ForceStop exhausted its bounded rounds
	// with in-scope processes still alive.
	ErrSurvivorsRemain = errors.New("wsproctree: survivors remain after force stop")
)

// ProcInfo is one process-table row as the cutover backend reports it.
// Fields are best effort per platform: UID and Birth are empty when the
// OS refused the query, CmdlineKnown is false when the command line could
// not be read, and Image is the executable base name.
type ProcInfo struct {
	PID          int
	PPID         int
	Image        string
	ImagePath    string
	UID          string // canonical owner: a Windows SID string, or "uid:<euid>"
	Birth        string // incarnation token, stable for one process lifetime
	BirthTime    time.Time
	Cmdline      []string
	CmdlineKnown bool
	Zombie       bool
	// CmdlineAccessDenied is a strictly non-authorizing hint from a
	// production backend: the OS-reported image is a Python interpreter
	// (a plausible legacy-holder candidate shape) but reading its
	// command line was denied or failed. It never makes a process a
	// root or killable; it only turns what would be a silent exclusion
	// into a named incomplete-proof gap, so a zero-survivor claim is
	// never reported over a candidate that could not be excluded.
	CmdlineAccessDenied bool
	// ImageTruncatedUnverified is a strictly non-authorizing flag from
	// a production backend: the OS-reported image may be a truncated
	// comm (for example a Darwin P_comm that fills all 16 bytes) and no
	// trustworthy non-truncated executable path was obtained to
	// replace it. It never makes a process a root or killable; the
	// core reports a family-shaped candidate carrying it as blocked
	// (incomplete proof) instead of authorizing a possible longer
	// lookalike name such as ws-mcp-dashboard-extra, and a kill-time
	// recheck fails closed on it. It is cleared only when a verified
	// executable path replaces the truncated image; argv[0] claim
	// never clears it.
	ImageTruncatedUnverified bool
}

// CutoverBackend is the process-table seam. Production uses the platform
// backend; tests inject a synthetic table. Terminate must re-verify the
// exact incarnation (birth token and owner) immediately before
// signalling and must return nil when the process is already gone.
type CutoverBackend interface {
	List(ctx context.Context) ([]ProcInfo, error)
	Inspect(ctx context.Context, pid int) (ProcInfo, bool, error)
	CurrentUser(ctx context.Context) (string, error)
	SelfPID() int
	Terminate(ctx context.Context, p ProcInfo, force bool) error
}

var (
	cutoverBackendMu        sync.RWMutex
	installedCutoverBackend CutoverBackend
)

// InstallCutoverBackend installs b as the backend Census and ForceStop
// use, replacing any previous install, and returns a function that
// restores the previous backend. Production startup installs nothing
// (the platform backend is the implicit default outside go test
// binaries); every test binary must install a synthetic backend here.
func InstallCutoverBackend(b CutoverBackend) (restore func()) {
	return installCutoverBackend(b)
}

func installCutoverBackend(b CutoverBackend) (restore func()) {
	cutoverBackendMu.Lock()
	prev := installedCutoverBackend
	installedCutoverBackend = b
	cutoverBackendMu.Unlock()
	return func() {
		cutoverBackendMu.Lock()
		installedCutoverBackend = prev
		cutoverBackendMu.Unlock()
	}
}

// resolveCutoverBackend picks the active backend. An explicitly
// installed backend always wins (that is how tests inject fakes). With
// no install, a go test binary is refused rather than handed the real
// process table, and a production binary gets the platform backend.
func resolveCutoverBackend() (CutoverBackend, error) {
	cutoverBackendMu.RLock()
	b := installedCutoverBackend
	cutoverBackendMu.RUnlock()
	if b != nil {
		return b, nil
	}
	if looksLikeGoTestBinary() {
		return nil, ErrGoTestGuard
	}
	return newProductionCutoverBackend(), nil
}

// looksLikeGoTestBinary reports whether this process is a go test
// binary: its executable name ends in .test or .test.exe, or it carries
// -test.* flags. Production binaries match neither, and no production
// code may import testing to ask. A false positive only ever refuses
// work, never grants it.
func looksLikeGoTestBinary() bool {
	if len(os.Args) == 0 {
		return false
	}
	name := strings.ToLower(filepath.Base(os.Args[0]))
	if strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".test.exe") {
		return true
	}
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.") {
			return true
		}
	}
	return false
}

const (
	// cutoverMaxRounds bounds ForceStop termination rounds. Round 0 asks
	// politely (SIGTERM where the OS distinguishes; Windows has only
	// TerminateProcess), later rounds force.
	cutoverMaxRounds = 3
	// cutoverSettleWait bounds the post-kill poll for processes to exit
	// within one round.
	cutoverSettleWait = 3 * time.Second
	cutoverPollEvery  = 50 * time.Millisecond
	// cutoverMaxProcs bounds a single process-table enumeration.
	cutoverMaxProcs = 200000
)

// Census is CensusWithOptions with the default ScopeCacheIsolated.
func Census(ctx context.Context, stateDir string) ([]Survivor, error) {
	return CensusWithOptions(ctx, stateDir, CutoverOptions{})
}

// CensusWithOptions returns the survivors of a consented cutover of
// stateDir within opts.Scope: every admitted root (a canonical ws-mcp /
// ws-mcp-dashboard executable including the content-addressed staged
// builds, a Go holder, or a strict-grammar legacy Python holder), and
// every descendant of those roots, matched again in later enumerations
// by PID+birth so a reparented descendant never falls out of scope.
// Self and launcher ancestry are always excluded (plus, for a
// relay-launched daemon, the re-proven attested starter and its
// ancestor chain; see cutover_relay.go), and when the self-ancestry
// chain, an attested chain, or a relay attestation is absent or
// incomplete nothing is reportable as killable. Processes proven to
// belong to a different user are excluded entirely. The census is
// read-only; it reads the target's records only to attribute an
// otherwise Unknown image.
func CensusWithOptions(ctx context.Context, stateDir string, opts CutoverOptions) ([]Survivor, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, err
	}
	op, err := newCutoverOperation(stateDir, resolveCutoverOptions(ctx, opts, "census"), nil)
	if err != nil {
		return nil, err
	}
	scope, err := censusScope(ctx, backend, op)
	return scope.survivors, err
}

// ForceStop is ForceStopWithOptions with the default
// ScopeCacheIsolated.
func ForceStop(ctx context.Context, stateDir string) ([]Survivor, error) {
	return ForceStopWithOptions(ctx, stateDir, CutoverOptions{})
}

// ForceStopWithOptions terminates every CensusWithOptions survivor
// children-first with fresh incarnation and cache-root proof
// immediately before each signal, re-enumerating between bounded rounds
// (including previously seen descendants that have been reparented)
// until a fresh enumeration proves zero in-scope survivors. It returns
// nil survivors on verified zero; foreign-owned processes and, under
// ScopeCacheIsolated, other cache roots never block that zero and are
// never signalled. On denial, incomplete proof, context cancellation,
// or exhausted rounds it returns the survivors still believed alive
// together with the error; it never reports success over a gap.
func ForceStopWithOptions(ctx context.Context, stateDir string, opts CutoverOptions) ([]Survivor, error) {
	return forceStop(ctx, stateDir, nil, opts)
}

// ForceStopWithKnown is ForceStopWithKnownOptions with the default
// ScopeCacheIsolated.
func ForceStopWithKnown(ctx context.Context, stateDir string, carry []KnownIncarnation) ([]Survivor, error) {
	return ForceStopWithKnownOptions(ctx, stateDir, carry, CutoverOptions{})
}

// ForceStopWithKnownOptions is ForceStopWithOptions that additionally
// carries incarnations proven before this call (see
// CaptureStalledStarters): a descendant seen under a since-discharged
// stalled starter stays in scope by PID+birth even after reparenting,
// while every carried identity is still re-proven (owner, birth,
// ancestry, cache root) against each fresh census inside the rounds.
// Carrying never widens scope beyond those exact incarnations.
func ForceStopWithKnownOptions(ctx context.Context, stateDir string, carry []KnownIncarnation, opts CutoverOptions) ([]Survivor, error) {
	return forceStop(ctx, stateDir, knownFromCarry(carry), opts)
}

func forceStop(ctx context.Context, stateDir string, known map[int]cutoverKnown, opts CutoverOptions) ([]Survivor, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, err
	}
	op, err := newCutoverOperation(stateDir, resolveCutoverOptions(ctx, opts, "force-stop"), known)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var denials []error
	for round := 0; round < cutoverMaxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return lastSurvivors(ctx, backend, op), err
		}
		scope, err := censusScope(ctx, backend, op)
		if err == nil && proveHiddenOthers(ctx, backend, scope) {
			scope, err = censusScope(ctx, backend, op)
		}
		if err != nil {
			return scope.survivors, err
		}
		if len(scope.killable) == 0 {
			if len(scope.blocked) == 0 && len(scope.gaps) == 0 {
				return nil, nil
			}
			return scope.survivors, scope.err()
		}
		settling := make([]ProcInfo, 0, len(scope.killable))
		for _, p := range scope.killable {
			if err := ctx.Err(); err != nil {
				return lastSurvivors(ctx, backend, op), err
			}
			denial := terminateOne(ctx, backend, scope, p, round > 0)
			if denial != nil {
				denials = append(denials, denial)
			}
			if !scope.refusedOther(p) {
				settling = append(settling, p)
			}
		}
		waitCutoverSettled(ctx, backend, settling)
	}
	final, err := censusScope(ctx, backend, op)
	if err != nil {
		return final.survivors, err
	}
	if len(final.killable) == 0 && len(final.blocked) == 0 && len(final.gaps) == 0 {
		return nil, nil
	}
	if len(final.killable) == 0 {
		return final.survivors, errors.Join(append([]error{final.err()}, denials...)...)
	}
	return final.survivors, errors.Join(append([]error{ErrSurvivorsRemain}, denials...)...)
}

func lastSurvivors(ctx context.Context, backend CutoverBackend, op *cutoverOperation) []Survivor {
	// Best effort final census for the error return; a failure here adds
	// nothing the caller can act on beyond the cancellation itself.
	scope, _ := censusScope(ctx, backend, op)
	return scope.survivors
}

// terminateOne re-proves p immediately before signalling: a fresh
// Inspect must name the same incarnation (nonempty, equal birth token),
// the same owner, and — for roots — the same OS-verified image/argv
// root proof, on a live process that is not our own ancestry. A process
// that died or whose PID was reused is a no-op (its known tracking is
// dropped); unprovable fresh identity is a denial, never a signal.
// Under ScopeCacheIsolated the fresh identity is attributed again: a
// process now proven to serve another cache root is refused without a
// denial and stays excluded for the rest of the operation. Every
// outcome is audited.
func terminateOne(ctx context.Context, backend CutoverBackend, scope cutoverScopeResult, p ProcInfo, force bool) error {
	why := scope.reasons[p.PID]
	audit := func(q ProcInfo, signal, outcome string) {
		scope.policy.audit.emitAttempt(q, why.reason, why.evidence, signal, outcome)
	}
	fresh, found, err := backend.Inspect(ctx, p.PID)
	if err != nil {
		audit(p, "none", "refused-inspect-failed")
		return fmt.Errorf("wsproctree: re-inspect pid %d before cutover kill: %w", p.PID, err)
	}
	if !found || fresh.Zombie {
		audit(p, "none", "already-gone")
		return nil
	}
	if fresh.PPID == 0 {
		fresh.PPID = p.PPID // the Windows Inspect carries no parent
	}
	if scope.ancestry[fresh.PID] {
		delete(scope.known, fresh.PID)
		audit(fresh, "none", "refused-ancestry")
		return nil
	}
	if p.Birth == "" || fresh.Birth == "" {
		audit(fresh, "none", "refused-birth-unverifiable")
		return fmt.Errorf("wsproctree: pid %d birth is unverifiable at kill time", p.PID)
	}
	if fresh.Birth != p.Birth {
		delete(scope.known, p.PID)
		audit(p, "none", "already-gone")
		return nil // PID reused; this incarnation is gone
	}
	attr := classifyCutoverAttribution(fresh, scope.policy.targetStateDir, scope.bases, scope.policy.records)
	foreign := fresh.UID != "" && fresh.UID != scope.ownUser
	if scope.policy.isolated() && attr.class == attrOther && !foreign {
		scope.refuseOther(fresh, attr)
		return nil
	}
	if fresh.UID == "" || scope.ownUser == "" || foreign {
		delete(scope.known, p.PID)
		audit(fresh, "none", "refused-owner-unproven")
		return fmt.Errorf("wsproctree: pid %d owner is not proven same-user at kill time", p.PID)
	}
	if reason := scope.rootProofLost(p.PID, fresh, attr); reason != "" {
		audit(fresh, "none", "refused-identity-changed")
		return fmt.Errorf("wsproctree: pid %d %s at kill time", p.PID, reason)
	}
	if err := backend.Terminate(ctx, fresh, force); err != nil {
		audit(fresh, cutoverSignalName(force), "terminate-failed")
		return fmt.Errorf("wsproctree: terminate pid %d: %w", p.PID, err)
	}
	audit(fresh, cutoverSignalName(force), "signalled")
	return nil
}

// rootProofLost rechecks the proof that made pid a root and returns
// why it no longer holds, or "". Descendants carry no root proof.
func (s cutoverScopeResult) rootProofLost(pid int, fresh ProcInfo, attr cutoverAttribution) string {
	kind, isRoot := s.rootKinds[pid]
	if !isRoot {
		return ""
	}
	if s.policy.isolated() && !s.policy.isDefaultRoot && s.attrs[pid].class == attrTarget && attr.class != attrTarget {
		return "is no longer attributed to the target cache root"
	}
	now, _ := anyCacheRootKind(fresh)
	switch kind {
	case rootImage:
		if !canonicalFamilyImage(fresh) {
			return "is no longer a canonical ws-mcp image"
		}
	case rootGoHolder:
		if now != rootGoHolder || (s.policy.isolated() && !goHolderArgvMatches(fresh.Cmdline, s.bases)) {
			return "no longer matches the Go holder launch"
		}
	case rootLegacy:
		if now != rootLegacy || (s.policy.isolated() && !legacyHolderMatches(fresh, s.bases)) {
			return "no longer matches the legacy holder argv"
		}
	}
	return ""
}

// waitCutoverSettled polls only the just-signalled PIDs (targeted
// Inspect, never a repeated full-table List) until those incarnations
// are gone (or reused) or the bounded settle window closes. The next
// round re-enumerates regardless; this only avoids signalling a process
// that is already exiting.
func waitCutoverSettled(ctx context.Context, backend CutoverBackend, targets []ProcInfo) {
	want := make(map[int]string, len(targets))
	for _, p := range targets {
		want[p.PID] = p.Birth
	}
	deadline := time.NewTimer(cutoverSettleWait)
	defer deadline.Stop()
	ticker := time.NewTicker(cutoverPollEvery)
	defer ticker.Stop()
	for {
		alive := false
		for pid, birth := range want {
			fresh, found, err := backend.Inspect(ctx, pid)
			if err != nil {
				alive = true
				continue
			}
			if !found || fresh.Zombie {
				continue
			}
			if birth != "" && fresh.Birth != "" && fresh.Birth != birth {
				continue // reused: the signalled incarnation is gone
			}
			alive = true
		}
		if !alive {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
		}
	}
}

type cutoverKnown struct {
	birth string
	depth int
}

// rootKind identifies why a process is an OS-verified cutover root; it
// drives the kill-time recheck in terminateOne. Descendants and
// remembered incarnations have no root kind.
type rootKind int

const (
	rootImage rootKind = iota + 1
	rootGoHolder
	rootLegacy
)

type cutoverScopeResult struct {
	survivors []Survivor // killable + blocked, PID-sorted, deduplicated
	killable  []ProcInfo // proven same-user scope, children-first
	blocked   []ProcInfo // candidates that could not be proven actionable
	gaps      []error
	ownUser   string
	ancestry  map[int]bool
	rootKinds map[int]rootKind
	bases     []string
	known     map[int]cutoverKnown
	attrs     map[int]cutoverAttribution // list-time attribution
	reasons   map[int]cutoverAttribution // why each killable PID is in scope
	policy    cutoverPolicy
}

func (s cutoverScopeResult) err() error {
	if len(s.gaps) == 0 {
		return nil
	}
	return errors.Join(append([]error{ErrIncompleteProof}, s.gaps...)...)
}

// cutoverOperation is the state one exported call keeps across its
// censuses: carried incarnations, processes proven Other, and the audit
// emitter that deduplicates skips.
type cutoverOperation struct {
	known  map[int]cutoverKnown
	policy cutoverPolicy
}

func newCutoverOperation(stateDir string, opts CutoverOptions, known map[int]cutoverKnown) (*cutoverOperation, error) {
	absDir, err := cutoverStateDir(stateDir)
	if err != nil {
		return nil, err
	}
	if known == nil {
		known = map[int]cutoverKnown{}
	}
	isDefaultRoot := false
	if opts.Scope != ScopeGlobalSameUser {
		isDefaultRoot = isDefaultCutoverStateDir(absDir)
	}
	return &cutoverOperation{known: known, policy: cutoverPolicy{
		scope:          opts.Scope,
		targetStateDir: absDir,
		isDefaultRoot:  isDefaultRoot,
		provenOther:    map[int]string{},
		audit:          newCutoverAuditEmitter(opts),
	}}, nil
}

// censusScope enumerates once and computes scope. op.known carries
// PID+birth of every killable process seen in earlier ForceStop rounds
// so reparented descendants stay in scope; it is updated in place.
func censusScope(ctx context.Context, backend CutoverBackend, op *cutoverOperation) (cutoverScopeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return cutoverScopeResult{}, err
	}
	procs, err := backend.List(ctx)
	if err != nil {
		return cutoverScopeResult{}, fmt.Errorf("wsproctree: process census: %w", err)
	}
	if len(procs) > cutoverMaxProcs {
		return cutoverScopeResult{}, fmt.Errorf("%w: process table exceeds %d entries", ErrIncompleteProof, cutoverMaxProcs)
	}
	ownUser, userErr := backend.CurrentUser(ctx)

	policy := op.policy
	bases := cutoverBases(policy.targetStateDir)
	policy.records = newCutoverTargetRecords(policy.targetStateDir, bases, ownUser)
	res := computeCutoverScopePolicy(procs, bases, ownUser, backend.SelfPID(), op.known, loadRelayAncestry(), policy)
	if userErr != nil {
		res.gaps = append(res.gaps, fmt.Errorf("current user: %w", userErr))
	}
	if len(res.gaps) > 0 {
		return res, res.err()
	}
	return res, nil
}

func cutoverStateDir(stateDir string) (string, error) {
	if strings.TrimSpace(stateDir) == "" {
		return "", errors.New("wsproctree: cutover census requires a state directory")
	}
	return absCutoverPath(stateDir)
}
