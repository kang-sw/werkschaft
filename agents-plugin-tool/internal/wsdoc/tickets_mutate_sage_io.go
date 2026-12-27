package wsdoc

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SageReviewConfig carries the resolved per-stage sage review config values
// ("" | "off" | "ask" | "auto"). Design comes from the sage_review_design key
// and Completeness from the sage_review key; the two stages are tuned
// independently, so neither value implies the other.
type SageReviewConfig struct {
	Design       string
	Completeness string
}

func ResolvedSageReviewPosture(sageReview string) string {
	switch strings.ToLower(strings.TrimSpace(sageReview)) {
	case "ask":
		return "recommended"
	case "auto":
		return "required"
	default:
		return "skipped"
	}
}

// resolvedDesignStamp is the design-stage posture a stamping site writes. An
// epic (design-only stage set) is stamped required whatever sage_review_design
// says: its design review is lead-judged and explicitly invoked, so the knob
// never governs it. Stamping the knob's recommended posture instead turned the
// epic todo gate into an ask whose `no` persisted skipped, which the next gate
// then silently revived to required (see resolveEpicDesignPosture).
func resolvedDesignStamp(designRequired, completenessRequired bool, designKnob string) string {
	if designRequired && !completenessRequired {
		return "required"
	}
	return ResolvedSageReviewPosture(designKnob)
}

// sageReviewStageRequirement reports whether a ticket category requires the
// design and/or completeness sage-review stage. The per-stage rule is stated
// here in full and owned here, so that changing any other category-keyed check
// cannot move this gate: `research`/`workset` need neither stage (there is
// nothing decompositional to review), `epic` needs only design (epics never
// reach implementation so completeness never applies), and every other
// category (the default/actionable categories) needs both. Only the shared
// ticketCategoryRE stem parser is reused; the category set is not.
func sageReviewStageRequirement(stem string) (design, completeness bool) {
	category := ""
	if match := ticketCategoryRE.FindStringSubmatch(stem); len(match) == 2 {
		category = match[1]
	}
	switch category {
	case "research", "workset":
		return false, false
	case "epic":
		return true, false
	default:
		return true, true
	}
}

// sageReviewPostures carries the effective per-stage posture for a ticket;
// a stage's field is empty when that stage does not apply to the ticket's
// category.
type sageReviewPostures struct {
	Design       string
	Completeness string
}

// effectiveSageReviewPostures reads the new two-field sage-review state from
// frontmatter. When neither new field is present, it lazily migrates the
// legacy single sage-review: field: a completed/skipped/blocked legacy value
// is authoritative for both new fields (a ticket that already finished sage
// review under the old model had both existing reviewer roles run against
// it); any other legacy value (recommended/required/pending, or missing) is
// treated as absent for both fields so each is resolved fresh, same as new
// ticket stamping. This keeps migration self-healing without a bulk rewrite
// of existing ticket files.
func effectiveSageReviewPostures(fm map[string]any) (design, completeness string) {
	designValue, _ := fm["sage-review-design"].(string)
	completenessValue, _ := fm["sage-review-completeness"].(string)
	design = strings.TrimSpace(designValue)
	completeness = strings.TrimSpace(completenessValue)
	if design != "" || completeness != "" {
		return design, completeness
	}

	legacyValue, _ := fm["sage-review"].(string)
	switch strings.TrimSpace(legacyValue) {
	case "completed":
		return "completed", "completed"
	case "skipped":
		return "skipped", "skipped"
	case "blocked":
		return "blocked", "blocked"
	default:
		return "", ""
	}
}

// sageReviewStageError builds the ready-promotion posture error for a single
// stage field, mirroring the original single-field error wording.
func sageReviewStageError(field, posture string) error {
	switch posture {
	case "recommended":
		return fmt.Errorf("%s: recommended; run sage review or skip recommended review before promoting to ready", field)
	case "required":
		return fmt.Errorf("%s: required; run sage review before promoting to ready", field)
	default:
		return fmt.Errorf("%s: %s; review must complete or be skipped before promoting to ready", field, posture)
	}
}

