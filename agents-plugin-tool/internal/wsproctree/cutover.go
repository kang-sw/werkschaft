// Cutover process census and force stop for the consented dashboard
// upgrade path: enumerate every same-user ws-mcp / ws-mcp-dashboard /
// holder process tree and, on request, terminate it with fresh identity
// proof per process. Consent and minor-version gating are the caller's
// job; this file only enumerates and terminates what it can prove is in
// scope. Roots are proven from OS-reported identity only (canonical
// executable basename, Go holder launch argv, strict legacy Python
// holder argv); holder record files are never authority and their
// corruption never blocks the census. A process proven to belong to a
// different user is excluded outright: it is never signalled and never
// blocks cleanup of owned processes. Unprovable same-user candidates
// (unknown owner or birth, truncated image name without a canonical
// basename, incomplete self-ancestry chain) are reported named with
// ErrIncompleteProof instead of a silent zero.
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
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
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

// Census returns the same-user survivors of a consented cutover in
// stateDir: every process whose canonical executable basename is a
// ws-mcp / ws-mcp-dashboard binary (including the content-addressed
// staged builds), every Go holder and every strict-grammar legacy
// Python holder proven from OS argv, and every descendant of those
// roots, matched again in later enumerations by PID+birth so a
// reparented descendant never falls out of scope. Self and launcher
// ancestry are always excluded, and when the self-ancestry chain is
// absent or incomplete nothing is reportable as killable. Processes
// proven to belong to a different user are excluded entirely.
// Census is read-only and never reads holder record files.
func Census(ctx context.Context, stateDir string) ([]Survivor, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, err
	}
	scope, err := censusScope(ctx, backend, stateDir, nil)
	if err != nil {
		return scope.survivors, err
	}
	return scope.survivors, nil
}

// ForceStop terminates every Census survivor children-first with fresh
// incarnation proof immediately before each signal, re-enumerating
// between bounded rounds (including previously seen descendants that
// have been reparented) until a fresh enumeration proves zero in-scope
// survivors. It returns nil survivors on verified zero; foreign-owned
// processes never block that zero and are never signalled. On denial,
// incomplete proof, context cancellation, or exhausted rounds it
// returns the survivors still believed alive together with the error;
// it never reports success over a gap.
func ForceStop(ctx context.Context, stateDir string) ([]Survivor, error) {
	return forceStop(ctx, stateDir, nil)
}

// ForceStopWithKnown is ForceStop that additionally carries
// incarnations proven before this call (see CaptureStalledStarters):
// a descendant seen under a since-discharged stalled starter stays
// in scope by PID+birth even after reparenting, while every carried
// identity is still re-proven (owner, birth, ancestry) against each
// fresh census inside the rounds. Carrying never widens scope beyond
// those exact incarnations.
func ForceStopWithKnown(ctx context.Context, stateDir string, carry []KnownIncarnation) ([]Survivor, error) {
	return forceStop(ctx, stateDir, knownFromCarry(carry))
}

func forceStop(ctx context.Context, stateDir string, known map[int]cutoverKnown) ([]Survivor, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, err
	}
	if _, err := cutoverStateDir(stateDir); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if known == nil {
		known = map[int]cutoverKnown{}
	}
	var denials []error
	for round := 0; round < cutoverMaxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return lastSurvivors(ctx, backend, stateDir, known), err
		}
		scope, err := censusScope(ctx, backend, stateDir, known)
		if err != nil {
			return scope.survivors, err
		}
		if len(scope.killable) == 0 {
			if len(scope.blocked) == 0 && len(scope.gaps) == 0 {
				return nil, nil
			}
			return scope.survivors, scope.err()
		}
		for _, p := range scope.killable {
			if err := ctx.Err(); err != nil {
				return lastSurvivors(ctx, backend, stateDir, known), err
			}
			denial := terminateOne(ctx, backend, scope, p, round > 0)
			if denial != nil {
				denials = append(denials, denial)
			}
		}
		waitCutoverSettled(ctx, backend, scope.killable)
	}
	final, err := censusScope(ctx, backend, stateDir, known)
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

func lastSurvivors(ctx context.Context, backend CutoverBackend, stateDir string, known map[int]cutoverKnown) []Survivor {
	// Best effort final census for the error return; a failure here adds
	// nothing the caller can act on beyond the cancellation itself.
	scope, err := censusScope(ctx, backend, stateDir, known)
	if err != nil {
		return scope.survivors
	}
	return scope.survivors
}

