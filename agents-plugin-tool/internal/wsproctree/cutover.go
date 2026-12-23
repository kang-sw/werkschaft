// Cutover process census and force stop for the consented dashboard
// upgrade path: enumerate every same-user ws-mcp / ws-mcp-dashboard /
// holder process tree and, on request, terminate it with fresh identity
// proof per process. Consent and minor-version gating are the caller's
// job; this file only enumerates and terminates what it can prove is in
// scope, and refuses (with the survivors named) whenever proof is
// incomplete. Nothing here silently skips a gap.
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
	"regexp"
	"sort"
	"strconv"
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
	// same-user, argv-verified, or otherwise in scope, so a zero-survivor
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

// InstallProductionCutoverBackend explicitly installs the platform
// backend. The dedicated cutover helper binary calls it before
// Census/ForceStop. Never call it from a test.
func InstallProductionCutoverBackend() {
	installCutoverBackend(newProductionCutoverBackend())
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
// -test.* flags. Production binaries (installed names, the cutover
// helper) match neither, and no production code may import testing to
// ask. A false positive only ever refuses work, never grants it.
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
	// cutoverBirthTolerance mirrors the holder guarded-kill tolerance
	// for wall-clock start comparisons.
	cutoverBirthTolerance = 2 * time.Second
)

