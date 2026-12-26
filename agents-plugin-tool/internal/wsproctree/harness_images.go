// Harness image census and consented termination for the Windows
// harness stop-and-update helper. A harness CLI binary cannot be
// replaced while any process still runs one of its executable images,
// so the dashboard needs (1) a read-only scan naming every same-user
// process running an exact harness image path plus their descendants,
// and (2) a confirmed stop that terminates only the external
// incarnations (PID + birth) the user consented to, then rescans.
//
// Scope is proven per process, never by name alone:
//
//   - Roots are same-user processes whose OS-reported image path,
//     normalized, is exactly one of the caller's absolute image paths
//     (the precomputed wsharnessupdate.ImagePaths set). The executable
//     base name is only a prefilter; a production Windows List leaves
//     ImagePath empty for non-family images, so every prefiltered
//     candidate is re-read with Inspect (which carries no PPID; the
//     List row supplies it) and must name the same incarnation.
//   - Generic interpreters (node.exe, python, shells) never join the
//     image set and are never roots; they appear only as descendants
//     of a matched root. Ancestors of a root are never in scope.
//   - Descendants are closed over parent links that are valid by birth
//     order, so a recycled parent PID never adopts an unrelated process.
//   - Self/launcher ancestry is never terminated. A harness root that
//     is our own ancestor is reported Owned together with its subtree.
//   - Werkschaft-owned processes (caller-supplied holder and shard-host
//     PIDs, plus our own process) and their descendants are reported
//     Owned: they block an update but retire through their owners and
//     are never terminated here, even when named in a confirmation.
//
// Every operation resolves the backend through resolveCutoverBackend,
// so go test binaries without an injected backend get ErrGoTestGuard.
// The legacy cutover Census/ForceStop path is untouched.
package wsproctree

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

var (
	// ErrHarnessImageSet rejects an image set that cannot safely scope a
	// harness scan: empty, relative or malformed paths, or generic
	// interpreter images.
	ErrHarnessImageSet = errors.New("wsproctree: harness image set is not a safe exact executable set")
	// ErrHarnessProcessRef rejects a confirmation or settle reference
	// without a positive PID (and, for confirmations, a birth token).
	ErrHarnessProcessRef = errors.New("wsproctree: harness process reference is incomplete")
)

const (
	// harnessMaxImages bounds the caller image set.
	harnessMaxImages = 256
	// harnessMaxInspect bounds per-scan targeted Inspect calls (image
	// candidates plus descendants); exceeding it is incomplete proof.
	harnessMaxInspect = 4096
	// harnessStopRounds bounds confirmed termination rounds; round 0
	// asks politely where the OS distinguishes, later rounds force.
	harnessStopRounds = 2
	// harnessMaxSettleWait caps caller-supplied settle windows.
	harnessMaxSettleWait = 60 * time.Second
	// harnessMaxRefs bounds confirmation and settle reference lists.
	harnessMaxRefs = 4096
)

// HarnessImageScope names what a harness scan matches and which
// processes are Werkschaft-owned.
type HarnessImageScope struct {
	// ImagePaths are absolute executable image paths (Windows drive,
	// UNC or \\?\ forms, or POSIX absolute). Matching normalizes
	// separators and folds ASCII case for Windows-shaped paths; it is
	// otherwise exact. Generic interpreter images are rejected.
	ImagePaths []string
	// OwnedPIDs are Werkschaft-owned process PIDs (holderhub shared
	// generation processes, holder and shard-host processes, including
	// idle shard hosts). In-scope processes at or below these PIDs are
	// reported Owned and never terminated. A PID that was since reused
	// only makes the new process Owned (fail-safe: blocks, never kills).
	OwnedPIDs []int
}

// HarnessProcessRef is one process incarnation: PID plus the backend
// birth token that is stable for one process lifetime.
type HarnessProcessRef struct {
	PID   int    `json:"pid"`
	Birth string `json:"birth"`
}

// HarnessImageProcess is one in-scope process identity.
type HarnessImageProcess struct {
	PID   int    `json:"pid"`
	Birth string `json:"birth"`
	// ImagePath is the freshly inspected image path when the backend
	// reported one, else the best-effort base image name.
	ImagePath string `json:"image_path"`
	// Owned marks Werkschaft-owned processes (owned PIDs, our own
	// process, or a harness root in our own ancestry, and their
	// descendants). Owned processes block an update but are never
	// terminated by StopConfirmedHarnessImages.
	Owned bool `json:"owned"`
}

