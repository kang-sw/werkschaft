package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsreview"
)

// gitStatusResult keeps the generic git observation intact while allowing the
// MCP layer to attach workflow context. wsgit deliberately has no wsdoc
// dependency, so ticket ownership is resolved here rather than in wsgit.
type gitStatusResult struct {
	wsgit.StatusResult
	ImplTicket *implTicketStatus `json:"impl_ticket,omitempty"`
	// Nudge carries the same prescriptive guidance as text output for a
	// name-rooted implementation branch without one or multiple active tickets.
	Nudge string `json:"nudge,omitempty"`
	// Leases lists the tickets the ticket index shows leased to this
	// worktree's owner triple; absent when the project has no index.
	Leases []string `json:"leases,omitempty"`
}

const (
	implTicketMissingNudge   = "current branch is impl/* but no active ticket matches; inspect before selecting another ticket"
	implTicketAmbiguousNudge = "current branch is impl/* but multiple active tickets match; inspect before selecting another ticket"
)

func implTicketNudge(implTicket *implTicketStatus) string {
	if implTicket == nil {
		return ""
	}
	switch implTicket.State {
	case "missing":
		return implTicketMissingNudge
	case "ambiguous":
		return implTicketAmbiguousNudge
	case "closing":
		return ""
	default:
		return ""
	}
}

type implTicketStatus struct {
	State  string `json:"state"`
	Stem   string `json:"stem,omitempty"`
	Path   string `json:"path,omitempty"`
	Status string `json:"status,omitempty"`
	// Owner is the active ticket's lease from the ticket index (cache only);
	// absent when the project has no index.
	Owner *wsdoc.TicketOwnership `json:"owner,omitempty"`
}

func formatGitStatus(result wsgit.StatusResult) string {
	var b strings.Builder
	head := displayOrDash(result.Branch.Head)
	oid := shortHash(result.Branch.OID)
	if oid != "" {
		fmt.Fprintf(&b, "%s %s", head, oid)
	} else {
		fmt.Fprintf(&b, "%s", head)
	}
	if result.Branch.Upstream != "" {
		fmt.Fprintf(&b, " %s", result.Branch.Upstream)
	}
	if result.Branch.Ahead != 0 || result.Branch.Behind != 0 {
		fmt.Fprintf(&b, " ahead=%d behind=%d", result.Branch.Ahead, result.Branch.Behind)
	}
	if result.Clean {
		b.WriteString(" clean\n")
		return b.String()
	}
	fmt.Fprintf(&b, " dirty: %d files\n", len(result.ChangedFiles))
	for _, file := range result.ChangedFiles {
		status := file.Status
		if status == "" {
			status = file.IndexStatus + file.WorktreeStatus
		}
		if status == "" {
			status = "??"
		}
		if file.OldPath != "" {
			fmt.Fprintf(&b, "%s %s <- %s\n", status, file.Path, file.OldPath)
		} else {
			fmt.Fprintf(&b, "%s %s\n", status, file.Path)
		}
	}
	return b.String()
}

func formatGitStatusWithImplTicket(result wsgit.StatusResult, implTicket *implTicketStatus) string {
	text := formatGitStatus(result)
	if implTicket == nil {
		return text
	}
	switch implTicket.State {
	case "active":
		return text + fmt.Sprintf("active ticket: %s (%s)\n", implTicket.Stem, implTicket.Status)
	case "closing":
		return text + fmt.Sprintf("closing ticket: %s (%s)\n", implTicket.Stem, implTicket.Status)
	default:
		if nudge := implTicketNudge(implTicket); nudge != "" {
			return text + "nudge: " + nudge + "\n"
		}
		return text
	}
}

