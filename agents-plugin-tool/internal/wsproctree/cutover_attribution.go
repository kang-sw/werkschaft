package wsproctree

// Cache-root attribution for cutover scoping: which cache root does an
// already name-proven process serve? A process is Target, Other, or
// Unknown by strict evidence precedence:
//
//  1. holder argv (Go holder --cache-dir, legacy Python holder --dir),
//  2. image path below <cacheRoot>/dashboard/(bin|launcher),
//  3. the target's own endpoint/holder records, only for a process that
//     1 and 2 left Unknown.
//
// Records never nominate a PID and never override evidence 1 or 2, so a
// planted record cannot widen kill scope. Environment variables are not
// evidence on any platform.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type cutoverAttrClass int

const (
	attrUnknown cutoverAttrClass = iota
	attrTarget
	attrOther
)

// cutoverAttribution is one classification plus its audit wording.
type cutoverAttribution struct {
	class    cutoverAttrClass
	reason   string
	evidence string
}

const (
	reasonSkippedOther   = "skipped-other"
	reasonSkippedUnknown = "skipped-unknown"
	reasonOtherBarrier   = "other-barrier"
	reasonProofGap       = "proof-gap"
	reasonDescendant     = "descendant"
	reasonStalledStarter = "stalled-starter"
	reasonDefaultUnknown = "default-root-unknown"

	evidenceUnmarked        = "none:unmarked"
	evidenceDefaultUnmarked = "default-root:unmarked"
	evidenceProvenOther     = "inspect:proven-other"
)

func otherAttribution(evidence string) cutoverAttribution {
	return cutoverAttribution{class: attrOther, reason: reasonSkippedOther, evidence: evidence}
}

// classifyCutoverAttribution attributes p to the target cache root.
// Only a canonical family image or a strict legacy Python holder can be
// anything but Unknown.
func classifyCutoverAttribution(p ProcInfo, targetStateDir string, bases []string, records *cutoverTargetRecords) cutoverAttribution {
	unknown := cutoverAttribution{class: attrUnknown, reason: reasonSkippedUnknown, evidence: evidenceUnmarked}
	if !canonicalFamilyImage(p) {
		if base, ok := extractLegacyHolderBase(p); ok {
			if cutoverBaseMatches(base, bases) {
				return cutoverAttribution{class: attrTarget, reason: "legacy-holder", evidence: "argv:legacy-holder:target"}
			}
			return otherAttribution("argv:legacy-holder:other")
		}
		return unknown
	}
	if p.CmdlineKnown {
		if dir, ok := extractGoHolderCacheDir(p.Cmdline); ok {
			if cutoverBaseMatches(dir, bases) {
				return cutoverAttribution{class: attrTarget, reason: "go-holder", evidence: "argv:go-holder:target"}
			}
			return otherAttribution("argv:go-holder:other")
		}
	}
	if targetStateDir != "" && cutoverPathIsAbs(p.ImagePath) {
		target := cutoverAttribution{class: attrTarget, reason: "image-root", evidence: "image-path:target"}
		for _, sub := range []string{"bin", "launcher"} {
			if cutoverPathHasDirPrefix(p.ImagePath, filepath.Join(targetStateDir, sub)) {
				return target
			}
		}
		roots := cutoverDashboardImageRoots(p.ImagePath)
		for _, root := range roots {
			if cutoverPathEqual(root, targetStateDir) {
				return target
			}
		}
		if len(roots) > 0 {
			return otherAttribution("image-path:other")
		}
	}
	if evidence, ok := records.corroborate(p); ok {
		return cutoverAttribution{class: attrTarget, reason: "record-corroborated", evidence: evidence}
	}
	return unknown
}

// cutoverBaseMatches never resolves a relative argv path: the target
// process's working directory is not ours.
func cutoverBaseMatches(dir string, bases []string) bool {
	if !cutoverPathIsAbs(dir) {
		return false
	}
	for _, base := range bases {
		if cutoverPathEqual(dir, base) {
			return true
		}
	}
	return false
}