// Ref returns the incarnation reference of p.
func (p HarnessImageProcess) Ref() HarnessProcessRef {
	return HarnessProcessRef{PID: p.PID, Birth: p.Birth}
}

// HarnessImageScan is the result of one scan.
type HarnessImageScan struct {
	// Processes are every proven in-scope live process, Owned or
	// external, PID-sorted. Any entry blocks a binary update.
	Processes []HarnessImageProcess `json:"processes"`
	// Unproven are candidates whose scope or identity could not be
	// proven (denied Inspect, missing owner/birth, PID changed during
	// the scan, unverifiable image path, incomplete self ancestry).
	// They are never terminated; a non-empty list comes with
	// ErrIncompleteProof and also blocks an update.
	Unproven []HarnessImageProcess `json:"unproven,omitempty"`
}

// External returns the in-scope processes that are not Owned: the set
// a consent plan lists as processes outside Werkschaft.
func (s HarnessImageScan) External() []HarnessImageProcess {
	var out []HarnessImageProcess
	for _, p := range s.Processes {
		if !p.Owned {
			out = append(out, p)
		}
	}
	return out
}

// Blocking reports whether anything in the scan still blocks an update.
func (s HarnessImageScan) Blocking() bool {
	return len(s.Processes) > 0 || len(s.Unproven) > 0
}

// HarnessImageStopOptions tunes StopConfirmedHarnessImages.
type HarnessImageStopOptions struct {
	// SettleTimeout bounds the per-round wait for signalled
	// incarnations to exit; <= 0 selects the cutover default (3s),
	// larger values are capped at 60s.
	SettleTimeout time.Duration
}

// HarnessImageStop is the outcome of a confirmed stop.
type HarnessImageStop struct {
	// Terminated are confirmed external incarnations the backend
	// signalled after fresh proof.
	Terminated []HarnessImageProcess `json:"terminated"`
	// Final is the post-stop rescan: every in-scope process still
	// alive (Owned, unconfirmed external, or surviving confirmed) and
	// every unproven candidate.
	Final HarnessImageScan `json:"final"`
}

// ScanHarnessImages is the read-only single scan used for the consent
// dry run, post-stop proof, and update preflight. It never signals.
// On incomplete proof it returns the partial scan (with Unproven
// filled) together with ErrIncompleteProof.
func ScanHarnessImages(ctx context.Context, scope HarnessImageScope) (HarnessImageScan, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return HarnessImageScan{}, err
	}
	set, err := harnessImageSet(scope.ImagePaths)
	if err != nil {
		return HarnessImageScan{}, err
	}
	res, err := harnessScan(ctx, backend, set, scope.OwnedPIDs, nil, nil)
	return res.scan, err
}

