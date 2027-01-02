package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	reviewReceiptTestStem   = "261218-feat-review-receipt"
	reviewReceiptTestBranch = "impl/develop/review-receipt-test"
)

var reviewReceiptTestTime = time.Date(2026, 12, 18, 3, 4, 5, 0, time.UTC)

type reviewReceiptRepo struct {
	root, branch, base, head string
}

func newReviewReceiptRepo(t *testing.T, branch string) reviewReceiptRepo {
	t.Helper()
	root := t.TempDir()
	initGit(t, root)
	root = canonicalRootForTest(t, root)
	mustWrite(t, root, "ai-docs/.review-ledger.md", "sentinel review ledger\n")
	mustWrite(t, root, "seed.txt", "seed\n")
	runGit(t, root, "add", "ai-docs/.review-ledger.md", "seed.txt")
	runGit(t, root, "commit", "-m", "seed")
	runGit(t, root, "branch", "-M", branch)
	base := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	mustWrite(t, root, "work.txt", "work\n")
	runGit(t, root, "add", "work.txt")
	runGit(t, root, "commit", "-m", "work")
	head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	return reviewReceiptRepo{root: root, branch: branch, base: base, head: head}
}

func reviewTestEnv(t *testing.T, cache, config string) []string {
	t.Helper()
	return parallelTestEnv(t, "WS_CACHE_HOME="+cache, "WS_CONFIG_HOME="+config)
}

func mintReviewReceiptKey(t *testing.T, root, cache, config string, scope toolRole, parent string) string {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: reviewTestEnv(t, cache, config)})
	defer s.Close()
	key, err := s.sessions.mint(root, scope, parent)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func reviewReceiptTestRecord(key, root, playbook, tier string) wsagent.Record {
	return wsagent.Record{
		ReplyID: wsmailbox.ReplyID(key), WSKey: key, Root: root, Backend: wsagent.BackendClaude,
		Playbook: playbook, PlaybookVerified: playbook != "", Tier: tier,
	}
}

func newReviewReceiptBoundServer(t *testing.T, root, cache, config, key string, level wsagent.PermissionLevel, reader AgentRecordReader) *Server {
	t.Helper()
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cache, "WS_CONFIG_HOME="+config,
		wsagent.EnvAgentSessionKey+"="+key,
		wsagent.EnvPermissionLevel+"="+string(level))
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	if reader != nil {
		s.recordReader = reader
	}
	s.sessions.now = func() time.Time { return reviewReceiptTestTime }
	t.Cleanup(s.Close)
	return s
}

func newReviewReceiptChildServer(t *testing.T, root, cache, config string, scope toolRole, parent string, readOnly bool, playbook, tier string) (*Server, string, wsagent.Record) {
	t.Helper()
	key := mintReviewReceiptKey(t, root, cache, config, scope, parent)
	rec := reviewReceiptTestRecord(key, root, playbook, tier)
	level := wsagent.PermissionWorkdirWrite
	if readOnly {
		level = wsagent.PermissionReadOnly
	}
	s := newReviewReceiptBoundServer(t, root, cache, config, key, level, newTestRecordReader(rec))
	return s, key, rec
}

type reviewReceiptHostedFixture struct {
	s         *Server
	key       string
	rec       wsagent.Record
	authority atomic.Value
}

func newReviewReceiptHostedFixture(t *testing.T, root, cache, config string) *reviewReceiptHostedFixture {
	t.Helper()
	key := mintReviewReceiptKey(t, root, cache, config, roleLead, "")
	rec := reviewReceiptTestRecord(key, root, "code-reviewer", "medium")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cache, "WS_CONFIG_HOME="+config,
		envHostedSession+"=1",
		envHostedSessionKey+"="+key)
	f := &reviewReceiptHostedFixture{key: key, rec: rec}
	f.authority.Store(wsfs.AuthorityReadOnly)
	binding := &FileWriteSession{
		Root: root, Cwd: root,
		CurrentAuthority: func() wsfs.Authority { return f.authority.Load().(wsfs.Authority) },
	}
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Env: env,
		Conversation: wsmailbox.ReplyID(key),
		FileWrites:   binding,
		RecordReader: newTestRecordReader(rec),
	})
	s.sessions.now = func() time.Time { return reviewReceiptTestTime }
	f.s = s
	t.Cleanup(s.Close)
	return f
}

type reviewMismatchRecordReader struct {
	rec wsagent.Record
}

func (r reviewMismatchRecordReader) RecordByReplyID(string) (wsagent.Record, bool) {
	return r.rec, true
}

func reviewReceiptCall(t *testing.T, s *Server, key string, args map[string]any) response {
	t.Helper()
	payload := make(map[string]any, len(args)+1)
	for k, v := range args {
		payload[k] = v
	}
	if key != "" {
		payload["session_key"] = key
	}
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), "review.receipt", payload, nil))
}

func requireReviewReceiptRefused(t *testing.T, resp response, want ...string) string {
	t.Helper()
	if !responseIsError(resp) {
		t.Fatalf("expected refusal, got %q", doResponseText(resp))
	}
	text := doResponseText(resp)
	for _, fragment := range want {
		if !strings.Contains(text, fragment) {
			t.Fatalf("refusal %q missing %q", text, fragment)
		}
	}
	return text
}

func reviewReceiptParseJSON(t *testing.T, resp response) reviewReceiptJSON {
	t.Helper()
	if responseIsError(resp) {
		t.Fatalf("review.receipt failed: %s", doResponseText(resp))
	}
	var out reviewReceiptJSON
	if err := json.Unmarshal([]byte(strings.TrimSpace(doResponseText(resp))), &out); err != nil {
		t.Fatalf("parse review.receipt JSON %q: %v", doResponseText(resp), err)
	}
	return out
}

func reviewReceiptWorktree(t *testing.T, s *Server, root string) string {
	t.Helper()
	wt, err := wsstate.WorktreeHash(s.stateOptions(), root)
	if err != nil {
		t.Fatal(err)
	}
	return wt
}

func reviewReceiptStoreDir(t *testing.T, s *Server, root string) string {
	t.Helper()
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func reviewReceiptStoreFileExists(t *testing.T, s *Server, root string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(reviewReceiptStoreDir(t, s, root), wsdostate.DBName))
	if err == nil {
		return true
	}
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	t.Fatal(err)
	return false
}