// activeImplTicket resolves ticket ownership for a name-rooted implementation
// branch: first an active ticket (idea/todo/ready) using resolve mode so
// sparse-checkout hidden tickets are included (an unreadable inventory fails
// closed with an error); when zero active tickets match, a staged
// tickets.close move (state "closing") from changed; and when that also finds
// zero matches, committed closed tickets under .done/.dropped (resolved by
// filename/dir listing and sparse-checkout index paths without reading bodies).
func activeImplTicket(root, branch string, env []string, changed []wsgit.FileStatus) (*implTicketStatus, error) {
	_, suffix, ok := parseImplBranchRoot(branch)
	if !ok {
		return nil, nil
	}
	if err := verifyActiveTicketInventory(root); err != nil {
		return nil, err
	}
	candidates, err := wsdoc.TicketsFind(root, wsdoc.TicketFindOptions{
		Env:      env,
		Statuses: []string{"idea", "todo", "ready"}, Resolve: true,
	})
	if err != nil {
		return nil, fmt.Errorf("git.status: inspect active ticket inventory: %w", err)
	}
	stems := make([]string, 0, len(candidates))
	byStem := make(map[string]wsdoc.TicketInfo, len(candidates))
	for _, candidate := range candidates {
		stems = append(stems, candidate.Stem)
		byStem[candidate.Stem] = candidate
	}
	matches := matchImplTicketStems(suffix, stems)
	switch len(matches) {
	case 0:
		if staged := stagedCloseImplTicket(suffix, changed); staged.State != "missing" {
			return staged, nil
		}
		return closedImplTicket(root, suffix, env, changed)
	case 1:
		match := byStem[matches[0]]
		return &implTicketStatus{State: "active", Stem: match.Stem, Path: match.Path, Status: match.Status}, nil
	default:
		return &implTicketStatus{State: "ambiguous"}, nil
	}
}

type closeTarget struct {
	status string
	path   string
}

func stagedCloseImplTicket(suffix string, changed []wsgit.FileStatus) *implTicketStatus {
	if len(changed) == 0 {
		return &implTicketStatus{State: "missing"}
	}
	activeDeleted := make(map[string]bool)
	closeAdded := make(map[string][]closeTarget)
	renamedClose := make(map[string][]closeTarget)
	candidateSet := make(map[string]bool)

	for _, entry := range changed {
		switch entry.IndexStatus {
		case "R":
			oldDir, oldStem, _, ok := parseTicketStatusPath(entry.OldPath)
			if !ok || !isActiveTicketDir(oldDir) {
				continue
			}
			newDir, newStem, newPath, ok := parseTicketStatusPath(entry.Path)
			if !ok || !isCloseTicketDir(newDir) || newStem != oldStem {
				continue
			}
			renamedClose[newStem] = append(renamedClose[newStem], closeTarget{status: newDir, path: newPath})
			candidateSet[newStem] = true
		case "D":
			dir, stem, _, ok := parseTicketStatusPath(entry.Path)
			if !ok || !isActiveTicketDir(dir) {
				continue
			}
			activeDeleted[stem] = true
			if len(closeAdded[stem]) > 0 {
				candidateSet[stem] = true
			}
		case "A":
			dir, stem, path, ok := parseTicketStatusPath(entry.Path)
			if !ok || !isCloseTicketDir(dir) {
				continue
			}
			closeAdded[stem] = append(closeAdded[stem], closeTarget{status: dir, path: path})
			if activeDeleted[stem] {
				candidateSet[stem] = true
			}
		}
	}

	if len(candidateSet) == 0 {
		return &implTicketStatus{State: "missing"}
	}
	stems := make([]string, 0, len(candidateSet))
	for stem := range candidateSet {
		stems = append(stems, stem)
	}
	sort.Strings(stems)

	matches := matchImplTicketStems(suffix, stems)
	switch len(matches) {
	case 0:
		return &implTicketStatus{State: "missing"}
	case 1:
		stem := matches[0]
		target, ok := uniqueCloseTarget(renamedClose[stem], activeDeleted[stem], closeAdded[stem])
		if !ok {
			return &implTicketStatus{State: "ambiguous"}
		}
		return &implTicketStatus{State: "closing", Stem: stem, Path: target.path, Status: target.status}
	default:
		return &implTicketStatus{State: "ambiguous"}
	}
}

func uniqueCloseTarget(renamed []closeTarget, hasDelete bool, added []closeTarget) (closeTarget, bool) {
	var chosen closeTarget
	for _, t := range renamed {
		if chosen.status == "" {
			chosen = t
		} else if chosen.status != t.status {
			return closeTarget{}, false
		}
	}
	if hasDelete {
		for _, t := range added {
			if chosen.status == "" {
				chosen = t
			} else if chosen.status != t.status {
				return closeTarget{}, false
			}
		}
	}
	if chosen.status == "" {
		return closeTarget{}, false
	}
	return chosen, true
}

