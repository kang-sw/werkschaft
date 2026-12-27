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
// gaps). Cache-root scope is the same as ForceStop's: under
// ScopeCacheIsolated a starter of another cache root, an Unknown one on
// a non-default root, and an Unknown one below another root's process
// are never captured or signalled. Discharge never runs a broad
// ForceStop and never unlinks or bypasses launcher-start.lock.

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

// CaptureStalledStarters is CaptureStalledStartersWithOptions with the
// default ScopeCacheIsolated.
func CaptureStalledStarters(ctx context.Context, stateDir string) ([]StalledStarter, []KnownIncarnation, error) {
	return CaptureStalledStartersWithOptions(ctx, stateDir, CutoverOptions{})
}

// starterTable is one enumeration prepared for starter proof.
type starterTable struct {
	*cutoverTable
	children map[int][]int
	ownUser  string
	ancestry map[int]bool
	bases    []string
	policy   cutoverPolicy
}

// listStarterTable enumerates once and attributes every row. An unknown
// current user or an incomplete self-ancestry chain refuses the whole
// operation.
func listStarterTable(ctx context.Context, backend CutoverBackend, op *cutoverOperation, what string) (*starterTable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	procs, err := backend.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("wsproctree: stalled starter %s: %w", what, err)
	}
	if len(procs) > cutoverMaxProcs {
		return nil, fmt.Errorf("%w: process table exceeds %d entries", ErrIncompleteProof, cutoverMaxProcs)
	}
	ownUser, userErr := backend.CurrentUser(ctx)
	if userErr != nil || ownUser == "" {
		return nil, fmt.Errorf("%w: current user is not proven", ErrStalledStarterUnverified)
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
		return nil, fmt.Errorf("%w: self ancestry chain is absent or incomplete", ErrStalledStarterUnverified)
	}
	policy := op.policy
	bases := cutoverBases(policy.targetStateDir)
	policy.records = newCutoverTargetRecords(policy.targetStateDir, bases, ownUser)
	return &starterTable{
		cutoverTable: attributeCutoverTable(byPID, bases, ownUser, policy),
		children:     children,
		ownUser:      ownUser,
		ancestry:     ancestry,
		bases:        bases,
		policy:       policy,
	}, nil
}

func (t *starterTable) classify(fresh ProcInfo) cutoverAttribution {
	return classifyCutoverAttribution(fresh, t.policy.targetStateDir, t.bases, t.policy.records)
}

// inspect re-reads one listed row and folds the fresh attribution into
// the table. An Other row never becomes anything else.
func (t *starterTable) inspect(ctx context.Context, backend CutoverBackend, pid int) (ProcInfo, bool, error) {
	listed := t.byPID[pid]
	fresh, found, err := backend.Inspect(ctx, pid)
	if err != nil || !found {
		return fresh, false, err
	}
	if fresh.PPID == 0 {
		fresh.PPID = listed.PPID // the Windows Inspect carries no parent
	}
	if fresh.Zombie || fresh.Birth == "" || fresh.Birth != listed.Birth || t.other[pid] {
		return fresh, true, nil
	}
	attr := t.classify(fresh)
	if attr.class == attrOther && t.policy.isolated() {
		t.other[pid] = true
	}
	if attr.class != attrUnknown {
		t.attrs[pid] = attr
	}
	return fresh, true, nil
}

// inspectAncestors re-reads the family ancestors of pid whose listed
// row left them unattributed, so a barrier whose argv or image path was
// unreadable in the enumeration is still seen.
func (t *starterTable) inspectAncestors(ctx context.Context, backend CutoverBackend, pid int) {
	if !t.policy.isolated() {
		return
	}
	seen := map[int]bool{pid: true}
	for cur := t.byPID[pid].PPID; !seen[cur]; cur = t.byPID[cur].PPID {
		p, ok := t.byPID[cur]
		if !ok {
			return
		}
		seen[cur] = true
		if canonicalFamilyImage(p) && t.attrs[cur].class == attrUnknown {
			_, _, _ = t.inspect(ctx, backend, cur)
		}
	}
}