// StopConfirmedHarnessImages terminates only the confirmed external
// incarnations still in scope, children-first, with fresh owner,
// incarnation and image-path proof immediately before each signal,
// then rescans. Owned processes, self/launcher ancestry and
// unconfirmed processes (including ones that appeared after the plan)
// are never signalled; they stay in Final. A confirmed descendant
// whose harness root has since exited is still terminated when its
// own incarnation is proven, same-user, and its parent link is proven
// dead; every incarnation in scope during this call stays tracked by
// PID+birth so an orphaned unconfirmed descendant is still reported.
// Incomplete proof in any scan aborts before further signals.
//
// It returns nil only when the final rescan proves zero in-scope
// processes and zero unproven candidates; otherwise ErrSurvivorsRemain
// and/or ErrIncompleteProof, joined with any termination denials.
func StopConfirmedHarnessImages(ctx context.Context, scope HarnessImageScope, confirmed []HarnessProcessRef, opts HarnessImageStopOptions) (HarnessImageStop, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return HarnessImageStop{}, err
	}
	set, err := harnessImageSet(scope.ImagePaths)
	if err != nil {
		return HarnessImageStop{}, err
	}
	if len(confirmed) > harnessMaxRefs {
		return HarnessImageStop{}, fmt.Errorf("%w: more than %d confirmed processes", ErrHarnessProcessRef, harnessMaxRefs)
	}
	confirmedSet := make(map[int]string, len(confirmed))
	for _, ref := range confirmed {
		if ref.PID <= 0 || ref.Birth == "" {
			return HarnessImageStop{}, fmt.Errorf("%w: confirmed pid %d birth %q", ErrHarnessProcessRef, ref.PID, ref.Birth)
		}
		if prev, dup := confirmedSet[ref.PID]; dup && prev != ref.Birth {
			return HarnessImageStop{}, fmt.Errorf("%w: confirmed pid %d names two incarnations", ErrHarnessProcessRef, ref.PID)
		}
		confirmedSet[ref.PID] = ref.Birth
	}
	settle := harnessSettleTimeout(opts.SettleTimeout)
	if ctx == nil {
		ctx = context.Background()
	}
	known := map[int]string{}
	var out HarnessImageStop
	signalled := map[HarnessProcessRef]bool{}
	var denials []error
	for round := 0; round < harnessStopRounds; round++ {
		res, err := harnessScan(ctx, backend, set, scope.OwnedPIDs, known, confirmedSet)
		if err != nil {
			out.Final = res.scan
			return out, errors.Join(append([]error{err}, denials...)...)
		}
		targets := res.confirmedTargets(confirmedSet)
		if len(targets) == 0 {
			break
		}
		var sent []ProcInfo
		for _, p := range targets {
			if err := ctx.Err(); err != nil {
				out.Final = res.scan
				return out, errors.Join(append([]error{err}, denials...)...)
			}
			ok, denial := terminateHarnessOne(ctx, backend, res, p, round > 0)
			if denial != nil {
				denials = append(denials, denial)
			}
			if ok {
				sent = append(sent, p)
				ref := HarnessProcessRef{PID: p.PID, Birth: p.Birth}
				if !signalled[ref] {
					signalled[ref] = true
					out.Terminated = append(out.Terminated, res.process(p.PID))
				}
			}
		}
		if len(sent) > 0 {
			want := make(map[int]string, len(sent))
			for _, p := range sent {
				want[p.PID] = p.Birth
			}
			waitHarnessIncarnations(ctx, backend, want, settle)
		}
	}
	final, err := harnessScan(ctx, backend, set, scope.OwnedPIDs, known, confirmedSet)
	out.Final = final.scan
	sort.Slice(out.Terminated, func(i, j int) bool { return out.Terminated[i].PID < out.Terminated[j].PID })
	errs := []error{}
	if err != nil {
		errs = append(errs, err)
	}
	if len(final.scan.Processes) > 0 {
		errs = append(errs, ErrSurvivorsRemain)
	}
	if len(errs) == 0 {
		return out, nil
	}
	return out, errors.Join(append(errs, denials...)...)
}

// WaitHarnessProcessesExited is the bounded settle for selected,
// already-stopped incarnations (for example the holder and shard-host
// processes of the selected harness after a stop or drain): it polls
// only those PIDs with targeted Inspect (never a full-table List) until
// each incarnation is gone or reused, or timeout elapses (<= 0 selects
// 3s, capped at 60s). A ref with an empty Birth adopts the birth first
// observed. It returns the incarnations still alive and, when any
// remain, ErrSurvivorsRemain (or the context error).
func WaitHarnessProcessesExited(ctx context.Context, refs []HarnessProcessRef, timeout time.Duration) ([]HarnessProcessRef, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return nil, err
	}
	if len(refs) > harnessMaxRefs {
		return nil, fmt.Errorf("%w: more than %d settle references", ErrHarnessProcessRef, harnessMaxRefs)
	}
	want := make(map[int]string, len(refs))
	for _, ref := range refs {
		if ref.PID <= 0 {
			return nil, fmt.Errorf("%w: settle pid %d", ErrHarnessProcessRef, ref.PID)
		}
		if prev, dup := want[ref.PID]; dup && prev != "" && ref.Birth != "" && prev != ref.Birth {
			return nil, fmt.Errorf("%w: settle pid %d names two incarnations", ErrHarnessProcessRef, ref.PID)
		}
		if want[ref.PID] == "" {
			want[ref.PID] = ref.Birth
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	remaining := waitHarnessIncarnations(ctx, backend, want, harnessSettleTimeout(timeout))
	if len(remaining) == 0 {
		return nil, nil
	}
	out := make([]HarnessProcessRef, 0, len(remaining))
	for pid, birth := range remaining {
		out = append(out, HarnessProcessRef{PID: pid, Birth: birth})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	if err := ctx.Err(); err != nil {
		return out, err
	}
	return out, ErrSurvivorsRemain
}

func harnessSettleTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return cutoverSettleWait
	}
	if d > harnessMaxSettleWait {
		return harnessMaxSettleWait
	}
	return d
}

