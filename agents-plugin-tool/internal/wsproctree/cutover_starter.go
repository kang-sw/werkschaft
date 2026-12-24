package wsproctree

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// Stalled-starter discharge for the consented cutover recovery path
// (261223-bug-v056-cutover-deadend-trap-elimination, review C1): a
// same-user ws-mcp daemon-start process that remains stalled while
// retaining launcher-start.lock blocks the ordinary locked ForceStop,
// because the lock callback can never run. These helpers let the
// caller (daemon-recover --action=cutover only, after its own dynamic
// crossing recheck) discharge exactly those proven starters, then
// reacquire the launcher lock and run the regular locked ForceStop.
//
// A starter is proven only from OS-reported identity, never from an
// argv0 claim: a canonical ws-mcp / ws-mcp-dashboard family executable
// (including staged hashed builds, via the same canonicalFamilyImage
// check ForceStop uses), proven same-user, with a nonempty birth, not
// in the caller's own ancestry, and with exact argv[1]=="daemon-start"
// read by a targeted Inspect. Python launchers, other commands, foreign
// owners and unverifiable rows are never candidates here; they remain
// excluded (or, inside the regular locked ForceStop, blocked proof
// gaps) exactly as before. Discharge never runs a broad ForceStop and
// never unlinks or bypasses launcher-start.lock.

var (
	// ErrStalledStarterUnverified means the captured starter set could
	// not be re-proven stable (gone, reused, wrong owner, wrong
	// executable/argv, ancestry, or insufficient proof). No process
	// was signalled on account of the unverified candidate(s) named
	// in the returned survivors.
	ErrStalledStarterUnverified = errors.New("wsproctree: stalled starter identity is not stable")
)

// StalledStarter is one captured daemon-start contender identity.
type StalledStarter struct {
	PID   int
	Image string
	Birth string
	UID   string
}

// KnownIncarnation is one PID+birth incarnation carried into a later
// ForceStopWithKnown so reparented descendants of a discharged starter
// stay in scope. Depth is the descendant distance from the starter
// (0 for the starter itself) and only orders children-first rounds.
type KnownIncarnation struct {
	PID   int
	Birth string
	Depth int
}

func knownFromCarry(carry []KnownIncarnation) map[int]cutoverKnown {
	known := make(map[int]cutoverKnown, len(carry))
	for _, k := range carry {
		if k.PID <= 0 || k.Birth == "" {
			continue
		}
		if _, dup := known[k.PID]; dup {
			continue
		}
		known[k.PID] = cutoverKnown{birth: k.Birth, depth: k.Depth}
	}
	return known
}

func starterIdentityMatches(p ProcInfo, pid int, birth, uid, ownUser string, ancestry map[int]bool) bool {
	if p.PID != pid || p.Zombie || ancestry[pid] {
		return false
	}
	if birth == "" || p.Birth == "" || p.Birth != birth {
		return false
	}
	if uid == "" || ownUser == "" || p.UID == "" || p.UID != uid || p.UID != ownUser {
		return false
	}
	if !canonicalFamilyImage(p) {
		return false
	}
	return p.CmdlineKnown && len(p.Cmdline) >= 2 && p.Cmdline[1] == "daemon-start"
}