// closedImplTicket resolves committed closed tickets under .done/ and
// .dropped/ matching suffix using directory filenames (plus sparse-checkout
// index paths via wsdoc.TicketScopeEnv) without opening or reading ticket
// markdown bodies.
func closedImplTicket(root, suffix string, env []string, changed []wsgit.FileStatus) (*implTicketStatus, error) {
	board := filepath.Join(root, "ai-docs", "tickets")
	uncommitted := uncommittedClosePaths(changed)
	targetsByStem := make(map[string][]closeTarget)
	candidateSet := make(map[string]bool)

	for _, dir := range []string{".done", ".dropped"} {
		entries, err := os.ReadDir(filepath.Join(board, dir))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("git.status: inspect closed ticket inventory: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".md") {
				continue
			}
			stem := strings.TrimSuffix(name, ".md")
			if stem == "" {
				continue
			}
			relPath := "ai-docs/tickets/" + dir + "/" + name
			if uncommitted[relPath] {
				continue
			}
			targetsByStem[stem] = append(targetsByStem[stem], closeTarget{status: dir, path: relPath})
			candidateSet[stem] = true
		}
	}

	scopeInfo, err := wsdoc.TicketScopeEnv(root, []string{".done", ".dropped"}, env)
	if err != nil {
		return nil, fmt.Errorf("git.status: inspect closed ticket inventory: %w", err)
	}
	hiddenCounts := make(map[string]int)
	if scopeInfo.Active {
		for _, stem := range scopeInfo.HiddenStems {
			hiddenCounts[stem]++
			candidateSet[stem] = true
		}
	}

	if len(candidateSet) == 0 {
		return &implTicketStatus{State: "missing"}, nil
	}
	stems := make([]string, 0, len(candidateSet))
	for stem := range candidateSet {
		stems = append(stems, stem)
	}
	sort.Strings(stems)

	matches := matchImplTicketStems(suffix, stems)
	switch len(matches) {
	case 0:
		return &implTicketStatus{State: "missing"}, nil
	case 1:
		stem := matches[0]
		onDisk := targetsByStem[stem]
		hiddenCount := hiddenCounts[stem]
		if len(onDisk)+hiddenCount != 1 {
			return &implTicketStatus{State: "ambiguous"}, nil
		}
		if len(onDisk) == 1 {
			target := onDisk[0]
			return &implTicketStatus{State: "closing", Stem: stem, Path: target.path, Status: target.status}, nil
		}
		path, status, _, err := wsdoc.FindTicketPathEnv(root, stem, env)
		if err != nil {
			return nil, fmt.Errorf("git.status: resolve closed ticket %s: %w", stem, err)
		}
		if !isCloseTicketDir(status) || uncommitted[path] {
			return &implTicketStatus{State: "missing"}, nil
		}
		return &implTicketStatus{State: "closing", Stem: stem, Path: path, Status: status}, nil
	default:
		return &implTicketStatus{State: "ambiguous"}, nil
	}
}

// uncommittedClosePaths indexes .done/.dropped paths in changed that are
// uncommitted additions, renames, or untracked files so closedImplTicket does
// not treat an unstaged/uncommitted file on disk as a committed close.
func uncommittedClosePaths(changed []wsgit.FileStatus) map[string]bool {
	if len(changed) == 0 {
		return nil
	}
	var uncommitted map[string]bool
	for _, entry := range changed {
		if entry.IndexStatus != "A" && entry.IndexStatus != "R" && entry.WorktreeStatus != "?" && entry.Status != "?" && entry.Status != "??" {
			continue
		}
		dir, _, normalized, ok := parseTicketStatusPath(entry.Path)
		if !ok || !isCloseTicketDir(dir) {
			continue
		}
		if uncommitted == nil {
			uncommitted = make(map[string]bool)
		}
		uncommitted[normalized] = true
	}
	return uncommitted
}

func parseTicketStatusPath(p string) (dir, stem, normalized string, ok bool) {
	normalized = filepath.ToSlash(filepath.Clean(p))
	const prefix = "ai-docs/tickets/"
	if !strings.HasPrefix(normalized, prefix) || !strings.HasSuffix(normalized, ".md") {
		return "", "", "", false
	}
	rest := strings.TrimPrefix(normalized, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return "", "", "", false
	}
	stem = strings.TrimSuffix(parts[1], ".md")
	if stem == "" {
		return "", "", "", false
	}
	return parts[0], stem, normalized, true
}

func isActiveTicketDir(dir string) bool {
	return dir == "idea" || dir == "todo" || dir == "ready"
}

func isCloseTicketDir(dir string) bool {
	return dir == ".done" || dir == ".dropped"
}