func sageReviewBlockedError(field string) error {
	return fmt.Errorf("%s: blocked; address blocked review before promoting", field)
}

// blockedUpwardMoveError keeps unresolved epic design from being re-settled
// by a status move alone. Actionable todo moves never call it.
func blockedUpwardMoveError(postures sageReviewPostures) error {
	if postures.Design == "blocked" {
		return sageReviewBlockedError("sage-review-design")
	}
	if postures.Completeness == "blocked" {
		return sageReviewBlockedError("sage-review-completeness")
	}
	return nil
}

// sageReviewNonWaivableAdvisory is the shared non-waivable statement +
// review-scope line surfaced everywhere a sage-review posture reaches an
// agent on its ordinary path: the ready-landing mutation-time warning
// (tickets.move, tickets.create_empty — see readySagePostureWarning) and
// tickets.sage_gate's `required` -> run result and `recommended` -> ask
// prompt (tickets_sage.go). Kept as a single constant so the two surfaces
// cannot drift in wording.
const sageReviewNonWaivableAdvisory = "sage review is not waivable per ticket (see ws/config.list: sage_review_design sets the design stage, sage_review the completeness stage); " +
	"design review checks coherence, right-problem framing, and executability; completeness review checks structure, " +
	"fields, and clarity — neither judges whether the underlying research itself is settled."

// prepareSageReviewForUpwardMove resolves and persists up to two frontmatter
// fields (sage-review-design, sage-review-completeness) for an upward move,
// gated by which stages the ticket's category requires. It no longer blocks
// on posture: ws/git.commit's ready-sage-posture guardrail (tickets_verify.go)
// is the single HARD enforcement point for the ready-landing invariant; a
// caller landing at ready with a non-terminal or blocked posture gets a soft
// warning instead (built by the caller via readyPostureProblems +
// readySagePostureWarning, since this function no longer needs to know the
// destination status). The only error this function can still return is a
// genuine I/O failure from the persisted-write below. changed reports whether
// that write altered the file's bytes (false for a byte-identical re-persist),
// so a later write-then-reject notice claims the postures only when they moved.
func prepareSageReviewForUpwardMove(ticketAbsPath, stem string, sageReview SageReviewConfig) (postures sageReviewPostures, changed bool, err error) {
	designRequired, completenessRequired := sageReviewStageRequirement(stem)
	fm := frontmatter(ticketAbsPath)
	design, completeness := effectiveSageReviewPostures(fm)

	if designRequired && (design == "" || design == "pending") {
		design = resolvedDesignStamp(designRequired, completenessRequired, sageReview.Design)
	}
	if completenessRequired && (completeness == "" || completeness == "pending") {
		completeness = ResolvedSageReviewPosture(sageReview.Completeness)
	}

	// Always (re)persist the effective value for each required field in a
	// single writeFrontmatterField call. This is a no-op write when the new
	// field already held that value, and is the self-healing migration write
	// for a ticket that only had the legacy single sage-review: field (see
	// effectiveSageReviewPostures) — the migration replaces the read-time
	// inference with a persisted value on first touch, without a separate
	// bulk-rewrite script. Both fields land in the same os.WriteFile call
	// (writeFrontmatterField builds the full new content in memory before
	// writing once), so there is no partial-write window between them.
	writes := map[string]string{}
	if designRequired {
		writes["sage-review-design"] = design
	}
	if completenessRequired {
		writes["sage-review-completeness"] = completeness
	}
	if len(writes) > 0 {
		if changed, err = writeFrontmatterFieldChanged(ticketAbsPath, writes); err != nil {
			return sageReviewPostures{}, false, err
		}
	}
	if !designRequired {
		design = ""
	}
	if !completenessRequired {
		completeness = ""
	}

	return sageReviewPostures{Design: design, Completeness: completeness}, changed, nil
}

// readyPostureProblem describes one required sage-review stage that is not
// yet in a ready-eligible terminal posture (completed, skipped).
type readyPostureProblem struct {
	Field   string // "sage-review-design" | "sage-review-completeness"
	Posture string
	Blocked bool
}