// waitHarnessIncarnations polls want (pid -> birth, "" adopts the
// first observed birth, updated in place) until every incarnation is
// gone or reused, ctx ends, or timeout elapses. It returns the
// incarnations still believed alive; an Inspect error counts as alive.
func waitHarnessIncarnations(ctx context.Context, backend CutoverBackend, want map[int]string, timeout time.Duration) map[int]string {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(cutoverPollEvery)
	defer ticker.Stop()
	for {
		alive := map[int]string{}
		for pid, birth := range want {
			fresh, found, err := backend.Inspect(ctx, pid)
			if err != nil {
				alive[pid] = birth
				continue
			}
			if !found || fresh.Zombie {
				continue
			}
			if birth == "" && fresh.Birth != "" {
				birth = fresh.Birth
				want[pid] = birth
			}
			if birth != "" && fresh.Birth != "" && fresh.Birth != birth {
				continue // reused: the selected incarnation is gone
			}
			alive[pid] = birth
		}
		if len(alive) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return alive
		case <-deadline.C:
			return alive
		case <-ticker.C:
		}
	}
}

// --- image set normalization -------------------------------------------

type harnessImageSetT struct {
	paths map[string]bool // normalized full paths
	bases map[string]bool // ASCII-folded base names (prefilter only)
}

// harnessGenericImages are interpreter/shell images shared by unrelated
// programs (mirrors wsharnessupdate's generic interpreter list). They
// never scope a scan by image.
var harnessGenericImages = map[string]bool{
	"node": true, "nodejs": true, "bun": true, "deno": true, "python": true, "python3": true,
	"pythonw": true, "py": true, "pwsh": true, "powershell": true, "cmd": true, "conhost": true,
	"wscript": true, "cscript": true, "bash": true, "sh": true,
}

func harnessImageSet(paths []string) (harnessImageSetT, error) {
	if len(paths) == 0 {
		return harnessImageSetT{}, fmt.Errorf("%w: no image paths", ErrHarnessImageSet)
	}
	if len(paths) > harnessMaxImages {
		return harnessImageSetT{}, fmt.Errorf("%w: more than %d image paths", ErrHarnessImageSet, harnessMaxImages)
	}
	set := harnessImageSetT{paths: map[string]bool{}, bases: map[string]bool{}}
	for _, p := range paths {
		norm, base, ok := normalizeHarnessImagePath(p)
		if !ok {
			return harnessImageSetT{}, fmt.Errorf("%w: %q is not an absolute image path", ErrHarnessImageSet, p)
		}
		if harnessGenericImage(base) || isPythonImageName(base) {
			return harnessImageSetT{}, fmt.Errorf("%w: %q is a generic interpreter image", ErrHarnessImageSet, p)
		}
		set.paths[norm] = true
		set.bases[harnessASCIILower(base)] = true
	}
	return set, nil
}

func harnessGenericImage(base string) bool {
	name := harnessASCIILower(base)
	name = strings.TrimSuffix(name, ".exe")
	return harnessGenericImages[name]
}