// verifyActiveTicketInventory closes the gap in wsdoc's discovery-oriented
// walk, where an unreadable directory can look like an empty one. Missing
// individual status directories are normal; an absent board or an I/O error is
// not evidence that an impl branch has no owner.
func verifyActiveTicketInventory(root string) error {
	board := filepath.Join(root, "ai-docs", "tickets")
	if _, err := os.Stat(board); err != nil {
		return fmt.Errorf("git.status: inspect active ticket inventory: %w", err)
	}
	for _, status := range []string{"idea", "todo", "ready"} {
		_, err := os.ReadDir(filepath.Join(board, status))
		if err == nil || os.IsNotExist(err) {
			continue
		}
		return fmt.Errorf("git.status: inspect active ticket inventory: %w", err)
	}
	return nil
}

func formatGitLog(result wsgit.LogResult) string {
	var b strings.Builder
	if result.Range != "" {
		fmt.Fprintf(&b, "range: %s\n", result.Range)
	}
	if len(result.Paths) > 0 {
		fmt.Fprintf(&b, "paths: %s\n", strings.Join(result.Paths, ", "))
	}
	if len(result.Commits) == 0 {
		return b.String()
	}
	for i, commit := range result.Commits {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "commit %s\n", commit.Hash)
		if commit.Subject != "" {
			fmt.Fprintf(&b, "subject: %s\n", commit.Subject)
		}
		if commit.Author != "" {
			fmt.Fprintf(&b, "author: %s\n", commit.Author)
		}
		if commit.Date != "" {
			fmt.Fprintf(&b, "date: %s\n", commit.Date)
		}
		if commit.Provenance != nil {
			fmt.Fprintf(&b, "provenance: %s\n", wsrationale.CompactProvenance(*commit.Provenance))
		}
		if strings.TrimSpace(commit.Body) != "" {
			b.WriteString("\n")
			b.WriteString(strings.TrimSpace(commit.Body))
			b.WriteString("\n")
		}
	}
	return b.String()
}

func formatMergeBase(result wsgit.MergeBaseResult) string {
	return fmt.Sprintf("merge_base: %s (%s %s)\n", result.MergeBase, result.Base, result.Head)
}

// formatTicketChangeStatus words the status part of a ticket_changes line. A
// move keeps from->to; an entry with no source status is an edit, an addition
// or a deletion inside one status directory, never a move from nothing.
func formatTicketChangeStatus(change wsgit.TicketChange) string {
	if change.FromStatus != "" {
		return fmt.Sprintf(" %s->%s", change.FromStatus, displayOrDash(change.ToStatus))
	}
	if change.ToStatus == "" {
		return ""
	}
	switch change.Kind {
	case "A":
		return " added in " + change.ToStatus
	case "D":
		return " deleted from " + change.ToStatus
	default:
		return " edited in " + change.ToStatus
	}
}