// readyPostureProblems reports, in design-before-completeness order, which
// required sage-review stage(s) block a ticket from landing at ready/. A
// stage is only checked when its *Required flag is true (the category gate
// from sageReviewStageRequirement); an empty posture for a required stage
// means the review was never resolved and is reported as "unset" rather than
// silently treated as not-applicable — deliberately distinct from an
// unrequired stage's empty value, so a hand-authored ready/ ticket that
// never went through TicketsMove's resolved-posture stamping is still
// caught. Pure: no I/O, no writes. This is the single implementation of the
// ready-landing terminal-posture rule, shared by TicketsMove's ready-landing
// warning builder (readySagePostureWarning, below — the soft mutation-time
// path) and TicketVerify's ready-sage-posture guardrail (which wraps the
// result in sageReviewStageError/sageReviewBlockedError for the hard FAIL
// text — the sole HARD enforcement point).
func readyPostureProblems(designRequired bool, design string, completenessRequired bool, completeness string) []readyPostureProblem {
	var problems []readyPostureProblem
	for _, stage := range []struct {
		field    string
		required bool
		posture  string
	}{
		{"sage-review-design", designRequired, design},
		{"sage-review-completeness", completenessRequired, completeness},
	} {
		if !stage.required {
			continue
		}
		switch stage.posture {
		case "completed", "skipped":
		case "blocked":
			problems = append(problems, readyPostureProblem{Field: stage.field, Posture: stage.posture, Blocked: true})
		case "":
			problems = append(problems, readyPostureProblem{Field: stage.field, Posture: "unset"})
		default:
			problems = append(problems, readyPostureProblem{Field: stage.field, Posture: stage.posture})
		}
	}
	return problems
}

// readySagePostureWarning builds the soft, mutation-time advisory for a
// ready-landing move/create that leaves a required sage-review stage in a
// non-terminal posture. Unlike sageReviewStageError/sageReviewBlockedError
// (which build tickets.verify's HARD FAIL text — the sole enforcement
// point), this text never blocks the caller; it states the consequence
// (ws/git.commit will still fail on guardrail ready-sage-posture) and a
// reachable escape. Only the first problem is reported, matching
// readyPostureProblems' design-before-completeness order and the historical
// single-field error precedent. The "unreviewed" and "blocked" variants are
// deliberately distinct sentences (per ticket decision): unreviewed means
// review has not run yet; blocked means a prior review already found
// unresolved issues — the two imply different next actions for the caller.
// Their instruction clauses differ for the same reason: ws/tickets.sage_gate
// resolves an unreviewed posture, but it is a no-op on `blocked` (it returns
// stop_blocked before any resolution logic), so only ws/tickets.sage_stamp
// with a non-block verdict can clear that state. Naming an escape no tool can
// perform would reproduce the dead end this warning exists to remove.
func readySagePostureWarning(problems []readyPostureProblem, envs ...[]string) string {
	if len(problems) == 0 {
		return ""
	}
	var env []string
	if len(envs) > 0 {
		env = envs[0]
		if env == nil {
			env = os.Environ()
		}
	}
	namespace := "ws"
	for _, entry := range env {
		if strings.HasPrefix(entry, "WS_MCP_NAMESPACE=") {
			namespace = strings.TrimSpace(strings.TrimPrefix(entry, "WS_MCP_NAMESPACE="))
			if namespace == "" {
				namespace = "ws"
			}
		}
	}
	first := problems[0]
	var state, instruction string
	if first.Blocked {
		state = "blocked (a prior review found unresolved issues)"
		instruction = "Address the blocker, then re-run the review and record a non-block verdict via " +
			namespace + "/tickets.sage_stamp(stem, stage, verdicts) to resolve it — " + namespace + "/tickets.sage_gate cannot clear a blocked posture"
	} else {
		state = "unreviewed (posture " + first.Posture + "; review has not run yet)"
		instruction = "Call " + namespace + "/tickets.sage_gate(stem, landing: \"ready\") to resolve it"
	}
	return fmt.Sprintf(
		"%s is %s; %s/git.commit will fail on guardrail ready-sage-posture until this resolves. "+
			"%s; %s",
		first.Field, state, namespace, instruction, strings.ReplaceAll(sageReviewNonWaivableAdvisory, "ws/", namespace+"/"),
	)
}