// terminateOne re-proves p immediately before signalling: a fresh
// Inspect must name the same incarnation (nonempty, equal birth token),
// the same owner, and — for roots — the same OS-verified image/argv
// root proof, on a live process that is not our own ancestry. A process
// that died or whose PID was reused is a no-op (its known tracking is
// dropped); unprovable fresh identity is a denial, never a signal.
func terminateOne(ctx context.Context, backend CutoverBackend, scope cutoverScopeResult, p ProcInfo, force bool) error {
	fresh, found, err := backend.Inspect(ctx, p.PID)
	if err != nil {
		return fmt.Errorf("wsproctree: re-inspect pid %d before cutover kill: %w", p.PID, err)
	}
	if !found || fresh.Zombie {
		return nil
	}
	if scope.ancestry[fresh.PID] {
		delete(scope.known, fresh.PID)
		return nil
	}
	if p.Birth == "" || fresh.Birth == "" {
		return fmt.Errorf("wsproctree: pid %d birth is unverifiable at kill time", p.PID)
	}
	if fresh.Birth != p.Birth {
		delete(scope.known, p.PID)
		return nil // PID reused; this incarnation is gone
	}
	if fresh.UID == "" || scope.ownUser == "" || fresh.UID != scope.ownUser {
		delete(scope.known, p.PID)
		return fmt.Errorf("wsproctree: pid %d owner is not proven same-user at kill time", p.PID)
	}
	switch scope.rootKinds[p.PID] {
	case rootImage:
		if !canonicalFamilyImage(fresh) {
			return fmt.Errorf("wsproctree: pid %d is no longer a canonical ws-mcp image at kill time", p.PID)
		}
	case rootGoHolder:
		if !canonicalFamilyImage(fresh) || !goHolderArgvMatches(fresh.Cmdline, scope.bases) {
			return fmt.Errorf("wsproctree: pid %d no longer matches the Go holder launch at kill time", p.PID)
		}
	case rootLegacy:
		if !legacyHolderMatches(fresh, scope.bases) {
			return fmt.Errorf("wsproctree: pid %d no longer matches the legacy holder argv at kill time", p.PID)
		}
	}
	if err := backend.Terminate(ctx, fresh, force); err != nil {
		return fmt.Errorf("wsproctree: terminate pid %d: %w", p.PID, err)
	}
	return nil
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
}

func (s cutoverScopeResult) err() error {
	if len(s.gaps) == 0 {
		return nil
	}
	return errors.Join(append([]error{ErrIncompleteProof}, s.gaps...)...)
}

// censusScope enumerates once and computes scope. known carries
// PID+birth of every killable process seen in earlier ForceStop rounds
// so reparented descendants stay in scope; it is updated in place.
func censusScope(ctx context.Context, backend CutoverBackend, stateDir string, known map[int]cutoverKnown) (cutoverScopeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return cutoverScopeResult{}, err
	}
	absDir, err := cutoverStateDir(stateDir)
	if err != nil {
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

	res := computeCutoverScope(procs, cutoverBases(absDir), ownUser, backend.SelfPID(), known)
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
	return filepath.Abs(stateDir)
}

