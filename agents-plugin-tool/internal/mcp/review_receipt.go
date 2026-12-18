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

var reviewPinnedSHARE = regexp.MustCompile(`^[0-9a-f]{40}$`)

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
	Worktree         string `json:"worktree"`
	CreatedAt        string `json:"created_at"`
}

type reviewReceiptCaller struct {
	Key         string
	ReplyID     string
	Root        string
	Playbook    string
	Tier        string
	Worktree    string
	Authority   string
	Record      wsagent.Record
	RecordFound bool
	Entry       sessionEntry
	EntryFound  bool
}

func (s *Server) handleReviewReceipt(ctx context.Context, id json.RawMessage, args, meta map[string]any, callerKey string) response {
	for _, name := range []string{
		"reviewer_reply_id", "reply_id", "reviewer_identity", "reviewer_role",
		"reviewer_authority", "authority", "permission_level", "reviewer_playbook",
		"reviewer_tier", "worktree", "reviewer",
	} {
		if _, present := args[name]; present {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: caller-supplied identity field %q is not accepted; identity and authority come from the authenticated session", name))
		}
	}

	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	if bound := strings.TrimSpace(s.connectionSessionKey()); bound != "" && key != "" && key != bound {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: supplied session_key does not match the connection-bound session key"))
	}
	if key == "" {
		key = strings.TrimSpace(callerKey)
	}
	if key == "" {
		key = strings.TrimSpace(s.connectionSessionKey())
	}
	if key == "" {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: mandatory session_key is required"))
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
	case "clean", "non-clean", "blocked":
	default:
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: invalid verdict %q (want clean, non-clean, or blocked)", verdict))
	}

	caller, err := s.resolveReviewReceiptCaller(ctx, key)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	root := caller.Root
	if strings.TrimSpace(root) == "" {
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
	if raw, present, err := optionalReviewString(args, "head"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present && raw != "" {
		reviewedHead, err = resolveReviewPinnedCommit(ctx, runner, root, raw)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: head: %w", err))
		}
		ok, err := reviewCommitIsAncestor(ctx, runner, root, reviewedHead, currentHead)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: inspect reviewed head lineage: %w", err))
		}
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: reviewed head %s is not on the current branch %q lineage at HEAD %s", reviewedHead, branch, currentHead))
		}
	}

	reviewedBase := ""
	if raw, present, err := optionalReviewString(args, "base"); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: %w", err))
	} else if present && raw != "" {
		reviewedBase, err = resolveReviewPinnedCommit(ctx, runner, root, raw)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: base: %w", err))
		}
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
	}
	store, storeDir, err := s.reviewEvidenceStore(ctx, root)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("review.receipt refused: clone-local project store %s: %w", storeDir, err))
	}
	if err := store.UpsertReviewReceipt(ctx, row); err != nil {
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
	if !present || raw == nil {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", false, fmt.Errorf("%s must be a string", name)
	}
	return strings.TrimSpace(value), true, nil
}

// resolveReviewReceiptCaller verifies exact read-only authority from either a
// known live session binding or a daemon-verified stdio child binding. A bare
// permission environment variable is never accepted as authority.
func (s *Server) resolveReviewReceiptCaller(ctx context.Context, key string) (reviewReceiptCaller, error) {
	replyID := wsmailbox.ReplyID(key)
	if !wsdashboard.ValidReplyID(replyID) {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: authenticated session key has no valid reply-id")
	}
	caller := reviewReceiptCaller{Key: key, ReplyID: replyID, Authority: string(wsfs.AuthorityReadOnly)}

	if s.fileWrites != nil {
		level := s.fileWrites.AuthorityForCall()
		if level != wsfs.AuthorityReadOnly {
			if level == "" {
				return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: read-only authority is unavailable or revoked on this connection; exact server-verified read-only authority is required")
			}
			return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: exact server-verified read-only authority is required; current live authority is %q", string(level))
		}
		entry, found := s.lookupSession(key)
		if !found {
			return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: unknown_session: session key not found in the live session registry; cannot verify live read-only authority")
		}
		caller.Entry = entry
		caller.EntryFound = true
		caller.Root = entry.root
		rec, recFound, _ := s.lookupAgentRecord(key)
		if recFound && rec.ReplyID != "" && rec.ReplyID != replyID {
			return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: authenticated reply-id %q does not match daemon agent record reply-id %q", replyID, rec.ReplyID)
		}
		caller.Record = rec
		caller.RecordFound = recFound
		caller.Playbook = s.callerPlaybookStem(key, rec, recFound)
		caller.Tier = rec.Tier
		caller.Worktree, _ = wsstate.WorktreeHash(s.stateOptions(), caller.Root)
		return caller, nil
	}

	bound := strings.TrimSpace(s.connectionSessionKey())
	if bound == "" || bound != key {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: no live authority binding for this connection; environment permission flags alone are not a verified binding")
	}
	rec, authority, found, err := s.lookupVerifiedReviewBinding(ctx, key)
	if err != nil {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: verified daemon agent binding unavailable: %w", err)
	}
	if !found {
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: no verified daemon agent binding for this session key; environment permission flags alone are not a verified binding")
	}
	if authority != string(wsagent.PermissionReadOnly) {
		if authority == "" {
			return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: verified daemon binding has no live authority; exact read-only authority is required")
		}
		return reviewReceiptCaller{}, fmt.Errorf("review.receipt refused: verified daemon binding authority is %q; exact read-only authority is required", authority)
	}
	caller.Record = rec
	caller.RecordFound = true
	caller.Root = rec.Root
	caller.Playbook = s.callerPlaybookStem(key, rec, true)
	caller.Tier = rec.Tier
	caller.Worktree, _ = wsstate.WorktreeHash(s.stateOptions(), caller.Root)
	return caller, nil
}