// currentSageReviewPostures returns the effective per-stage posture for a
// ticket after a move, applying the same category gating and legacy
// migration read as prepareSageReviewForUpwardMove so the post-move tip
// reflects the correct value even for a legacy-only ticket.
func currentSageReviewPostures(ticketAbsPath, stem string) sageReviewPostures {
	designRequired, completenessRequired := sageReviewStageRequirement(stem)
	fm := frontmatter(ticketAbsPath)
	design, completeness := effectiveSageReviewPostures(fm)
	if !designRequired {
		design = ""
	}
	if !completenessRequired {
		completeness = ""
	}
	return sageReviewPostures{Design: design, Completeness: completeness}
}

// epicSkippedDesignNote qualifies a "design skipped" tip on an epic: stamping
// sites now write required for an epic (resolvedDesignStamp), but an epic can
// still carry a skipped posture stamped before that, and the epic's
// landing: "todo" gate revives it to required (see resolveEpicDesignPosture),
// so the bare tip would misstate what the next gate call does.
func epicSkippedDesignNote(designRequired, completenessRequired bool, design string) string {
	if designRequired && !completenessRequired && design == "skipped" {
		return " An epic's tickets.sage_gate(landing: \"todo\") still resolves a skipped design posture to required."
	}
	return ""
}

func sageReviewPostureTip(postures sageReviewPostures) string {
	var parts []string
	if postures.Design != "" {
		parts = append(parts, "design "+postures.Design)
	}
	if postures.Completeness != "" {
		parts = append(parts, "completeness "+postures.Completeness)
	}
	if len(parts) == 0 {
		return ""
	}
	return "sage review posture: " + strings.Join(parts, ", ") + "."
}

func ticketRelPath(statusDir, stem string) string {
	return strings.Join([]string{"ai-docs", "tickets", statusDir, stem + ".md"}, "/")
}

// findTicketPath scans the five status directories for <stem>.md and returns the
// repo-relative forward-slash path, its status directory token, and whether the
// ticket resolved only through the index (hidden by this worktree's
// sparse-checkout scope) rather than from disk.
//
// The hidden bit is what makes "present but not checked out" distinguishable
// from "does not exist" at all, and it is the same index lookup tickets.status
// now performs — so the two surfaces cannot disagree about whether a stem
// exists. A nil scope skips the index entirely, i.e. today's behavior.
func findTicketPath(root string, scope *ticketScope, stem string) (path string, status string, hidden bool, err error) {
	if !ticketStemRE.MatchString(strings.TrimSpace(stem)) {
		return "", "", false, fmt.Errorf("stem must be a ticket stem")
	}
	statuses := []string{"idea", "todo", "ready", ".done", ".dropped"}
	for _, status := range statuses {
		candidate := filepath.Join(root, "ai-docs", "tickets", statusDirs[status], stem+".md")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return ticketRelPath(status, stem), status, false, nil
		}
	}
	if scope != nil {
		for _, status := range statuses {
			rel := ticketRelPath(statusDirs[status], stem)
			present, indexErr := scope.hasIndexPath(rel)
			if indexErr != nil {
				return "", "", false, indexErr
			}
			if present {
				return rel, status, true, nil
			}
		}
	}
	return "", "", false, fmt.Errorf("%w: %s", ErrTicketNotFound, stem)
}

// writeFrontmatterField updates or inserts scalar key/value pairs inside the
// leading --- frontmatter fences, preserving all other content verbatim.
func writeFrontmatterField(path string, fields map[string]string) error {
	_, err := writeFrontmatterFieldChanged(path, fields)
	return err
}