// CaptureStalledStarters enumerates once and returns every proven
// same-user canonical ws-mcp/ws-mcp-dashboard daemon-start contender
// (each re-proven by a targeted Inspect carrying exact
// argv[1]=="daemon-start"), sorted by PID, plus the PID+birth
// incarnations of those starters and their provenance-linked
// descendants to carry into the later locked ForceStop. Candidates
// failing any proof are silently excluded from the starter set (they
// are never signalled here); an empty result is the caller's signal
// to refuse discharge. An unknown current user or an incomplete
// self-ancestry chain refuses the whole capture.
func CaptureStalledStarters(ctx context.Context, stateDir string) ([]StalledStarter, []KnownIncarnation, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, nil, err
	}
	if _, err := cutoverStateDir(stateDir); err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	procs, err := backend.List(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("wsproctree: stalled starter census: %w", err)
	}
	if len(procs) > cutoverMaxProcs {
		return nil, nil, fmt.Errorf("%w: process table exceeds %d entries", ErrIncompleteProof, cutoverMaxProcs)
	}
	ownUser, userErr := backend.CurrentUser(ctx)
	if userErr != nil || ownUser == "" {
		return nil, nil, fmt.Errorf("%w: current user is not proven", ErrStalledStarterUnverified)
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
	ancestry, complete := cutoverAncestry(byPID, backend.SelfPID())
	if !complete {
		return nil, nil, fmt.Errorf("%w: self ancestry chain is absent or incomplete", ErrStalledStarterUnverified)
	}
	pids := make([]int, 0, len(byPID))
	for pid := range byPID {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	var starters []StalledStarter
	for _, pid := range pids {
		p := byPID[pid]
		// Cheap census prefilter: canonical family executable, proven
		// same-user with birth, outside own ancestry. argv is proven
		// by the targeted Inspect below, never by an argv0 claim.
		if p.Zombie || ancestry[pid] || p.Birth == "" || p.UID == "" || p.UID != ownUser || !canonicalFamilyImage(p) {
			continue
		}
		fresh, found, ierr := backend.Inspect(ctx, pid)
		if ierr != nil || !found {
			continue
		}
		if !starterIdentityMatches(fresh, pid, p.Birth, ownUser, ownUser, ancestry) {
			continue
		}
		starters = append(starters, StalledStarter{PID: pid, Image: survivorImage(fresh), Birth: p.Birth, UID: ownUser})
	}
	if len(starters) == 0 {
		return nil, nil, nil
	}
	// Carry the starters and their provenance-linked descendants so a
	// child reparented by the discharge stays in scope for the later
	// locked ForceStop. Foreign/unverifiable descendants are carried
	// only as bare identities; ForceStopWithKnown re-proves every one
	// against its fresh census and drops what it cannot prove.
	carryByPID := map[int]KnownIncarnation{}
	type frame struct {
		pid   int
		depth int
	}
	queue := make([]frame, 0, len(starters))
	for _, s := range starters {
		carryByPID[s.PID] = KnownIncarnation{PID: s.PID, Birth: s.Birth, Depth: 0}
		queue = append(queue, frame{pid: s.PID})
	}
	for i := 0; i < len(queue); i++ {
		u := queue[i]
		parent := byPID[u.pid]
		for _, kid := range children[u.pid] {
			if ancestry[kid] {
				continue
			}
			if _, seen := carryByPID[kid]; seen {
				continue
			}
			child, ok := byPID[kid]
			if !ok || child.Zombie || child.Birth == "" || !parentBornBeforeChild(parent, child) {
				continue
			}
			carryByPID[kid] = KnownIncarnation{PID: kid, Birth: child.Birth, Depth: u.depth + 1}
			queue = append(queue, frame{pid: kid, depth: u.depth + 1})
		}
	}
	carry := make([]KnownIncarnation, 0, len(carryByPID))
	for _, k := range carryByPID {
		carry = append(carry, k)
	}
	sort.Slice(carry, func(i, j int) bool { return carry[i].PID < carry[j].PID })
	return starters, carry, nil
}

// TerminateStalledStarters narrowly terminates exactly the captured
// starters, and only those: it re-enumerates for ancestry/current-user,
// target-Inspects every starter, and refuses to signal anything unless
// the whole set still proves stable (same PID+birth, same owner,
// canonical family executable, exact argv[1]=="daemon-start", outside
// own ancestry). Each process is then re-Inspected immediately before
// its Terminate call. On an OS denial it returns that starter as a
// survivor with the denial error (non-sentinel); on any proof failure
// it returns the unverified starter(s) as survivors with
// ErrStalledStarterUnverified and signals nothing further. It never
// touches descendants: they are left for the caller's locked
// ForceStopWithKnown, which re-proves them from the carried
// incarnations.
func TerminateStalledStarters(ctx context.Context, stateDir string, starters []StalledStarter) ([]Survivor, error) {
	if len(starters) == 0 {
		return nil, fmt.Errorf("%w: no captured starters", ErrStalledStarterUnverified)
	}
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
	survivorOf := func(s StalledStarter) Survivor {
		image := s.Image
		if image == "" {
			image = "unknown"
		}
		return Survivor{PID: s.PID, Image: image}
	}
	seen := map[int]bool{}
	for _, s := range starters {
		if s.PID <= 0 || s.Birth == "" || s.UID == "" || seen[s.PID] {
			return []Survivor{survivorOf(s)}, fmt.Errorf("%w: captured starter identity is incomplete", ErrStalledStarterUnverified)
		}
		seen[s.PID] = true
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	procs, err := backend.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("wsproctree: stalled starter re-census: %w", err)
	}
	ownUser, userErr := backend.CurrentUser(ctx)
	if userErr != nil || ownUser == "" {
		return nil, fmt.Errorf("%w: current user is not proven", ErrStalledStarterUnverified)
	}
	byPID := make(map[int]ProcInfo, len(procs))
	for _, p := range procs {
		if p.PID > 0 {
			if _, dup := byPID[p.PID]; !dup {
				byPID[p.PID] = p
			}
		}
	}
	ancestry, complete := cutoverAncestry(byPID, backend.SelfPID())
	if !complete {
		return nil, fmt.Errorf("%w: self ancestry chain is absent or incomplete", ErrStalledStarterUnverified)
	}
	// Pre-verify the whole set against the fresh census plus a
	// targeted Inspect each, before any signal.
	for _, s := range starters {
		listed, ok := byPID[s.PID]
		if !ok || listed.Zombie || listed.Birth != s.Birth || listed.UID != s.UID {
			return []Survivor{survivorOf(s)}, fmt.Errorf("%w: pid %d changed or vanished since capture", ErrStalledStarterUnverified, s.PID)
		}
		fresh, found, ierr := backend.Inspect(ctx, s.PID)
		if ierr != nil {
			return []Survivor{survivorOf(s)}, fmt.Errorf("%w: inspect pid %d: %v", ErrStalledStarterUnverified, s.PID, ierr)
		}
		if !found || !starterIdentityMatches(fresh, s.PID, s.Birth, s.UID, ownUser, ancestry) {
			return []Survivor{survivorOf(s)}, fmt.Errorf("%w: pid %d identity is not stable", ErrStalledStarterUnverified, s.PID)
		}
	}
	var survivors []Survivor
	var denials []error
	for _, s := range starters {
		if err := ctx.Err(); err != nil {
			survivors = append(survivors, survivorOf(s))
			return survivors, err
		}
		fresh, found, ierr := backend.Inspect(ctx, s.PID)
		if ierr != nil {
			survivors = append(survivors, survivorOf(s))
			return survivors, fmt.Errorf("%w: inspect pid %d before termination: %v", ErrStalledStarterUnverified, s.PID, ierr)
		}
		if !found || !starterIdentityMatches(fresh, s.PID, s.Birth, s.UID, ownUser, ancestry) {
			survivors = append(survivors, survivorOf(s))
			return survivors, fmt.Errorf("%w: pid %d identity changed before termination", ErrStalledStarterUnverified, s.PID)
		}
		if err := backend.Terminate(ctx, fresh, true); err != nil {
			survivors = append(survivors, Survivor{PID: s.PID, Image: survivorImage(fresh)})
			denials = append(denials, fmt.Errorf("wsproctree: terminate stalled starter pid %d: %w", s.PID, err))
		}
	}
	if len(denials) > 0 {
		return survivors, errors.Join(denials...)
	}
	return nil, nil
}