// cutoverDashboardImageRoots returns every <prefix>/dashboard that has
// a bin/ or launcher/ directory containing the absolute image path.
func cutoverDashboardImageRoots(image string) []string {
	clean, shaped := cleanWindowsCutoverPath(image)
	sep, equal := `\`, cutoverASCIIEqualFold
	if !shaped {
		clean, sep = filepath.Clean(image), string(filepath.Separator)
		equal = func(a, b string) bool { return a == b }
	}
	comps := strings.Split(clean, sep)
	var roots []string
	for i := 1; i+2 < len(comps); i++ {
		if !equal(comps[i], "dashboard") || !(equal(comps[i+1], "bin") || equal(comps[i+1], "launcher")) {
			continue
		}
		if strings.Join(comps[:i], sep) == "" {
			continue
		}
		roots = append(roots, strings.Join(comps[:i+1], sep))
	}
	return roots
}

// --- paths ------------------------------------------------------------

// isWindowsShapedCutoverPath recognizes absolute Windows path forms on
// every host, so Windows rows classify identically in tests anywhere.
func isWindowsShapedCutoverPath(p string) bool {
	if len(p) >= 3 && isCutoverASCIILetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return true
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `\??\`) {
		return true
	}
	return runtime.GOOS == "windows" && strings.HasPrefix(p, "//")
}

// cleanWindowsCutoverPath lexically cleans a Windows-shaped path:
// backslash separators, no \\?\ or \??\ prefix, no "." or ".."
// components. Case is preserved; ok is false for any other shape.
func cleanWindowsCutoverPath(p string) (string, bool) {
	if !isWindowsShapedCutoverPath(p) {
		return "", false
	}
	w := strings.ReplaceAll(p, "/", `\`)
	lower := harnessASCIILower(w)
	switch {
	case strings.HasPrefix(lower, `\\?\unc\`), strings.HasPrefix(lower, `\??\unc\`):
		w = `\\` + w[len(`\\?\unc\`):]
	case strings.HasPrefix(w, `\\?\`), strings.HasPrefix(w, `\??\`):
		w = w[len(`\\?\`):]
	}
	root, keep := "", 0
	switch {
	case strings.HasPrefix(w, `\\`):
		root, w, keep = `\\`, w[2:], 2 // server and share are never popped
	case len(w) >= 2 && isCutoverASCIILetter(w[0]) && w[1] == ':':
		root, w = w[:2]+`\`, w[2:]
	}
	var comps []string
	for _, c := range strings.Split(w, `\`) {
		switch c {
		case "", ".":
		case "..":
			if len(comps) > keep {
				comps = comps[:len(comps)-1]
			}
		default:
			comps = append(comps, c)
		}
	}
	return root + strings.Join(comps, `\`), true
}

func cutoverPathIsAbs(p string) bool {
	return p != "" && (isWindowsShapedCutoverPath(p) || filepath.IsAbs(p))
}

// absCutoverPath is filepath.Abs that leaves Windows-shaped paths alone.
func absCutoverPath(p string) (string, error) {
	if w, ok := cleanWindowsCutoverPath(p); ok {
		return w, nil
	}
	return filepath.Abs(p)
}

// cutoverSplitPath returns the cleaned parent directory and base name.
func cutoverSplitPath(p string) (dir, base string) {
	w, ok := cleanWindowsCutoverPath(p)
	if !ok {
		clean := filepath.Clean(p)
		return filepath.Dir(clean), filepath.Base(clean)
	}
	i := strings.LastIndexByte(w, '\\')
	dir, base = w[:i+1], w[i+1:]
	if len(dir) > 3 {
		dir = strings.TrimSuffix(dir, `\`)
	}
	return dir, base
}

func cutoverPathBase(p string) string {
	if isWindowsShapedCutoverPath(p) {
		_, base := cutoverSplitPath(p)
		return base
	}
	return filepath.Base(p)
}

// resolveCutoverPathPrefix resolves symlinks in the longest existing
// prefix (as wsstate does for the cache home), so /var and /private/var
// agree even while the leaf does not exist.
func resolveCutoverPathPrefix(abs string) string {
	evaluated, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return evaluated
	}
	missing := ""
	for prefix := abs; errors.Is(err, os.ErrNotExist); {
		parent := filepath.Dir(prefix)
		if parent == prefix {
			break
		}
		missing = filepath.Join(filepath.Base(prefix), missing)
		prefix = parent
		if evaluated, err = filepath.EvalSymlinks(prefix); err == nil {
			return filepath.Join(evaluated, missing)
		}
	}
	return abs
}

// cutoverPathKey is the comparison key of p. Windows-shaped paths fold
// ASCII case only, so Unicode lookalikes never alias.
func cutoverPathKey(p string, resolve bool) string {
	if abs, err := absCutoverPath(p); err == nil {
		p = abs
	}
	if w, ok := cleanWindowsCutoverPath(p); ok {
		if resolve && runtime.GOOS == "windows" {
			if c, ok := cleanWindowsCutoverPath(resolveCutoverPathPrefix(w)); ok {
				w = c
			}
		}
		return harnessASCIILower(w)
	}
	if resolve {
		p = resolveCutoverPathPrefix(p)
	}
	return filepath.Clean(p)
}

// cutoverPathEqual reports whether two paths name the same location:
// equal lexical or symlink-resolved keys, or the same existing file.
func cutoverPathEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if cutoverPathKey(a, false) == cutoverPathKey(b, false) || cutoverPathKey(a, true) == cutoverPathKey(b, true) {
		return true
	}
	if runtime.GOOS != "windows" && (isWindowsShapedCutoverPath(a) || isWindowsShapedCutoverPath(b)) {
		return false
	}
	ia, ea := os.Stat(a)
	ib, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(ia, ib)
}

// cutoverPathHasDirPrefix reports whether child lies strictly below
// dir. The leaf itself is not resolved: an executable is attributed by
// where it was launched from.
func cutoverPathHasDirPrefix(child, dir string) bool {
	if child == "" || dir == "" {
		return false
	}
	below := func(c, d string) bool {
		sep := string(filepath.Separator)
		if isWindowsShapedCutoverPath(d) {
			sep = `\`
		}
		d = strings.TrimSuffix(d, sep) + sep
		return len(c) > len(d) && strings.HasPrefix(c, d)
	}
	if below(cutoverPathKey(child, false), cutoverPathKey(dir, false)) {
		return true
	}
	parent, base := cutoverSplitPath(child)
	key := cutoverPathKey(parent, true)
	if isWindowsShapedCutoverPath(key) {
		key = strings.TrimSuffix(key, `\`) + `\` + harnessASCIILower(base)
	} else {
		key = filepath.Join(key, base)
	}
	return below(key, cutoverPathKey(dir, true))
}

// --- real default cache root --------------------------------------------

// cutoverDefaultRootSeam overrides default-root detection in tests; nil
// members select production behaviour.
type cutoverDefaultRootSeam struct {
	homeDir func() (string, error)
	matches func(targetStateDir string) bool
}

var (
	cutoverDefaultRootMu   sync.RWMutex
	cutoverDefaultRootHook cutoverDefaultRootSeam
)

func installCutoverDefaultRoot(seam cutoverDefaultRootSeam) (restore func()) {
	cutoverDefaultRootMu.Lock()
	prev := cutoverDefaultRootHook
	cutoverDefaultRootHook = seam
	cutoverDefaultRootMu.Unlock()
	return func() {
		cutoverDefaultRootMu.Lock()
		cutoverDefaultRootHook = prev
		cutoverDefaultRootMu.Unlock()
	}
}

// isDefaultCutoverStateDir reports whether targetStateDir belongs to
// the OS account's real default cache root. The home comes from the
// user database, never $HOME/%USERPROFILE%; any doubt is non-default,
// which only ever narrows scope.
func isDefaultCutoverStateDir(targetStateDir string) bool {
	cutoverDefaultRootMu.RLock()
	seam := cutoverDefaultRootHook
	cutoverDefaultRootMu.RUnlock()
	if seam.matches != nil {
		return seam.matches(targetStateDir)
	}
	homeDir := seam.homeDir
	if homeDir == nil {
		homeDir = osRealUserHomeDir
	}
	home, err := homeDir()
	if err != nil || !cutoverPathIsAbs(home) {
		return false
	}
	return cutoverPathEqual(targetStateDir, filepath.Join(home, ".cache", wsstate.DefaultCacheDirName, "dashboard"))
}

// --- corroborating target records -----------------------------------------

const (
	cutoverRecordMaxBytes = 64 << 10
	cutoverRecordMaxFiles = 256
	// cutoverRecordMaxEntries bounds the directory read itself.
	cutoverRecordMaxEntries = 4096
	// cutoverEndpointSlack covers endpoint.json's one-second precision.
	cutoverEndpointSlack = time.Second
)

// cutoverRecord holds the only fields ever decoded from a record; the
// bearer token beside them is deliberately absent.
type cutoverRecord struct {
	PID        int    `json:"pid"`
	StartedAt  string `json:"started_at"`
	StartTicks uint64 `json:"start_ticks"`
	started    time.Time
}

// cutoverTargetRecords lazily reads the target's records, at most once
// per census and only when some process is still Unknown.
type cutoverTargetRecords struct {
	stateDir string
	bases    []string
	ownUser  string
	loaded   bool
	endpoint *cutoverRecord
	holders  map[int][]cutoverRecord
}

func newCutoverTargetRecords(stateDir string, bases []string, ownUser string) *cutoverTargetRecords {
	return &cutoverTargetRecords{stateDir: stateDir, bases: bases, ownUser: ownUser}
}

func (r *cutoverTargetRecords) load() {
	if r.loaded {
		return
	}
	r.loaded = true
	if rec, ok := readCutoverRecord(filepath.Join(r.stateDir, "endpoint.json")); ok {
		r.endpoint = &rec
	}
	r.holders = map[int][]cutoverRecord{}
	for _, base := range r.bases {
		for _, sub := range []string{"", "pty", "shards"} {
			for _, path := range cutoverRecordFiles(filepath.Join(base, cutoverGoHoldersDir, sub)) {
				if rec, ok := readCutoverRecord(path); ok {
					r.holders[rec.PID] = append(r.holders[rec.PID], rec)
				}
			}
		}
	}
}

// corroborate matches an already name-proven same-user process against
// the target's records by PID and birth.
func (r *cutoverTargetRecords) corroborate(p ProcInfo) (string, bool) {
	if r == nil || r.stateDir == "" || p.Birth == "" || r.ownUser == "" || p.UID != r.ownUser {
		return "", false
	}
	r.load()
	// endpoint.json is stamped after startup, not at process birth, so
	// the check is one-sided: a later birth is a reused PID.
	if ep := r.endpoint; ep != nil && ep.PID == p.PID && !ep.started.IsZero() &&
		!p.BirthTime.IsZero() && !p.BirthTime.After(ep.started.Add(cutoverEndpointSlack)) {
		return "record:endpoint", true
	}
	for _, rec := range r.holders[p.PID] {
		if holderRecordBirthMatches(p, rec) {
			return "record:holder-go", true
		}
	}
	return "", false
}

func holderRecordBirthMatches(p ProcInfo, rec cutoverRecord) bool {
	ticks, err := strconv.ParseUint(p.Birth, 10, 64)
	if runtime.GOOS == "linux" || (rec.StartTicks != 0 && err == nil) {
		return err == nil && rec.StartTicks != 0 && ticks == rec.StartTicks
	}
	return !rec.started.IsZero() && !p.BirthTime.IsZero() && p.BirthTime.Equal(rec.started)
}

// readCutoverRecord reads one bounded regular file. Any defect is "no
// evidence": a corrupt record never blocks the census.
func readCutoverRecord(path string) (cutoverRecord, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > cutoverRecordMaxBytes {
		return cutoverRecord{}, false
	}
	f, err := wsstate.OpenReadShared(path)
	if err != nil {
		return cutoverRecord{}, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, cutoverRecordMaxBytes+1))
	if err != nil || len(raw) > cutoverRecordMaxBytes {
		return cutoverRecord{}, false
	}
	var rec cutoverRecord
	if json.Unmarshal(raw, &rec) != nil || rec.PID <= 0 {
		return cutoverRecord{}, false
	}
	rec.started, _ = time.Parse(time.RFC3339Nano, rec.StartedAt)
	return rec, true
}

func cutoverRecordFiles(dir string) []string {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(cutoverRecordMaxEntries)
	sort.Strings(names)
	var out []string
	for _, name := range names {
		if len(out) == cutoverRecordMaxFiles {
			break
		}
		if strings.HasSuffix(name, ".json") {
			out = append(out, filepath.Join(dir, name))
		}
	}
	return out
}

// --- process-table attribution -----------------------------------------------

// cutoverPolicy is the caller's scope plus the state one operation
// carries across its rounds. The zero value is an isolated, non-default
// target without records or audit.
type cutoverPolicy struct {
	scope          CutoverScope
	targetStateDir string
	isDefaultRoot  bool
	records        *cutoverTargetRecords
	// provenOther maps PID to the birth of a process proven Other
	// earlier in this operation, so a later failed argv read cannot
	// turn it back into Unknown.
	provenOther map[int]string
	audit       *cutoverAuditEmitter
}

func (p cutoverPolicy) isolated() bool { return p.scope != ScopeGlobalSameUser }

// cutoverTable is one process snapshot with its attributions. other is
// the barrier set; it stays empty under ScopeGlobalSameUser.
type cutoverTable struct {
	byPID map[int]ProcInfo
	attrs map[int]cutoverAttribution
	other map[int]bool
}

// attributeCutoverTable classifies every live, not proven-foreign row,
// including our own ancestry: an Other ancestor of self still shields
// its other children.
func attributeCutoverTable(byPID map[int]ProcInfo, bases []string, ownUser string, policy cutoverPolicy) *cutoverTable {
	t := &cutoverTable{byPID: byPID, attrs: map[int]cutoverAttribution{}, other: map[int]bool{}}
	for pid, p := range byPID {
		if p.Zombie || (ownUser != "" && p.UID != "" && p.UID != ownUser) {
			continue
		}
		attr := classifyCutoverAttribution(p, policy.targetStateDir, bases, policy.records)
		if policy.isolated() {
			if birth, ok := policy.provenOther[pid]; ok && p.Birth != "" {
				if birth != p.Birth {
					delete(policy.provenOther, pid) // PID reused
				} else if attr.class != attrOther {
					attr = otherAttribution(evidenceProvenOther)
				}
			}
			if attr.class == attrOther {
				t.other[pid] = true
				if p.Birth != "" && policy.provenOther != nil {
					policy.provenOther[pid] = p.Birth
				}
			}
		}
		t.attrs[pid] = attr
	}
	return t
}

// otherAncestor returns the nearest Other ancestor of pid, or 0 when
// there is none or a Target sits between. A link is ignored only when
// the parent PID is proven recycled: the barrier spares on doubt.
func (t *cutoverTable) otherAncestor(pid int) int {
	if len(t.other) == 0 {
		return 0
	}
	seen := map[int]bool{pid: true}
	for cur := t.byPID[pid]; ; {
		par, ok := t.byPID[cur.PPID]
		if !ok || seen[par.PID] || parentProvenAfterChild(par, cur) {
			return 0
		}
		if t.other[par.PID] {
			return par.PID
		}
		if t.attrs[par.PID].class == attrTarget {
			return 0
		}
		seen[par.PID] = true
		cur = par
	}
}

// emitSpared logs a non-Other process left alone by the barrier or by
// the non-default Unknown rule.
func (t *cutoverTable) emitSpared(audit *cutoverAuditEmitter, p ProcInfo) {
	if other := t.otherAncestor(p.PID); other != 0 {
		audit.emitSkip(p, reasonOtherBarrier, "other-ancestor:pid="+strconv.Itoa(other), "skipped")
		return
	}
	audit.emitSkip(p, reasonSkippedUnknown, evidenceUnmarked, "skipped")
}

// admits reports whether attr (a fresh attribution of pid) may be
// signalled under policy, with the audit reason when it may not.
func (t *cutoverTable) admits(pid int, attr cutoverAttribution, policy cutoverPolicy) (ok bool, reason, evidence string) {
	switch {
	case !policy.isolated():
		return true, "", attr.evidence
	case attr.class == attrOther:
		return false, attr.reason, attr.evidence
	case t.other[pid]:
		return false, reasonSkippedOther, t.attrs[pid].evidence
	case attr.class == attrTarget:
		return true, "", attr.evidence
	}
	if other := t.otherAncestor(pid); other != 0 {
		return false, reasonOtherBarrier, "other-ancestor:pid=" + strconv.Itoa(other)
	}
	if !policy.isDefaultRoot {
		return false, reasonSkippedUnknown, evidenceUnmarked
	}
	return true, "", evidenceDefaultUnmarked
}

// cutoverKillReason words the audit record of an admitted root.
func cutoverKillReason(kind rootKind, attr cutoverAttribution, policy cutoverPolicy) (reason, evidence string) {
	switch {
	case attr.class == attrTarget:
		return attr.reason, attr.evidence
	case policy.isolated():
		return reasonDefaultUnknown, evidenceDefaultUnmarked
	case kind == rootGoHolder:
		return "go-holder", attr.evidence
	case kind == rootLegacy:
		return "legacy-holder", attr.evidence
	}
	return "image-root", attr.evidence
}

// refuseOther records a process that a fresh Inspect proved to serve
// another cache root: it leaves the known set and stays excluded, with
// its subtree, for the rest of the operation.
func (s cutoverScopeResult) refuseOther(fresh ProcInfo, attr cutoverAttribution) {
	delete(s.known, fresh.PID)
	if s.policy.provenOther != nil {
		s.policy.provenOther[fresh.PID] = fresh.Birth
	}
	audit := s.policy.audit
	audit.emitAttempt(fresh, reasonSkippedOther, attr.evidence, "none", "refused-other-at-kill")
	if audit != nil {
		// Later censuses must not log the same skip again.
		audit.seenSkips[cutoverSkipKey{pid: fresh.PID, birth: fresh.Birth, matchReason: reasonSkippedOther}] = true
	}
}

// refusedOther reports whether this operation proved p to be Other.
func (s cutoverScopeResult) refusedOther(p ProcInfo) bool {
	return s.policy.isolated() && p.Birth != "" && s.policy.provenOther[p.PID] == p.Birth
}

// proveHiddenOthers re-reads family processes whose listed argv or image
// path was unreadable and that have killable children. Kills run children-first,
// so an Other parent must be recognized before its subtree is
// signalled, not when its own turn comes. It reports whether any was
// refused and the scope has to be recomputed.
func proveHiddenOthers(ctx context.Context, backend CutoverBackend, scope cutoverScopeResult) bool {
	if !scope.policy.isolated() {
		return false
	}
	parents := map[int]bool{}
	for _, p := range scope.killable {
		parents[p.PPID] = true
	}
	refused := false
	for _, p := range scope.killable {
		if (p.CmdlineKnown && p.ImagePath != "") || !parents[p.PID] || !canonicalFamilyImage(p) {
			continue
		}
		fresh, found, err := backend.Inspect(ctx, p.PID)
		if err != nil || !found || fresh.Zombie || fresh.Birth == "" || fresh.Birth != p.Birth {
			continue
		}
		attr := classifyCutoverAttribution(fresh, scope.policy.targetStateDir, scope.bases, scope.policy.records)
		if attr.class == attrOther {
			scope.refuseOther(fresh, attr)
			refused = true
		}
	}
	return refused
}