// CaptureStalledStartersWithOptions enumerates once and returns every
// proven same-user canonical ws-mcp/ws-mcp-dashboard daemon-start
// contender within opts.Scope (each re-proven by a targeted Inspect
// carrying exact argv[1]=="daemon-start"), sorted by PID, plus the
// PID+birth incarnations of those starters and their provenance-linked
// descendants to carry into the later locked ForceStop. The descendant
// walk stops at another cache root's process. Candidates failing any
// proof are excluded from the starter set (they are never signalled
// here) and audited; an empty result is the caller's signal to refuse
// discharge. An unknown current user or an incomplete self-ancestry
// chain refuses the whole capture.
func CaptureStalledStartersWithOptions(ctx context.Context, stateDir string, opts CutoverOptions) ([]StalledStarter, []KnownIncarnation, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, nil, err
	}
	op, err := newCutoverOperation(stateDir, resolveCutoverOptions(ctx, opts, "capture-stalled-starters"), nil)
	if err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	table, err := listStarterTable(ctx, backend, op, "census")
	if err != nil {
		return nil, nil, err
	}
	pids := make([]int, 0, len(table.byPID))
	for pid := range table.byPID {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	audit := op.policy.audit
	proofGap := func(p ProcInfo) {
		if !table.other[p.PID] && (!p.CmdlineKnown || isDaemonStartArgv(p)) {
			audit.emitSkip(p, reasonProofGap, proofGapEvidence(table.attrs[p.PID]), "blocked-proof-gap")
		}
	}
	// Inspect every family row before admitting any starter: a parent
	// may turn out to be another cache root's process.
	var contenders []ProcInfo
	for _, pid := range pids {
		p := table.byPID[pid]
		// Cheap census prefilter: canonical family executable, proven
		// same-user with birth, outside own ancestry. argv is proven
		// by the targeted Inspect below, never by an argv0 claim.
		if p.Zombie || table.ancestry[pid] || !canonicalFamilyImage(p) || (p.UID != "" && p.UID != table.ownUser) {
			continue
		}
		if p.Birth == "" || p.UID == "" {
			proofGap(p)
			continue
		}
		fresh, found, ierr := table.inspect(ctx, backend, pid)
		if ierr != nil {
			proofGap(p)
			continue
		}
		if !found {
			continue
		}
		if !starterIdentityMatches(fresh, pid, p.Birth, table.ownUser, table.ownUser, table.ancestry) {
			if fresh.Birth == p.Birth && !fresh.CmdlineKnown {
				proofGap(fresh)
			}
			continue
		}
		contenders = append(contenders, fresh)
	}
	var starters []StalledStarter
	var spared []ProcInfo
	for _, fresh := range contenders {
		ok, reason, evidence := table.admits(fresh.PID, table.attrs[fresh.PID], table.policy)
		switch {
		case ok:
			starters = append(starters, StalledStarter{PID: fresh.PID, Image: survivorImage(fresh), Birth: fresh.Birth, UID: table.ownUser})
		case reason == reasonSkippedOther:
			audit.emitSkip(fresh, reason, evidence, "skipped")
		default:
			spared = append(spared, fresh)
		}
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
		parent := table.byPID[u.pid]
		for _, kid := range table.children[u.pid] {
			if table.ancestry[kid] || table.other[kid] {
				continue
			}
			if _, seen := carryByPID[kid]; seen {
				continue
			}
			child, ok := table.byPID[kid]
			if !ok || child.Zombie || child.Birth == "" || !parentBornBeforeChild(parent, child) {
				continue
			}
			carryByPID[kid] = KnownIncarnation{PID: kid, Birth: child.Birth, Depth: u.depth + 1}
			queue = append(queue, frame{pid: kid, depth: u.depth + 1})
		}
	}
	for _, p := range spared {
		if _, carried := carryByPID[p.PID]; !carried {
			table.emitSpared(audit, p)
		}
	}
	if len(starters) == 0 {
		return nil, nil, nil
	}
	carry := make([]KnownIncarnation, 0, len(carryByPID))
	for _, k := range carryByPID {
		carry = append(carry, k)
	}
	sort.Slice(carry, func(i, j int) bool { return carry[i].PID < carry[j].PID })
	return starters, carry, nil
}

func isDaemonStartArgv(p ProcInfo) bool {
	return p.CmdlineKnown && len(p.Cmdline) >= 2 && p.Cmdline[1] == "daemon-start"
}

// TerminateStalledStarters is TerminateStalledStartersWithOptions with
// the default ScopeCacheIsolated.
func TerminateStalledStarters(ctx context.Context, stateDir string, starters []StalledStarter) ([]Survivor, error) {
	return TerminateStalledStartersWithOptions(ctx, stateDir, starters, CutoverOptions{})
}