func reviewReceiptRows(t *testing.T, s *Server, root, stem, branch string) []wsdostate.ReviewReceipt {
	t.Helper()
	dir := reviewReceiptStoreDir(t, s, root)
	ctx := context.Background()
	if store := s.doStateStores().Existing(dir); store != nil {
		rows, err := store.LookupReviewReceipts(ctx, stem, branch)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if !reviewReceiptStoreFileExists(t, s, root) {
		return nil
	}
	ro, err := wsdostate.OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	rows, err := ro.LookupReviewReceipts(ctx, stem, branch)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func reviewReceiptListedTools(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	resp := s.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
	if resp.Error != nil {
		t.Fatalf("tools/list: %v", resp.Error)
	}
	result, _ := resp.Result.(map[string]any)
	tools, _ := result["tools"].([]map[string]any)
	return reviewReceiptToolNames(tools)
}

func reviewReceiptToolNames(tools []map[string]any) map[string]bool {
	names := map[string]bool{}
	for _, tool := range tools {
		if name, ok := tool["name"].(string); ok {
			names[name] = true
		}
	}
	return names
}

func TestReviewReceiptStdioChildDirectWSDODiscoveryAndNoLedger(t *testing.T) {
	repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
	cache, config := t.TempDir(), t.TempDir()
	s, key, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
	ordinaryToolInventory(t, s)

	if !reviewReceiptListedTools(t, s)["review.receipt"] {
		t.Fatal("tools/list lacks review.receipt for the read-only stdio child")
	}
	entry, found := s.lookupSession(key)
	if !found {
		t.Fatalf("minted child session %q not found", key)
	}
	if !reviewReceiptToolNames(s.callDiscoveryTools(key, entry, found))["review.receipt"] {
		t.Fatal("call discovery lacks review.receipt for the read-only stdio child")
	}
	ck, sk := s.codeModeCapabilityKeys(key, entry, found)
	if !reviewReceiptToolNames(s.codeModeVisibleTools(key, entry, found, ck, sk))["review.receipt"] {
		t.Fatal("code-mode discovery lacks Tier 2 review.receipt for the read-only stdio child")
	}
	if !slices.Contains(wsagent.ChildSafeWSTools, "review.receipt") {
		t.Fatal("review.receipt missing from ChildSafeWSTools")
	}

	worktree := reviewReceiptWorktree(t, s, repo.root)
	replyID := wsmailbox.ReplyID(key)
	createdAt := reviewReceiptTestTime.Format(time.RFC3339)
	wantRow := wsdostate.ReviewReceipt{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewerReplyID: replyID, ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
		Authority: string(wsfs.AuthorityReadOnly), ReviewedBase: repo.base,
		Verdict: "clean", FindingsPath: "ai-docs/reviews/r.md", CreatedAt: createdAt,
	}

	compact := reviewReceiptCall(t, s, key, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "clean",
		"base": repo.base, "findings_path": " ai-docs/reviews/r.md ",
	})
	if responseIsError(compact) {
		t.Fatalf("direct compact review.receipt failed: %s", doResponseText(compact))
	}
	wantCompact := fmt.Sprintf(
		"review receipt recorded: ticket %s branch %s head %s base %s verdict clean reviewer %s playbook code-reviewer tier small authority read-only worktree %s findings ai-docs/reviews/r.md at %s\n",
		reviewReceiptTestStem, repo.branch, repo.head, repo.base, replyID, worktree, createdAt)
	if got := doResponseText(compact); got != wantCompact {
		t.Fatalf("compact response = %q, want %q", got, wantCompact)
	}
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); !reflect.DeepEqual(rows, []wsdostate.ReviewReceipt{wantRow}) {
		t.Fatalf("rows after compact receipt = %+v, want %+v", rows, wantRow)
	}

	jsonResp := reviewReceiptCall(t, s, key, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "non-clean",
		"base": repo.base, "findings_path": "ai-docs/reviews/r2.md", "format": "json",
	})
	gotJSON := reviewReceiptParseJSON(t, jsonResp)
	wantJSON := reviewReceiptJSON{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewedBase: repo.base, ReviewerReplyID: replyID, ReviewerPlaybook: "code-reviewer",
		ReviewerTier: "small", Authority: string(wsfs.AuthorityReadOnly),
		Verdict: "non-clean", FindingsPath: "ai-docs/reviews/r2.md", Worktree: worktree, CreatedAt: createdAt,
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("JSON receipt = %+v, want %+v", gotJSON, wantJSON)
	}
	wantRow.Verdict = "non-clean"
	wantRow.FindingsPath = "ai-docs/reviews/r2.md"
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); !reflect.DeepEqual(rows, []wsdostate.ReviewReceipt{wantRow}) {
		t.Fatalf("rows after JSON upsert = %+v, want %+v", rows, wantRow)
	}

	doResp := runDo(t, s, key, fmt.Sprintf(
		"return ws.review.receipt({ticket_stem:%q, verdict:%q});",
		reviewReceiptTestStem, "blocked"))
	doResult := doValue(t, doResp)
	doMap, ok := doResult.(map[string]any)
	if !ok {
		t.Fatalf("ws/do review.receipt returned %#v", doResult)
	}
	for field, want := range map[string]any{
		"ticket_stem": reviewReceiptTestStem, "branch": repo.branch, "reviewed_head": repo.head,
		"reviewer_reply_id": replyID, "reviewer_playbook": "code-reviewer", "reviewer_tier": "small",
		"authority": string(wsfs.AuthorityReadOnly), "verdict": "blocked", "worktree": worktree,
		"created_at": createdAt,
	} {
		if doMap[field] != want {
			t.Fatalf("ws/do review.receipt[%s] = %#v, want %#v", field, doMap[field], want)
		}
	}
	for _, absent := range []string{"reviewed_base", "findings_path"} {
		if _, present := doMap[absent]; present {
			t.Fatalf("ws/do review.receipt unexpectedly has %s: %#v", absent, doMap)
		}
	}
	wantRow.Verdict = "blocked"
	wantRow.ReviewedBase = ""
	wantRow.FindingsPath = ""
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); !reflect.DeepEqual(rows, []wsdostate.ReviewReceipt{wantRow}) {
		t.Fatalf("rows after ws/do upsert = %+v, want %+v", rows, wantRow)
	}

	ledger, err := os.ReadFile(filepath.Join(repo.root, "ai-docs/.review-ledger.md"))
	if err != nil || string(ledger) != "sentinel review ledger\n" {
		t.Fatalf("review.receipt touched review ledger: %q, err=%v", ledger, err)
	}
	if status := strings.TrimSpace(string(runGitOutput(t, repo.root, "status", "--porcelain"))); status != "" {
		t.Fatalf("review.receipt changed the repository worktree: %q", status)
	}
}