// normalizeHarnessImagePath canonicalizes an absolute image path
// independent of the host OS. Windows-shaped paths (X:\, UNC, \\?\ and
// \??\ prefixes, either separator) become backslash-separated with
// ASCII case folded (non-ASCII bytes must match exactly, so Unicode
// lookalikes never alias); POSIX absolute paths stay case-sensitive.
// Empty, ".", ".." components, trailing dots/spaces (Windows), control
// characters and relative paths are rejected rather than resolved.
// It returns the normalized key and the original-case base name.
func normalizeHarnessImagePath(p string) (string, string, bool) {
	if p == "" || strings.TrimSpace(p) != p || strings.ContainsRune(p, 0) {
		return "", "", false
	}
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") {
		comps := strings.Split(p[1:], "/")
		for _, c := range comps {
			if c == "" || c == "." || c == ".." {
				return "", "", false
			}
		}
		clean := path.Clean(p)
		return clean, comps[len(comps)-1], true
	}
	w := strings.ReplaceAll(p, "/", `\`)
	switch {
	case strings.HasPrefix(w, `\\?\UNC\`):
		w = `\\` + w[len(`\\?\UNC\`):]
	case strings.HasPrefix(w, `\\?\`):
		w = w[len(`\\?\`):]
	case strings.HasPrefix(w, `\??\`):
		w = w[len(`\??\`):]
	}
	var root, rest string
	switch {
	case len(w) >= 3 && isCutoverASCIILetter(w[0]) && w[1] == ':' && w[2] == '\\':
		root, rest = w[:3], w[3:]
	case strings.HasPrefix(w, `\\`) && !strings.HasPrefix(w, `\\\`):
		// UNC: \\server\share\... — server and share are components.
		root, rest = `\\`, w[2:]
	default:
		return "", "", false
	}
	comps := strings.Split(rest, `\`)
	if len(comps) == 0 || (root == `\\` && len(comps) < 3) {
		return "", "", false
	}
	for _, c := range comps {
		if c == "" || c == "." || c == ".." || strings.HasSuffix(c, " ") || strings.HasSuffix(c, ".") ||
			strings.ContainsAny(c, `<>:"|?*`) {
			return "", "", false
		}
		for i := 0; i < len(c); i++ {
			if c[i] < 0x20 {
				return "", "", false
			}
		}
	}
	return harnessASCIILower(root + strings.Join(comps, `\`)), comps[len(comps)-1], true
}

func harnessASCIILower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// harnessBase returns the last component of a Windows- or POSIX-shaped
// path or name.
func harnessBase(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (s harnessImageSetT) baseCandidate(p ProcInfo) bool {
	if p.Image != "" && s.bases[harnessASCIILower(harnessBase(p.Image))] {
		return true
	}
	return p.ImagePath != "" && s.bases[harnessASCIILower(harnessBase(p.ImagePath))]
}

func (s harnessImageSetT) matches(imagePath string) bool {
	norm, _, ok := normalizeHarnessImagePath(imagePath)
	return ok && s.paths[norm]
}

// --- scan core ------------------------------------------------------------

type harnessScanResult struct {
	scan      HarnessImageScan
	fresh     map[int]ProcInfo // inspected identity (List PPID merged)
	inScope   map[int]bool
	owned     map[int]bool
	roots     map[int]bool
	depth     map[int]int
	ancestry  map[int]bool
	ownUser   string
	set       harnessImageSetT
	processes map[int]HarnessImageProcess
}

func (r harnessScanResult) process(pid int) HarnessImageProcess {
	return r.processes[pid]
}

// confirmedTargets are the in-scope, non-owned, non-ancestry processes
// whose fresh incarnation exactly matches a confirmation, children-first.
func (r harnessScanResult) confirmedTargets(confirmed map[int]string) []ProcInfo {
	var out []ProcInfo
	for pid := range r.inScope {
		p := r.fresh[pid]
		birth, ok := confirmed[pid]
		if !ok || r.owned[pid] || r.ancestry[pid] || p.Birth == "" || p.Birth != birth {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if r.depth[out[i].PID] != r.depth[out[j].PID] {
			return r.depth[out[i].PID] > r.depth[out[j].PID]
		}
		return out[i].PID < out[j].PID
	})
	return out
}

// harnessScan enumerates once and proves scope. known (pid -> birth,
// updated in place; nil for read-only scans) carries in-scope
// incarnations from earlier scans of one stop call; confirmed admits
// orphaned confirmed incarnations whose parent link is proven dead.
func harnessScan(ctx context.Context, backend CutoverBackend, set harnessImageSetT, ownedPIDs []int, known map[int]string, confirmed map[int]string) (harnessScanResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res := harnessScanResult{
		fresh:     map[int]ProcInfo{},
		inScope:   map[int]bool{},
		owned:     map[int]bool{},
		roots:     map[int]bool{},
		depth:     map[int]int{},
		set:       set,
		processes: map[int]HarnessImageProcess{},
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	procs, err := backend.List(ctx)
	if err != nil {
		return res, fmt.Errorf("wsproctree: harness image census: %w", err)
	}
	if len(procs) > cutoverMaxProcs {
		return res, fmt.Errorf("%w: process table exceeds %d entries", ErrIncompleteProof, cutoverMaxProcs)
	}
	ownUser, userErr := backend.CurrentUser(ctx)
	if userErr != nil {
		ownUser = ""
	}
	res.ownUser = ownUser
	selfPID := backend.SelfPID()

	byPID := make(map[int]ProcInfo, len(procs))
	children := map[int][]int{}
	order := make([]int, 0, len(procs))
	for _, p := range procs {
		if p.PID <= 0 {
			continue
		}
		if _, dup := byPID[p.PID]; dup {
			continue
		}
		byPID[p.PID] = p
		order = append(order, p.PID)
		if p.PPID != p.PID {
			children[p.PPID] = append(children[p.PPID], p.PID)
		}
	}
	sort.Ints(order)
	for ppid := range children {
		sort.Ints(children[ppid])
	}
	ancestry, ancestryComplete := cutoverAncestry(byPID, selfPID)
	res.ancestry = ancestry
	foreign := func(uid string) bool { return ownUser != "" && uid != "" && uid != ownUser }

	var gaps []error
	if userErr != nil {
		gaps = append(gaps, fmt.Errorf("current user: %w", userErr))
	} else if ownUser == "" {
		gaps = append(gaps, errors.New("current user is unknown"))
	}
	unproven := map[int]HarnessImageProcess{}
	markUnproven := func(row ProcInfo, fresh ProcInfo, reason string) {
		if _, ok := unproven[row.PID]; ok {
			return
		}
		id := fresh
		if id.PID == 0 {
			id = row
		}
		birth := row.Birth
		if birth == "" {
			birth = id.Birth
		}
		unproven[row.PID] = HarnessImageProcess{PID: row.PID, Birth: birth, ImagePath: harnessDisplayImage(id, row)}
		gaps = append(gaps, fmt.Errorf("pid %d (%s): %s", row.PID, harnessDisplayImage(id, row), reason))
	}

	inspects := 0
	// inspect re-reads a List row with a targeted Inspect. gone means
	// the row's incarnation exited; a non-empty reason is a proof gap.
	inspect := func(row ProcInfo) (fresh ProcInfo, gone bool, reason string) {
		if inspects >= harnessMaxInspect {
			return ProcInfo{}, false, fmt.Sprintf("targeted inspection budget (%d) exhausted", harnessMaxInspect)
		}
		inspects++
		f, found, err := backend.Inspect(ctx, row.PID)
		if err != nil {
			return ProcInfo{}, false, fmt.Sprintf("inspect failed: %v", err)
		}
		if !found || f.Zombie {
			return ProcInfo{}, true, ""
		}
		if row.Birth != "" && f.Birth != "" && f.Birth != row.Birth {
			return f, false, "pid changed incarnation during the scan"
		}
		if row.UID != "" && f.UID != "" && f.UID != row.UID {
			return f, false, "owner changed during the scan"
		}
		f.PID = row.PID
		f.PPID = row.PPID // Inspect carries no parent; List supplies it
		if f.Birth == "" {
			f.Birth = row.Birth
		}
		if f.BirthTime.IsZero() {
			f.BirthTime = row.BirthTime
		}
		if f.UID == "" {
			f.UID = row.UID
		}
		if f.Image == "" {
			f.Image = row.Image
		}
		return f, false, ""
	}
	// identityGap reports why a same-user candidate cannot be in scope.
	identityGap := func(f ProcInfo) string {
		switch {
		case !ancestryComplete:
			return "self ancestry chain is absent or incomplete"
		case ownUser == "":
			return "current user unknown; same-user proof unavailable"
		case f.UID == "":
			return "owner is unverifiable"
		case f.Birth == "":
			return "birth is unverifiable"
		}
		return ""
	}

	ancestryRoots := map[int]bool{}
	// Roots: exact normalized image path, proven by Inspect.
	for _, pid := range order {
		row := byPID[pid]
		if row.Zombie || !set.baseCandidate(row) || foreign(row.UID) {
			continue
		}
		f, gone, reason := inspect(row)
		if gone {
			continue
		}
		if reason != "" {
			markUnproven(row, f, reason)
			continue
		}
		if f.ImagePath == "" {
			markUnproven(row, f, "image path is unverifiable")
			continue
		}
		if _, _, ok := normalizeHarnessImagePath(f.ImagePath); !ok {
			markUnproven(row, f, "image path is not a normalizable absolute path")
			continue
		}
		if !set.matches(f.ImagePath) || foreign(f.UID) {
			continue // same base name, different executable or user
		}
		if ancestry[pid] {
			// Our own launcher runs this image: it blocks the update
			// but is never terminated; report it and its subtree owned.
			ancestryRoots[pid] = true
			res.inScope[pid] = true
			res.roots[pid] = true
			res.fresh[pid] = f
			continue
		}
		if r := identityGap(f); r != "" {
			markUnproven(row, f, r)
			continue
		}
		res.inScope[pid] = true
		res.roots[pid] = true
		res.fresh[pid] = f
	}

	admit := func(pid int, birth string, orphanOnly bool) {
		row, ok := byPID[pid]
		if !ok || row.Zombie || ancestry[pid] || res.inScope[pid] {
			return
		}
		if _, ok := unproven[pid]; ok {
			return
		}
		if birth == "" || row.Birth != birth || foreign(row.UID) {
			return
		}
		if orphanOnly && !harnessParentLinkDead(byPID, row) {
			return // parent alive and not in scope: not a harness descendant
		}
		f, gone, reason := inspect(row)
		if gone || foreign(f.UID) {
			return
		}
		if reason != "" {
			markUnproven(row, f, reason)
			return
		}
		if f.Birth != birth {
			return
		}
		if r := identityGap(f); r != "" {
			markUnproven(row, f, r)
			return
		}
		res.inScope[pid] = true
		res.fresh[pid] = f
	}
	// Incarnations already in scope earlier in this stop call stay in
	// scope while PID+birth match, even when reparented or orphaned.
	knownPIDs := make([]int, 0, len(known))
	for pid := range known {
		knownPIDs = append(knownPIDs, pid)
	}
	sort.Ints(knownPIDs)
	for _, pid := range knownPIDs {
		admit(pid, known[pid], false)
	}

	// Confirmed orphans: a confirmed incarnation whose harness root
	// exited before this call (parent link proven dead); admitted
	// before the closure so their own descendants stay in scope.
	if len(confirmed) > 0 {
		confirmedPIDs := make([]int, 0, len(confirmed))
		for pid := range confirmed {
			confirmedPIDs = append(confirmedPIDs, pid)
		}
		sort.Ints(confirmedPIDs)
		for _, pid := range confirmedPIDs {
			admit(pid, confirmed[pid], true)
		}
	}

	// Descendant closure over birth-order-valid parent links.
	type frame struct {
		pid     int
		blocked bool
	}
	queue := make([]frame, 0, len(res.inScope))
	visited := map[int]bool{}
	for _, pid := range order {
		if res.inScope[pid] {
			queue = append(queue, frame{pid: pid})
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
			row, ok := byPID[kid]
			if !ok || row.Zombie || !parentBornBeforeChild(parent, row) {
				continue
			}
			visited[kid] = true
			if res.inScope[kid] {
				queue = append(queue, frame{pid: kid})
				continue
			}
			if foreign(row.UID) {
				queue = append(queue, frame{pid: kid, blocked: u.blocked}) // through-node only
				continue
			}
			if u.blocked {
				markUnproven(row, ProcInfo{}, "descendant of an unproven process")
				queue = append(queue, frame{pid: kid, blocked: true})
				continue
			}
			f, gone, reason := inspect(row)
			if gone {
				continue
			}
			if reason == "" && foreign(f.UID) {
				queue = append(queue, frame{pid: kid})
				continue
			}
			if reason == "" {
				reason = identityGap(f)
			}
			if reason != "" {
				markUnproven(row, f, reason)
				queue = append(queue, frame{pid: kid, blocked: true})
				continue
			}
			res.inScope[kid] = true
			res.fresh[kid] = f
			queue = append(queue, frame{pid: kid})
		}
	}

	// Owned closure: owned PIDs, our own process, and harness roots in
	// our own ancestry, with their birth-order-valid descendants.
	ownedSeeds := append([]int{selfPID}, ownedPIDs...)
	for pid := range ancestryRoots {
		ownedSeeds = append(ownedSeeds, pid)
	}
	ownedQueue := make([]int, 0, len(ownedSeeds))
	for _, pid := range ownedSeeds {
		if _, ok := byPID[pid]; ok && !res.owned[pid] {
			res.owned[pid] = true
			ownedQueue = append(ownedQueue, pid)
		}
	}
	for i := 0; i < len(ownedQueue); i++ {
		parent := byPID[ownedQueue[i]]
		for _, kid := range children[parent.PID] {
			row, ok := byPID[kid]
			if !ok || res.owned[kid] || !parentBornBeforeChild(parent, row) {
				continue
			}
			res.owned[kid] = true
			ownedQueue = append(ownedQueue, kid)
		}
	}

	// Depth (count of in-scope ancestors over valid links) orders
	// children-first termination.
	for pid := range res.inScope {
		steps, depth := 0, 0
		seen := map[int]bool{pid: true}
		for cur := pid; ; {
			ppid := byPID[cur].PPID
			par, ok := byPID[ppid]
			if !ok || ppid == cur || seen[ppid] || !parentBornBeforeChild(par, byPID[cur]) {
				break
			}
			steps++
			if res.inScope[ppid] {
				depth = steps
			}
			seen[ppid] = true
			cur = ppid
		}
		res.depth[pid] = depth
	}

	for pid := range res.inScope {
		f := res.fresh[pid]
		proc := HarnessImageProcess{PID: pid, Birth: f.Birth, ImagePath: harnessDisplayImage(f, byPID[pid]), Owned: res.owned[pid]}
		res.processes[pid] = proc
		res.scan.Processes = append(res.scan.Processes, proc)
		if known != nil && f.Birth != "" && !ancestry[pid] {
			known[pid] = f.Birth
		}
	}
	if known != nil {
		for pid := range known {
			if !res.inScope[pid] {
				delete(known, pid)
			}
		}
	}
	for _, p := range unproven {
		res.scan.Unproven = append(res.scan.Unproven, p)
	}
	sort.Slice(res.scan.Processes, func(i, j int) bool { return res.scan.Processes[i].PID < res.scan.Processes[j].PID })
	sort.Slice(res.scan.Unproven, func(i, j int) bool { return res.scan.Unproven[i].PID < res.scan.Unproven[j].PID })
	if len(gaps) > 0 {
		return res, errors.Join(append([]error{ErrIncompleteProof}, gaps...)...)
	}
	return res, nil
}

// harnessParentLinkDead reports whether row's parent link is proven
// not to name a live creator: the parent PID is absent from a complete
// snapshot, or the PID was recycled by a process born after row.
func harnessParentLinkDead(byPID map[int]ProcInfo, row ProcInfo) bool {
	if row.PPID <= 0 || row.PPID == row.PID {
		return false
	}
	par, ok := byPID[row.PPID]
	if !ok {
		return true
	}
	return parentProvenAfterChild(par, row)
}

func harnessDisplayImage(f, row ProcInfo) string {
	switch {
	case f.ImagePath != "":
		return f.ImagePath
	case row.ImagePath != "":
		return row.ImagePath
	case f.Image != "":
		return f.Image
	case row.Image != "":
		return row.Image
	}
	return "unknown"
}

// terminateHarnessOne re-proves p immediately before signalling: a
// fresh Inspect must name the same incarnation (equal nonempty birth),
// the same owner as the current user, a non-ancestry process, and the
// same image path proof (roots: still an exact image-set path; others:
// the scanned path when one was recorded). A gone or reused PID is a
// no-op (ok=false, no denial); unprovable identity is a denial.
func terminateHarnessOne(ctx context.Context, backend CutoverBackend, res harnessScanResult, p ProcInfo, force bool) (bool, error) {
	fresh, found, err := backend.Inspect(ctx, p.PID)
	if err != nil {
		return false, fmt.Errorf("wsproctree: re-inspect pid %d before harness kill: %w", p.PID, err)
	}
	if !found || fresh.Zombie {
		return false, nil
	}
	if res.ancestry[p.PID] || res.owned[p.PID] {
		return false, nil
	}
	if p.Birth == "" || fresh.Birth == "" {
		return false, fmt.Errorf("wsproctree: pid %d birth is unverifiable at harness kill time", p.PID)
	}
	if fresh.Birth != p.Birth {
		return false, nil // PID reused; the confirmed incarnation is gone
	}
	if fresh.UID == "" || res.ownUser == "" || fresh.UID != res.ownUser {
		return false, fmt.Errorf("wsproctree: pid %d owner is not proven same-user at harness kill time", p.PID)
	}
	if res.roots[p.PID] {
		if fresh.ImagePath == "" || !res.set.matches(fresh.ImagePath) {
			return false, fmt.Errorf("wsproctree: pid %d no longer runs a harness image path at kill time", p.PID)
		}
	} else if p.ImagePath != "" {
		want, _, wok := normalizeHarnessImagePath(p.ImagePath)
		got, _, gok := normalizeHarnessImagePath(fresh.ImagePath)
		if !wok || !gok || want != got {
			return false, fmt.Errorf("wsproctree: pid %d image path changed before harness kill", p.PID)
		}
	}
	fresh.PID = p.PID
	fresh.PPID = p.PPID
	if err := backend.Terminate(ctx, fresh, force); err != nil {
		return false, fmt.Errorf("wsproctree: terminate pid %d: %w", p.PID, err)
	}
	return true, nil
}
