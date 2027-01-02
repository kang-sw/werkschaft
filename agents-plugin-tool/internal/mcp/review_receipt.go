package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsreview"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	reviewEvidenceDeadline     = 300 * time.Millisecond
	reviewEvidenceOpenDeadline = 30 * time.Second
)

var reviewPinnedSHARE = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// reviewReceiptJSON is review.receipt's format=json structured output.
type reviewReceiptJSON struct {
	TicketStem       string `json:"ticket_stem"`
	Branch           string `json:"branch"`
	ReviewedHead     string `json:"reviewed_head"`
	ReviewedBase     string `json:"reviewed_base,omitempty"`
	ReviewerReplyID  string `json:"reviewer_reply_id"`
	ReviewerPlaybook string `json:"reviewer_playbook"`
	ReviewerTier     string `json:"reviewer_tier"`
	Authority        string `json:"authority"`
	Verdict          string `json:"verdict"`
	FindingsPath     string `json:"findings_path,omitempty"`
	MatchedRules     string `json:"matched_rules,omitempty"`
	Rationale        string `json:"rationale,omitempty"`
	Worktree         string `json:"worktree"`
	CreatedAt        string `json:"created_at"`
}

type reviewReceiptCaller struct {
	ReplyID          string
	Root             string
	Playbook         string
	VerifiedPlaybook string
	Tier             string
	Worktree         string
}