func TestReviewReceiptHostedLiveBindingAuthorityAndDiscovery(t *testing.T) {
	repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
	cache, config := t.TempDir(), t.TempDir()
	fx := newReviewReceiptHostedFixture(t, repo.root, cache, config)
	s := fx.s
	ordinaryToolInventory(t, s)

	if !reviewReceiptListedTools(t, s)["review.receipt"] {
		t.Fatal("tools/list lacks review.receipt for the hosted live binding")
	}
	entry, found := s.lookupSession(fx.key)
	if !found {
		t.Fatalf("hosted session %q not found", fx.key)
	}
	if !reviewReceiptToolNames(s.callDiscoveryTools(fx.key, entry, found))["review.receipt"] {
		t.Fatal("call discovery lacks review.receipt for the hosted live binding")
	}

	worktree := reviewReceiptWorktree(t, s, repo.root)
	replyID := wsmailbox.ReplyID(fx.key)
	createdAt := reviewReceiptTestTime.Format(time.RFC3339)
	first := reviewReceiptParseJSON(t, reviewReceiptCall(t, s, fx.key, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "format": "json",
	}))
	want := reviewReceiptJSON{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewerReplyID: replyID, ReviewerPlaybook: "code-reviewer", ReviewerTier: "medium",
		Authority: string(wsfs.AuthorityReadOnly), Verdict: "clean", Worktree: worktree, CreatedAt: createdAt,
	}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("hosted receipt = %+v, want %+v", first, want)
	}
	rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch)
	if len(rows) != 1 || rows[0].Verdict != "clean" || rows[0].ReviewerReplyID != replyID {
		t.Fatalf("hosted receipt rows = %+v", rows)
	}

	otherKey := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
	requireReviewReceiptRefused(t,
		reviewReceiptCall(t, s, otherKey, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "blocked"}),
		"this session is hosted and its session key is fixed")

	fx.authority.Store(wsfs.Authority(""))
	requireReviewReceiptRefused(t,
		reviewReceiptCall(t, s, fx.key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "blocked"}),
		"read-only authority is unavailable or revoked")
	fx.authority.Store(wsfs.AuthorityWorkdirWrite)
	requireReviewReceiptRefused(t,
		reviewReceiptCall(t, s, fx.key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "blocked"}),
		"exact server-verified read-only authority is required", string(wsfs.AuthorityWorkdirWrite))
	fx.authority.Store(wsfs.AuthorityFull)
	requireReviewReceiptRefused(t,
		reviewReceiptCall(t, s, fx.key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "blocked"}),
		"exact server-verified read-only authority is required", string(wsfs.AuthorityFull))
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 1 || rows[0].Verdict != "clean" {
		t.Fatalf("authority refusals changed rows: %+v", rows)
	}

	fx.authority.Store(wsfs.AuthorityReadOnly)
	updated := reviewReceiptParseJSON(t, reviewReceiptCall(t, s, fx.key, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "blocked", "format": "json",
	}))
	if updated.Verdict != "blocked" {
		t.Fatalf("live authority recovery verdict = %q", updated.Verdict)
	}
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 1 || rows[0].Verdict != "blocked" {
		t.Fatalf("rows after live authority recovery = %+v", rows)
	}

	s.fileWrites = nil
	requireReviewReceiptRefused(t,
		reviewReceiptCall(t, s, fx.key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "non-clean"}),
		"no live read-only authority binding for this connection")
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 1 || rows[0].Verdict != "blocked" {
		t.Fatalf("unavailable binding changed rows: %+v", rows)
	}
}

