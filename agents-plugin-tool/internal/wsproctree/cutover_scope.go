package wsproctree

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// computeCutoverScope is the pure scoping core for a non-default,
// cache-isolated target without records or relay state; see
// computeCutoverScopePolicy.
func computeCutoverScope(procs []ProcInfo, bases []string, ownUser string, selfPID int, known map[int]cutoverKnown) cutoverScopeResult {
	return computeCutoverScopePolicy(procs, bases, ownUser, selfPID, known, relayAncestryState{}, cutoverPolicy{})
}

// computeCutoverScopePolicy computes one census: OS-verified roots
// (canonical family image, Go holder launch argv, strict legacy Python
// holder argv) admitted by policy, closed under descendants with valid
// parent links and under previously known (reparented) incarnations,
// minus self/ancestry, partitioned into killable (proven same-user with
// nonempty birth) and blocked (candidate proof failed). Processes
// proven foreign-owned are excluded entirely — never killed, never
// blocking — while traversal still passes through them to owned
// descendants of an owned root. ownUser == "" blocks every candidate.
//
// Under ScopeCacheIsolated a process attributed to another cache root
// (Other) is excluded before any proof-gap check and is a barrier: the
// closure stops there, and Unknown roots and carried incarnations below
// it are excluded too. A Target below an Other stays its own root.
// Unknown is a root only on the user's real default cache root. Under
// ScopeGlobalSameUser every same-user root is admitted.
//
// relay is the committed relay ancestry input (see
// applyRelayAncestry): an accepted, re-proven attestation widens the
// exclusion set by the attested starter and its kernel ancestor chain;
// an unprovable attestation, an incomplete attested chain, or a
// rejected attestation with an older possible starter alive makes
// ancestry incomplete, blocking every kill.
func computeCutoverScopePolicy(procs []ProcInfo, bases []string, ownUser string, selfPID int, known map[int]cutoverKnown, relay relayAncestryState, policy cutoverPolicy) cutoverScopeResult {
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
	ancestryGap := "self ancestry chain is absent or incomplete"
	if ancestryComplete {
		var relayGap string
		ancestry, ancestryComplete, relayGap = applyRelayAncestry(byPID, selfPID, ownUser, ancestry, relay)
		if !ancestryComplete {
			ancestryGap = relayGap
		}
	}
	table := attributeCutoverTable(byPID, bases, ownUser, policy)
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
	reasons := map[int]cutoverAttribution{}
	var spared []ProcInfo // logged after the closure settles
	inScope := map[int]bool{}
	seen := map[int]bool{}
	for _, p := range procs {
		if p.PID <= 0 || p.Zombie || ancestry[p.PID] || seen[p.PID] {
			continue
		}
		seen[p.PID] = true
		if table.other[p.PID] {
			delete(known, p.PID)
			policy.audit.emitSkip(p, reasonSkippedOther, table.attrs[p.PID].evidence, "skipped")
			continue
		}
		kind, isRoot := osRootKind(p, bases)
		if !policy.isolated() {
			kind, isRoot = anyCacheRootKind(p)
		}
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
			addBlocked(p, ancestryGap)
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
			attr := table.attrs[p.PID]
			if ok, _, _ := table.admits(p.PID, attr, policy); !ok {
				spared = append(spared, p)
				continue
			}
			inScope[p.PID] = true
			kinds[p.PID] = kind
			reason, evidence := cutoverKillReason(kind, attr, policy)
			reasons[p.PID] = cutoverAttribution{reason: reason, evidence: evidence}
		}
	}

	// Remembered incarnations from earlier rounds: resurrect at their
	// stored depth with ownership and birth re-proven against this
	// snapshot. Stale entries (absent, reused, foreign, unverifiable)
	// are dropped, never tracked forward.
	for pid, k := range known {
		p, ok := byPID[pid]
		if !ok || p.Zombie || ancestry[pid] || table.other[pid] {
			delete(known, pid)
			continue
		}
		if table.attrs[pid].class != attrTarget && p.Birth == k.birth && !foreign(p) && table.otherAncestor(pid) != 0 {
			delete(known, pid)
			spared = append(spared, p)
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
			addBlocked(p, ancestryGap)
			delete(known, pid)
		case ownUser == "" || p.UID == "":
			addBlocked(p, "known descendant owner is unverifiable")
			delete(known, pid)
		default:
			inScope[pid] = true
			if _, isRoot := kinds[pid]; !isRoot {
				reasons[pid] = cutoverAttribution{reason: reasonDescendant, evidence: "carried:known-incarnation"}
			}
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
			if ancestry[kid] || visited[kid] || table.other[kid] {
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
				addBlocked(child, ancestryGap)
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
				reasons[kid] = cutoverAttribution{reason: reasonDescendant, evidence: "parent:pid=" + strconv.Itoa(u.pid)}
				queue = append(queue, frame{pid: kid})
			}
		}
	}

	for _, p := range spared {
		if _, isBlocked := blockedReason[p.PID]; !inScope[p.PID] && !isBlocked {
			table.emitSpared(policy.audit, p)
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
	for _, p := range blocked {
		policy.audit.emitSkip(p, reasonProofGap, proofGapEvidence(table.attrs[p.PID]), "blocked-proof-gap")
	}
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
		attrs:     table.attrs,
		reasons:   reasons,
		policy:    policy,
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

// anyCacheRootKind is osRootKind without a cache-root restriction, for
// ScopeGlobalSameUser.
func anyCacheRootKind(p ProcInfo) (rootKind, bool) {
	if canonicalFamilyImage(p) {
		if _, ok := extractGoHolderCacheDir(p.Cmdline); ok && p.CmdlineKnown {
			return rootGoHolder, true
		}
		return rootImage, true
	}
	if _, ok := extractLegacyHolderBase(p); ok {
		return rootLegacy, true
	}
	return 0, false
}

func proofGapEvidence(attr cutoverAttribution) string {
	if attr.class == attrTarget {
		return attr.evidence
	}
	return "none:unverifiable"
}

func survivorImage(p ProcInfo) string {
	if p.ImagePath != "" {
		if base := cutoverPathBase(p.ImagePath); base != "" && base != "." {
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
	name = strings.ToLower(strings.TrimSpace(cutoverPathBase(name)))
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
		return matchCutoverImageName(cutoverPathBase(p.ImagePath))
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
	return isPythonImageName(p.Image) || isPythonImageName(cutoverPathBase(p.ImagePath))
}

// isTruncatedCutoverImageName reports the 15-byte Linux comm truncation
// of every dashboard-family name. Such a row is only a candidate: it
// becomes killable solely when a canonical basename accompanies it
// (image path or argv0), which canonicalFamilyImage/osRootKind check.
func isTruncatedCutoverImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(cutoverPathBase(name)))
	name = strings.TrimSuffix(name, ".exe")
	return name == "ws-mcp-dashboar"
}

var pythonImagePattern = regexp.MustCompile(`^pythonw?(\d+(\.\d+)*)?$`)

// isPythonImageName reports whether an executable base name belongs to
// a Python interpreter (python, python3.11, pythonw, py, ...). It only
// gates argv verification; a python image alone is never in scope.
func isPythonImageName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(cutoverPathBase(name)))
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