// writeFrontmatterFieldChanged is writeFrontmatterField that also reports
// whether the new content differs from the bytes it read. It still always
// writes (callers' mtime expectations are unchanged); changed only feeds
// write-then-reject notices that must not claim a byte-identical re-persist.
func writeFrontmatterFieldChanged(path string, fields map[string]string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	text := string(raw)
	if !strings.HasPrefix(text, "---") {
		return false, fmt.Errorf("no frontmatter fences in %s", path)
	}
	lines := strings.Split(text, "\n")
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end == -1 {
		return false, fmt.Errorf("no closing frontmatter fence in %s", path)
	}

	for key, value := range fields {
		newLine := key + ": " + value
		replaced := false
		for i := 1; i < end; i++ {
			if !strings.HasPrefix(lines[i], " ") && strings.HasPrefix(lines[i], key+":") {
				lines[i] = newLine
				replaced = true
				break
			}
		}
		if !replaced {
			lines = append(lines[:end], append([]string{newLine}, lines[end:]...)...)
			end++
		}
	}

	updated := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return false, err
	}
	return updated != text, nil
}

func appendResolution(path, today, resolution string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	section := "\n\n## Resolution (" + today + ")\n\n" + resolution + "\n"
	return os.WriteFile(path, append(raw, []byte(section)...), 0o644)
}

// scopeDestinationError is the destination half of the scope pre-flight:
// `git sparse-checkout check-rules` is exact even for a path that does not
// exist yet, which is what lets it run *before* the caller writes anything.
// Every caller must invoke it before its first source write — that ordering,
// not git's own atomicity, is what makes a scope refusal a true no-op.
//
// It fails open on git < 2.42, where the subcommand is absent; scopedGitMove's
// post-hoc wrap is the backstop for that case.
func scopeDestinationError(scope *ticketScope, newPath string) error {
	if scope == nil || scope.includes(newPath) {
		return nil
	}
	return scopeBlockedMoveError("destination path", newPath)
}

// scopedGitMove is the non-classifying backstop layer: it runs atomicGitMove
// and, when a scope is active, wraps a failure rather than replacing it, so an
// unrelated git failure stays legible and the added sentence never claims a
// cause it did not verify.
//
// No git stderr is parsed here or in the pre-flight. Git's sparse-path advice
// is gettext-localized, so a substring match would be locale-dependent — and
// the index knowledge needed to classify correctly is already in hand.
//
// A cross-scope `git mv` is itself atomic (exit 1, index/worktree/HEAD
// unchanged), but that says nothing about the caller: both callers write to the
// source file before this point, so a failure reaching here can be a
// write-then-reject, which the caller reports through
// TicketMutateResult.PartialMutationNotice when the write actually changed the
// file. The pre-flight exists precisely so the ordinary scope refusal never
// reaches this layer.
func scopedGitMove(root string, scope *ticketScope, runner GitRunner, oldPath, newPath string) error {
	err := atomicGitMove(root, runner, oldPath, newPath)
	if err != nil && scope != nil {
		return wrapScopeMoveError(err, newPath)
	}
	return err
}

// moveTicket runs the status move: a filesystem rename in a plain folder
// (plain: runner is never called), else scopedGitMove.
func moveTicket(root string, scope *ticketScope, runner GitRunner, plain bool, oldPath, newPath string) error {
	if plain {
		return plainMove(root, oldPath, newPath)
	}
	return scopedGitMove(root, scope, runner, oldPath, newPath)
}

// plainMove is the plain-folder move: create the destination status directory
// when needed, then rename. Like `git mv --force`, it replaces an existing
// destination file.
func plainMove(root, oldPath, newPath string) error {
	absNew := filepath.Join(root, filepath.FromSlash(newPath))
	if err := os.MkdirAll(filepath.Dir(absNew), 0o755); err != nil {
		return err
	}
	return os.Rename(filepath.Join(root, filepath.FromSlash(oldPath)), absNew)
}