func TestReviewReceiptAuthorityRefusalsAndSpoofing(t *testing.T) {
	repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
	validArgs := func() map[string]any {
		return map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean"}
	}
	freshChild := func(t *testing.T, level wsagent.PermissionLevel) (*Server, string, wsagent.Record, string) {
		t.Helper()
		cache, config := t.TempDir(), t.TempDir()
		key := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
		rec := reviewReceiptTestRecord(key, repo.root, "code-reviewer", "small")
		s := newReviewReceiptBoundServer(t, repo.root, cache, config, key, level, newTestRecordReader(rec))
		return s, key, rec, cache
	}
	for _, tc := range []struct {
		name  string
		level wsagent.PermissionLevel
	}{
		{"workdir-write", wsagent.PermissionWorkdirWrite},
		{"full", wsagent.PermissionFull},
		{"empty", wsagent.PermissionLevel("")},
	} {
		t.Run("stdio-"+tc.name, func(t *testing.T) {
			s, key, _, _ := freshChild(t, tc.level)
			requireReviewReceiptRefused(t, reviewReceiptCall(t, s, key, validArgs()), "no live read-only authority binding for this connection")
			if reviewReceiptStoreFileExists(t, s, repo.root) {
				t.Fatalf("refused %s authority created the store", tc.name)
			}
		})
	}

	t.Run("unknown-session", func(t *testing.T) {
		otherCache, otherConfig := t.TempDir(), t.TempDir()
		key := mintReviewReceiptKey(t, repo.root, otherCache, otherConfig, roleDelegate, "")
		rec := reviewReceiptTestRecord(key, repo.root, "code-reviewer", "small")
		cache, config := t.TempDir(), t.TempDir()
		s := newReviewReceiptBoundServer(t, repo.root, cache, config, key, wsagent.PermissionReadOnly, newTestRecordReader(rec))
		requireReviewReceiptRefused(t, reviewReceiptCall(t, s, key, validArgs()), "unknown_session: session key not found in the live session registry")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("unknown session refusal created the store")
		}
	})

	t.Run("reply-id-mismatch", func(t *testing.T) {
		cache, config := t.TempDir(), t.TempDir()
		key := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
		rec := reviewReceiptTestRecord(key, repo.root, "code-reviewer", "small")
		rec.ReplyID = "other-reply-id"
		s := newReviewReceiptBoundServer(t, repo.root, cache, config, key, wsagent.PermissionReadOnly, reviewMismatchRecordReader{rec: rec})
		requireReviewReceiptRefused(t, reviewReceiptCall(t, s, key, validArgs()), "does not match daemon agent record reply-id")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("reply-id mismatch refusal created the store")
		}
	})

	t.Run("mismatched-bound-key", func(t *testing.T) {
		cache, config := t.TempDir(), t.TempDir()
		key := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
		rec := reviewReceiptTestRecord(key, repo.root, "code-reviewer", "small")
		s := newReviewReceiptBoundServer(t, repo.root, cache, config, key, wsagent.PermissionReadOnly, newTestRecordReader(rec))
		otherKey := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
		requireReviewReceiptRefused(t, reviewReceiptCall(t, s, otherKey, validArgs()), "supplied session_key does not match the connection-bound session key")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("bound key mismatch created the store")
		}
	})

	t.Run("missing-session-key", func(t *testing.T) {
		s, _, _, _ := freshChild(t, wsagent.PermissionReadOnly)
		requireReviewReceiptRefused(t, reviewReceiptCall(t, s, "", validArgs()), "session_key is required")
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("missing session key refusal created the store")
		}
	})

	t.Run("caller-supplied-identity", func(t *testing.T) {
		s, key, _, _ := freshChild(t, wsagent.PermissionReadOnly)
		fields := []string{
			"reviewer_reply_id", "reply_id", "reviewer_identity", "reviewer_role",
			"reviewer_authority", "authority", "permission_level", "reviewer_playbook",
			"reviewer_tier", "worktree", "reviewer",
		}
		for _, field := range fields {
			args := validArgs()
			args[field] = "forged"
			text := requireReviewReceiptRefused(t, reviewReceiptCall(t, s, key, args), field)
			if strings.Contains(text, "unknown tool") {
				t.Fatalf("spoof field %q reported unknown tool: %s", field, text)
			}
		}
		doResp := runDo(t, s, key, fmt.Sprintf(
			"return ws.review.receipt({ticket_stem:%q, verdict:'clean', authority:'read-only'});",
			reviewReceiptTestStem))
		doText := requireReviewReceiptRefused(t, doResp, "authority")
		if strings.Contains(doText, "unknown tool") {
			t.Fatalf("ws/do spoof reported unknown tool: %s", doText)
		}
		if reviewReceiptStoreFileExists(t, s, repo.root) {
			t.Fatal("spoofed identity refusal created the store")
		}
	})
}

func TestReviewReceiptPinnedCommitsLineageAndValidation(t *testing.T) {
	repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
	runGit(t, repo.root, "checkout", "-b", "foreign-review-branch", repo.base)
	mustWrite(t, repo.root, "foreign.txt", "foreign\n")
	runGit(t, repo.root, "add", "foreign.txt")
	runGit(t, repo.root, "commit", "-m", "foreign")
	foreignHead := strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "HEAD")))
	runGit(t, repo.root, "checkout", repo.branch)
	runGit(t, repo.root, "tag", "-a", "review-tag-object", "-m", "tag object", repo.base)
	tagObject := strings.TrimSpace(string(runGitOutput(t, repo.root, "rev-parse", "review-tag-object")))
	if tagObject == repo.base {
		t.Fatal("annotated tag object SHA unexpectedly equals its commit")
	}

	cache, config := t.TempDir(), t.TempDir()
	s, key, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")

	refusals := []struct {
		name string
		key  string
		args map[string]any
		want string
	}{
		{"missing-ticket", key, map[string]any{"verdict": "clean"}, "missing required: ticket_stem"},
		{"invalid-ticket", key, map[string]any{"ticket_stem": "bad", "verdict": "clean"}, "invalid ticket_stem"},
		{"invalid-verdict", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "pass"}, "invalid verdict"},
		{"missing-session", "", map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean"}, "session_key is required"},
		{"abbreviated-head", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "head": repo.base[:12]}, "must be a full 40-character hex SHA"},
		{"ref-name-head", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "head": "HEAD"}, "must be a full 40-character hex SHA"},
		{"tag-object-head", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "head": tagObject}, "tag-object SHAs are refused"},
		{"missing-head", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "head": strings.Repeat("e", 40)}, "not found locally"},
		{"foreign-head", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "head": foreignHead}, "not on the current branch"},
		{"base-after-head", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "base": repo.head, "head": repo.base}, "not an ancestor of reviewed head"},
		{"missing-base", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "base": strings.Repeat("d", 40)}, "not found locally"},
		{"foreign-base", key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "base": foreignHead, "head": repo.head}, "not an ancestor of reviewed head"},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			requireReviewReceiptRefused(t, reviewReceiptCall(t, s, tc.key, tc.args), tc.want)
			if reviewReceiptStoreFileExists(t, s, repo.root) {
				t.Fatalf("%s refusal created the store", tc.name)
			}
		})
	}

	defaultHead := reviewReceiptParseJSON(t, reviewReceiptCall(t, s, key, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "base": repo.base, "format": "json",
	}))
	if defaultHead.ReviewedHead != repo.head || defaultHead.ReviewedBase != repo.base || defaultHead.Branch != repo.branch {
		t.Fatalf("default-head receipt = %+v", defaultHead)
	}
	ancestorHead := reviewReceiptParseJSON(t, reviewReceiptCall(t, s, key, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "non-clean",
		"base": repo.base, "head": strings.ToUpper(repo.base), "format": "json",
	}))
	if ancestorHead.ReviewedHead != repo.base || ancestorHead.ReviewedBase != repo.base || ancestorHead.Branch != repo.branch {
		t.Fatalf("ancestor/uppercase receipt = %+v", ancestorHead)
	}
	rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch)
	if len(rows) != 2 {
		t.Fatalf("accepted pinned receipts = %+v, want 2 rows", rows)
	}
	byHead := map[string]wsdostate.ReviewReceipt{}
	for _, row := range rows {
		byHead[row.ReviewedHead] = row
	}
	if row := byHead[repo.head]; row.Verdict != "clean" || row.ReviewedBase != repo.base {
		t.Fatalf("default-head row = %+v", row)
	}
	if row := byHead[repo.base]; row.Verdict != "non-clean" || row.ReviewedBase != repo.base {
		t.Fatalf("ancestor-head row = %+v", row)
	}

	runGit(t, repo.root, "checkout", "--detach", repo.head)
	requireReviewReceiptRefused(t,
		reviewReceiptCall(t, s, key, map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "blocked"}),
		"HEAD is detached")
	if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 2 {
		t.Fatalf("detached refusal changed rows: %+v", rows)
	}
}