// Census returns the same-user survivors of a consented cutover in
// stateDir: every process whose image is a ws-mcp / ws-mcp-dashboard
// binary (including the content-addressed staged dashboard builds),
// every record-verified Go or legacy Python holder, and every
// descendant of those roots, matched again in later enumerations by
// PID+birth so a reparented descendant never falls out of scope.
// Self and launcher ancestry are always excluded. Census is read-only.
// When proof is incomplete (an unreadable seed, a candidate whose owner
// or argv cannot be verified, a different-user candidate), Census
// returns the survivors it could name together with an
// ErrIncompleteProof error instead of a silent zero.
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
// survivors. It returns nil survivors on verified zero. On denial,
// incomplete proof, context cancellation, or exhausted rounds it
// returns the survivors still believed alive together with the error;
// it never reports success over a gap.
func ForceStop(ctx context.Context, stateDir string) ([]Survivor, error) {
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
	known := map[int]cutoverKnown{}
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
// Inspect must still name the same incarnation (birth), the same owner,
// and a live process that is not our own ancestry. A process that died
// or whose PID was reused is a no-op here; the next enumeration
// re-scopes whatever now owns the PID.
func terminateOne(ctx context.Context, backend CutoverBackend, scope cutoverScopeResult, p ProcInfo, force bool) error {
	fresh, found, err := backend.Inspect(ctx, p.PID)
	if err != nil {
		return fmt.Errorf("wsproctree: re-inspect pid %d before cutover kill: %w", p.PID, err)
	}
	if !found || fresh.Zombie {
		return nil
	}
	if scope.ancestry[fresh.PID] {
		return nil
	}
	if p.Birth != "" && fresh.Birth != "" && fresh.Birth != p.Birth {
		return nil // PID reused; this incarnation is gone
	}
	if fresh.UID == "" || scope.ownUser == "" || fresh.UID != scope.ownUser {
		return fmt.Errorf("wsproctree: pid %d owner is not proven same-user at kill time", p.PID)
	}
	if err := backend.Terminate(ctx, fresh, force); err != nil {
		return fmt.Errorf("wsproctree: terminate pid %d: %w", p.PID, err)
	}
	return nil
}

// waitCutoverSettled polls until the just-signalled incarnations are
// gone (or reused) or the bounded settle window closes. The next round
// re-enumerates regardless; this only avoids signalling a process that
// is already exiting.
func waitCutoverSettled(ctx context.Context, backend CutoverBackend, targets []ProcInfo) {
	want := make(map[int]string, len(targets))
	for _, p := range targets {
		want[p.PID] = p.Birth
	}
	deadline := time.NewTimer(cutoverSettleWait)
	defer deadline.Stop()
	for {
		procs, err := backend.List(ctx)
		if err == nil {
			alive := false
			for _, p := range procs {
				if birth, ok := want[p.PID]; ok && !p.Zombie && (birth == "" || p.Birth == "" || p.Birth == birth) {
					alive = true
					break
				}
			}
			if !alive {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-time.After(cutoverPollEvery):
		}
	}
}

type cutoverKnown struct {
	birth string
	depth int
}

type cutoverScopeResult struct {
	survivors []Survivor // killable + blocked, PID-sorted, deduplicated
	killable  []ProcInfo // proven same-user scope, children-first
	blocked   []ProcInfo // candidates that could not be proven actionable
	gaps      []error
	ownUser   string
	ancestry  map[int]bool
}

func (s cutoverScopeResult) err() error {
	if len(s.gaps) == 0 {
		return nil
	}
	return errors.Join(append([]error{ErrIncompleteProof}, s.gaps...)...)
}

// censusScope enumerates once and computes scope. known carries
// PID+birth of every process seen in earlier ForceStop rounds so
// reparented descendants stay in scope; it is updated in place.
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
	seeds, seedErr := readCutoverSeeds(absDir)
	ownUser, userErr := backend.CurrentUser(ctx)

	procs = enrichCutoverSeedProcs(ctx, backend, procs, seeds)
	res := computeCutoverScope(procs, seeds, ownUser, backend.SelfPID(), known)
	if userErr != nil {
		res.gaps = append(res.gaps, fmt.Errorf("current user: %w", userErr))
	}
	if seedErr != nil {
		res.gaps = append(res.gaps, seedErr)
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

// enrichCutoverSeedProcs fills command lines (and any missing identity
// fields) for record-seeded PIDs via Inspect, since List only reads
// command lines for python-named processes.
func enrichCutoverSeedProcs(ctx context.Context, backend CutoverBackend, procs []ProcInfo, seeds []cutoverSeed) []ProcInfo {
	byPID := make(map[int]int, len(procs))
	for i := range procs {
		byPID[procs[i].PID] = i
	}
	for _, seed := range seeds {
		i, ok := byPID[seed.pid]
		if !ok {
			continue
		}
		if procs[i].CmdlineKnown && procs[i].Birth != "" && procs[i].UID != "" {
			continue
		}
		fresh, found, err := backend.Inspect(ctx, seed.pid)
		if err != nil || !found {
			continue // computeCutoverScope records the gap from List data
		}
		if fresh.CmdlineKnown {
			procs[i].Cmdline = fresh.Cmdline
			procs[i].CmdlineKnown = true
		}
		if procs[i].Birth == "" {
			procs[i].Birth = fresh.Birth
			procs[i].BirthTime = fresh.BirthTime
		}
		if procs[i].UID == "" {
			procs[i].UID = fresh.UID
		}
		if procs[i].ImagePath == "" {
			procs[i].ImagePath = fresh.ImagePath
		}
	}
	return procs
}

// computeCutoverScope is the pure scoping core: image-name roots plus
// record-verified holder roots, closed under descendants and under
// previously known (reparented) descendants, minus self/ancestry,
// partitioned into killable (proven same-user) and blocked (candidate
// proof failed). ownUser == "" blocks every candidate with a gap.
func computeCutoverScope(procs []ProcInfo, seeds []cutoverSeed, ownUser string, selfPID int, known map[int]cutoverKnown) cutoverScopeResult {
	if known == nil {
		known = map[int]cutoverKnown{}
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
	ancestry := cutoverAncestry(byPID, selfPID)

	seedByPID := make(map[int][]cutoverSeed)
	for _, s := range seeds {
		seedByPID[s.pid] = append(seedByPID[s.pid], s)
	}

	var roots []int
	var gaps []error
	blockedReason := map[int]string{}
	addBlocked := func(p ProcInfo, reason string) {
		if _, ok := blockedReason[p.PID]; !ok {
			blockedReason[p.PID] = reason
		}
	}
	for _, p := range procs {
		if p.PID <= 0 || p.Zombie || ancestry[p.PID] {
			continue
		}
		nameMatch := matchCutoverImageName(p.Image) || matchCutoverImageName(filepath.Base(p.ImagePath))
		_, knownBefore := known[p.PID]
		knownMatch := knownBefore && p.Birth != "" && known[p.PID].birth == p.Birth
		seedMatch, seedGap := cutoverSeedMatch(p, seedByPID[p.PID])
		if seedGap != "" {
			addBlocked(p, seedGap)
			continue
		}
		if !nameMatch && !seedMatch && !knownMatch {
			continue
		}
		switch {
		case ownUser == "":
			addBlocked(p, "current user unknown; same-user proof unavailable")
		case p.UID == "":
			addBlocked(p, "candidate owner is unverifiable")
		case p.UID != ownUser:
			addBlocked(p, "candidate belongs to a different user")
		default:
			roots = append(roots, p.PID)
		}
	}
	if ownUser == "" {
		gaps = append(gaps, errors.New("current user is unknown"))
	}

	// Closure: descendants of verified roots, plus still-alive known
	// incarnations however they are parented now.
	depth := map[int]int{}
	queue := append([]int(nil), roots...)
	for _, pid := range queue {
		depth[pid] = 0
	}
	for pid, k := range known {
		p, ok := byPID[pid]
		if !ok || p.Zombie || ancestry[pid] || p.Birth == "" || p.Birth != k.birth {
			continue
		}
		if _, isRoot := depth[pid]; !isRoot {
			if _, blocked := blockedReason[pid]; !blocked {
				// Re-verify ownership before resurrecting a known PID.
				switch {
				case ownUser == "" || p.UID == "":
					addBlocked(p, "known descendant owner is unverifiable")
					continue
				case p.UID != ownUser:
					addBlocked(p, "known descendant belongs to a different user")
					continue
				}
				depth[pid] = k.depth
				queue = append(queue, pid)
			}
		}
	}
	for i := 0; i < len(queue); i++ {
		pid := queue[i]
		for _, kid := range children[pid] {
			if ancestry[kid] {
				continue
			}
			if _, seen := depth[kid]; seen {
				continue
			}
			if _, blocked := blockedReason[kid]; blocked {
				continue
			}
			child := byPID[kid]
			if child.Zombie {
				continue
			}
			switch {
			case ownUser == "":
				addBlocked(child, "descendant owner is unverifiable")
				continue
			case child.UID == "":
				addBlocked(child, "descendant owner is unverifiable")
				continue
			case child.UID != ownUser:
				addBlocked(child, "descendant belongs to a different user")
				continue
			}
			depth[kid] = depth[pid] + 1
			queue = append(queue, kid)
		}
	}
	// Descendants of a blocked process are blocked too: killing around
	// an unprovable node would silently drop part of its tree.
	for pid := range blockedReason {
		visited := map[int]bool{pid: true}
		stack := append([]int(nil), children[pid]...)
		for len(stack) > 0 {
			kid := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if visited[kid] {
				continue
			}
			visited[kid] = true
			if ancestry[kid] {
				continue
			}
			child, ok := byPID[kid]
			if !ok || child.Zombie {
				continue
			}
			if _, already := depth[kid]; !already {
				if _, inBlocked := blockedReason[kid]; !inBlocked {
					blockedReason[kid] = "descendant of an unverifiable candidate"
				}
				stack = append(stack, children[kid]...)
			}
		}
	}

	var killable, blocked []ProcInfo
	for pid := range depth {
		killable = append(killable, byPID[pid])
	}
	for pid := range blockedReason {
		if _, isKillable := depth[pid]; isKillable {
			continue
		}
		blocked = append(blocked, byPID[pid])
		gaps = append(gaps, fmt.Errorf("pid %d (%s): %s", pid, survivorImage(byPID[pid]), blockedReason[pid]))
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
	for _, p := range blocked {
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
	}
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
// snapshot's parent links. A broken chain (self absent from the table)
// still excludes selfPID itself.
func cutoverAncestry(byPID map[int]ProcInfo, selfPID int) map[int]bool {
	out := map[int]bool{}
	if selfPID <= 0 {
		return out
	}
	for pid := selfPID; pid > 0 && !out[pid]; {
		out[pid] = true
		p, ok := byPID[pid]
		if !ok || p.PPID == pid || p.PPID <= 0 {
			break
		}
		pid = p.PPID
	}
	return out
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
// exactly one of the cutover families: ws-mcp, ws-mcp-dashboard, or
// their staged hashed builds. Matching is case-insensitive and strips
// a trailing .exe. The 15-byte Linux comm truncation of every
// dashboard name also matches.
func matchCutoverImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	if name == "" || name == "." {
		return false
	}
	name = strings.TrimSuffix(name, ".exe")
	switch name {
	case "ws-mcp", "ws-mcp-dashboard", "ws-mcp-dashboar":
		return true
	}
	return stagedHashedDashboard.MatchString(name) || stagedHashedStarter.MatchString(name)
}

var pythonImagePattern = regexp.MustCompile(`^python(\d+(\.\d+)*)?$`)

// isPythonImageName reports whether an executable base name belongs to
// a Python interpreter (python, python3.11, py, ...). It only gates
// argv verification; a python image alone is never in scope.
func isPythonImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	name = strings.TrimSuffix(name, ".exe")
	if name == "py" {
		return true
	}
	return pythonImagePattern.MatchString(name)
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

// birthMatchesSeed decides whether p is the incarnation a seed record
// describes. Exact boot-clock ticks (Linux) decide when both sides have
// them in comparable form; otherwise wall-clock birth must sit within
// the holder tolerance. A numeric birth token that disagrees with
// recorded ticks is a reused PID, never a wall-clock fallback.
func birthMatchesSeed(p ProcInfo, seed cutoverSeed) bool {
	if seed.startTicks > 0 && p.Birth != "" {
		if ticks, err := strconv.ParseUint(p.Birth, 10, 64); err == nil {
			return ticks == seed.startTicks
		}
	}
	if seed.hasStartedAt && !p.BirthTime.IsZero() {
		diff := p.BirthTime.Sub(seed.startedAt)
		if diff < 0 {
			diff = -diff
		}
		return diff <= cutoverBirthTolerance
	}
	return false
}