// destinationDirError is the read-only moveability pre-flight every caller
// runs before its first source write: the destination's status directory must
// be a directory or not exist yet (the move creates it). Without it, a status
// path occupied by a file failed only at the move, after the frontmatter
// writes had landed.
func destinationDirError(root, newPath string) error {
	dir := filepath.Dir(filepath.Join(root, filepath.FromSlash(newPath)))
	info, err := os.Stat(dir)
	switch {
	case err == nil && !info.IsDir():
		return fmt.Errorf("cannot move the ticket: destination %s exists and is not a directory", filepath.ToSlash(filepath.Dir(newPath)))
	case err != nil && !os.IsNotExist(err):
		return fmt.Errorf("cannot move the ticket: inspect destination %s: %w", filepath.ToSlash(filepath.Dir(newPath)), err)
	}
	return nil
}

// captureUnscopedTicketBytes snapshots a ticket file before a mutation's
// writes when no sparse-checkout scope is active, the configuration whose
// failed move returns no PartialMutationNotice: rollbackTicketWrites restores
// the snapshot so the failure leaves no partial edit behind. Under a scope it
// returns nil (the notice reports the window instead).
func captureUnscopedTicketBytes(scope *ticketScope, absPath string) []byte {
	if scope != nil {
		return nil
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	return raw
}

// rollbackTicketWrites restores a ticket's pre-call bytes after its move
// failed, and in a Git checkout re-stages the restored file (atomicGitMove may
// already have staged the edit; a failure to re-stage, as with no repository,
// is ignored). It reports whether the file now holds original; a nil original
// means there is nothing to restore.
func rollbackTicketWrites(root string, runner GitRunner, plain bool, oldPath string, original []byte) bool {
	if original == nil {
		return true
	}
	absOld := filepath.Join(root, filepath.FromSlash(oldPath))
	if current, err := os.ReadFile(absOld); err == nil && bytes.Equal(current, original) {
		return true
	}
	if err := os.WriteFile(absOld, original, 0o644); err != nil {
		return false
	}
	if !plain && runner != nil {
		_, _ = runner.RunGit(context.Background(), root, "add", oldPath)
	}
	return true
}

// captureTicketBytes snapshots a ticket file before a mutation helper's own
// writes, but only when a sparse-checkout scope is active. The snapshot exists
// solely to decide whether a write-then-reject notice is truthful, and that
// notice is itself scope-gated: the ticket's constraint is that with the filter
// off behavior and cost stay byte-identical to today, so the filter-off path
// must not pay for a read it will never use. A nil return means "no window to
// report", which ticketBytesChanged renders as unchanged.
func captureTicketBytes(scope *ticketScope, absPath string) []byte {
	if scope == nil {
		return nil
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	return raw
}

// ticketBytesChanged reports whether the ticket file now differs from the
// snapshot captureTicketBytes took. An unreadable file after a write attempt
// counts as changed: the caller must not be told its retry will find the
// original file when we cannot show that it would.
func ticketBytesChanged(absPath string, before []byte) bool {
	if before == nil {
		return false
	}
	after, err := os.ReadFile(absPath)
	if err != nil {
		return true
	}
	return !bytes.Equal(before, after)
}

// partialCloseNotice describes exactly which non-idempotent writes TicketsClose
// already made when its git move failed, so a caller acting on the error's
// widen-then-retry remedy knows a blind retry would append a second
// `## Resolution` section.
func partialCloseNotice(oldPath, resolution string) string {
	notice := "the close date was already written to " + oldPath + " before the move failed"
	if strings.TrimSpace(resolution) != "" {
		notice += ", and a `## Resolution` section was already appended; remove it before retrying, or the retry will append a second one"
	}
	return notice + "."
}

// atomicGitMove always stages the working-tree edit before the move so a prior
// frontmatter write can never be left unstaged behind the rename.
func atomicGitMove(root string, runner GitRunner, oldPath, newPath string) error {
	ctx := context.Background()
	if _, err := runner.RunGit(ctx, root, "add", oldPath); err != nil {
		return err
	}
	// git mv does not create intermediate destination directories (e.g. .done/
	// on a fresh repo), so ensure the parent exists before the rename.
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(newPath))), 0o755); err != nil {
		return err
	}
	if _, err := runner.RunGit(ctx, root, "mv", "--force", oldPath, newPath); err != nil {
		return err
	}
	return nil
}