func TestReviewReceiptIdempotencyAndKeyedSeparation(t *testing.T) {
	repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
	cache, config := t.TempDir(), t.TempDir()
	keyA := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
	keyB := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
	recA := reviewReceiptTestRecord(keyA, repo.root, "code-reviewer", "small")
	recB := reviewReceiptTestRecord(keyB, repo.root, "code-review-lite", "medium")
	sA := newReviewReceiptBoundServer(t, repo.root, cache, config, keyA, wsagent.PermissionReadOnly, newTestRecordReader(recA))
	sB := newReviewReceiptBoundServer(t, repo.root, cache, config, keyB, wsagent.PermissionReadOnly, newTestRecordReader(recB))
	createdAt := reviewReceiptTestTime.Format(time.RFC3339)
	replyA, replyB := wsmailbox.ReplyID(keyA), wsmailbox.ReplyID(keyB)

	callA := func(stem, head, verdict, findings string) response {
		args := map[string]any{"ticket_stem": stem, "verdict": verdict, "format": "json"}
		if head != "" {
			args["head"] = head
		}
		if findings != "" {
			args["findings_path"] = findings
		}
		return reviewReceiptCall(t, sA, keyA, args)
	}
	reviewReceiptParseJSON(t, callA(reviewReceiptTestStem, repo.head, "clean", "ai-docs/reviews/a.md"))
	reviewReceiptParseJSON(t, callA(reviewReceiptTestStem, repo.head, "clean", "ai-docs/reviews/a.md"))
	wantA := wsdostate.ReviewReceipt{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewerReplyID: replyA, ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
		Authority: string(wsfs.AuthorityReadOnly), Verdict: "clean",
		FindingsPath: "ai-docs/reviews/a.md", CreatedAt: createdAt,
	}
	if rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, repo.branch); !reflect.DeepEqual(rows, []wsdostate.ReviewReceipt{wantA}) {
		t.Fatalf("rows after idempotent repeat = %+v, want %+v", rows, wantA)
	}

	reviewReceiptParseJSON(t, callA(reviewReceiptTestStem, repo.head, "blocked", "ai-docs/reviews/a-v2.md"))
	wantA.Verdict = "blocked"
	wantA.FindingsPath = "ai-docs/reviews/a-v2.md"
	if rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, repo.branch); !reflect.DeepEqual(rows, []wsdostate.ReviewReceipt{wantA}) {
		t.Fatalf("rows after same-key upsert = %+v, want %+v", rows, wantA)
	}

	reviewReceiptParseJSON(t, reviewReceiptCall(t, sB, keyB, map[string]any{
		"ticket_stem": reviewReceiptTestStem, "verdict": "non-clean", "head": repo.head, "format": "json",
	}))
	wantB := wsdostate.ReviewReceipt{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewerReplyID: replyB, ReviewerPlaybook: "code-review-lite", ReviewerTier: "medium",
		Authority: string(wsfs.AuthorityReadOnly), Verdict: "non-clean", CreatedAt: createdAt,
	}
	rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, repo.branch)
	if len(rows) != 2 {
		t.Fatalf("reviewer-keyed rows = %+v, want 2", rows)
	}
	byReviewer := map[string]wsdostate.ReviewReceipt{}
	for _, row := range rows {
		byReviewer[row.ReviewerReplyID] = row
	}
	if !reflect.DeepEqual(byReviewer[replyA], wantA) || !reflect.DeepEqual(byReviewer[replyB], wantB) {
		t.Fatalf("reviewer-keyed rows = %+v, want %+v and %+v", byReviewer, wantA, wantB)
	}

	reviewReceiptParseJSON(t, callA(reviewReceiptTestStem, repo.base, "clean", ""))
	if rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 3 {
		t.Fatalf("head-keyed rows = %+v, want 3", rows)
	}

	otherStem := "261218-feat-other-review"
	reviewReceiptParseJSON(t, callA(otherStem, repo.head, "clean", ""))
	if rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 3 {
		t.Fatalf("other-stem call changed original rows: %+v", rows)
	}
	if rows := reviewReceiptRows(t, sA, repo.root, otherStem, repo.branch); len(rows) != 1 {
		t.Fatalf("other-stem rows = %+v, want 1", rows)
	}

	otherBranch := "impl/develop/review-receipt-other"
	runGit(t, repo.root, "checkout", "-b", otherBranch, repo.head)
	reviewReceiptParseJSON(t, callA(reviewReceiptTestStem, "", "clean", ""))
	if rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 3 {
		t.Fatalf("other-branch call changed original rows: %+v", rows)
	}
	if rows := reviewReceiptRows(t, sA, repo.root, reviewReceiptTestStem, otherBranch); len(rows) != 1 || rows[0].Branch != otherBranch {
		t.Fatalf("other-branch rows = %+v, want 1 on %s", rows, otherBranch)
	}

	ledger, err := os.ReadFile(filepath.Join(repo.root, "ai-docs/.review-ledger.md"))
	if err != nil || string(ledger) != "sentinel review ledger\n" {
		t.Fatalf("keyed receipt calls touched review ledger: %q, err=%v", ledger, err)
	}
}

