package wsdoc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func ticketStatuses(opts ticketScanOptions) []string {
	return EffectiveTicketStatuses(opts.Statuses, opts.IncludeDone, opts.IncludeDropped)
}

// EffectiveTicketStatuses is the single implementation of "which status
// directories does this request actually cover": the default open set when no
// status is named, plus the archive gating that drops an explicitly requested
// .done/.dropped unless the matching include flag is set.
//
// It is exported because a second caller outside wsdoc needs the same answer:
// the MCP layer's hidden-ticket annotation must count exactly the statuses the
// accompanying listing covered, or a listing that is empty because of the
// caller's own include flags gets blamed on the sparse-checkout scope. Sharing
// the rule keeps the two from drifting if a further archive status is ever
// added.
func EffectiveTicketStatuses(statuses []string, includeDone, includeDropped bool) []string {
	if len(statuses) == 0 {
		out := []string{"ready", "todo", "idea"}
		if includeDone {
			out = append(out, ".done")
		}
		if includeDropped {
			out = append(out, ".dropped")
		}
		return out
	}
	seen := map[string]bool{}
	out := []string{}
	for _, status := range statuses {
		normalized := normalizeTicketStatus(status)
		if normalized == "" || seen[normalized] {
			continue
		}
		if normalized == ".done" && !includeDone {
			continue
		}
		if normalized == ".dropped" && !includeDropped {
			continue
		}
		out = append(out, normalized)
		seen[normalized] = true
	}
	return out
}

func normalizeTicketStatus(status string) string {
	switch strings.TrimSpace(status) {
	case "idea", "todo", "ready", "wip":
		return strings.TrimSpace(status)
	case "done", ".done":
		return ".done"
	case "dropped", ".dropped":
		return ".dropped"
	default:
		return ""
	}
}

func ticketStatusRank(status string) int {
	switch status {
	case "ready":
		return 0
	case "todo":
		return 1
	case "idea":
		return 2
	case "wip":
		return 3
	case ".done":
		return 4
	case ".dropped":
		return 5
	default:
		return 9
	}
}

func readTicket(root, path, status string) (TicketInfo, error) {
	raw, err := readTicketFile(path)
	if err != nil {
		return TicketInfo{}, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return TicketInfo{}, err
	}
	return readTicketFromBytes(filepath.ToSlash(rel), status, string(raw)), nil
}

// readTicketFromBytes is the parse half of readTicket, taking the already-read
// text so the disk path and the index-blob path share one implementation. It
// also removes readTicket's former double read of every ticket file (once for
// the body, once inside frontmatter(path)).
func readTicketFromBytes(relPath, status, text string) TicketInfo {
	fm := frontmatterFromText(text)
	phases, resultPresent := ticketPhases(text)
	info := TicketInfo{
		Stem:          ticketStemFromRelPath(relPath),
		Path:          relPath,
		Status:        status,
		ResultPresent: resultPresent,
		Phases:        phases,
	}
	info.Title, _ = fm["title"].(string)
	info.Parent, _ = fm["parent"].(string)
	info.Related = relatedEntries(fm["related"])
	info.BlockedBy = blockedByEntries(fm["blocked-by"])
	info.Plans = scalarList(fm["plans"])
	info.Skeletons = scalarList(fm["skeletons"])
	info.Assignee = scalarList(fm["assignee"])
	info.Completed, _ = fm["completed"].(string)
	info.Promoted, _ = fm["promoted"].(string)
	info.Dropped, _ = fm["dropped"].(string)
	info.RouteFactsPresent, info.RouteFacts = ticketRouteFacts(text)
	info.BlockedHeadings = blockedHeadings(text)
	for _, phase := range phases {
		if !phase.ResultPresent {
			info.UnresolvedPhases = append(info.UnresolvedPhases, phase.Heading)
		}
	}
	return detachTicketInfo(info)
}