// computeCutoverScope is the pure scoping core: OS-verified roots
// (canonical family image, Go holder launch argv, strict legacy Python
// holder argv), closed under descendants with valid parent links and
// under previously known (reparented) incarnations, minus
// self/ancestry, partitioned into killable (proven same-user with
// nonempty birth) and blocked (candidate proof failed). Processes
// proven foreign-owned are excluded entirely — never killed, never
// blocking — while traversal still passes through them to owned
// descendants of an owned root. ownUser == "" blocks every candidate.
func computeCutoverScope(procs []ProcInfo, bases []string, ownUser string, selfPID int, known map[int]cutoverKnown) cutoverScopeResult {
	if known == nil {
		known = map[int]cutoverKnown{}
	}
	storedDepth := make(map[int]int, len(known))
	for pid, k := range known {
		storedDepth[pid] = k.depth
	}
	byPID := make(map[int]ProcInfo, len(procs))
	children := map[int][]int{}
	for _, p := range procs {
		if p.PID <= 0 {
			continue
		}
		if _, dup := byPID[p.PID]; dup {
			continue
		}
		byPID[p.PID] = p
		if p.PPID != p.PID {
			children[p.PPID] = append(children[p.PPID], p.PID)
		}
	}
	ancestry, ancestryComplete := cutoverAncestry(byPID, selfPID)
	foreign := func(p ProcInfo) bool {
		return ownUser != "" && p.UID != "" && p.UID != ownUser
	}

	blockedReason := map[int]string{}
	addBlocked := func(p ProcInfo, reason string) {
		if _, ok := blockedReason[p.PID]; !ok {
			blockedReason[p.PID] = reason
		}
	}
	kinds := map[int]rootKind{}
	inScope := map[int]bool{}
	seen := map[int]bool{}
	for _, p := range procs {
		if p.PID <= 0 || p.Zombie || ancestry[p.PID] || seen[p.PID] {
			continue
		}
		seen[p.PID] = true
		kind, isRoot := osRootKind(p, bases)
		truncated := !isRoot && isTruncatedCutoverImageName(p.Image)
		ambiguous := !isRoot && isUnverifiedTruncatedCandidate(p)
		// A Python image whose command line could not be read is a
		// plausible legacy-holder candidate that cannot be proven
		// excluded: report it blocked (never killable) instead of
		// silently dropping it to a zero-survivor claim. The hint is
		// set only by production backends; a merely unknown command
		// line on an otherwise readable row stays an exclusion.
		deniedHint := !isRoot && p.CmdlineAccessDenied && osPythonImage(p)
		if !isRoot && !truncated && !ambiguous && !deniedHint {
			continue
		}
		if foreign(p) {
			delete(known, p.PID)
			continue // excluded outright; never a survivor, never a gap
		}
		switch {
		case !ancestryComplete:
			addBlocked(p, "self ancestry chain is absent or incomplete")
		case ownUser == "":
			addBlocked(p, "current user unknown; same-user proof unavailable")
		case p.UID == "":
			addBlocked(p, "candidate owner is unverifiable")
		case p.Birth == "":
			addBlocked(p, "candidate birth is unverifiable")
		case truncated:
			addBlocked(p, "truncated image name without a canonical executable basename")
		case ambiguous:
			addBlocked(p, "truncated image name without a verified executable path")
		case deniedHint:
			addBlocked(p, "python candidate command line is unverifiable (access denied)")
		default:
			inScope[p.PID] = true
			kinds[p.PID] = kind
		}
	}

	// Remembered incarnations from earlier rounds: resurrect at their
	// stored depth with ownership and birth re-proven against this
	// snapshot. Stale entries (absent, reused, foreign, unverifiable)
	// are dropped, never tracked forward.
	for pid, k := range known {
		p, ok := byPID[pid]
		if !ok || p.Zombie || ancestry[pid] {
			delete(known, pid)
			continue
		}
		if _, blocked := blockedReason[pid]; blocked {
			delete(known, pid)
			continue
		}
		switch {
		case p.Birth == "" || k.birth == "" || p.Birth != k.birth:
			delete(known, pid) // reused or unprovable incarnation
		case foreign(p):
			delete(known, pid)
		case !ancestryComplete:
			addBlocked(p, "self ancestry chain is absent or incomplete")
			delete(known, pid)
		case ownUser == "" || p.UID == "":
			addBlocked(p, "known descendant owner is unverifiable")
			delete(known, pid)
		default:
			inScope[pid] = true
		}
	}

	// Closure over descendants. Traversal passes through foreign-owned
	// nodes (excluded, but owned descendants of an owned root behind
	// them stay killable) and through blocked nodes (their descendants
	// are blocked too, unless independently in scope). A parent link
	// is only valid when the parent was born before the child, so a
	// recycled parent PID never adopts an unrelated process.
	type frame struct {
		pid     int
		blocked bool // subtree rooted here is unverifiable
	}
	queue := make([]frame, 0, len(inScope)+len(blockedReason))
	visited := map[int]bool{}
	for pid := range inScope {
		queue = append(queue, frame{pid: pid})
		visited[pid] = true
	}
	for pid := range blockedReason {
		if !visited[pid] {
			queue = append(queue, frame{pid: pid, blocked: true})
			visited[pid] = true
		}
	}
	for i := 0; i < len(queue); i++ {
		u := queue[i]
		parent := byPID[u.pid]
		for _, kid := range children[u.pid] {
			if ancestry[kid] || visited[kid] {
				continue
			}
			child, ok := byPID[kid]
			if !ok || child.Zombie {
				continue
			}
			if !parentBornBeforeChild(parent, child) {
				continue
			}
			visited[kid] = true
			switch {
			case inScope[kid]:
				queue = append(queue, frame{pid: kid})
			case u.blocked:
				addBlocked(child, "descendant of an unverifiable candidate")
				queue = append(queue, frame{pid: kid, blocked: true})
			case foreign(child):
				delete(known, kid)
				queue = append(queue, frame{pid: kid}) // through-node only
			case !ancestryComplete:
				addBlocked(child, "self ancestry chain is absent or incomplete")
				queue = append(queue, frame{pid: kid, blocked: true})
			case ownUser == "":
				addBlocked(child, "descendant owner is unverifiable")
				queue = append(queue, frame{pid: kid, blocked: true})
			case child.UID == "":
				addBlocked(child, "descendant owner is unverifiable")
				queue = append(queue, frame{pid: kid, blocked: true})
			case child.Birth == "":
				addBlocked(child, "descendant birth is unverifiable")
				queue = append(queue, frame{pid: kid, blocked: true})
			default:
				inScope[kid] = true
				queue = append(queue, frame{pid: kid})
			}
		}
	}

	depthOf := func(pid int) int {
		// Depth is the step count of the highest in-scope ancestor
		// (counting through foreign through-nodes), so a nested named
		// root keeps its descendant depth instead of flattening to 0.
		steps, depth, found := 0, 0, false
		seen := map[int]bool{pid: true}
		for cur := pid; ; {
			ppid := byPID[cur].PPID
			par, ok := byPID[ppid]
			if !ok || ppid == cur || seen[ppid] || !parentBornBeforeChild(par, byPID[cur]) {
				break
			}
			steps++
			if inScope[ppid] {
				depth, found = steps, true
			}
			seen[ppid] = true
			cur = ppid
		}
		if found {
			return depth
		}
		if _, isRoot := kinds[pid]; isRoot {
			return 0
		}
		if d, ok := storedDepth[pid]; ok {
			return d
		}
		return steps
	}

	var killable, blocked []ProcInfo
	for pid := range inScope {
		killable = append(killable, byPID[pid])
	}
	var gaps []error
	if ownUser == "" {
		gaps = append(gaps, errors.New("current user is unknown"))
	}
	for pid, reason := range blockedReason {
		if inScope[pid] {
			delete(blockedReason, pid)
			continue
		}
		blocked = append(blocked, byPID[pid])
		gaps = append(gaps, fmt.Errorf("pid %d (%s): %s", pid, survivorImage(byPID[pid]), reason))
	}
	depth := map[int]int{}
	for _, p := range killable {
		depth[p.PID] = depthOf(p.PID)
	}
	// Children first: deepest depth first, PID as a stable tiebreak.
	sort.Slice(killable, func(i, j int) bool {
		if depth[killable[i].PID] != depth[killable[j].PID] {
			return depth[killable[i].PID] > depth[killable[j].PID]
		}
		return killable[i].PID < killable[j].PID
	})
	sort.Slice(blocked, func(i, j int) bool { return blocked[i].PID < blocked[j].PID })
	for _, p := range killable {
		known[p.PID] = cutoverKnown{birth: p.Birth, depth: depth[p.PID]}
	}
	survivors := make([]Survivor, 0, len(killable)+len(blocked))
	for _, p := range append(append([]ProcInfo(nil), killable...), blocked...) {
		survivors = append(survivors, Survivor{PID: p.PID, Image: survivorImage(p)})
	}
	sort.Slice(survivors, func(i, j int) bool { return survivors[i].PID < survivors[j].PID })
	return cutoverScopeResult{
		survivors: survivors,
		killable:  killable,
		blocked:   blocked,
		gaps:      gaps,
		ownUser:   ownUser,
		ancestry:  ancestry,
		rootKinds: kinds,
		bases:     bases,
		known:     known,
	}
}