func TestReviewReceiptStoreReuseAndBoundedFailures(t *testing.T) {
	for _, warm := range []bool{false, true} {
		name := "cold"
		if warm {
			name = "warm"
		}
		t.Run("reuse-"+name, func(t *testing.T) {
			repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
			cache, config := t.TempDir(), t.TempDir()
			s, key, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
			registry := s.doStateStores()
			dir := reviewReceiptStoreDir(t, s, repo.root)
			var held *wsdostate.Store
			if warm {
				var err error
				held, err = registry.GetOrOpenBounded(context.Background(), dir)
				if err != nil {
					t.Fatal(err)
				}
			} else if registry.Existing(dir) != nil {
				t.Fatal("cold registry already held a store")
			}
			args := map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "format": "json"}
			reviewReceiptParseJSON(t, reviewReceiptCall(t, s, key, args))
			first := registry.Existing(dir)
			if first == nil || (held != nil && first != held) {
				t.Fatal("review.receipt did not reuse/register the held store")
			}
			reviewReceiptParseJSON(t, reviewReceiptCall(t, s, key, args))
			if registry.Existing(dir) != first {
				t.Fatal("second review.receipt reopened the store")
			}
			if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 1 {
				t.Fatalf("reused-store rows = %+v, want 1", rows)
			}
		})
	}

	t.Run("bounded-open-failure", func(t *testing.T) {
		repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
		cache, config := t.TempDir(), t.TempDir()
		s, key, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
		dir := reviewReceiptStoreDir(t, s, repo.root)
		store, err := wsdostate.Open(dir, wsdostate.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		release := holdCommitProvenanceWriter(t, dir)
		args := map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "clean", "format": "json"}
		resp := boundedReviewReceiptCall(t, release, func() response { return reviewReceiptCall(t, s, key, args) })
		requireReviewReceiptRefused(t, resp, "clone-local project store")
		if s.doStateStores().Existing(dir) != nil {
			t.Fatal("failed cold open registered a store")
		}
		release()
		reviewReceiptParseJSON(t, reviewReceiptCall(t, s, key, args))
		if s.doStateStores().Existing(dir) == nil {
			t.Fatal("review.receipt did not open the store after release")
		}
		if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 1 {
			t.Fatalf("rows after bounded open recovery = %+v, want 1", rows)
		}
	})

	t.Run("bounded-write-failure", func(t *testing.T) {
		repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
		cache, config := t.TempDir(), t.TempDir()
		s, key, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "code-reviewer", "small")
		dir := reviewReceiptStoreDir(t, s, repo.root)
		held, err := s.doStateStores().GetOrOpenBounded(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		release := holdCommitProvenanceWriter(t, dir)
		args := map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "blocked", "format": "json"}
		resp := boundedReviewReceiptCall(t, release, func() response { return reviewReceiptCall(t, s, key, args) })
		requireReviewReceiptRefused(t, resp, "write clone-local project store")
		if s.doStateStores().Existing(dir) != held {
			t.Fatal("failed write replaced the held store")
		}
		if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 0 {
			t.Fatalf("locked write persisted rows: %+v", rows)
		}
		release()
		reviewReceiptParseJSON(t, reviewReceiptCall(t, s, key, args))
		if rows := reviewReceiptRows(t, s, repo.root, reviewReceiptTestStem, repo.branch); len(rows) != 1 || rows[0].Verdict != "blocked" {
			t.Fatalf("rows after bounded write recovery = %+v", rows)
		}
	})
}

func boundedReviewReceiptCall(t *testing.T, release func(), fn func() response) response {
	t.Helper()
	done := make(chan struct{})
	var result response
	go func() {
		defer close(done)
		result = fn()
	}()
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "review receipt handler joined", done)
	})
	wstestutil.WaitSignal(t, "bounded review receipt handler", done)
	return result
}

func TestReviewReceiptRoutedSkipValidationAndCallerRestriction(t *testing.T) {
	repo := newReviewReceiptRepo(t, reviewReceiptTestBranch)
	cache, config := t.TempDir(), t.TempDir()
	router, routerKey, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "review-router", "small")
	spoofKey := mintReviewReceiptKey(t, repo.root, cache, config, roleDelegate, "")
	spoofRec := wsagent.Record{
		ReplyID: wsmailbox.ReplyID(spoofKey), WSKey: spoofKey, Root: repo.root, Backend: wsagent.BackendClaude,
		Playbook: "review-router", PlaybookVerified: false, Tier: "small",
	}
	spoof := newReviewReceiptBoundServer(t, repo.root, cache, config, spoofKey, wsagent.PermissionReadOnly, newTestRecordReader(spoofRec))
	explore, exploreKey, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "explore", "small")
	unmarked, unmarkedKey, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", true, "", "small")
	writable, writableKey, _ := newReviewReceiptChildServer(t, repo.root, cache, config, roleDelegate, "", false, "review-router", "small")

	matchedRules := "review.rules.default_posture: 1-file mechanical edit"
	rationale := "small helper edit covered by focused test"
	createdAt := reviewReceiptTestTime.Format(time.RFC3339)
	replyID := wsmailbox.ReplyID(routerKey)
	worktree := reviewReceiptWorktree(t, router, repo.root)

	// Missing or blank matched_rules / rationale fail closed before store creation.
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"missing-matched-rules", map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "routed_skip", "rationale": rationale}, "matched_rules"},
		{"blank-matched-rules", map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "routed_skip", "matched_rules": " \t ", "rationale": rationale}, "matched_rules"},
		{"missing-rationale", map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "routed_skip", "matched_rules": matchedRules}, "rationale"},
		{"blank-rationale", map[string]any{"ticket_stem": reviewReceiptTestStem, "verdict": "routed_skip", "matched_rules": matchedRules, "rationale": "\n  "}, "rationale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireReviewReceiptRefused(t, reviewReceiptCall(t, router, routerKey, tc.args), tc.want)
			if reviewReceiptStoreFileExists(t, router, repo.root) {
				t.Fatalf("%s refusal created the store", tc.name)
			}
		})
	}

	validArgs := func(extra map[string]any) map[string]any {
		args := map[string]any{
			"ticket_stem":   reviewReceiptTestStem,
			"verdict":       "routed_skip",
			"base":          repo.base,
			"matched_rules": matchedRules,
			"rationale":     rationale,
		}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}

	// Non-router read-only callers and writable callers are refused.
	for _, tc := range []struct {
		name string
		s    *Server
		key  string
		want string
	}{
		{"readonly-unverified-review-router", spoof, spoofKey, "unverified"},
		{"readonly-explore", explore, exploreKey, "review-router"},
		{"readonly-empty-playbook", unmarked, unmarkedKey, "review-router"},
		{"writable-review-router", writable, writableKey, "read-only authority"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireReviewReceiptRefused(t, reviewReceiptCall(t, tc.s, tc.key, validArgs(nil)), tc.want)
			if reviewReceiptStoreFileExists(t, tc.s, repo.root) {
				t.Fatalf("%s refusal created the store", tc.name)
			}
		})
	}

	// Authenticated read-only review-router succeeds in text and JSON and persists metadata.
	compact := reviewReceiptCall(t, router, routerKey, validArgs(nil))
	if responseIsError(compact) {
		t.Fatalf("compact routed_skip failed: %s", doResponseText(compact))
	}
	text := doResponseText(compact)
	for _, want := range []string{"verdict routed_skip", fmt.Sprintf("matched_rules %q", matchedRules), fmt.Sprintf("rationale %q", rationale)} {
		if !strings.Contains(text, want) {
			t.Fatalf("compact routed_skip response %q missing %q", text, want)
		}
	}

	gotJSON := reviewReceiptParseJSON(t, reviewReceiptCall(t, router, routerKey, validArgs(map[string]any{"format": "json"})))
	wantJSON := reviewReceiptJSON{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewedBase: repo.base, ReviewerReplyID: replyID, ReviewerPlaybook: "review-router",
		ReviewerTier: "small", Authority: string(wsfs.AuthorityReadOnly),
		Verdict: "routed_skip", MatchedRules: matchedRules, Rationale: rationale,
		Worktree: worktree, CreatedAt: createdAt,
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("routed_skip JSON = %+v, want %+v", gotJSON, wantJSON)
	}
	wantRow := wsdostate.ReviewReceipt{
		TicketStem: reviewReceiptTestStem, Branch: repo.branch, ReviewedHead: repo.head,
		ReviewerReplyID: replyID, ReviewerPlaybook: "review-router", ReviewerTier: "small",
		Authority: string(wsfs.AuthorityReadOnly), ReviewedBase: repo.base,
		Verdict: "routed_skip", CreatedAt: createdAt,
		MatchedRules: matchedRules, Rationale: rationale,
	}
	if rows := reviewReceiptRows(t, router, repo.root, reviewReceiptTestStem, repo.branch); !reflect.DeepEqual(rows, []wsdostate.ReviewReceipt{wantRow}) {
		t.Fatalf("routed_skip rows = %+v, want [%+v]", rows, wantRow)
	}
}