// detachTicketInfo clones substrings sliced from the full ticket file text so
// caching TicketInfo in RAM never retains the full markdown body buffer.
func detachTicketInfo(info TicketInfo) TicketInfo {
	info.Stem = strings.Clone(info.Stem)
	info.Path = strings.Clone(info.Path)
	info.Status = strings.Clone(info.Status)
	info.Title = strings.Clone(info.Title)
	info.Parent = strings.Clone(info.Parent)
	info.Completed = strings.Clone(info.Completed)
	info.Promoted = strings.Clone(info.Promoted)
	info.Dropped = strings.Clone(info.Dropped)
	if len(info.Related) > 0 {
		m := make(map[string]string, len(info.Related))
		for k, v := range info.Related {
			m[strings.Clone(k)] = strings.Clone(v)
		}
		info.Related = m
	}
	if len(info.RouteFacts) > 0 {
		m := make(map[string]string, len(info.RouteFacts))
		for k, v := range info.RouteFacts {
			m[strings.Clone(k)] = strings.Clone(v)
		}
		info.RouteFacts = m
	}
	cloneStrings := func(in []string) []string {
		if len(in) == 0 {
			return in
		}
		out := make([]string, len(in))
		for i, s := range in {
			out[i] = strings.Clone(s)
		}
		return out
	}
	info.Plans = cloneStrings(info.Plans)
	info.Skeletons = cloneStrings(info.Skeletons)
	info.UnresolvedPhases = cloneStrings(info.UnresolvedPhases)
	info.MatchingSnippets = cloneStrings(info.MatchingSnippets)
	info.BlockedBy = cloneStrings(info.BlockedBy)
	info.BlockedHeadings = cloneStrings(info.BlockedHeadings)
	info.Assignee = cloneStrings(info.Assignee)
	if len(info.Phases) > 0 {
		phases := make([]TicketPhase, len(info.Phases))
		for i, p := range info.Phases {
			phases[i] = TicketPhase{Heading: strings.Clone(p.Heading), ResultPresent: p.ResultPresent}
		}
		info.Phases = phases
	}
	return info
}

// RouteFactsHeading is the ticket body heading under which the fact populator
// writes the route-facts table. Both the ready gate and the implementation
// route resolver address the section by this exact heading, so the two can
// never disagree about what "present" means.
const RouteFactsHeading = "## Route Facts"

// ticketsDirPrefix is the board root every ticket path sits under.
const ticketsDirPrefix = "ai-docs/tickets/"

const ticketFileSuffix = ".md"

// TicketAt projects one ticket addressed by its board-relative path
// (`ai-docs/tickets/<status>/<stem>.md`) through readTicketFromBytes — the
// same reader every listing, status, and find query uses. It exists because
// the implementation route resolver holds a ticket path rather than a stem and
// must not grow a second ticket parser of its own.
func TicketAt(root, relPath string) (TicketInfo, error) {
	// An absolute path under the root names the same ticket as its
	// board-relative form, and callers relay whatever path their task block
	// carries. Rebasing it here keeps the confinement below the sole test of
	// what counts as a ticket, instead of letting the path's spelling decide.
	if filepath.IsAbs(relPath) {
		// Reconcile symlink aliases before rebasing. The root arrives already
		// canonicalized (canonicalGitRoot evaluates it), while the caller
		// relays whatever absolute path its task block carries — which may
		// spell a parent directory through a symlink alias, as macOS spells a
		// /var/folders temp dir as an alias of /private/var/folders. Rebasing
		// the two spellings directly rebases the same directory to a `../`
		// escape and rejects a real ticket. Evaluating both with the same
		// best-effort idiom the root canonicalization already uses collapses
		// them onto one spelling; a genuine escape (including a ticket-shaped
		// symlink pointing off the board) still resolves outside the root and
		// is refused by the board-prefix check below.
		rebased, err := filepath.Rel(evalSymlinksBestEffort(root), evalSymlinksBestEffort(relPath))
		if err != nil {
			return TicketInfo{}, fmt.Errorf("not a ticket path: %s", relPath)
		}
		relPath = rebased
	}
	clean := filepath.ToSlash(filepath.Clean(relPath))
	// The path is caller-supplied, so it is confined to the ticket board
	// rather than trusted as a repo-relative read: nothing outside the board
	// is a ticket, a traversal out of the root is not a ticket either, and a
	// status directory is not a ticket even though it lives on the board.
	if !strings.HasPrefix(clean, ticketsDirPrefix) || !strings.HasSuffix(clean, ticketFileSuffix) {
		return TicketInfo{}, fmt.Errorf("not a ticket path: %s", relPath)
	}
	status := ""
	if idx := strings.LastIndex(clean, "/"); idx > 0 {
		parent := clean[:idx]
		status = normalizeTicketStatus(parent[strings.LastIndex(parent, "/")+1:])
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(clean)))
	if err != nil {
		return TicketInfo{}, err
	}
	return readTicketFromBytes(clean, status, string(raw)), nil
}