func (s *Server) handleReviewReceipt(ctx context.Context, id json.RawMessage, args, _ map[string]any, _ string) response {
	for _, name := range []string{
		"reviewer_reply_id", "reply_id", "reviewer_identity", "reviewer_role",
		"reviewer_authority", "authority", "permission_level", "reviewer_playbook",
		"reviewer_tier", "worktree", "reviewer",
	} {
		if _, present := args[name]; present {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: caller-supplied identity field %q is not accepted; identity and authority come from the authenticated session", name))
		}
	}

	key, err := requiredReviewString(args, "session_key")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	}
	if bound := strings.TrimSpace(s.connectionSessionKey()); bound != "" && key != bound {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: supplied session_key does not match the connection-bound session key"))
	}

	stem, err := requiredReviewString(args, "ticket_stem")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	}
	if !wsdoc.ValidTicketStem(stem) {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: invalid ticket_stem %q (want YYMMDD-category-name)", stem))
	}
	verdict, err := requiredReviewString(args, "verdict")
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	}
	switch verdict {
	case "clean", "non-clean", "blocked", "routed_skip":
	default:
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: invalid verdict %q (want clean, non-clean, blocked, or routed_skip)", verdict))
	}

	matchedRules := ""
	if raw, present, err := optionalReviewString(args, "matched_rules"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present {
		matchedRules = raw
	}
	rationale := ""
	if raw, present, err := optionalReviewString(args, "rationale"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present {
		rationale = raw
	}
	if verdict == "routed_skip" {
		if matchedRules == "" {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: routed_skip requires nonblank matched_rules"))
		}
		if rationale == "" {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: routed_skip requires nonblank rationale"))
		}
	}

	caller, err := s.resolveReviewReceiptCaller(key)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if verdict == "routed_skip" && caller.VerifiedPlaybook != "review-router" {
		if caller.Playbook == "review-router" {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: routed_skip requires a server-verified authenticated read-only review-router session (playbook %q is display-only metadata from an unverified prompt; spawn via agent.spawn_playbook)", caller.Playbook))
		}
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: routed_skip requires a server-verified authenticated read-only review-router session (got playbook %q)", caller.Playbook))
	}
	root := strings.TrimSpace(caller.Root)
	if root == "" {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: authenticated session has no project root"))
	}
	if s.rootIsPlain(root) {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: root %q is a plain folder with no Git branch or commit lineage", root))
	}

	runner := s.gitRunner()
	branch, currentHead, err := reviewAttachedBranchHead(ctx, runner, root)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	}

	reviewedHead := currentHead
	if head, present, err := reviewPinnedArgument(ctx, runner, root, args, "head"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present {
		reviewedHead = head
		ok, err := reviewCommitIsAncestor(ctx, runner, root, reviewedHead, currentHead)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: inspect reviewed head lineage: %w", err))
		}
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: reviewed head %s is not on the current branch %q lineage at HEAD %s", reviewedHead, branch, currentHead))
		}
	}

	reviewedBase := ""
	if base, present, err := reviewPinnedArgument(ctx, runner, root, args, "base"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present {
		reviewedBase = base
		ok, err := reviewCommitIsAncestor(ctx, runner, root, reviewedBase, reviewedHead)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: inspect reviewed base lineage: %w", err))
		}
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: reviewed base %s is not an ancestor of reviewed head %s on branch %q", reviewedBase, reviewedHead, branch))
		}
	}

	findingsPath := ""
	if raw, present, err := optionalReviewString(args, "findings_path"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present {
		findingsPath = raw
	}

	createdAt := time.Now().UTC().Format(time.RFC3339)
	if s.sessions != nil {
		createdAt = s.sessions.clock().UTC().Format(time.RFC3339)
	}
	row := wsdostate.ReviewReceipt{
		TicketStem:       stem,
		Branch:           branch,
		ReviewedHead:     reviewedHead,
		ReviewerReplyID:  caller.ReplyID,
		ReviewerPlaybook: caller.Playbook,
		ReviewerTier:     caller.Tier,
		Authority:        string(wsfs.AuthorityReadOnly),
		ReviewedBase:     reviewedBase,
		Verdict:          verdict,
		FindingsPath:     findingsPath,
		CreatedAt:        createdAt,
		MatchedRules:     matchedRules,
		Rationale:        rationale,
	}
	store, storeDir, err := s.reviewEvidenceStore(ctx, root)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: clone-local project store %s: %w", storeDir, err))
	}
	writeCtx, writeCancel := context.WithTimeout(ctx, reviewEvidenceDeadline)
	defer writeCancel()
	if err := store.UpsertReviewReceipt(writeCtx, row); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: write clone-local project store %s: %w", storeDir, err))
	}

	if wantsJSON(args) {
		return toolJSONResponse(id, reviewReceiptJSON{
			TicketStem:       stem,
			Branch:           branch,
			ReviewedHead:     reviewedHead,
			ReviewedBase:     reviewedBase,
			ReviewerReplyID:  caller.ReplyID,
			ReviewerPlaybook: caller.Playbook,
			ReviewerTier:     caller.Tier,
			Authority:        row.Authority,
			Verdict:          verdict,
			FindingsPath:     findingsPath,
			MatchedRules:     matchedRules,
			Rationale:        rationale,
			Worktree:         caller.Worktree,
			CreatedAt:        createdAt,
		}, nil)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "review receipt recorded: ticket %s branch %s head %s", stem, branch, reviewedHead)
	if reviewedBase != "" {
		fmt.Fprintf(&b, " base %s", reviewedBase)
	}
	fmt.Fprintf(&b, " verdict %s reviewer %s", verdict, caller.ReplyID)
	if caller.Playbook != "" {
		fmt.Fprintf(&b, " playbook %s", caller.Playbook)
	}
	if caller.Tier != "" {
		fmt.Fprintf(&b, " tier %s", caller.Tier)
	}
	fmt.Fprintf(&b, " authority %s", row.Authority)
	if caller.Worktree != "" {
		fmt.Fprintf(&b, " worktree %s", caller.Worktree)
	}
	if findingsPath != "" {
		fmt.Fprintf(&b, " findings %s", findingsPath)
	}
	if matchedRules != "" {
		fmt.Fprintf(&b, " matched_rules %q", matchedRules)
	}
	if rationale != "" {
		fmt.Fprintf(&b, " rationale %q", rationale)
	}
	fmt.Fprintf(&b, " at %s\n", createdAt)
	return toolTextResponse(id, b.String(), nil)
}

func requiredReviewString(args map[string]any, name string) (string, error) {
	raw, present := args[name]
	if !present {
		return "", fmt.Errorf("%s is required", name)
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", name)
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s must be nonblank", name)
	}
	return value, nil
}

func optionalReviewString(args map[string]any, name string) (string, bool, error) {
	raw, present := args[name]
	if !present {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, fmt.Errorf("%s must be a string", name)
	}
	return strings.TrimSpace(value), true, nil
}

func reviewPinnedArgument(ctx context.Context, runner wsgit.Runner, root string, args map[string]any, name string) (string, bool, error) {
	raw, present, err := optionalReviewString(args, name)
	if err != nil || !present {
		return "", present, err
	}
	if raw == "" {
		return "", true, fmt.Errorf("%s must be nonblank when supplied", name)
	}
	sha, err := resolveReviewPinnedCommit(ctx, runner, root, raw)
	if err != nil {
		return "", true, fmt.Errorf("%s: %w", name, err)
	}
	return sha, true, nil
}