// osRootKind classifies an OS-verified root: a canonical family image,
// a Go holder launch (family basename plus holder/serve argv), or a
// strict-grammar legacy Python holder. A truncated-only image name is
// not a root (see isTruncatedCutoverImageName).
func osRootKind(p ProcInfo, bases []string) (rootKind, bool) {
	if canonicalFamilyImage(p) {
		if p.CmdlineKnown && goHolderArgvMatches(p.Cmdline, bases) {
			return rootGoHolder, true
		}
		return rootImage, true
	}
	// A command line alone never nominates a root: argv0 claiming a
	// family or holder shape is not a substitute for the OS-reported
	// executable identity. Only the strict legacy Python grammar
	// below may nominate a non-family image, and it additionally
	// requires a Python OS image (see legacyHolderMatches).
	if legacyHolderMatches(p, bases) {
		return rootLegacy, true
	}
	return 0, false
}

func survivorImage(p ProcInfo) string {
	if p.ImagePath != "" {
		if base := filepath.Base(p.ImagePath); base != "" && base != "." {
			return base
		}
	}
	if p.Image != "" {
		return p.Image
	}
	return "unknown"
}

// cutoverAncestry is selfPID plus every ancestor reachable through the
// snapshot's parent links. complete reports whether the chain was
// walked all the way to a parentless process present in the table; an
// absent self, a missing link, or a cycle is incomplete, and callers
// must not kill anything on incomplete ancestry (a stale or recycled
// PID in a broken chain could silently mislabel launcher ancestry).
//
// On Windows (cutoverExitedParentOK) a complete Toolhelp snapshot
// additionally proves a missing ancestor exited and a parent born
// after its child is a recycled, unrelated PID: Toolhelp parent IDs
// routinely name already-exited creators (explorer.exe, userinit,
// ...) that will never reappear, so requiring the chain to reach
// PID 0 there would block every kill. In that mode the walk excludes
// every reachable live ancestor and stops, complete, at the first
// proven-exited or proven-recycled link. Self absent and cycles stay
// incomplete in both modes.
func cutoverAncestry(byPID map[int]ProcInfo, selfPID int) (map[int]bool, bool) {
	return cutoverAncestryMode(byPID, selfPID, cutoverExitedParentOK)
}