// evalSymlinksBestEffort resolves symlink aliases in a path, returning the path
// unchanged when it cannot be evaluated (it does not exist yet, or a lookup
// fails). It matches the canonicalization idiom the root already carries
// (canonicalGitRoot in the MCP server, canonicalPath in wsstate), so the two
// sides of a rebase are spelled the same way.
func evalSymlinksBestEffort(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// ticketRouteFacts parses the `## Route Facts` markdown table into its
// fact -> value pairs. The header row and the `---` separator row are skipped
// by shape (a first cell of "fact" in any case, or a cell made only of "-" and
// ":"), not by position, so a table written without a separator or with extra
// leading prose still parses. Only the first two columns are read; the evidence column
// is the reviewer's, not the resolver's.
func ticketRouteFacts(text string) (bool, map[string]string) {
	lines := strings.Split(text, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == RouteFactsHeading {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return false, nil
	}
	facts := map[string]string{}
	for _, line := range lines[start:] {
		trimmed := strings.TrimSpace(line)
		// Any heading ends the section, not just a sibling `## ` one: a
		// `### Result` or `#### Edition` landing after the table must not have
		// its own rows absorbed into the facts.
		if strings.HasPrefix(trimmed, "#") {
			break
		}
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(trimmed, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		key := strings.TrimSpace(cells[0])
		value := strings.TrimSpace(cells[1])
		if key == "" || strings.EqualFold(key, "fact") || isTableRule(key) {
			continue
		}
		if value == "" {
			continue
		}
		facts[key] = value
	}
	if len(facts) == 0 {
		return true, nil
	}
	return true, facts
}

// isTableRule reports whether a cell is a markdown alignment rule (`---`,
// `:---:`) rather than content.
func isTableRule(cell string) bool {
	if cell == "" {
		return false
	}
	return strings.Trim(cell, "-: ") == ""
}

// openDecisionQueueHeading is the temporary section the lead holds unsettled
// queue items in while settling a ticket. Its presence gates promotion.
const openDecisionQueueHeading = "## Open Decision Queue"

// containsOpenDecisionQueue is the text half of hasOpenDecisionQueue
// (tickets_mutate.go): the exact heading line outside fenced code blocks.
func containsOpenDecisionQueue(text string) bool {
	var fenceChar byte
	fenceLen := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if char, n, info := markdownFence(line); n > 0 {
			if fenceLen == 0 {
				fenceChar, fenceLen = char, n
				continue
			}
			// A closing fence repeats the opening character at least as many
			// times and carries no info string.
			if char == fenceChar && n >= fenceLen && info == "" {
				fenceLen = 0
			}
			continue
		}
		if fenceLen == 0 && line == openDecisionQueueHeading {
			return true
		}
	}
	return false
}

// markdownFence reports a CommonMark code-fence line: up to three spaces of
// indentation, then a run of at least three backticks or tildes. It returns
// the fence character, the run length, and the trimmed info string; n is 0
// when the line is not a fence.
func markdownFence(line string) (char byte, n int, info string) {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if indent > 3 {
		return 0, 0, ""
	}
	rest := line[indent:]
	if rest == "" || (rest[0] != '`' && rest[0] != '~') {
		return 0, 0, ""
	}
	char = rest[0]
	for n < len(rest) && rest[n] == char {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	info = strings.TrimSpace(rest[n:])
	// A backtick fence's info string may not contain a backtick.
	if char == '`' && strings.Contains(info, "`") {
		return 0, 0, ""
	}
	return char, n, info
}

// blockedHeadings collects every body heading line that begins with
// `## Blocked`, verbatim (leading/trailing whitespace trimmed) and in document
// order. The suffix is never interpreted: a `## Blocked (2026-07-27) — RESOLVED
// 2026-08-11` line is returned whole, and whether the blocker is current is the
// caller's judgment after reading the section, not the parser's. This is the
// advisory-marker half of the dispatch gate — deliberately not promoted to
// DispatchBlocked and creating no hard refusal.
func blockedHeadings(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		// Design-accepted limitation: this matches by line prefix alone, so a
		// `## Blocked (...)` line inside a fenced code block or quoted example
		// prose is surfaced too. Advisory-only, and currency is the caller's
		// judgment per the doc comment above, so this is not treated as a bug.
		if strings.HasPrefix(trimmed, "## Blocked") {
			out = append(out, trimmed)
		}
	}
	return out
}

// ticketStemFromRelPath takes the basename of a forward-slash board-relative
// path; filepath.Base is avoided so an index path parses identically on
// Windows, where the separator differs from the one git reports.
func ticketStemFromRelPath(relPath string) string {
	if idx := strings.LastIndex(relPath, "/"); idx >= 0 {
		relPath = relPath[idx+1:]
	}
	return strings.TrimSuffix(relPath, ticketFileSuffix)
}

// scannedPhase is one "### Phase " section as seen by scanTicketPhases.
type scannedPhase struct {
	Heading  string // trimmed heading line, including the "### " prefix
	Dropped  bool   // "[dropped]" appears in the heading line
	Resolved bool   // a canonical "### Result" line sits in the phase scope
	Nested   []int  // 1-based line numbers of "#### Result" lines in scope
}

// scanTicketPhases is the single Phase/Result line scanner shared by
// ticketPhases, ticketUnresolvedPhaseWarning and the close/verify/query
// paths. It skips ">" quoted lines and CommonMark fenced blocks (same rules as
// ticketPhaseHeadingProblems). A phase scope runs from its heading to the next
// "### Phase " heading or EOF. Only the canonical "### Result" prefix resolves
// a phase; a nested "#### Result" is recorded but never resolves it. anyResult
// reports a canonical Result line anywhere, including before the first phase.
func scanTicketPhases(text string) (phases []scannedPhase, anyResult bool) {
	current := -1
	var fenceChar byte
	fenceLen := 0
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, ">") {
			continue
		}
		if char, n, info := markdownFence(line); n > 0 {
			if fenceLen == 0 {
				fenceChar, fenceLen = char, n
			} else if char == fenceChar && n >= fenceLen && info == "" {
				fenceLen = 0
			}
			continue
		}
		if fenceLen > 0 {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "### Phase "):
			phases = append(phases, scannedPhase{Heading: trimmed, Dropped: strings.Contains(trimmed, "[dropped]")})
			current = len(phases) - 1
		case strings.HasPrefix(trimmed, "### Result"):
			anyResult = true
			if current >= 0 {
				phases[current].Resolved = true
			}
		case strings.HasPrefix(trimmed, "#### Result"):
			if current >= 0 {
				phases[current].Nested = append(phases[current].Nested, i+1)
			}
		}
	}
	return phases, anyResult
}