// resolveReviewReceiptCaller verifies exact read-only authority from the live
// connection resolver or an authenticated read-only stdio child binding and
// derives reviewer identity from the known session and daemon agent record.
func (s *Server) resolveReviewReceiptCaller(key string) (reviewReceiptCaller, error) {
	replyID := wsmailbox.ReplyID(key)
	if !wsdashboard.ValidReplyID(replyID) {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: authenticated session key has no valid reply-id")
	}
	if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil {
		switch level := s.fileWrites.CurrentAuthority(); level {
		case wsfs.AuthorityReadOnly:
		case "":
			return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: read-only authority is unavailable or revoked on this connection; exact server-verified read-only authority is required")
		default:
			return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: exact server-verified read-only authority is required; current live authority is %q", string(level))
		}
	} else if s.hostedSessionKey() != "" ||
		s.getenv(wsagent.EnvAgentSessionKey) != key ||
		s.getenv(wsagent.EnvPermissionLevel) != string(wsagent.PermissionReadOnly) {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: no live read-only authority binding for this connection; an authenticated read-only stdio child binding or server-verified live read-only authority is required")
	}
	entry, found := s.lookupSession(key)
	if !found {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: unknown_session: session key not found in the live session registry; cannot verify live read-only authority")
	}
	rec, recFound, _ := s.lookupAgentRecord(key)
	if recFound && rec.ReplyID != "" && rec.ReplyID != replyID {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: authenticated reply-id %q does not match daemon agent record reply-id %q", replyID, rec.ReplyID)
	}
	caller := reviewReceiptCaller{
		ReplyID:          replyID,
		Root:             entry.root,
		Playbook:         s.callerPlaybookStem(key, rec, recFound),
		VerifiedPlaybook: s.verifiedPlaybookStem(key, rec, recFound),
		Tier:             rec.Tier,
	}
	caller.Worktree, _ = wsstate.WorktreeHash(s.stateOptions(), caller.Root)
	return caller, nil
}

// reviewEvidenceStore opens the clone-local do-state store with bounded wait
// and open budgets, shared by review.receipt and the later tickets.close gate.
func (s *Server) reviewEvidenceStore(ctx context.Context, root string) (*wsdostate.Store, string, error) {
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err != nil {
		return nil, "", err
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, reviewEvidenceDeadline)
	defer waitCancel()
	openCtx, openCancel := context.WithTimeout(ctx, reviewEvidenceOpenDeadline)
	defer openCancel()
	store, err := s.doStateStores().GetOrOpenBoundedWait(waitCtx, openCtx, dir)
	if err != nil {
		return nil, dir, err
	}
	return store, dir, nil
}

// reviewAttachedBranchHead returns the attached branch and canonical HEAD
// commit for a Git worktree, rejecting detached HEAD and non-commit objects.
func reviewAttachedBranchHead(ctx context.Context, runner wsgit.Runner, root string) (string, string, error) {
	branch, err := wsgit.CurrentBranch(ctx, runner, root)
	if err != nil {
		return "", "", fmt.Errorf("resolve attached branch for %q: %w", root, err)
	}
	if branch == "" {
		return "", "", fmt.Errorf("HEAD is detached in %q; an attached branch is required", root)
	}
	head, err := wsreview.ResolveCommitLocal(ctx, runner, root, "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("resolve HEAD commit in %q: %w", root, err)
	}
	return branch, head, nil
}

// resolveReviewPinnedCommit validates a full 40-hex pinned commit SHA whose
// object is a commit, rejecting tag-object SHAs and abbreviations.
func resolveReviewPinnedCommit(ctx context.Context, runner wsgit.Runner, root, raw string) (string, error) {
	sha := strings.ToLower(strings.TrimSpace(raw))
	if !reviewPinnedSHARE.MatchString(sha) {
		return "", fmt.Errorf("pinned commit %q must be a full 40-character hex SHA", raw)
	}
	resolved, err := wsreview.ResolveCommitLocal(ctx, runner, root, sha)
	if err != nil {
		return "", fmt.Errorf("pinned commit %s not found locally: %w", sha, err)
	}
	if resolved != sha {
		return "", fmt.Errorf("pinned commit %q resolves to %s; tag-object SHAs are refused, pass the pinned commit SHA", raw, resolved)
	}
	return sha, nil
}

// reviewCommitIsAncestor reports whether ancestor is equal to or an ancestor
// of descendant using local objects only.
func reviewCommitIsAncestor(ctx context.Context, runner wsgit.Runner, root, ancestor, descendant string) (bool, error) {
	if ancestor == descendant {
		return true, nil
	}
	return wsreview.IsAncestorLocal(ctx, runner, root, ancestor, descendant)
}