type reviewAgentSnapshotHost interface {
	AgentRecord(replyID string) (wsdashboard.AgentRecordSnapshot, bool)
}

func (s *Server) lookupVerifiedReviewBinding(ctx context.Context, key string) (wsagent.Record, string, bool, error) {
	replyID := wsmailbox.ReplyID(key)
	if !wsdashboard.ValidReplyID(replyID) {
		return wsagent.Record{}, "", false, nil
	}
	if host, ok := s.agents.(reviewAgentSnapshotHost); ok {
		snap, found := host.AgentRecord(replyID)
		if !found || snap.WSKey != key {
			return wsagent.Record{}, "", false, nil
		}
		return recordFromSnapshot(snap, key), snap.Authority, true, nil
	}
	if reader := s.agentRecordReader(); reader != nil {
		if host, ok := reader.(reviewAgentSnapshotHost); ok {
			snap, found := host.AgentRecord(replyID)
			if !found || snap.WSKey != key {
				return wsagent.Record{}, "", false, nil
			}
			return recordFromSnapshot(snap, key), snap.Authority, true, nil
		}
		rec, found := reader.RecordByReplyID(replyID)
		if !found || rec.WSKey != key {
			return wsagent.Record{}, "", false, nil
		}
		authority := ""
		if rec.MCPEnv[wsagent.EnvAgentSessionKey] == key {
			authority = rec.MCPEnv[wsagent.EnvPermissionLevel]
		}
		return rec, authority, true, nil
	}
	dir, err := s.dashboard.stateDir()
	if err != nil {
		return wsagent.Record{}, "", false, err
	}
	var snap wsdashboard.AgentRecordSnapshot
	var found bool
	client := s.metaHTTPClient()
	err = s.withDaemonMeta(dir, func() error {
		var fetchErr error
		snap, found, fetchErr = wsdashboard.FetchAgentRecord(ctx, client, dir, replyID, key, s.endpoint)
		return fetchErr
	})
	if err != nil {
		return wsagent.Record{}, "", false, err
	}
	if !found {
		return wsagent.Record{}, "", false, nil
	}
	return recordFromSnapshot(snap, key), snap.Authority, true, nil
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
	out, err := runner.RunGit(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("resolve HEAD commit in %q: %w", root, err)
	}
	head := strings.TrimSpace(string(out))
	if _, err := resolveReviewPinnedCommit(ctx, runner, root, head); err != nil {
		return "", "", fmt.Errorf("validate HEAD commit %q: %w", head, err)
	}
	return branch, head, nil
}

// resolveReviewPinnedCommit validates a full lowercase 40-hex pinned commit
// SHA whose object is a commit, rejecting tag-object SHAs and abbreviations.
func resolveReviewPinnedCommit(ctx context.Context, runner wsgit.Runner, root, raw string) (string, error) {
	sha := strings.TrimSpace(raw)
	if !reviewPinnedSHARE.MatchString(sha) {
		return "", fmt.Errorf("pinned commit %q must be a full 40-character lowercase hex SHA", raw)
	}
	out, err := runner.RunGit(ctx, root, "cat-file", "-t", sha)
	if err != nil {
		return "", fmt.Errorf("pinned commit %s not found locally: %w", sha, err)
	}
	objectType := strings.TrimSpace(string(out))
	if objectType != "commit" {
		return "", fmt.Errorf("%s is a %s object, not a commit; tag-object SHAs are refused, pass the pinned commit SHA", sha, objectType)
	}
	out, err = runner.RunGit(ctx, root, "rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("pinned commit %s did not resolve as a commit: %w", sha, err)
	}
	if resolved := strings.TrimSpace(string(out)); resolved != sha {
		return "", fmt.Errorf("pinned commit %q is not canonical (resolved to %s)", raw, resolved)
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