func ticketPhases(text string) ([]TicketPhase, bool) {
	scanned, anyResult := scanTicketPhases(text)
	phases := []TicketPhase{}
	for _, sp := range scanned {
		phases = append(phases, TicketPhase{Heading: strings.TrimPrefix(sp.Heading, "### "), ResultPresent: sp.Resolved})
	}
	return phases, anyResult
}

// relatedEntries normalises every frontmatter shape the hand-rolled parser
// (frontmatter.go) can produce for `related:` into the stem -> note map
// TicketInfo advertises. The nested `key: note` form already arrives as
// map[string]string, but the equally legal list form (`- <stem>` items)
// arrives as []string and used to be dropped on the floor by a bare type
// assertion, so a list-form related: silently resolved to nil. List items also
// never pass through cleanScalar in the parser, so a trailing " # comment"
// stays glued to the item and is stripped here. Normalising is what lets the
// cross-reference integrity checks (tickets_graph.go) see a frontmatter shape
// they would otherwise skip without saying so — the ticket forbids advertising
// a floor the check does not cover.
func relatedEntries(value any) map[string]string {
	switch typed := value.(type) {
	case map[string]string:
		return typed
	case []string:
		out := map[string]string{}
		for _, item := range typed {
			item = cleanScalar(item)
			if item == "" {
				continue
			}
			stem, note := item, ""
			if idx := strings.Index(item, ":"); idx >= 0 {
				stem = strings.TrimSpace(item[:idx])
				note = strings.TrimSpace(item[idx+1:])
			}
			if stem == "" {
				continue
			}
			out[stem] = note
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case string:
		stem := cleanScalar(typed)
		if stem == "" {
			return nil
		}
		return map[string]string{stem: ""}
	default:
		return nil
	}
}

func scalarList(value any) []string {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return nil
		}
		return []string{typed}
	case []string:
		out := []string{}
		for _, item := range typed {
			if item != "" {
				out = append(out, item)
			}
		}
		return out
	default:
		return nil
	}
}

// queryTokens splits a query into lowercase whitespace-separated tokens.
func queryTokens(query string) []string {
	return strings.Fields(strings.ToLower(strings.TrimSpace(query)))
}

// queryMatchesFold reports whether every whitespace token of query appears as
// a case-insensitive substring of text. A single-token or exact-phrase query
// behaves exactly as a whole-string substring check; a multi-word query also
// matches when its tokens appear in different fields, which is strictly
// looser than the old whole-string check (every previous positive match
// remains positive).
func queryMatchesFold(text, query string) bool {
	lowerText := strings.ToLower(text)
	for _, token := range queryTokens(query) {
		if !strings.Contains(lowerText, token) {
			return false
		}
	}
	return true
}

func snippets(text, query string, limit int) []string {
	if query == "" || limit <= 0 {
		return nil
	}
	tokens := queryTokens(query)
	out := []string{}
	// First pass keeps the old full-phrase behavior: lines containing every
	// token. When none exist, fall back to any-token lines so tokens spread
	// across stem/title/body still surface instead of emptying the snippets.
	for _, requireAll := range []bool{true, false} {
		for _, line := range strings.Split(text, "\n") {
			lowerLine := strings.ToLower(line)
			matches := 0
			for _, token := range tokens {
				if strings.Contains(lowerLine, token) {
					matches++
				}
			}
			if (requireAll && matches == len(tokens)) || (!requireAll && matches > 0) {
				out = append(out, strings.TrimSpace(line))
				if len(out) >= limit {
					return out
				}
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out
}