func cutoverAncestryMode(byPID map[int]ProcInfo, selfPID int, exitedParentOK bool) (map[int]bool, bool) {
	out := map[int]bool{}
	if selfPID <= 0 {
		return out, false
	}
	for pid := selfPID; ; {
		if out[pid] {
			out[selfPID] = true
			return out, false // cycle: chain never reaches a root
		}
		p, ok := byPID[pid]
		out[pid] = true
		if !ok {
			if exitedParentOK && pid != selfPID {
				return out, true // proven-exited creator on a complete snapshot
			}
			return out, false // self or an ancestor absent from the table
		}
		if p.PPID <= 0 || p.PPID == pid {
			return out, true
		}
		if exitedParentOK {
			if par, pok := byPID[p.PPID]; pok && parentProvenAfterChild(par, p) {
				// Recycled parent PID: the link names an unrelated
				// later process, not an ancestor. Normalize it away
				// (neither excluded as ancestry nor a proof gap).
				return out, true
			}
		}
		pid = p.PPID
	}
}

// parentProvenAfterChild reports whether both birth proofs are
// comparable and prove the parent incarnation was born strictly
// after the child, so the parent link cannot be the child's creator.
func parentProvenAfterChild(parent, child ProcInfo) bool {
	if !parent.BirthTime.IsZero() && !child.BirthTime.IsZero() {
		return parent.BirthTime.After(child.BirthTime)
	}
	pt, perr := strconv.ParseInt(parent.Birth, 10, 64)
	ct, cerr := strconv.ParseInt(child.Birth, 10, 64)
	if perr == nil && cerr == nil {
		return pt > ct
	}
	return false
}

// parentBornBeforeChild proves a snapshot parent link cannot be a
// recycled parent PID: the parent incarnation must have been born no
// later than the child. Comparable birth times win; otherwise both
// birth tokens must parse as integers on the same clock (Windows
// FILETIME ticks, Linux start ticks). Incomparable pairs never
// validate a link.
func parentBornBeforeChild(parent, child ProcInfo) bool {
	if !parent.BirthTime.IsZero() && !child.BirthTime.IsZero() {
		return !parent.BirthTime.After(child.BirthTime)
	}
	pt, perr := strconv.ParseInt(parent.Birth, 10, 64)
	ct, cerr := strconv.ParseInt(child.Birth, 10, 64)
	if perr == nil && cerr == nil {
		return pt <= ct
	}
	return false
}