func formatGitCommit(result wsgit.CommitResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "commit: %s\n", result.Hash)
	fmt.Fprintf(&b, "title: %s\n", result.Title)
	if len(result.Paths) > 0 {
		b.WriteString("paths:\n")
		for _, path := range result.Paths {
			fmt.Fprintf(&b, "  - %s\n", path)
		}
	}
	if len(result.TicketChanges) > 0 {
		b.WriteString("ticket_changes:\n")
		for _, change := range result.TicketChanges {
			fmt.Fprintf(&b, "  - %s", change.Stem)
			b.WriteString(formatTicketChangeStatus(change))
			if change.ResultAdded {
				b.WriteString(" result")
				if change.ResultHeading != "" {
					fmt.Fprintf(&b, " %q", change.ResultHeading)
				}
			}
			if change.Path != "" {
				fmt.Fprintf(&b, " (%s)", change.Path)
			}
			b.WriteString("\n")
		}
	}
	if len(result.Followups) > 0 {
		b.WriteString("followups:\n")
		for _, f := range result.Followups {
			fmt.Fprintf(&b, "  - %s %s/%s: %s\n", f.ID, f.Level, f.Category, f.Content)
		}
	}
	if len(result.Warnings) > 0 {
		b.WriteString("warnings:\n")
		for _, warning := range result.Warnings {
			fmt.Fprintf(&b, "  - %s\n", warning)
		}
	}
	if len(result.Advisories) > 0 {
		b.WriteString("advisories:\n")
		for i, advisory := range result.Advisories {
			// Advisories are separated by a blank line. Without it a
			// multi-line block (a "## Parent Board" section) and the
			// single-block advisory after it run together as one wall of
			// text, which is only reachable now that Phase 2 puts both kinds
			// on this channel at once.
			if i > 0 {
				b.WriteString("\n")
			}
			// Each advisory may itself be multi-line; indent every line
			// consistently rather than only the first, so a multi-line
			// advisory does not lose its indentation on line 2+.
			for _, line := range strings.Split(advisory, "\n") {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}
	return b.String()
}

// reviewRefSuffix renders a ledger entry's optional routed-ticket-stem Ref
// as its display-text " -> <ref>" tail, or "" when Ref is empty.
func reviewRefSuffix(ref string) string {
	if ref == "" {
		return ""
	}
	return " -> " + ref
}

// reviewClaimJSON is one open claimed slice in review.marker's JSON output.
type reviewClaimJSON struct {
	Base string `json:"base"`
	Head string `json:"head"`
	Ref  string `json:"ref,omitempty"`
}

// reviewMarkerJSON is review.marker's format=json structured output: the
// bare-SHA/structured frontier head a caller (the lead-ship gate, in
// particular) consumes without string-scraping the text-mode response.
// Base/Head/Verdict/Ref/Found describe the folded effective frontier; the
// omitempty 2-cursor fields appear only when claims or fix witnesses exist, so
// a claim-free ledger keeps the legacy shape byte-for-byte. The gate-fact
// fields (Candidate, UnreviewedCount, EligibleCut) appear only when the call
// passes candidate, so a candidate-free call also keeps the legacy shape.
type reviewMarkerJSON struct {
	Base            string            `json:"base"`
	Head            string            `json:"head"`
	Verdict         string            `json:"verdict"`
	Ref             string            `json:"ref,omitempty"`
	Found           bool              `json:"found"`
	ClaimedHead     string            `json:"claimed_head,omitempty"`
	OpenClaims      []reviewClaimJSON `json:"open_claims,omitempty"`
	PendingFixHeads []string          `json:"pending_fix_heads,omitempty"`
	// Candidate is the resolved full SHA of the candidate argument.
	Candidate string `json:"candidate,omitempty"`
	// UnreviewedCount counts commits reachable from Candidate but not from the
	// frontier head (all of Candidate's history when Found is false). Non-nil
	// whenever Candidate is set, including a zero count.
	UnreviewedCount *int `json:"unreviewed_count,omitempty"`
	// EligibleCut is the frontier head when it is a clearing pass/concern
	// frontier (never a bootstrap seed) with no pending fix witnesses and is an
	// ancestor of or equal to Candidate; empty (omitted) otherwise.
	EligibleCut string `json:"eligible_cut,omitempty"`
}

func reviewMarkerJSONValue(state wsreview.LedgerState) reviewMarkerJSON {
	entry := state.EffectiveFrontier
	v := reviewMarkerJSON{Base: entry.Base, Head: entry.Head, Verdict: entry.Verdict, Ref: entry.Ref, Found: state.Found, PendingFixHeads: state.PendingFixHeads}
	if state.ClaimedHead != entry.Head {
		v.ClaimedHead = state.ClaimedHead
	}
	for _, c := range state.OpenClaims {
		v.OpenClaims = append(v.OpenClaims, reviewClaimJSON{Base: c.Base, Head: c.Head, Ref: c.Ref})
	}
	return v
}

// reviewGateFacts are review.marker's candidate-scoped release-gate facts,
// computed read-only from the folded ledger state.
type reviewGateFacts struct {
	candidate   string
	unreviewed  int
	eligibleCut string
}

// resolveReviewMarkerCandidate resolves review.marker's candidate argument to
// a full commit SHA from local objects only. An option-looking value is refused
// before it reaches Git.
func resolveReviewMarkerCandidate(ctx context.Context, runner wsgit.Runner, root, candidate string) (string, error) {
	if strings.HasPrefix(candidate, "-") {
		return "", fmt.Errorf("review.marker: candidate %q must be a revision, not an option", candidate)
	}
	sha, err := wsreview.ResolveCommitLocal(ctx, runner, root, candidate)
	if err != nil {
		return "", fmt.Errorf("review.marker: candidate %q does not resolve to a local commit: %w", candidate, err)
	}
	return sha, nil
}

// computeReviewGateFacts derives the gate facts for a resolved candidate from
// state. The unreviewed range is <frontier head>..<candidate> when the
// frontier is found and all of the candidate's history otherwise. The eligible
// cut is the frontier head only for a clearing pass/concern frontier (never a
// bootstrap seed) with no pending fix witnesses that is an ancestor of or equal
// to the candidate. Every Git inspection failure fails closed.
func computeReviewGateFacts(ctx context.Context, runner wsgit.Runner, root string, state wsreview.LedgerState, candidateSHA string) (reviewGateFacts, error) {
	facts := reviewGateFacts{candidate: candidateSHA}
	if !state.Found {
		n, err := wsreview.CountCommitsLocal(ctx, runner, root, "", candidateSHA)
		if err != nil {
			return reviewGateFacts{}, fmt.Errorf("review.marker: count commits reachable from candidate %s: %w", candidateSHA, err)
		}
		facts.unreviewed = n
		return facts, nil
	}
	rawHead := state.EffectiveFrontier.Head
	headSHA, err := wsreview.ResolveCommitLocal(ctx, runner, root, rawHead)
	if err != nil {
		return reviewGateFacts{}, fmt.Errorf("review.marker: frontier head %q does not resolve to a local commit: %w", rawHead, err)
	}
	n, err := wsreview.CountCommitsLocal(ctx, runner, root, headSHA, candidateSHA)
	if err != nil {
		return reviewGateFacts{}, fmt.Errorf("review.marker: count commits %s..%s: %w", headSHA, candidateSHA, err)
	}
	facts.unreviewed = n
	switch state.EffectiveFrontier.Verdict {
	case wsreview.VerdictPass, wsreview.VerdictConcern:
	default:
		return facts, nil
	}
	if len(state.PendingFixHeads) > 0 {
		return facts, nil
	}
	ok, err := wsreview.IsAncestorLocal(ctx, runner, root, headSHA, candidateSHA)
	if err != nil {
		return reviewGateFacts{}, fmt.Errorf("review.marker: check frontier head %s against candidate %s: %w", headSHA, candidateSHA, err)
	}
	if ok {
		facts.eligibleCut = headSHA
	}
	return facts, nil
}

// applyJSON adds the gate facts to review.marker's JSON value.
func (f reviewGateFacts) applyJSON(v *reviewMarkerJSON) {
	n := f.unreviewed
	v.Candidate = f.candidate
	v.UnreviewedCount = &n
	v.EligibleCut = f.eligibleCut
}

// text renders the single text-mode gate-facts line.
func (f reviewGateFacts) text() string {
	cut := f.eligibleCut
	if cut == "" {
		cut = "none"
	}
	return fmt.Sprintf("gate facts: candidate %s, unreviewed_count %d, eligible_cut %s\n", f.candidate, f.unreviewed, cut)
}

// reviewMarkerClaimText renders review.marker's text-mode 2-cursor summary:
// one line for open claims and one for pending fix witnesses, each only when
// non-empty, so a claim-free ledger renders exactly as before.
func reviewMarkerClaimText(state wsreview.LedgerState) string {
	var b strings.Builder
	if len(state.OpenClaims) > 0 {
		ranges := make([]string, 0, len(state.OpenClaims))
		for _, c := range state.OpenClaims {
			ranges = append(ranges, c.Base+".."+c.Head)
		}
		fmt.Fprintf(&b, "open claims: %s (claimed sweeps not yet closed by a clearing or block stamp)\n", strings.Join(ranges, ", "))
	}
	if len(state.PendingFixHeads) > 0 {
		fmt.Fprintf(&b, "pending fix witnesses: %s (the frontier head is not a standalone release cut until these fix merges are reached)\n", strings.Join(state.PendingFixHeads, ", "))
	}
	return b.String()
}

// readReviewLedgerState reads the working-tree ledger at root and folds it at
// tip. A missing ledger is the zero state. readErr reports an unreadable
// ledger (zero state); foldErr reports a failed Git inspection, in which case
// state is the conservative in-order prefix view before the first claimed or
// fix-witness entry (status/evidence callers may fail open; review.marker fails
// closed).
func readReviewLedgerState(ctx context.Context, runner wsgit.Runner, root, tip string) (state wsreview.LedgerState, foldErr, readErr error) {
	raw, err := os.ReadFile(wsreview.LedgerPath(root))
	if os.IsNotExist(err) {
		return wsreview.LedgerState{}, nil, nil
	}
	if err != nil {
		return wsreview.LedgerState{}, nil, fmt.Errorf("read review ledger %s: %w", wsreview.LedgerPath(root), err)
	}
	state, foldErr = wsreview.ResolveLedgerState(ctx, runner, root, string(raw), tip)
	return state, foldErr, nil
}
