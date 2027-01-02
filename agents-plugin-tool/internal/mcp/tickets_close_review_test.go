package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsprovenance"
)

const (
	closeReviewStem       = "261218-feat-close-review-gate"
	closeReviewSecondStem = "261218-feat-close-review-second"
	closeReviewBranch     = "impl/develop/close-review-gate"
)

type closeReviewRepo struct {
	root, branch, base, head, stem string
}

func newCloseReviewRepo(t *testing.T, stem string, files map[string]string) closeReviewRepo {
	t.Helper()
	root := t.TempDir()
	initGit(t, root)
	root = canonicalRootForTest(t, root)
	mustWrite(t, root, "seed.txt", "seed\n")
	runGit(t, root, "add", "seed.txt")
	runGit(t, root, "commit", "-m", "seed")
	runGit(t, root, "branch", "-M", "develop")
	base := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	branch := "impl/develop/" + stem
	runGit(t, root, "checkout", "-b", branch)
	mustWrite(t, root, "ai-docs/tickets/todo/"+stem+".md", "---\ntitle: Close review gate\n---\n# Close review gate\n")
	for rel, body := range files {
		mustWrite(t, root, rel, body)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-m", "work")
	head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	return closeReviewRepo{root: root, branch: branch, base: base, head: head, stem: stem}
}

func closeReviewEnv(t *testing.T) (cache, config string) {
	t.Helper()
	return t.TempDir(), t.TempDir()
}

// newCloseReviewServer pins wsflow: tickets.close review-gate behavior is a
// preexisting wsflow contract, including its plain-folder auto-allow case,
// which the plain-folder -> Vanilla fallback would otherwise hide.
func newCloseReviewServer(t *testing.T, root, cache, config string, reader AgentRecordReader, extraEnv ...string) *Server {
	t.Helper()
	kv := append([]string{"WS_CACHE_HOME=" + cache, "WS_CONFIG_HOME=" + config}, extraEnv...)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: parallelTestEnv(t, kv...), WorkflowMode: wsflowmode.ModeWSFlow})
	if reader != nil {
		s.recordReader = reader
	}
	t.Cleanup(s.Close)
	return s
}

func closeReviewKey(t *testing.T, root, cache, config string, scope toolRole, parent string) string {
	t.Helper()
	return mintReviewReceiptKey(t, root, cache, config, scope, parent)
}

func closeReviewRec(key, root string) wsagent.Record {
	return reviewReceiptTestRecord(key, root, "delegate-implementer", "medium")
}

func closeReviewCall(t *testing.T, s *Server, key string, args map[string]any) response {
	t.Helper()
	payload := make(map[string]any, len(args)+1)
	for k, v := range args {
		payload[k] = v
	}
	if key != "" {
		payload["session_key"] = key
	}
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), "tickets.close", payload, nil))
}

func requireCloseReviewRefused(t *testing.T, resp response, wants ...string) string {
	t.Helper()
	if !responseIsError(resp) {
		t.Fatalf("expected refusal, got %q", doResponseText(resp))
	}
	text := doResponseText(resp)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal %q missing %q", text, want)
		}
	}
	return text
}

func closeReviewTicketPath(repo closeReviewRepo, statusDir string) string {
	return filepath.Join(repo.root, "ai-docs", "tickets", statusDir, repo.stem+".md")
}

func requireCloseReviewTicketInPlace(t *testing.T, repo closeReviewRepo) {
	t.Helper()
	if _, err := os.Stat(closeReviewTicketPath(repo, "todo")); err != nil {
		t.Fatalf("refused close moved the ticket: %v", err)
	}
	if _, err := os.Stat(closeReviewTicketPath(repo, ".done")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused close created a .done ticket: %v", err)
	}
	if status := strings.TrimSpace(string(runGitOutput(t, repo.root, "status", "--porcelain"))); status != "" {
		t.Fatalf("refused close changed the checkout:\n%s", status)
	}
}

func requireCloseReviewTicketMoved(t *testing.T, repo closeReviewRepo, statusDir string) {
	t.Helper()
	if _, err := os.Stat(closeReviewTicketPath(repo, statusDir)); err != nil {
		t.Fatalf("closed ticket missing from %s: %v", statusDir, err)
	}
	if _, err := os.Stat(closeReviewTicketPath(repo, "todo")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed ticket still in todo: %v", err)
	}
}