func TestReviewReceiptRoutedSkipRequiresServerVerifiedPlaybook(t *testing.T) {
	var f *dynamicRouterSpawnFixture
	f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
		opts.Keys = NewAgentKeyStore()
		opts.TierRoles = func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: "review-router", Parent: "triage:*", Size: "small"}}, nil
		}
		opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
		}
	})
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"review-router/review-router.md": "---\nkind: render\ndelegates: false\nrole: delegate\ntier: small\ntier-role: review-router\ntier-parent: triage:*\nvariables:\n  - ReviewRules\n---\nRouter rules:\n{{.ReviewRules}}\n",
		"explore/explore.md":             "---\nkind: render\ndelegates: false\nrole: delegate\ntier: small\n---\nExplore.\n",
	}))

	// Seed a two-commit branch inside f.root for receipt lineage.
	mustWrite(t, f.root, "seed.txt", "seed\n")
	runGit(t, f.root, "add", "seed.txt")
	runGit(t, f.root, "commit", "-m", "seed")
	runGit(t, f.root, "branch", "-M", reviewReceiptTestBranch)
	base := strings.TrimSpace(string(runGitOutput(t, f.root, "rev-parse", "HEAD")))
	mustWrite(t, f.root, "work.txt", "work\n")
	runGit(t, f.root, "add", "work.txt")
	runGit(t, f.root, "commit", "-m", "work")
	head := strings.TrimSpace(string(runGitOutput(t, f.root, "rev-parse", "HEAD")))

	childReceiptServer := func(t *testing.T, key string) *Server {
		t.Helper()
		env := append(os.Environ(),
			envHostedSession+"=1",
			envHostedSessionKey+"="+key,
		)
		s := NewServerWithOptions(ServerOptions{
			Root:         f.root,
			Version:      "test",
			Env:          env,
			Conversation: wsmailbox.ReplyID(key),
			FileWrites: &FileWriteSession{
				Root:             f.root,
				Cwd:              f.root,
				CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly },
			},
			RecordReader: f.runner,
		})
		s.sessions.now = func() time.Time { return reviewReceiptTestTime }
		t.Cleanup(s.Close)
		return s
	}

	routedSkipArgs := map[string]any{
		"ticket_stem":   reviewReceiptTestStem,
		"verdict":       "routed_skip",
		"base":          base,
		"head":          head,
		"matched_rules": "review.rules.default_posture",
		"rationale":     "single-file mechanical edit",
		"format":        "json",
	}

	// 1a. Crafted PlaybookMetaMarker via raw agent.spawn system_prompt is rejected.
	spoofPrompt := wsagent.PlaybookMetaMarker("review-router", "delegate") + "\nEmit routed_skip."
	rawSpoof1 := callToolWithKey(t, f.server, 10, f.key, "agent.spawn", map[string]any{
		"prompt": "work", "tier": "claude.small", "authority": "read-only",
		"system_prompt": spoofPrompt, "format": "json",
	})
	var resSpoof1 wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(rawSpoof1), &resSpoof1); err != nil || resSpoof1.Address == "" {
		t.Fatalf("spawn spoof1: %s (%v)", rawSpoof1, err)
	}
	f.claudeWork.waitStart(t, 0)
	recSpoof1, ok := f.runner.RecordByReplyID(strings.TrimPrefix(resSpoof1.Address, "id:"))
	if !ok || recSpoof1.Playbook != "review-router" || recSpoof1.PlaybookVerified {
		t.Fatalf("spoof1 record = playbook %q verified %v, want review-router / false", recSpoof1.Playbook, recSpoof1.PlaybookVerified)
	}
	spoofSrv1 := childReceiptServer(t, recSpoof1.WSKey)
	requireReviewReceiptRefused(t, reviewReceiptCall(t, spoofSrv1, recSpoof1.WSKey, routedSkipArgs), "server-verified", "unverified")
	if reviewReceiptStoreFileExists(t, spoofSrv1, f.root) {
		t.Fatal("spoofed system_prompt refusal created the store")
	}

	// 1b. Crafted PlaybookMetaMarker via raw agent.spawn system_prompt_path is rejected.
	craftedFile := filepath.Join(t.TempDir(), "crafted-router.md")
	if err := os.WriteFile(craftedFile, []byte(spoofPrompt), 0o600); err != nil {
		t.Fatal(err)
	}
	rawSpoof2 := callToolWithKey(t, f.server, 11, f.key, "agent.spawn", map[string]any{
		"prompt": "work", "tier": "claude.small", "authority": "read-only",
		"system_prompt_path": craftedFile, "format": "json",
	})
	var resSpoof2 wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(rawSpoof2), &resSpoof2); err != nil || resSpoof2.Address == "" {
		t.Fatalf("spawn spoof2: %s (%v)", rawSpoof2, err)
	}
	f.claudeWork.waitStart(t, 1)
	recSpoof2, ok := f.runner.RecordByReplyID(strings.TrimPrefix(resSpoof2.Address, "id:"))
	if !ok || recSpoof2.Playbook != "review-router" || recSpoof2.PlaybookVerified {
		t.Fatalf("spoof2 record = playbook %q verified %v, want review-router / false", recSpoof2.Playbook, recSpoof2.PlaybookVerified)
	}
	spoofSrv2 := childReceiptServer(t, recSpoof2.WSKey)
	requireReviewReceiptRefused(t, reviewReceiptCall(t, spoofSrv2, recSpoof2.WSKey, routedSkipArgs), "server-verified", "unverified")
	if reviewReceiptStoreFileExists(t, spoofSrv2, f.root) {
		t.Fatal("spoofed system_prompt_path refusal created the store")
	}

	// 2. Authentic server-rendered agent.spawn_playbook(review-router:small) is accepted.
	rawAuth := callToolWithKey(t, f.server, 12, f.key, spawnPlaybookTool, map[string]any{
		"playbook": "review-router:small", "prompt": "triage diff", "authority": "read-only", "format": "json",
	})
	var resAuth wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(rawAuth), &resAuth); err != nil || resAuth.Address == "" {
		t.Fatalf("spawn_playbook review-router: %s (%v)", rawAuth, err)
	}
	f.claudeWork.waitStart(t, 2)
	recAuth, ok := f.runner.RecordByReplyID(strings.TrimPrefix(resAuth.Address, "id:"))
	if !ok || recAuth.Playbook != "review-router" || !recAuth.PlaybookVerified {
		t.Fatalf("authentic review-router record = playbook %q verified %v, want review-router / true", recAuth.Playbook, recAuth.PlaybookVerified)
	}
	authSrv := childReceiptServer(t, recAuth.WSKey)
	got := reviewReceiptParseJSON(t, reviewReceiptCall(t, authSrv, recAuth.WSKey, routedSkipArgs))
	if got.Verdict != "routed_skip" || got.ReviewerPlaybook != "review-router" || got.ReviewerReplyID != recAuth.ReplyID {
		t.Fatalf("authentic routed_skip JSON = %+v", got)
	}

	// 3. Server-minted playbook.render key (no runner Record, standalone read-only stdio binding):
	// review-router is accepted; explore is rejected.
	standaloneCache, standaloneConfig := t.TempDir(), t.TempDir()
	leadSrv := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", Env: reviewTestEnv(t, standaloneCache, standaloneConfig)})
	t.Cleanup(leadSrv.Close)
	leadKey, err := leadSrv.sessions.mint(f.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	renderMintKey := func(stem string) string {
		t.Helper()
		resp := leadSrv.callTool(context.Background(), doRequest(json.RawMessage("20"), "playbook.render", map[string]any{
			"session_key": leadKey,
			"name":        stem,
		}, nil))
		if responseIsError(resp) {
			t.Fatalf("playbook.render(%s): %s", stem, doResponseText(resp))
		}
		text := doResponseText(resp)
		renderedPath := strings.TrimSpace(strings.Split(text, "\n")[0])
		if renderedPath == "" {
			t.Fatalf("playbook.render(%s) missing path in:\n%s", stem, text)
		}
		rawBody, err := os.ReadFile(renderedPath)
		if err != nil {
			t.Fatalf("read rendered %s: %v", renderedPath, err)
		}
		for _, line := range strings.Split(string(rawBody), "\n") {
			if _, rest, ok := strings.Cut(line, "Your ws session_key: `"); ok {
				if key, _, ok := strings.Cut(rest, "`"); ok && key != "" {
					return key
				}
			}
		}
		t.Fatalf("rendered %s missing minted session key:\n%s", stem, string(rawBody))
		return ""
	}
	exploreRenderKey := renderMintKey("explore")
	exploreRenderSrv := newReviewReceiptBoundServer(t, f.root, standaloneCache, standaloneConfig, exploreRenderKey, wsagent.PermissionReadOnly, nil)
	requireReviewReceiptRefused(t, reviewReceiptCall(t, exploreRenderSrv, exploreRenderKey, routedSkipArgs), "server-verified", "explore")
	if reviewReceiptStoreFileExists(t, exploreRenderSrv, f.root) {
		t.Fatal("explore playbook.render refusal created the store")
	}

	routerRenderKey := renderMintKey("review-router")
	routerRenderSrv := newReviewReceiptBoundServer(t, f.root, standaloneCache, standaloneConfig, routerRenderKey, wsagent.PermissionReadOnly, nil)
	gotRender := reviewReceiptParseJSON(t, reviewReceiptCall(t, routerRenderSrv, routerRenderKey, routedSkipArgs))
	if gotRender.Verdict != "routed_skip" || gotRender.ReviewerPlaybook != "review-router" || gotRender.ReviewerReplyID != wsmailbox.ReplyID(routerRenderKey) {
		t.Fatalf("server-minted playbook.render routed_skip JSON = %+v", gotRender)
	}
}