var (
	// stagedHashedDashboard matches the content-addressed staged
	// dashboard build names: ws-mcp-dashboard-<16 lower hex>, optionally
	// with the .exe suffix or the extra .<variant>-<12 hex> suffix the
	// staging code can append.
	stagedHashedDashboard = regexp.MustCompile(`^ws-mcp-dashboard-[0-9a-f]{16}(\.[0-9a-z-]+-[0-9a-f]{12})?$`)
	stagedHashedStarter   = regexp.MustCompile(`^ws-mcp-[0-9a-f]{16}$`)
)

// matchCutoverImageName reports whether an executable base name is
// canonically one of the cutover families: ws-mcp, ws-mcp-dashboard, or
// their staged hashed builds. Matching is case-insensitive and strips
// a trailing .exe. The truncated 15-byte comm form never matches here:
// it is platform truncation uncertainty, not a canonical basename.
func matchCutoverImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	if name == "" || name == "." {
		return false
	}
	name = strings.TrimSuffix(name, ".exe")
	switch name {
	case "ws-mcp", "ws-mcp-dashboard":
		return true
	}
	return stagedHashedDashboard.MatchString(name) || stagedHashedStarter.MatchString(name)
}

// canonicalFamilyImage reports whether p's OS-reported executable
// identity is a canonical cutover family name. A full image path,
// when the backend could read one, is the actual executable identity
// and wins over a possibly truncated comm-style image name: a
// truncated "ws-mcp-dashboard" prefix must not kill a
// "ws-mcp-dashboard-extra" executable whose real path is known.
func canonicalFamilyImage(p ProcInfo) bool {
	if p.ImageTruncatedUnverified && p.ImagePath == "" {
		return false
	}
	if p.ImagePath != "" {
		return matchCutoverImageName(filepath.Base(p.ImagePath))
	}
	return matchCutoverImageName(p.Image)
}

// isUnverifiedTruncatedCandidate reports whether p carries the
// non-authorizing ImageTruncatedUnverified flag with no verified
// executable path, on a ws-mcp-family-shaped image. Such a row can
// never be proven to be the canonical name (a Darwin 16-byte comm
// reading "ws-mcp-dashboard" may be a truncation of a longer
// lookalike), so the core blocks it rather than killing or silently
// excluding it. Rows without the flag are unaffected.
func isUnverifiedTruncatedCandidate(p ProcInfo) bool {
	if !p.ImageTruncatedUnverified || p.ImagePath != "" {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(filepath.Base(p.Image)))
	name = strings.TrimSuffix(name, ".exe")
	return strings.HasPrefix(name, "ws-mcp")
}

// osPythonImage reports whether the OS-reported executable identity
// (image name or full image path basename) is a Python interpreter.
// Identity claimed only inside a command line never counts here.
func osPythonImage(p ProcInfo) bool {
	return isPythonImageName(p.Image) || isPythonImageName(filepath.Base(p.ImagePath))
}

// isTruncatedCutoverImageName reports the 15-byte Linux comm truncation
// of every dashboard-family name. Such a row is only a candidate: it
// becomes killable solely when a canonical basename accompanies it
// (image path or argv0), which canonicalFamilyImage/osRootKind check.
func isTruncatedCutoverImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	name = strings.TrimSuffix(name, ".exe")
	return name == "ws-mcp-dashboar"
}

var pythonImagePattern = regexp.MustCompile(`^pythonw?(\d+(\.\d+)*)?$`)

// isPythonImageName reports whether an executable base name belongs to
// a Python interpreter (python, python3.11, pythonw, py, ...). It only
// gates argv verification; a python image alone is never in scope.
func isPythonImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	name = strings.TrimSuffix(name, ".exe")
	if name == "py" {
		return true
	}
	return pythonImagePattern.MatchString(name)
}

// windowsFiletimeBirthTime converts Windows FILETIME ticks (100ns
// units since 1601-01-01) to a Unix time. The FILETIME epoch precedes
// the Unix epoch by 11644473600 seconds.
func windowsFiletimeBirthTime(ticks int64) time.Time {
	const filetimeUnixEpochOffset100ns = 116444736000000000
	return time.Unix(0, (ticks-filetimeUnixEpochOffset100ns)*100).UTC()
}