func closeReviewStore(t *testing.T, s *Server, root string) *wsdostate.Store {
	t.Helper()
	store, err := s.doStateStores().GetOrOpenBounded(context.Background(), reviewReceiptStoreDir(t, s, root))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func closeReviewRecordProvenance(t *testing.T, s *Server, repo closeReviewRepo, replyID string) {
	t.Helper()
	store := closeReviewStore(t, s, repo.root)
	err := store.RecordCommitProvenance(context.Background(), repo.head, wsprovenance.Provenance{
		Harness: "fixture", Model: "fixture-model", Provider: "fixture", Effort: "medium",
		Tier: "medium", Playbook: "delegate-implementer", WT: "fixture", ReplyID: replyID,
		Branch: repo.branch, Kind: wsprovenance.KindCommit, CreatedAt: reviewReceiptTestTime.Format("2006-01-02T15:04:05Z"),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func closeReviewInsertReceipt(t *testing.T, s *Server, repo closeReviewRepo, reviewerReplyID, verdict, authority string) {
	t.Helper()
	store := closeReviewStore(t, s, repo.root)
	err := store.UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
		TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewerReplyID: reviewerReplyID, ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
		Authority: authority, Verdict: verdict, CreatedAt: reviewReceiptTestTime.Format("2006-01-02T15:04:05Z"),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func closeReviewIssueReceipt(t *testing.T, reviewer *Server, reviewerKey string, args map[string]any) {
	t.Helper()
	resp := reviewReceiptCall(t, reviewer, reviewerKey, args)
	if responseIsError(resp) {
		t.Fatalf("review.receipt failed: %s", doResponseText(resp))
	}
}

type closeReviewOverrideRow struct {
	stem, branch, head, actor, scope, reason string
}

func closeReviewOverrideRows(t *testing.T, s *Server, root string) []closeReviewOverrideRow {
	t.Helper()
	if !reviewReceiptStoreFileExists(t, s, root) {
		return nil
	}
	db := provenanceTestDB(t, reviewReceiptStoreDir(t, s, root))
	rows, err := db.Query("SELECT ticket_stem,branch,head,actor_reply_id,actor_scope,reason FROM review_gate_overrides ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []closeReviewOverrideRow
	for rows.Next() {
		var row closeReviewOverrideRow
		if err := rows.Scan(&row.stem, &row.branch, &row.head, &row.actor, &row.scope, &row.reason); err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTicketsCloseReviewGateAutoAllowsAndNoStore(t *testing.T) {
	t.Run("dropped-ungated", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "dropped"})
		if responseIsError(resp) {
			t.Fatalf("dropped close failed: %s", doResponseText(resp))
		}
		requireCloseReviewTicketMoved(t, repo, ".dropped")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("dropped close opened or created the clone-local review store")
		}
	})

	t.Run("plain-folder", func(t *testing.T) {
		root := t.TempDir()
		stem := closeReviewStem
		mustWrite(t, root, "ai-docs/tickets/todo/"+stem+".md", "---\ntitle: Plain\n---\n# Plain\n")
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, root, cache, config, newTestRecordReader(closeReviewRec(key, root)))
		resp := closeReviewCall(t, s, key, map[string]any{"stem": stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("plain-folder close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"auto-allowed plain-folder", "review_phase: lite"} {
			if !strings.Contains(text, want) {
				t.Fatalf("plain-folder response missing %q:\n%s", want, text)
			}
		}
		if _, err := os.Stat(filepath.Join(root, "ai-docs", "tickets", ".done", stem+".md")); err != nil {
			t.Fatalf("plain-folder close did not move the ticket: %v", err)
		}
		if reviewReceiptStoreFileExists(t, s, root) {
			t.Fatal("plain-folder close created the clone-local review store")
		}
	})

	t.Run("review-phase-off", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
		disableTicketsCloseReviewPhase(t, s, key)
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("review_phase=off close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"auto-allowed review_phase=off", "review_phase: off (resolution: session)"} {
			if !strings.Contains(text, want) {
				t.Fatalf("review_phase=off response missing %q:\n%s", want, text)
			}
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("review_phase=off close created the clone-local review store")
		}
	})

	t.Run("pure-docs", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"ai-docs/notes.md": "doc\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("pure-docs close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"auto-allowed pure-docs", "review_phase: lite"} {
			if !strings.Contains(text, want) {
				t.Fatalf("pure-docs response missing %q:\n%s", want, text)
			}
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("pure-docs close created the clone-local review store")
		}
	})

	t.Run("pure-docs-configured-exclude", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"generated/out.go": "package generated\n"})
		mustWrite(t, repo.root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nexclude: generated/**\n")
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("pure-docs excluded close failed: %s", doResponseText(resp))
		}
		if !strings.Contains(doResponseText(resp), "auto-allowed pure-docs") {
			t.Fatalf("excluded close was not auto-allowed as pure-docs: %s", doResponseText(resp))
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("pure-docs excluded close created the clone-local review store")
		}
	})
}

func TestTicketsCloseReviewGateRefusalsAndNoMutation(t *testing.T) {
	t.Run("missing-receipt", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		reader := newTestRecordReader(closeReviewRec(key, repo.root), closeReviewRec(impl, repo.root))
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		requireCloseReviewRefused(t, resp, "no review receipt exists", "store_scope: clone-local project store", "remedies:", "review.receipt(ticket_stem: \""+repo.stem+"\")")
		requireCloseReviewTicketInPlace(t, repo)
	})

	for _, verdict := range []string{"non-clean", "blocked"} {
		t.Run("verdict-"+verdict, func(t *testing.T) {
			repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
			cache, config := closeReviewEnv(t)
			key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
			impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
			reviewer, reviewerKey, reviewerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
			reader := newTestRecordReader(closeReviewRec(key, repo.root), closeReviewRec(impl, repo.root), reviewerRec)
			s := newCloseReviewServer(t, repo.root, cache, config, reader)
			closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
			closeReviewIssueReceipt(t, reviewer, reviewerKey, map[string]any{"ticket_stem": repo.stem, "verdict": verdict})
			resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
			requireCloseReviewRefused(t, resp, "not clean")
			requireCloseReviewTicketInPlace(t, repo)
		})
	}

	t.Run("missing-provenance", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		reviewer, reviewerKey, reviewerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root), reviewerRec))
		closeReviewIssueReceipt(t, reviewer, reviewerKey, map[string]any{"ticket_stem": repo.stem, "verdict": "clean"})
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		requireCloseReviewRefused(t, resp, "no commit_provenance row", "re-commit via ws/git.commit", "review_gate_override: true", "store_scope: clone-local project store")
		requireCloseReviewTicketInPlace(t, repo)
	})

	t.Run("stale-reviewed-head", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		reviewerKey := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		reader := newTestRecordReader(closeReviewRec(key, repo.root), closeReviewRec(impl, repo.root), closeReviewRec(reviewerKey, repo.root))
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))

		runGit(t, repo.root, "checkout", "-b", "side", repo.base)
		mustWrite(t, repo.root, "side.go", "package side\n")
		runGit(t, repo.root, "add", "side.go")
		runGit(t, repo.root, "commit", "-m", "side")
		sideHead := strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "HEAD")))
		runGit(t, repo.root, "checkout", repo.branch)

		store := closeReviewStore(t, s, repo.root)
		err := store.UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
			TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: sideHead,
			ReviewerReplyID: wsmailbox.ReplyID(reviewerKey), ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
			Authority: "read-only", Verdict: "clean", CreatedAt: reviewReceiptTestTime.Format("2006-01-02T15:04:05Z"),
		})
		if err != nil {
			t.Fatal(err)
		}
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		requireCloseReviewRefused(t, resp, "not ancestors of the current HEAD", "stale or other-branch receipts ignored")
		requireCloseReviewTicketInPlace(t, repo)
	})

	t.Run("other-branch-and-stem-receipts-ignored", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		reviewerKey := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		reader := newTestRecordReader(closeReviewRec(key, repo.root), closeReviewRec(impl, repo.root), closeReviewRec(reviewerKey, repo.root))
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		store := closeReviewStore(t, s, repo.root)
		for _, row := range []wsdostate.ReviewReceipt{
			{TicketStem: repo.stem, Branch: "impl/develop/other", ReviewedHead: repo.head, ReviewerReplyID: wsmailbox.ReplyID(reviewerKey), Authority: "read-only", Verdict: "clean", CreatedAt: "2026-12-18T00:00:00Z"},
			{TicketStem: closeReviewSecondStem, Branch: repo.branch, ReviewedHead: repo.head, ReviewerReplyID: wsmailbox.ReplyID(reviewerKey), Authority: "read-only", Verdict: "clean", CreatedAt: "2026-12-18T00:00:00Z"},
		} {
			if err := store.UpsertReviewReceipt(context.Background(), row); err != nil {
				t.Fatal(err)
			}
		}
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		requireCloseReviewRefused(t, resp, "no review receipt exists")
		requireCloseReviewTicketInPlace(t, repo)
	})

	t.Run("ancestor-reviewed-head-accepted", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		reviewedHead := repo.head
		mustWrite(t, repo.root, "app/more.go", "package app\n")
		runGit(t, repo.root, "add", "app/more.go")
		runGit(t, repo.root, "commit", "-m", "later work")
		repo.head = strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "HEAD")))

		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		reviewer, reviewerKey, reviewerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
		reader := newTestRecordReader(closeReviewRec(key, repo.root), closeReviewRec(impl, repo.root), reviewerRec)
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		closeReviewIssueReceipt(t, reviewer, reviewerKey, map[string]any{
			"ticket_stem": repo.stem, "verdict": "clean", "head": reviewedHead,
		})
		resp := closeReviewCall(t, s, key, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("ancestor reviewed head close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"satisfied ticket " + repo.stem, "reviewed_head " + reviewedHead, "review_phase: lite"} {
			if !strings.Contains(text, want) {
				t.Fatalf("ancestor close response missing %q:\n%s", want, text)
			}
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
		rows := reviewReceiptRows(t, s, repo.root, repo.stem, repo.branch)
		if len(rows) != 1 || rows[0].ReviewedHead != reviewedHead || rows[0].Verdict != "clean" {
			t.Fatalf("ancestor receipt rows = %+v", rows)
		}
	})
}

func TestTicketsCloseReviewGateIdentityAliasesAndIndependentReviewer(t *testing.T) {
	t.Run("worker-spawned-readonly-child-accepted", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		lead := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		worker := closeReviewKey(t, repo.root, cache, config, roleLead, lead)
		reviewer, reviewerKey, reviewerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, worker, true, "code-reviewer", "small")
		reader := newTestRecordReader(closeReviewRec(lead, repo.root), closeReviewRec(worker, repo.root), reviewerRec)
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(worker))
		closeReviewIssueReceipt(t, reviewer, reviewerKey, map[string]any{"ticket_stem": repo.stem, "verdict": "clean"})
		resp := closeReviewCall(t, s, worker, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("worker-spawned read-only reviewer close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"satisfied ticket " + repo.stem, "reviewer " + wsmailbox.ReplyID(reviewerKey), "review_phase: lite"} {
			if !strings.Contains(text, want) {
				t.Fatalf("worker-spawned reviewer close response missing %q:\n%s", want, text)
			}
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
	})

	t.Run("hosted-readonly-reviewer-accepted", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		fx := newReviewReceiptHostedFixture(t, repo.root, cache, config)
		reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root), fx.rec)
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		closeReviewIssueReceipt(t, fx.s, fx.key, map[string]any{"ticket_stem": repo.stem, "verdict": "clean"})
		resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("hosted read-only reviewer close failed: %s", doResponseText(resp))
		}
		if !strings.Contains(doResponseText(resp), "reviewer "+wsmailbox.ReplyID(fx.key)) {
			t.Fatalf("hosted reviewer close response lacks reviewer identity:\n%s", doResponseText(resp))
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
	})

	t.Run("self-closing-and-alias-refused", func(t *testing.T) {
		for _, alias := range []bool{false, true} {
			name := "direct"
			if alias {
				name = "alias"
			}
			t.Run(name, func(t *testing.T) {
				repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
				cache, config := closeReviewEnv(t)
				closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
				impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
				reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root))
				reviewerReplyID := wsmailbox.ReplyID(closer)
				if alias {
					aliasID := wsmailbox.ReplyID(closeReviewKey(t, repo.root, cache, config, roleDelegate, ""))
					aliasRec := reviewReceiptTestRecord(closer, repo.root, "code-reviewer", "small")
					aliasRec.ReplyID = aliasID
					reader.Set(aliasRec)
					reviewerReplyID = aliasID
				}
				s := newCloseReviewServer(t, repo.root, cache, config, reader)
				closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
				closeReviewInsertReceipt(t, s, repo, reviewerReplyID, "clean", "read-only")
				resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
				requireCloseReviewRefused(t, resp, "closing caller (self-review refused, including identity aliases)")
				requireCloseReviewTicketInPlace(t, repo)
			})
		}
	})

	t.Run("head-implementer-and-alias-refused", func(t *testing.T) {
		for _, alias := range []bool{false, true} {
			name := "direct"
			if alias {
				name = "alias"
			}
			t.Run(name, func(t *testing.T) {
				repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
				cache, config := closeReviewEnv(t)
				closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
				impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
				reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root))
				reviewerReplyID := wsmailbox.ReplyID(impl)
				if alias {
					aliasID := wsmailbox.ReplyID(closeReviewKey(t, repo.root, cache, config, roleDelegate, ""))
					aliasRec := reviewReceiptTestRecord(impl, repo.root, "code-reviewer", "small")
					aliasRec.ReplyID = aliasID
					reader.Set(aliasRec)
					reviewerReplyID = aliasID
				}
				s := newCloseReviewServer(t, repo.root, cache, config, reader)
				closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
				closeReviewInsertReceipt(t, s, repo, reviewerReplyID, "clean", "read-only")
				resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
				requireCloseReviewRefused(t, resp, "HEAD commit_provenance implementer (self-review refused, including identity aliases)")
				requireCloseReviewTicketInPlace(t, repo)
			})
		}
	})
}

func TestTicketsCloseReviewGateLeadOverrideAuditAndRefusals(t *testing.T) {
	t.Run("lead-override-audit-and-replay-refusal", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{
			"app/main.go": "package app\n",
			"ai-docs/tickets/todo/" + closeReviewSecondStem + ".md": "---\ntitle: Second\n---\n# Second\n",
		})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
		reason := "emergency: reviewed offline"
		resp := closeReviewCall(t, s, key, map[string]any{
			"stem": repo.stem, "status": "done", "review_gate_override": true, "reason": reason,
		})
		if responseIsError(resp) {
			t.Fatalf("lead override close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"overridden by lead: " + reason, "review_phase: lite"} {
			if !strings.Contains(text, want) {
				t.Fatalf("override response missing %q:\n%s", want, text)
			}
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
		rows := closeReviewOverrideRows(t, s, repo.root)
		want := closeReviewOverrideRow{
			stem: repo.stem, branch: repo.branch, head: repo.head,
			actor: wsmailbox.ReplyID(key), scope: string(roleLead), reason: reason,
		}
		if len(rows) != 1 || rows[0] != want {
			t.Fatalf("override audit rows = %+v, want [%+v]", rows, want)
		}
		// The audit row is log-only and cannot authorize a later close.
		replay := closeReviewCall(t, s, key, map[string]any{"stem": closeReviewSecondStem, "status": "done"})
		requireCloseReviewRefused(t, replay, "no review receipt exists")
		if _, err := os.Stat(filepath.Join(repo.root, "ai-docs", "tickets", "todo", closeReviewSecondStem+".md")); err != nil {
			t.Fatalf("replay refusal moved the second ticket: %v", err)
		}
		if got := closeReviewOverrideRows(t, s, repo.root); len(got) != 1 {
			t.Fatalf("replay refusal changed override audit rows: %+v", got)
		}
	})

	t.Run("worker-and-child-refused-before-store", func(t *testing.T) {
		for _, tc := range []struct {
			name, scope string
			parented    bool
		}{
			{"parented-lead-worker", "lead", true},
			{"delegate-child", "delegate", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
				cache, config := closeReviewEnv(t)
				lead := closeReviewKey(t, repo.root, cache, config, roleLead, "")
				var key string
				if tc.scope == "lead" {
					key = closeReviewKey(t, repo.root, cache, config, roleLead, lead)
				} else {
					key = closeReviewKey(t, repo.root, cache, config, roleDelegate, lead)
				}
				reader := newTestRecordReader(closeReviewRec(lead, repo.root), closeReviewRec(key, repo.root))
				s := newCloseReviewServer(t, repo.root, cache, config, reader)
				resp := closeReviewCall(t, s, key, map[string]any{
					"stem": repo.stem, "status": "done", "review_gate_override": true, "reason": "worker try",
				})
				requireCloseReviewRefused(t, resp, "review_gate_override is lead-only")
				requireCloseReviewTicketInPlace(t, repo)
				if reviewReceiptStoreFileExists(t, s, repo.root) {
					t.Fatalf("%s override refusal created the review store", tc.name)
				}
			})
		}
	})

	t.Run("missing-and-blank-reason-refused-before-store", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args map[string]any
		}{
			{"missing", map[string]any{"stem": closeReviewStem, "status": "done", "review_gate_override": true}},
			{"blank", map[string]any{"stem": closeReviewStem, "status": "done", "review_gate_override": true, "reason": " \t "}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
				cache, config := closeReviewEnv(t)
				key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
				s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
				resp := closeReviewCall(t, s, key, tc.args)
				requireCloseReviewRefused(t, resp, "requires a nonblank reason")
				requireCloseReviewTicketInPlace(t, repo)
				if reviewReceiptStoreFileExists(t, s, repo.root) {
					t.Fatalf("%s reason refusal created the review store", tc.name)
				}
			})
		}
	})

	t.Run("readonly-override-refused-before-store", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		env := []string{
			wsagent.EnvAgentSessionKey + "=" + key,
			wsagent.EnvPermissionLevel + "=" + string(wsagent.PermissionReadOnly),
		}
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)), env...)
		args := map[string]any{
			"session_key": key, "stem": repo.stem, "status": "done",
			"review_gate_override": true, "reason": "read-only try",
		}
		resp := s.handleTicketsClose(context.Background(), json.RawMessage("1"), args, nil, key)
		requireCloseReviewRefused(t, resp, "unavailable to read-only callers")
		requireCloseReviewTicketInPlace(t, repo)
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("read-only override refusal created the review store")
		}
	})

	t.Run("bound-worker-presenting-lead-key-refused-before-store", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		lead := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		worker := closeReviewKey(t, repo.root, cache, config, roleLead, lead)
		env := []string{
			wsagent.EnvAgentSessionKey + "=" + worker,
			wsagent.EnvPermissionLevel + "=" + string(wsagent.PermissionWorkdirWrite),
		}
		reader := newTestRecordReader(closeReviewRec(lead, repo.root), closeReviewRec(worker, repo.root))
		s := newCloseReviewServer(t, repo.root, cache, config, reader, env...)
		resp := closeReviewCall(t, s, lead, map[string]any{
			"stem": repo.stem, "status": "done", "review_gate_override": true, "reason": "stolen lead key",
		})
		requireCloseReviewRefused(t, resp, "connection-bound session_key")
		requireCloseReviewTicketInPlace(t, repo)
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("bound worker lead-key refusal created the review store")
		}
	})

	t.Run("legacy-lease-override-cannot-bypass-review-gate", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
		resp := closeReviewCall(t, s, key, map[string]any{
			"stem": repo.stem, "status": "done",
			"dangerously_override_lease_status": true, "reason": "user asked to override lease",
		})
		requireCloseReviewRefused(t, resp, "no review receipt exists")
		requireCloseReviewTicketInPlace(t, repo)
		if rows := closeReviewOverrideRows(t, s, repo.root); len(rows) != 0 {
			t.Fatalf("legacy lease override wrote review-gate audit rows: %+v", rows)
		}
	})
}

func TestTicketsCloseReviewOldDaemonUndeclaredOverrideRefusedPreWrite(t *testing.T) {
	schema := toolInputSchema("tickets.close")
	props, _ := schema["properties"].(map[string]any)
	if _, declared := props["review_gate_override"]; !declared {
		t.Fatal("current tickets.close schema must declare review_gate_override")
	}
	legacyProps := make(map[string]any, len(props))
	for name, prop := range props {
		if name != "review_gate_override" {
			legacyProps[name] = prop
		}
	}
	legacySchema := make(map[string]any, len(schema))
	for key, value := range schema {
		legacySchema[key] = value
	}
	legacySchema["properties"] = legacyProps
	if !schemaClosed(legacySchema) {
		t.Fatal("legacy tickets.close schema must be closed for unknown-argument refusal")
	}
	refusal := toolArgumentsRefusal("tickets.close", legacySchema, nil, []string{"review_gate_override"}, "ws")
	for _, want := range []string{
		"tickets.close: invalid arguments; the tool did not run.",
		"unknown arguments: review_gate_override",
	} {
		if !strings.Contains(refusal, want) {
			t.Fatalf("legacy schema precheck refusal missing %q:\n%s", want, refusal)
		}
	}

	// Current dispatch also refuses an undeclared argument before the handler:
	// no ticket mutation and no review store are created.
	repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
	cache, config := closeReviewEnv(t)
	key := closeReviewKey(t, repo.root, cache, config, roleLead, "")
	s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(closeReviewRec(key, repo.root)))
	resp := closeReviewCall(t, s, key, map[string]any{
		"stem": repo.stem, "status": "done", "undeclared_override_flag": true,
	})
	requireCloseReviewRefused(t, resp, "tickets.close: invalid arguments; the tool did not run.", "unknown arguments: undeclared_override_flag")
	requireCloseReviewTicketInPlace(t, repo)
	if reviewReceiptStoreFileExists(t, s, repo.root) {
		t.Fatal("undeclared-argument precheck refusal created the review store")
	}
}

type closeReviewEvalFixture struct {
	repo      closeReviewRepo
	s         *Server
	reviewers []string
}

func newCloseReviewEvalFixture(t *testing.T, reviewerCount int) closeReviewEvalFixture {
	t.Helper()
	repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
	cache, config := closeReviewEnv(t)
	records := make([]wsagent.Record, 0, reviewerCount)
	reviewers := make([]string, 0, reviewerCount)
	for i := 0; i < reviewerCount; i++ {
		key := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		records = append(records, closeReviewRec(key, repo.root))
		reviewers = append(reviewers, wsmailbox.ReplyID(key))
	}
	s := newCloseReviewServer(t, repo.root, cache, config, newTestRecordReader(records...))
	return closeReviewEvalFixture{repo: repo, s: s, reviewers: reviewers}
}

func closeReviewCommitFile(t *testing.T, repo *closeReviewRepo, name string) string {
	t.Helper()
	mustWrite(t, repo.root, name, "recency\n")
	runGit(t, repo.root, "add", name)
	runGit(t, repo.root, "commit", "-m", name)
	head := strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "HEAD")))
	repo.head = head
	return head
}

// closeReviewCommitWithSmallerAncestor extends the branch until an ancestor's
// SHA sorts lexicographically before the new HEAD and returns that ancestor.
func closeReviewCommitWithSmallerAncestor(t *testing.T, repo *closeReviewRepo) string {
	t.Helper()
	seen := []string{repo.head}
	for i := 0; i < 256; i++ {
		head := closeReviewCommitFile(t, repo, fmt.Sprintf("recency-%d.txt", i))
		for _, sha := range seen {
			if sha < head {
				return sha
			}
		}
		seen = append(seen, head)
	}
	t.Fatal("could not produce an ancestor whose SHA sorts before the new HEAD")
	return ""
}

// closeReviewCommitWithAscendingAncestorPair extends the branch until two
// commits in history have an earlier lexically smaller SHA and a later
// lexically larger SHA, then adds one final commit so both stay strict
// ancestors of HEAD.
func closeReviewCommitWithAscendingAncestorPair(t *testing.T, repo *closeReviewRepo) (older, newer string) {
	t.Helper()
	seen := []string{repo.head}
	for i := 0; i < 256; i++ {
		head := closeReviewCommitFile(t, repo, fmt.Sprintf("pair-%d.txt", i))
		for _, sha := range seen {
			if sha < head {
				closeReviewCommitFile(t, repo, fmt.Sprintf("pair-head-%d.txt", i))
				return sha, head
			}
		}
		seen = append(seen, head)
	}
	t.Fatal("could not produce an ascending ancestor SHA pair")
	return "", ""
}

func closeReviewReceiptRow(repo closeReviewRepo, head, reviewer, verdict, authority, createdAt string) wsdostate.ReviewReceipt {
	return wsdostate.ReviewReceipt{
		TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: head,
		ReviewerReplyID: reviewer, ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
		Authority: authority, Verdict: verdict, CreatedAt: createdAt,
	}
}

// closeReviewEvaluate sorts rows in LookupReviewReceipts SQL order
// (reviewed_head ASC, reviewer_reply_id ASC) before invoking the gate evaluator.
func closeReviewEvaluate(t *testing.T, s *Server, repo closeReviewRepo, rows []wsdostate.ReviewReceipt, closingIDs, implementerIDs map[string]struct{}) *wsdostate.ReviewReceipt {
	t.Helper()
	ordered := append([]wsdostate.ReviewReceipt(nil), rows...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].ReviewedHead != ordered[j].ReviewedHead {
			return ordered[i].ReviewedHead < ordered[j].ReviewedHead
		}
		return ordered[i].ReviewerReplyID < ordered[j].ReviewerReplyID
	})
	accepted, diags := s.evaluateReviewReceipts(context.Background(), s.gitRunner(), repo.root, repo.head, ordered, closingIDs, implementerIDs)
	if accepted == nil {
		t.Fatalf("expected an accepted review receipt, got diagnostics %v", diags)
	}
	return accepted
}

func TestTicketsCloseReviewGateReceiptRecencySelection(t *testing.T) {
	t.Run("newer-exact-head-beats-older-lexically-smaller-ancestor", func(t *testing.T) {
		fx := newCloseReviewEvalFixture(t, 2)
		ancestor := closeReviewCommitWithSmallerAncestor(t, &fx.repo)
		head := fx.repo.head
		if !(ancestor < head) {
			t.Fatalf("fixture ancestor %s does not sort before head %s", ancestor, head)
		}
		rows := []wsdostate.ReviewReceipt{
			closeReviewReceiptRow(fx.repo, ancestor, fx.reviewers[0], "clean", "read-only", "2026-12-18T01:00:00Z"),
			closeReviewReceiptRow(fx.repo, head, fx.reviewers[1], "clean", "read-only", "2026-12-18T02:00:00Z"),
		}
		accepted := closeReviewEvaluate(t, fx.s, fx.repo, rows, nil, nil)
		if accepted.ReviewedHead != head || accepted.ReviewerReplyID != fx.reviewers[1] {
			t.Fatalf("selected %s from %s, want exact head %s from %s", accepted.ReviewedHead, accepted.ReviewerReplyID, head, fx.reviewers[1])
		}
	})

	t.Run("multiple-exact-head-newer-created-at-and-tie-break", func(t *testing.T) {
		fx := newCloseReviewEvalFixture(t, 2)
		first, second := fx.reviewers[0], fx.reviewers[1]
		if second < first {
			first, second = second, first
		}
		head := fx.repo.head
		// The first reviewer's timestamp is lexically larger but parses to an
		// earlier instant than the second reviewer's timestamp.
		rows := []wsdostate.ReviewReceipt{
			closeReviewReceiptRow(fx.repo, head, first, "clean", "read-only", "2026-12-18T03:00:00+02:00"),
			closeReviewReceiptRow(fx.repo, head, second, "clean", "read-only", "2026-12-18T02:00:00Z"),
		}
		accepted := closeReviewEvaluate(t, fx.s, fx.repo, rows, nil, nil)
		if accepted.ReviewerReplyID != second {
			t.Fatalf("selected reviewer %s, want newer CreatedAt reviewer %s", accepted.ReviewerReplyID, second)
		}

		tieRows := []wsdostate.ReviewReceipt{
			closeReviewReceiptRow(fx.repo, head, first, "clean", "read-only", "2026-12-18T04:00:00Z"),
			closeReviewReceiptRow(fx.repo, head, second, "clean", "read-only", "2026-12-18T04:00:00Z"),
		}
		accepted = closeReviewEvaluate(t, fx.s, fx.repo, tieRows, nil, nil)
		if accepted.ReviewerReplyID != first {
			t.Fatalf("selected reviewer %s on CreatedAt tie, want lexically smaller reviewer %s", accepted.ReviewerReplyID, first)
		}
	})

	t.Run("invalid-exact-head-never-displaces-valid-candidate", func(t *testing.T) {
		type badCase struct {
			name string
			ids  func(bad string) (closing, implementer map[string]struct{})
		}
		emptyIDs := func(string) (map[string]struct{}, map[string]struct{}) { return nil, nil }
		cases := []badCase{
			{"non-clean-verdict", emptyIDs},
			{"invalid-authority", emptyIDs},
			{"invalid-reviewer", emptyIDs},
			{"self-closing", func(bad string) (map[string]struct{}, map[string]struct{}) {
				return map[string]struct{}{bad: {}}, nil
			}},
			{"self-implementer", func(bad string) (map[string]struct{}, map[string]struct{}) {
				return nil, map[string]struct{}{bad: {}}
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fx := newCloseReviewEvalFixture(t, 3)
				ancestor := closeReviewCommitWithSmallerAncestor(t, &fx.repo)
				head := fx.repo.head
				goodExact, goodAncestor, badReviewer := fx.reviewers[0], fx.reviewers[1], fx.reviewers[2]
				bad := closeReviewReceiptRow(fx.repo, head, badReviewer, "clean", "read-only", "2026-12-18T09:00:00Z")
				switch tc.name {
				case "non-clean-verdict":
					bad.Verdict = "blocked"
				case "invalid-authority":
					bad.Authority = "workdir-write"
				case "invalid-reviewer":
					bad.ReviewerReplyID = ""
				}
				closingIDs, implementerIDs := tc.ids(badReviewer)

				exactRows := []wsdostate.ReviewReceipt{
					closeReviewReceiptRow(fx.repo, head, goodExact, "clean", "read-only", "2026-12-18T01:00:00Z"),
					bad,
				}
				accepted := closeReviewEvaluate(t, fx.s, fx.repo, exactRows, closingIDs, implementerIDs)
				if accepted.ReviewerReplyID != goodExact || accepted.ReviewedHead != head {
					t.Fatalf("selected %s from %s, want valid exact-head receipt from %s", accepted.ReviewedHead, accepted.ReviewerReplyID, goodExact)
				}

				ancestorRows := []wsdostate.ReviewReceipt{
					closeReviewReceiptRow(fx.repo, ancestor, goodAncestor, "clean", "read-only", "2026-12-18T01:00:00Z"),
					bad,
				}
				accepted = closeReviewEvaluate(t, fx.s, fx.repo, ancestorRows, closingIDs, implementerIDs)
				if accepted.ReviewerReplyID != goodAncestor || accepted.ReviewedHead != ancestor {
					t.Fatalf("selected %s from %s, want valid ancestor receipt %s from %s", accepted.ReviewedHead, accepted.ReviewerReplyID, ancestor, goodAncestor)
				}
			})
		}
	})

	t.Run("newer-created-at-ancestor-beats-older-lexically-smaller-ancestor", func(t *testing.T) {
		fx := newCloseReviewEvalFixture(t, 2)
		olderAncestor, newerAncestor := closeReviewCommitWithAscendingAncestorPair(t, &fx.repo)
		if !(olderAncestor < newerAncestor) {
			t.Fatalf("fixture older ancestor %s does not sort before newer ancestor %s", olderAncestor, newerAncestor)
		}
		if fx.repo.head == olderAncestor || fx.repo.head == newerAncestor {
			t.Fatalf("fixture HEAD %s must be distinct from ancestors %s and %s", fx.repo.head, olderAncestor, newerAncestor)
		}
		rows := []wsdostate.ReviewReceipt{
			closeReviewReceiptRow(fx.repo, olderAncestor, fx.reviewers[0], "clean", "read-only", "2026-12-18T01:00:00Z"),
			closeReviewReceiptRow(fx.repo, newerAncestor, fx.reviewers[1], "clean", "read-only", "2026-12-18T02:00:00Z"),
		}
		accepted := closeReviewEvaluate(t, fx.s, fx.repo, rows, nil, nil)
		if accepted.ReviewedHead != newerAncestor || accepted.ReviewerReplyID != fx.reviewers[1] {
			t.Fatalf("selected ancestor %s from %s, want newer CreatedAt ancestor %s from %s", accepted.ReviewedHead, accepted.ReviewerReplyID, newerAncestor, fx.reviewers[1])
		}
	})
}

func TestTicketsCloseReviewGateRoutedSkip(t *testing.T) {
	const (
		matchedRules = "review.rules.default_posture: 1-file mechanical edit"
		rationale    = "localized helper edit with focused test"
	)

	t.Run("exact-head-accepted", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		cache, config := closeReviewEnv(t)
		closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		router, routerKey, routerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "review-router", "small")
		reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root), routerRec)
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		closeReviewIssueReceipt(t, router, routerKey, map[string]any{
			"ticket_stem": repo.stem, "verdict": "routed_skip", "base": repo.base,
			"matched_rules": matchedRules, "rationale": rationale,
		})
		resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("exact-head routed_skip close failed: %s", doResponseText(resp))
		}
		if text := doResponseText(resp); !strings.Contains(text, "verdict routed_skip") {
			t.Fatalf("close response missing verdict routed_skip:\n%s", text)
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
	})

	t.Run("ancestor-with-docs-only-result-commit-accepted", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		reviewedHead := repo.head
		mustWrite(t, repo.root, "ai-docs/tickets/todo/"+repo.stem+".md", "---\ntitle: Close review gate\n---\n# Close review gate\n\n### Result\nDone.\n")
		runGit(t, repo.root, "add", "ai-docs/tickets/todo/"+repo.stem+".md")
		runGit(t, repo.root, "commit", "-m", "docs: add result")
		repo.head = strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "HEAD")))

		cache, config := closeReviewEnv(t)
		closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		router, routerKey, routerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "review-router", "small")
		reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root), routerRec)
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		closeReviewIssueReceipt(t, router, routerKey, map[string]any{
			"ticket_stem": repo.stem, "verdict": "routed_skip", "base": repo.base, "head": reviewedHead,
			"matched_rules": matchedRules, "rationale": rationale,
		})
		resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(resp) {
			t.Fatalf("docs-only post-routed_skip close failed: %s", doResponseText(resp))
		}
		text := doResponseText(resp)
		for _, want := range []string{"reviewed_head " + reviewedHead, "verdict routed_skip"} {
			if !strings.Contains(text, want) {
				t.Fatalf("close response missing %q:\n%s", want, text)
			}
		}
		requireCloseReviewTicketMoved(t, repo, ".done")
	})

	t.Run("ancestor-with-code-commit-rejected", func(t *testing.T) {
		repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
		reviewedHead := repo.head
		mustWrite(t, repo.root, "app/after.go", "package app\n")
		runGit(t, repo.root, "add", "app/after.go")
		runGit(t, repo.root, "commit", "-m", "code after routed_skip")
		repo.head = strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "HEAD")))

		cache, config := closeReviewEnv(t)
		closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
		impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
		router, routerKey, routerRec := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "review-router", "small")
		reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root), routerRec)
		s := newCloseReviewServer(t, repo.root, cache, config, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		closeReviewIssueReceipt(t, router, routerKey, map[string]any{
			"ticket_stem": repo.stem, "verdict": "routed_skip", "base": repo.base, "head": reviewedHead,
			"matched_rules": matchedRules, "rationale": rationale,
		})
		resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
		requireCloseReviewRefused(t, resp, "code changes landed after routed_skip")
		requireCloseReviewTicketInPlace(t, repo)
	})

	t.Run("self-review-implementer-missing-prov-and-forged-row-rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			setup   func(t *testing.T, s *Server, repo closeReviewRepo, closer, impl, router string)
			wantErr string
		}{
			{
				name: "self-closing",
				setup: func(t *testing.T, s *Server, repo closeReviewRepo, closer, impl, _ string) {
					closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
					if err := closeReviewStore(t, s, repo.root).UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
						TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: repo.head,
						ReviewerReplyID: wsmailbox.ReplyID(closer), ReviewerPlaybook: "review-router",
						Authority: "read-only", Verdict: "routed_skip",
						MatchedRules: matchedRules, Rationale: rationale, CreatedAt: "2027-01-02T05:00:00Z",
					}); err != nil {
						t.Fatal(err)
					}
				},
				wantErr: "closing caller",
			},
			{
				name: "self-implementer",
				setup: func(t *testing.T, s *Server, repo closeReviewRepo, _, impl, _ string) {
					closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
					if err := closeReviewStore(t, s, repo.root).UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
						TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: repo.head,
						ReviewerReplyID: wsmailbox.ReplyID(impl), ReviewerPlaybook: "review-router",
						Authority: "read-only", Verdict: "routed_skip",
						MatchedRules: matchedRules, Rationale: rationale, CreatedAt: "2027-01-02T05:00:00Z",
					}); err != nil {
						t.Fatal(err)
					}
				},
				wantErr: "HEAD commit_provenance implementer",
			},
			{
				name: "missing-provenance",
				setup: func(t *testing.T, s *Server, repo closeReviewRepo, _, _, router string) {
					if err := closeReviewStore(t, s, repo.root).UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
						TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: repo.head,
						ReviewerReplyID: wsmailbox.ReplyID(router), ReviewerPlaybook: "review-router",
						Authority: "read-only", Verdict: "routed_skip",
						MatchedRules: matchedRules, Rationale: rationale, CreatedAt: "2027-01-02T05:00:00Z",
					}); err != nil {
						t.Fatal(err)
					}
				},
				wantErr: "has verdict routed_skip, but HEAD commit_provenance is required",
			},
			{
				name: "forged-non-router-playbook",
				setup: func(t *testing.T, s *Server, repo closeReviewRepo, _, impl, router string) {
					closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
					if err := closeReviewStore(t, s, repo.root).UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
						TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: repo.head,
						ReviewerReplyID: wsmailbox.ReplyID(router), ReviewerPlaybook: "explore",
						Authority: "read-only", Verdict: "routed_skip",
						MatchedRules: matchedRules, Rationale: rationale, CreatedAt: "2027-01-02T05:00:00Z",
					}); err != nil {
						t.Fatal(err)
					}
				},
				wantErr: "routed_skip receipt(s) are invalid",
			},
			{
				name: "forged-blank-rationale",
				setup: func(t *testing.T, s *Server, repo closeReviewRepo, _, impl, router string) {
					closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
					if err := closeReviewStore(t, s, repo.root).UpsertReviewReceipt(context.Background(), wsdostate.ReviewReceipt{
						TicketStem: repo.stem, Branch: repo.branch, ReviewedHead: repo.head,
						ReviewerReplyID: wsmailbox.ReplyID(router), ReviewerPlaybook: "review-router",
						Authority: "read-only", Verdict: "routed_skip",
						MatchedRules: matchedRules, Rationale: "   ", CreatedAt: "2027-01-02T05:00:00Z",
					}); err != nil {
						t.Fatal(err)
					}
				},
				wantErr: "routed_skip receipt(s) are invalid",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := newCloseReviewRepo(t, closeReviewStem, map[string]string{"app/main.go": "package app\n"})
				cache, config := closeReviewEnv(t)
				closer := closeReviewKey(t, repo.root, cache, config, roleLead, "")
				impl := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
				router := closeReviewKey(t, repo.root, cache, config, roleDelegate, "")
				reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root), closeReviewRec(router, repo.root))
				s := newCloseReviewServer(t, repo.root, cache, config, reader)
				tc.setup(t, s, repo, closer, impl, router)
				resp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
				requireCloseReviewRefused(t, resp, tc.wantErr)
				requireCloseReviewTicketInPlace(t, repo)
			})
		}
	})
}