// TerminateStalledStartersWithOptions narrowly terminates exactly the
// captured starters, and only those: it re-enumerates for
// ancestry/current-user, target-Inspects every starter, and refuses to
// signal anything unless the whole set still proves stable (same
// PID+birth, same owner, canonical family executable, exact
// argv[1]=="daemon-start", outside own ancestry) and within
// opts.Scope. Each process is then re-Inspected immediately before its
// Terminate call. On an OS denial it returns that starter as a
// survivor with the denial error (non-sentinel); on any proof failure
// it returns the unverified starter(s) as survivors with
// ErrStalledStarterUnverified and signals nothing further. It never
// touches descendants: they are left for the caller's locked
// ForceStopWithKnown, which re-proves them from the carried
// incarnations. Every kill, failure, and refusal is audited.
func TerminateStalledStartersWithOptions(ctx context.Context, stateDir string, starters []StalledStarter, opts CutoverOptions) ([]Survivor, error) {
	if len(starters) == 0 {
		return nil, fmt.Errorf("%w: no captured starters", ErrStalledStarterUnverified)
	}
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, err
	}
	op, err := newCutoverOperation(stateDir, resolveCutoverOptions(ctx, opts, "terminate-stalled-starters"), nil)
	if err != nil {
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
	table, err := listStarterTable(ctx, backend, op, "re-census")
	if err != nil {
		return nil, err
	}
	// verify re-proves one starter's identity and scope from a fresh
	// Inspect; every refusal is audited and returned as unverified.
	verify := func(s StalledStarter, when string) (ProcInfo, string, error) {
		refuse := func(reason, evidence, outcome, why string) (ProcInfo, string, error) {
			p := table.byPID[s.PID]
			if p.Birth != s.Birth {
				p = ProcInfo{PID: s.PID, Image: s.Image, Birth: s.Birth}
			}
			op.policy.audit.emitAttempt(p, reason, evidence, "none", outcome)
			return ProcInfo{}, "", fmt.Errorf("%w: pid %d %s", ErrStalledStarterUnverified, s.PID, why)
		}
		fresh, found, ierr := table.inspect(ctx, backend, s.PID)
		if ierr != nil {
			return refuse(reasonProofGap, "none:unverifiable", "refused-inspect-failed", fmt.Sprintf("inspect%s: %v", when, ierr))
		}
		if !found || !starterIdentityMatches(fresh, s.PID, s.Birth, s.UID, table.ownUser, table.ancestry) {
			return refuse(reasonStalledStarter, "none:unverifiable", "refused-identity-changed", "identity is not stable"+when)
		}
		ok, reason, evidence := table.admits(s.PID, table.classify(fresh), table.policy)
		if !ok {
			outcome := "refused-out-of-scope"
			if reason == reasonSkippedOther {
				outcome = "refused-other-at-kill"
			}
			return refuse(reason, evidence, outcome, "is outside the target cache root"+when)
		}
		return fresh, evidence, nil
	}
	// Pre-verify the whole set against the fresh census plus a
	// targeted Inspect each, before any signal.
	for _, s := range starters {
		listed, ok := table.byPID[s.PID]
		if !ok || listed.Zombie || listed.Birth != s.Birth || listed.UID != s.UID {
			op.policy.audit.emitAttempt(ProcInfo{PID: s.PID, Image: s.Image, Birth: s.Birth}, reasonStalledStarter, "none:unverifiable", "none", "refused-identity-changed")
			return []Survivor{survivorOf(s)}, fmt.Errorf("%w: pid %d changed or vanished since capture", ErrStalledStarterUnverified, s.PID)
		}
		table.inspectAncestors(ctx, backend, s.PID)
		if _, _, err := verify(s, ""); err != nil {
			return []Survivor{survivorOf(s)}, err
		}
	}
	var survivors []Survivor
	var denials []error
	for _, s := range starters {
		if err := ctx.Err(); err != nil {
			survivors = append(survivors, survivorOf(s))
			return survivors, err
		}
		fresh, evidence, err := verify(s, " before termination")
		if err != nil {
			survivors = append(survivors, survivorOf(s))
			return survivors, err
		}
		outcome := "signalled"
		if err := backend.Terminate(ctx, fresh, true); err != nil {
			outcome = "terminate-failed"
			survivors = append(survivors, Survivor{PID: s.PID, Image: survivorImage(fresh)})
			denials = append(denials, fmt.Errorf("wsproctree: terminate stalled starter pid %d: %w", s.PID, err))
		}
		op.policy.audit.emitAttempt(fresh, reasonStalledStarter, evidence, cutoverSignalName(true), outcome)
	}
	if len(denials) > 0 {
		return survivors, errors.Join(denials...)
	}
	return nil, nil
}