// parseWindowsCommandLine splits a Windows command-line string with
// CommandLineToArgvW quoting rules: whitespace separates outside
// quotes, a quote toggles quoted state, and backslashes before a quote
// are halved (an odd trailing run quotes the quote literally).
func parseWindowsCommandLine(s string) []string {
	var out []string
	var cur strings.Builder
	inQuotes := false
	hasArg := false
	runes := []rune(s)
	for i := 0; i < len(runes); {
		c := runes[i]
		switch {
		case c == '\\':
			j := i
			for j < len(runes) && runes[j] == '\\' {
				j++
			}
			n := j - i
			if j < len(runes) && runes[j] == '"' {
				cur.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					cur.WriteRune('"')
				} else {
					inQuotes = !inQuotes
				}
				hasArg = true
				i = j + 1
			} else {
				cur.WriteString(strings.Repeat(`\`, n))
				hasArg = true
				i = j
			}
		case c == '"':
			inQuotes = !inQuotes
			hasArg = true
			i++
		case (c == ' ' || c == '\t') && !inQuotes:
			if hasArg {
				out = append(out, cur.String())
				cur.Reset()
				hasArg = false
			}
			i++
		default:
			cur.WriteRune(c)
			hasArg = true
			i++
		}
	}
	if hasArg {
		out = append(out, cur.String())
	}
	return out
}

// decodeWindowsCommandLineInformation extracts the command-line
// string from a ProcessCommandLineInformation result buffer. The
// kernel returns an inline copy (never a pointer into the target
// process): either a UNICODE_STRING header (Length/MaximumLength as
// u16, Buffer pointer at offset 8 naming the inline string inside
// this very allocation, string at offset 16 on 64-bit), the same
// header with the string overwriting the Buffer field at offset 8,
// or a MaximumLength/Length pair of u32 with the string at offset 8.
// Only forms that validate against the returned length are accepted;
// a Buffer value is trusted only when it points inside this
// allocation (base is its address), never into another process.
func decodeWindowsCommandLineInformation(buf []byte, retLen uint32, base uintptr) (string, error) {
	n := len(buf)
	if retLen != 0 {
		if int(retLen) > n {
			return "", errors.New("windows command line information length exceeds buffer")
		}
		n = int(retLen)
	}
	if n < 8 {
		return "", errors.New("windows command line information is truncated")
	}
	buf = buf[:n]
	const maxCommandLineBytes = 1 << 20
	decodeAt := func(off int, length int) (string, error) {
		if length <= 0 || length > maxCommandLineBytes || length%2 != 0 || off < 0 || off+length > n {
			return "", errors.New("windows command line information has an invalid length")
		}
		u16 := make([]uint16, length/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(buf[off+2*i:])
		}
		return string(utf16.Decode(u16)), nil
	}
	// UNICODE_STRING form, Buffer pointing at the inline string.
	length16 := int(binary.LittleEndian.Uint16(buf[0:2]))
	max16 := int(binary.LittleEndian.Uint16(buf[2:4]))
	if length16 > 0 && length16 <= max16 && n >= 16 {
		bufferPtr := uintptr(binary.LittleEndian.Uint64(buf[8:16]))
		if base != 0 && bufferPtr >= base && bufferPtr < base+uintptr(n) {
			off := int(bufferPtr - base)
			if off == 8 || off == 16 {
				if s, err := decodeAt(off, length16); err == nil {
					return s, nil
				}
			}
		}
	}
	// UNICODE_STRING form with the inline string overwriting the
	// Buffer field: Length must account for every returned byte past
	// the 8-byte header prefix it shares with the u32-pair form.
	// Checked before the u32-pair form: a u32 MaximumLength below
	// 64 KiB would read back as a zero u16 MaximumLength here, so the
	// exact-fit test cannot steal a genuine u32-pair buffer.
	if length16 > 0 && length16 <= max16 && 8+length16 == n {
		if s, err := decodeAt(8, length16); err == nil {
			return s, nil
		}
	}
	// MaximumLength/Length u32 pair form, string at offset 8.
	if max32, len32 := binary.LittleEndian.Uint32(buf[0:4]), binary.LittleEndian.Uint32(buf[4:8]); len32 > 0 && len32 <= max32 && len32 <= maxCommandLineBytes {
		if s, err := decodeAt(8, int(len32)); err == nil {
			return s, nil
		}
	}
	return "", errors.New("windows command line information layout is unrecognized")
}

// parseProcCmdlineBytes splits a NUL-separated /proc cmdline.
func parseProcCmdlineBytes(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	parts := strings.Split(string(b), "\x00")
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}
