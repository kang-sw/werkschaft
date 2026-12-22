package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestRationaleQueryListedAndSessionKeyed is Phase 1 acceptance test 12: the
// tool is advertised in tools/list and requires a session_key like git.log.
func TestRationaleQueryListedAndSessionKeyed(t *testing.T) {
	t.Parallel()
	if !toolSchemaRequiresSessionKey("rationale.query") {
		t.Fatal("toolSchemaRequiresSessionKey(\"rationale.query\") = false, want true")
	}

	root := t.TempDir()
	mustWrite(t, root, "README.md", "# Test\n")
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))

	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(server.Close)
	ordinaryToolInventory(t, server)
	listResp := callToolsList(t, server)
	if !toolNameListed(t, listResp, "rationale.query") {
		t.Fatalf("tools/list missing rationale.query: %s", listResp)
	}
	props := toolPropertiesByName(t, listResp, "rationale.query")
	if _, ok := props["session_key"]; !ok {
		t.Fatalf("rationale.query schema missing session_key property: %v", props)
	}
	if _, ok := props["site"]; !ok {
		t.Fatalf("rationale.query schema missing site property: %v", props)
	}
}

// TestRationaleQueryDispatchMapsArguments exercises the tools/call dispatch and
// the JSON-argument-to-Options mapping in server.go (which wsrationale's own
// tests bypass), so a typo'd or dropped argument key would be caught.
func TestRationaleQueryDispatchMapsArguments(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))
	mustWrite(t, root, "svc/handler.go", "package svc\n")
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "--cleanup=verbatim", "-m",
		"seed\n\n## AI Context\n- wired the widget for 260701-feat-widget\n")

	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(server.Close)
	key, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint key: %v", err)
	}

	// query + format=json map through the dispatch.
	jsonResp := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
		"session_key": key, "query": "widget", "format": "json",
	}))
	if !strings.Contains(jsonResp, "wired the widget") || !strings.Contains(jsonResp, "scanned_commits") {
		t.Fatalf("query/format args did not map through dispatch: %s", jsonResp)
	}

	// paths (array) maps: a non-matching glob excludes the record, a matching one keeps it.
	miss := toolText(t, callToolOnce(t, server, 3, "rationale.query", map[string]any{
		"session_key": key, "paths": []any{"no/such/dir"},
	}))
	if strings.Contains(miss, "wired the widget") {
		t.Fatalf("paths arg did not map (non-matching glob still returned the record): %s", miss)
	}
	hit := toolText(t, callToolOnce(t, server, 4, "rationale.query", map[string]any{
		"session_key": key, "paths": []any{"svc"},
	}))
	if !strings.Contains(hit, "wired the widget") {
		t.Fatalf("paths arg did not map (matching glob missed the record): %s", hit)
	}

	// exclude_stem (string) maps through.
	excl := toolText(t, callToolOnce(t, server, 5, "rationale.query", map[string]any{
		"session_key": key, "exclude_stem": "260701-feat-widget",
	}))
	if strings.Contains(excl, "wired the widget") {
		t.Fatalf("exclude_stem arg did not map (record not dropped): %s", excl)
	}
}

// TestRationaleQueryIncludeMergesDispatch exercises the include_merges
// argument mapping at the MCP boundary against a real merge commit: the
// paths-mode default excludes the merge (with the re-query hint), an
// explicit true includes it, an explicit false excludes it in query mode,
// and a non-bool value is rejected.
func TestRationaleQueryIncludeMergesDispatch(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- seedrationale token\n",
		map[string]string{"svc/handler.go": "package svc\n\n// v1\n"})
	branch := headBranch(t, root)
	runGit(t, root, "checkout", "-b", "feature-merge-fixture")
	commitDated(t, root, "2026-01-02", "branch\n\n## AI Context\n- branchrationale token\n",
		map[string]string{"svc/handler.go": "package svc\n\n// v2\n"})
	runGit(t, root, "checkout", branch)
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-03T00:00:00")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-03T00:00:00")
	runGit(t, root, "merge", "--no-ff", "-m", "merge feature\n\n## AI Context\n- mergerationale token\n", "feature-merge-fixture")

	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint key: %v", err)
	}
	call := func(id int, args map[string]any) string {
		t.Helper()
		return toolText(t, callToolOnce(t, server, id, "rationale.query", args))
	}

	// Paths mode default: merge excluded, hint shown, branch commit visible.
	def := call(2, map[string]any{"session_key": key, "paths": []any{"svc"}})
	if strings.Contains(def, "mergerationale") {
		t.Fatalf("paths default included the merge commit:\n%s", def)
	}
	if !strings.Contains(def, "branchrationale") {
		t.Fatalf("paths default lost the regular branch commit:\n%s", def)
	}
	if !strings.Contains(def, "1 merge commits excluded; re-query with include_merges: true") {
		t.Fatalf("paths default missing merge hint:\n%s", def)
	}

	// Explicit true with paths: merge included, no hint.
	inc := call(3, map[string]any{"session_key": key, "paths": []any{"svc"}, "include_merges": true})
	if !strings.Contains(inc, "mergerationale") {
		t.Fatalf("include_merges:true did not surface the merge commit:\n%s", inc)
	}
	if strings.Contains(inc, "merge commits excluded") {
		t.Fatalf("include_merges:true still emitted the exclusion hint:\n%s", inc)
	}

	// Explicit false in query mode: merge excluded.
	exc := call(4, map[string]any{"session_key": key, "query": "mergerationale", "include_merges": false})
	if strings.Contains(exc, "mergerationale token") {
		t.Fatalf("include_merges:false kept the merge commit:\n%s", exc)
	}

	// Non-bool include_merges is rejected.
	badLine := callToolOnce(t, server, 5, "rationale.query", map[string]any{
		"session_key": key, "include_merges": "yes",
	})
	if !toolIsError(t, badLine) {
		t.Fatalf("include_merges:string was not rejected: %s", badLine)
	}
}

// TestRationaleQueryIncludeMergesNullActsOmitted pins the wire-level nil:
// an explicit JSON null include_merges must behave exactly like an omitted
// argument (mode default), not as false and not as a type error. Paths mode
// therefore excludes the merge with the hint, while query mode includes it.
func TestRationaleQueryIncludeMergesNullActsOmitted(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- seednull token\n",
		map[string]string{"svc/handler.go": "package svc\n\n// v1\n"})
	branch := headBranch(t, root)
	runGit(t, root, "checkout", "-b", "feature-null-fixture")
	commitDated(t, root, "2026-01-02", "branch\n\n## AI Context\n- branchnull token\n",
		map[string]string{"svc/handler.go": "package svc\n\n// v2\n"})
	runGit(t, root, "checkout", branch)
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-03T00:00:00")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-03T00:00:00")
	runGit(t, root, "merge", "--no-ff", "-m", "merge feature\n\n## AI Context\n- mergenull token\n", "feature-null-fixture")

	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint key: %v", err)
	}
	call := func(id int, args map[string]any) string {
		t.Helper()
		return toolText(t, callToolOnce(t, server, id, "rationale.query", args))
	}

	// Paths + null: the paths-mode default applies (merge excluded, hint shown).
	pathsNull := call(2, map[string]any{
		"session_key": key, "paths": []any{"svc"}, "include_merges": nil,
	})
	if strings.Contains(pathsNull, "mergenull") {
		t.Fatalf("include_merges:null with paths included the merge (want omitted=default false):\n%s", pathsNull)
	}
	if !strings.Contains(pathsNull, "1 merge commits excluded; re-query with include_merges: true") {
		t.Fatalf("include_merges:null with paths missing the exclusion hint:\n%s", pathsNull)
	}

	// Query + null: the query-mode default applies (merge included, no hint).
	queryNull := call(3, map[string]any{
		"session_key": key, "query": "mergenull", "include_merges": nil,
	})
	if !strings.Contains(queryNull, "mergenull") {
		t.Fatalf("include_merges:null with query excluded the merge (want omitted=default true):\n%s", queryNull)
	}
	if strings.Contains(queryNull, "merge commits excluded") {
		t.Fatalf("include_merges:null with query emitted the exclusion hint:\n%s", queryNull)
	}
}

// commitDated stages files and commits them at a given author/committer date
// (YYYY-MM-DD), returning the new commit's short hash. wsrationale's own
// commitFixture helper lives in an unexported package, so the dispatch tests
// below need their own minimal equivalent.
func commitDated(t *testing.T, root, date, message string, files map[string]string) string {
	t.Helper()
	for rel, content := range files {
		mustWrite(t, root, rel, content)
	}
	runGit(t, root, "add", "-A")
	t.Setenv("GIT_AUTHOR_DATE", date+"T00:00:00")
	t.Setenv("GIT_COMMITTER_DATE", date+"T00:00:00")
	runGit(t, root, "commit", "--cleanup=verbatim", "-m", message)
	out := runGitOutput(t, root, "rev-parse", "--short", "HEAD")
	return strings.TrimSpace(string(out))
}

// TestRationaleQueryDispatchMapsRemainingArguments extends
// TestRationaleQueryDispatchMapsArguments to the other dispatch keys at
// server.go:981-994 that test only left implicitly covered: site, occurrence,
// pickaxe, since, until, stems, kinds, order, and limit. Each subtest isolates
// one (or a naturally paired two) argument's effect on the Options field it
// should map to, so a typo'd or dropped key at the MCP boundary shows up as a
// silently zero-valued field rather than a passing test.
func TestRationaleQueryDispatchMapsRemainingArguments(t *testing.T) {
	t.Run("site and occurrence", func(t *testing.T) {
		useLeadProfile(t)
		root := t.TempDir()
		initGit(t, root)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- seeded duplicate markers\n",
			map[string]string{"dup.go": "// foo one\n// foo two\n"})

		server := NewServer(root, "test")
		t.Cleanup(server.Close)
		key, err := server.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}

		// site (regex form, two matches) maps: without occurrence, the
		// K-locations note names the default occurrence.
		noOccurrence := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
			"session_key": key, "site": "dup.go:/foo/,+1",
		}))
		if !strings.Contains(noOccurrence, "site matched 2 locations; used occurrence 1") {
			t.Fatalf("site arg did not map (missing K-locations note): %s", noOccurrence)
		}

		// occurrence maps: an explicit occurrence (even the default's own
		// value would keep the note only when Occurrence < 1) suppresses the
		// note, proving the argument reached Options.Occurrence rather than
		// staying at its zero-value fallback.
		withOccurrence := toolText(t, callToolOnce(t, server, 3, "rationale.query", map[string]any{
			"session_key": key, "site": "dup.go:/foo/,+1", "occurrence": 2,
		}))
		if strings.Contains(withOccurrence, "used occurrence 1") {
			t.Fatalf("occurrence arg did not map (K-locations note still present for explicit occurrence=2): %s", withOccurrence)
		}
		if !strings.Contains(withOccurrence, "site: introduced") {
			t.Fatalf("occurrence call should still resolve a site chain summary: %s", withOccurrence)
		}
	})

	t.Run("pickaxe", func(t *testing.T) {
		useLeadProfile(t)
		root := t.TempDir()
		initGit(t, root)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		commitDated(t, root, "2026-01-01", "introduce\n\n## AI Context\n- introduced the pickaxe token\n",
			map[string]string{"token.go": "const K = \"PICKAXETOKEN\"\n"})
		commitDated(t, root, "2026-01-02", "remove\n\n## AI Context\n- removed the pickaxe token\n",
			map[string]string{"token.go": "const K = \"\"\n"})
		commitDated(t, root, "2026-01-03", "unrelated\n\n## AI Context\n- an unrelated change\n",
			map[string]string{"other.go": "package other\n"})

		server := NewServer(root, "test")
		t.Cleanup(server.Close)
		key, err := server.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}

		resp := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
			"session_key": key, "pickaxe": "PICKAXETOKEN",
		}))
		// pickaxe mode's own `git log -S` scan sees only the 2 commits that
		// touch the token, not the 3 in the full default scan — a dropped
		// pickaxe arg would fall through to the default scan and report 3.
		if !strings.Contains(resp, "omitted: scanned 2 commits") {
			t.Fatalf("pickaxe arg did not map (expected a pickaxe-scoped 2-commit scan): %s", resp)
		}
		if !strings.Contains(resp, "introduced the pickaxe token") || !strings.Contains(resp, "removed the pickaxe token") {
			t.Fatalf("pickaxe scan missing its introducing/removing commits: %s", resp)
		}
		if strings.Contains(resp, "an unrelated change") {
			t.Fatalf("pickaxe scan should not include the unrelated commit: %s", resp)
		}
	})

	t.Run("since and until", func(t *testing.T) {
		useLeadProfile(t)
		root := t.TempDir()
		initGit(t, root)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		commitDated(t, root, "2026-01-01", "old\n\n## AI Context\n- old decision recorded\n", map[string]string{"a.txt": "1"})
		commitDated(t, root, "2026-01-05", "mid\n\n## AI Context\n- mid decision recorded\n", map[string]string{"b.txt": "2"})
		commitDated(t, root, "2026-01-10", "new\n\n## AI Context\n- new decision recorded\n", map[string]string{"c.txt": "3"})

		server := NewServer(root, "test")
		t.Cleanup(server.Close)
		key, err := server.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}

		sinceResp := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
			"session_key": key, "since": "2026-01-05",
		}))
		if strings.Contains(sinceResp, "old decision recorded") {
			t.Fatalf("since arg did not map (a before-bound record was not excluded): %s", sinceResp)
		}
		if !strings.Contains(sinceResp, "mid decision recorded") || !strings.Contains(sinceResp, "new decision recorded") {
			t.Fatalf("since arg over-filtered on-or-after-bound records: %s", sinceResp)
		}

		untilResp := toolText(t, callToolOnce(t, server, 3, "rationale.query", map[string]any{
			"session_key": key, "until": "2026-01-05",
		}))
		if strings.Contains(untilResp, "new decision recorded") {
			t.Fatalf("until arg did not map (an after-bound record was not excluded): %s", untilResp)
		}
		if !strings.Contains(untilResp, "old decision recorded") || !strings.Contains(untilResp, "mid decision recorded") {
			t.Fatalf("until arg over-filtered on-or-before-bound records: %s", untilResp)
		}
	})

	t.Run("stems", func(t *testing.T) {
		useLeadProfile(t)
		root := t.TempDir()
		initGit(t, root)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- seeded work for 260701-feat-alpha\n", map[string]string{"a.txt": "1"})
		commitDated(t, root, "2026-01-02", "other\n\n## AI Context\n- unrelated work for 260702-feat-beta\n", map[string]string{"b.txt": "2"})

		server := NewServer(root, "test")
		t.Cleanup(server.Close)
		key, err := server.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}

		resp := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
			"session_key": key, "stems": []any{"260701-feat-alpha"},
		}))
		if !strings.Contains(resp, "seeded work for 260701-feat-alpha") {
			t.Fatalf("stems arg did not map (matching stem's record was dropped): %s", resp)
		}
		if strings.Contains(resp, "unrelated work for 260702-feat-beta") {
			t.Fatalf("stems arg did not map (non-matching stem's record was not filtered out): %s", resp)
		}
	})

	t.Run("kinds", func(t *testing.T) {
		useLeadProfile(t)
		root := t.TempDir()
		mustWrite(t, root, "ai-docs/tickets/todo/260701-feat-kinds.md",
			"---\ntitle: Kinds Ticket\n---\n# Kinds Ticket\n\n## Decisions\n- keep the kinds filter honest\n")
		initGit(t, root)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- recorded a commit decision\n", map[string]string{"a.txt": "1"})

		server := NewServer(root, "test")
		t.Cleanup(server.Close)
		key, err := server.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}

		resp := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
			"session_key": key, "kinds": []any{"ticket"},
		}))
		if !strings.Contains(resp, "keep the kinds filter honest") {
			t.Fatalf("kinds arg did not map (ticket record was dropped): %s", resp)
		}
		if strings.Contains(resp, "recorded a commit decision") {
			t.Fatalf("kinds arg did not map (commit record was not filtered out): %s", resp)
		}
	})

	t.Run("order", func(t *testing.T) {
		useLeadProfile(t)
		root := t.TempDir()
		initGit(t, root)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		// Distinct stems put each commit in its own thread, so cross-thread
		// order is what the assertions read. commit1 repeats the query term
		// to win on relevance despite being older; commit2 is newer and wins
		// on time.
		commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- alpha term term term for 260701-feat-alpha\n", map[string]string{"a.txt": "1"})
		commitDated(t, root, "2026-01-05", "mid\n\n## AI Context\n- beta term appears once for 260702-feat-beta\n", map[string]string{"b.txt": "2"})

		server := NewServer(root, "test")
		t.Cleanup(server.Close)
		key, err := server.sessions.mint(root, roleLead, "")
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}

		relevance := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{
			"session_key": key, "query": "term",
		}))
		alphaIdx, betaIdx := strings.Index(relevance, "260701-feat-alpha"), strings.Index(relevance, "260702-feat-beta")
		if alphaIdx < 0 || betaIdx < 0 || alphaIdx > betaIdx {
			t.Fatalf("default relevance order should rank the higher-scoring older thread first: %s", relevance)
		}

		byTime := toolText(t, callToolOnce(t, server, 3, "rationale.query", map[string]any{
			"session_key": key, "query": "term", "order": "time",
		}))
		alphaIdx, betaIdx = strings.Index(byTime, "260701-feat-alpha"), strings.Index(byTime, "260702-feat-beta")
		if alphaIdx < 0 || betaIdx < 0 || betaIdx > alphaIdx {
			t.Fatalf("order arg did not map (order=time should rank the newer thread first): %s", byTime)
		}
	})

	t.Run("limit", checkRationaleThreadPages)
}

func checkRationaleThreadPages(t *testing.T) {
	s, key := doTestServer(t)
	// In time order: A7 A6 A5 A4 / B3 B2 / A1. A4 is visited even
	// when the three-quote cap hides it. Only B is absent on page one.
	const a, b = "260101-feat-alpha", "260101-feat-beta"
	var hash [8]string
	for i, stem := range []string{a, b, b, a, a, a, a} {
		hash[i+1] = commitRationaleSecond(t, s.root, i+1, stem, "decision")
	}
	cursor := "2026-01-01|1767225604|" + hash[4]
	text := toolText(t, callToolOnce(t, s, 2, "rationale.query", map[string]any{"session_key": key, "limit": 1}))
	if !strings.Contains(text, "thread: "+a+" — 3 records +1 more") || strings.Count(text, " — decision") != 3 ||
		!strings.HasSuffix(text, "next_before: "+cursor+"\nomitted: scanned 7 commits; 1 threads past limit\n") {
		t.Fatalf("compact page: %s", text)
	}

	for _, detail := range []string{"compact", "full"} {
		first, total := []string{hash[7], hash[6], hash[5], hash[4]}, 0
		if detail == "compact" {
			first, total = first[:3], 4
		}
		pages := []struct {
			stem     string
			pointers []string
			total    int
			cursor   string
		}{
			{a, first, total, cursor},
			{b, []string{hash[3], hash[2]}, 0, "2026-01-01|1767225602|" + hash[2]},
			{a, []string{hash[1]}, 0, ""},
		}
		for _, via := range []string{"direct", "do"} {
			t.Run(via+"/"+detail, func(t *testing.T) {
				before := ""
				for i, want := range pages {
					var raw string
					if via == "direct" {
						raw = toolText(t, callToolOnce(t, s, i+3, "rationale.query", map[string]any{
							"session_key": key, "limit": 1, "order": "time", "detail": detail, "format": "json", "before": before,
						}))
					} else {
						code := fmt.Sprintf(`return JSON.stringify(ws.rationale.query({limit:1, order:"time", detail:%q, before:%q}));`, detail, before)
						raw = doValue(t, runDo(t, s, key, code)).(string)
					}
					got := decodeRationalePage(t, raw)
					var notes []string
					if want.cursor != "" {
						notes = []string{"1 threads past limit"}
					}
					if len(got.Threads) != 1 || got.Threads[0].Stem != want.stem || got.Threads[0].TotalRecords != want.total ||
						!slices.Equal(got.pointers(), want.pointers) || !slices.Equal(got.Omitted, notes) ||
						got.NextBefore != want.cursor || got.Truncated != (want.cursor != "") {
						t.Fatalf("page %d want %+v and notes %v, got %s", i+1, want, notes, raw)
					}
					before = got.NextBefore
				}
			})
		}
	}
}

// Give each commit a known timestamp and a full pointer for cursor assertions.
func commitRationaleSecond(t *testing.T, root string, second int, stem, bullets string) string {
	t.Helper()
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-01T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", fmt.Sprintf("2026-01-01T00:00:%02dZ", second))
	runGit(t, root, "commit", "--allow-empty", "--cleanup=verbatim", "-m",
		"fixture\n\n"+stem+"\n\n## AI Context\n- "+bullets+"\n")
	return strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
}

type rationalePage struct {
	Threads []struct {
		Stem         string
		TotalRecords int `json:"total_records"`
		Records      []struct{ Pointer, Text string }
	}
	Truncated  bool
	Omitted    []string
	NextBefore string `json:"next_before"`
}

func decodeRationalePage(t *testing.T, raw string) rationalePage {
	t.Helper()
	var got rationalePage
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode rationale page: %v: %.300s", err, raw)
	}
	return got
}

func (p rationalePage) pointers() []string {
	var out []string
	for _, th := range p.Threads {
		for _, r := range th.Records {
			out = append(out, r.Pointer)
		}
	}
	return out
}

func TestRationaleQueryByteBudget(t *testing.T) {
	server, key := rationaleBudgetServer(t, 120, strings.Repeat("界\" budget ", 3000))
	for _, format := range []string{"text", "json"} {
		text := toolText(t, callToolOnce(t, server, 2, "rationale.query", map[string]any{"session_key": key, "format": format, "limit": 200}))
		checkRationaleTicketBudget(t, format, text, 120, 100, 4096)
		if format == "text" && (!strings.Contains(text, "thread: 260701-feat-lossless-") || !strings.Contains(text, `ticket Decisions — 界" budget `)) {
			t.Fatalf("missing ticket quote: %s", text)
		}
	}
}

// Each fixture ticket contributes one record. Derive fully absent thread
// counts from the actual response, as text and JSON fit different prefixes.
func checkRationaleTicketBudget(t *testing.T, format, raw string, tickets, limit, ceiling int) {
	t.Helper()
	if len(raw) > ceiling || !utf8.ValidString(raw) {
		t.Fatalf("%s budget: got %d bytes, want valid UTF-8 within %d", format, len(raw), ceiling)
	}
	kept := strings.Count(raw, "thread: ")
	var notes, cursor string
	if format == "json" {
		got := decodeRationalePage(t, raw)
		kept = len(got.Threads)
		if !got.Truncated {
			t.Fatalf("expected truncated JSON: %.300s", raw)
		}
		for _, th := range got.Threads {
			if len(th.Records) != 1 || th.Records[0].Text == "" {
				t.Fatalf("missing ticket quote in %s", th.Stem)
			}
		}
		notes, cursor = strings.Join(got.Omitted, "; "), got.NextBefore
	} else {
		if strings.Count(raw, "ticket Decisions — ") != kept {
			t.Fatalf("missing ticket quotes: %.300s", raw)
		}
		_, footer, _ := strings.Cut(raw, "next_before: ")
		cursor, footer, _ = strings.Cut(footer, "\n")
		_, notes, _ = strings.Cut(strings.TrimSpace(footer), "omitted: scanned 1 commits; ")
	}
	if kept < 1 || kept >= limit || !strings.HasPrefix(cursor, "2026-07-01|0|260701-feat-") || !strings.HasSuffix(cursor, "#Decisions") {
		t.Fatalf("%s kept %d threads, cursor %q", format, kept, cursor)
	}
	var want []string
	if tickets > limit {
		want = append(want, fmt.Sprintf("%d threads past limit", tickets-limit))
	}
	want = append(want, fmt.Sprintf("%d threads omitted by byte budget", limit-kept))
	if ceiling == 32768 && format == "json" {
		want = append([]string{"record text clipped by byte budget"}, want...)
	}
	if notes != strings.Join(want, "; ") {
		t.Fatalf("%s omitted %q, want %v", format, notes, want)
	}
}

func TestRationaleQueryPartialByteTrim(t *testing.T) {
	s, key := doTestServer(t)
	// A6 B5 A4 fit. B3 adds two quotes as one pointer group, crossing
	// 4096 bytes in both formats. C2 is absent and D1 is past limit.
	const a, b = "260101-feat-alpha", "260101-feat-beta"
	wide := strings.Repeat("🌐", 200)
	d1 := commitRationaleSecond(t, s.root, 1, "260101-feat-delta", "delta")
	c2 := commitRationaleSecond(t, s.root, 2, "260101-feat-charlie", "charlie")
	b3 := commitRationaleSecond(t, s.root, 3, b, wide+"\n- "+wide)
	a4 := commitRationaleSecond(t, s.root, 4, a, wide)
	b5 := commitRationaleSecond(t, s.root, 5, b, wide)
	a6 := commitRationaleSecond(t, s.root, 6, a, wide)

	query := func(format, before string) string {
		t.Helper()
		return toolText(t, callToolOnce(t, s, 2, "rationale.query", map[string]any{
			"session_key": key, "order": "time", "limit": 3, "format": format, "before": before,
		}))
	}
	cursor := "2026-01-01|1767225604|" + a4
	notes := []string{"1 threads past limit", "1 threads omitted by byte budget", "1 threads partially trimmed by byte budget"}
	text := query("text", "")
	footer := "next_before: " + cursor + "\nomitted: scanned 6 commits; " + strings.Join(notes, "; ") + "\n"
	if len(text) > 4096 || !strings.HasSuffix(text, footer) || strings.Count(text, wide) != 3 {
		t.Fatalf("unexpected text page: %s", text)
	}
	raw := query("json", "")
	got := decodeRationalePage(t, raw)
	if len(raw) > 4096 || !got.Truncated || !slices.Equal(got.Omitted, notes) || got.NextBefore != cursor ||
		!slices.Equal(got.pointers(), []string{a6, a4, b5}) {
		t.Fatalf("unexpected JSON page: %s", raw)
	}
	rest := decodeRationalePage(t, query("json", got.NextBefore))
	if rest.Truncated || rest.NextBefore != "" || len(rest.Omitted) != 0 || !slices.Equal(rest.pointers(), []string{b3, b3, c2, d1}) {
		t.Fatalf("unexpected continuation: %+v", rest)
	}
}

func TestRationaleQueryStrictArraysAndBraces(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- included decision\n", map[string]string{"rail.js": "rail", "stream.js": "stream"})
	commitDated(t, root, "2026-01-02", "other\n\n## AI Context\n- excluded decision\n", map[string]string{"other.js": "other"})
	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"paths", "kinds"} {
		for _, value := range []any{"foo", 42, map[string]any{}, []any{42}, []any{nil}} {
			resp := callToolOnce(t, server, 2, "rationale.query", map[string]any{"session_key": key, name: value})
			if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), name+" must be an array of strings") {
				t.Fatalf("%s %v: %s", name, value, resp)
			}
		}
		for _, value := range []any{nil, []any{}} {
			resp := callToolOnce(t, server, 2, "rationale.query", map[string]any{"session_key": key, name: value})
			if toolIsError(t, resp) {
				t.Fatalf("empty %s: %s", name, resp)
			}
		}
	}
	resp := callToolOnce(t, server, 2, "rationale.query", map[string]any{"session_key": key, "paths": []any{"{rail,stream}.js"}})
	text := toolText(t, resp)
	if toolIsError(t, resp) || !strings.Contains(text, "included decision") || strings.Contains(text, "excluded decision") {
		t.Fatal(text)
	}
}

type blockingRationaleStreamRunner struct {
	mu          sync.Mutex
	hasDeadline bool
	deadline    time.Time
	startedOnce sync.Once
	started     chan struct{}
	canceled    chan struct{}
}

func (r *blockingRationaleStreamRunner) record(ctx context.Context) {
	r.mu.Lock()
	deadline, ok := ctx.Deadline()
	r.hasDeadline = ok
	r.deadline = deadline
	r.mu.Unlock()
	if r.started != nil {
		r.startedOnce.Do(func() { close(r.started) })
	}
}

func (r *blockingRationaleStreamRunner) RunGit(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	r.record(ctx)
	<-ctx.Done()
	if r.canceled != nil {
		close(r.canceled)
	}
	return nil, ctx.Err()
}

func (r *blockingRationaleStreamRunner) StreamGit(ctx context.Context, _ string, _ func(io.Reader) error, _ ...string) error {
	r.record(ctx)
	<-ctx.Done()
	if r.canceled != nil {
		close(r.canceled)
	}
	return ctx.Err()
}

func TestRationaleQueryGitRunnerDefaultsToGitbatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)

	r := s.rationaleGitRunner()
	execRunner, ok := r.(wsgit.ExecRunner)
	if !ok {
		t.Fatalf("rationaleGitRunner() = %T, want wsgit.ExecRunner", r)
	}
	if execRunner.Output == nil || execRunner.Stream == nil {
		t.Fatalf("rationaleGitRunner() Output=%v Stream=%v, want both non-nil", execRunner.Output != nil, execRunner.Stream != nil)
	}
	var _ wsgit.StreamRunner = execRunner
}

func TestRationaleQueryDoInnerRemainingBudgetPropagation(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))

	s := newCallTestServerWithEnv(root, env)
	t.Cleanup(s.Close)
	runner := &blockingRationaleStreamRunner{}
	s.rationaleRunner = runner

	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint key: %v", err)
	}

	before := time.Now()
	resp := s.callToolInternal(
		context.Background(),
		doRequest(json.RawMessage("1"), "rationale.query", map[string]any{"session_key": key}, nil),
		dispatchOptions{
			doInner:           true,
			suppressPiggyback: true,
			inner: &wsdo.CallRequest{
				HasBudget:       true,
				RemainingBudget: 80 * time.Millisecond,
				PauseTimer:      func() {},
				ResumeTimer:     func() {},
			},
		},
	)

	runner.mu.Lock()
	hasDeadline, deadline := runner.hasDeadline, runner.deadline
	runner.mu.Unlock()

	if !hasDeadline || deadline.Before(before) || deadline.Sub(before) > 2*time.Second {
		t.Fatalf("propagated deadline ok=%v deadline=%v before=%v, want within (0, 2s]", hasDeadline, deadline, before)
	}
	if !responseIsError(resp) {
		t.Fatalf("expected error response, got %+v", resp)
	}
	text := doResponseText(resp)
	if len(text) >= 1024 {
		t.Fatalf("error text too large (%d bytes): %s", len(text), text[:256])
	}
	if !strings.Contains(text, "since") || !strings.Contains(text, "paths") {
		t.Fatalf("error text missing narrowing advice (since/paths): %q", text)
	}
}

func TestRationaleQueryDoBudgetCancelsLongScan(t *testing.T) {
	// Keep this real-budget test serial so parallel race tests cannot consume
	// the soft budget during script startup before the scan is entered.
	s, key := newParallelDoTestServer(t)
	s.doLimits = wsdo.Limits{
		SoftDeadline: time.Second,
		HardDeadline: 2 * time.Second,
		CleanupGrace: 80 * time.Millisecond,
	}
	runner := &blockingRationaleStreamRunner{
		started:  make(chan struct{}),
		canceled: make(chan struct{}),
	}
	s.rationaleRunner = runner

	respCh := make(chan response, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		respCh <- runDo(t, s, key, `return ws.rationale.query({});`)
	}()

	wstestutil.WaitSignal(t, "long rationale scan started", runner.started)
	wstestutil.WaitSignal(t, "long rationale scan ctx canceled", runner.canceled)
	wstestutil.WaitSignal(t, "runDo completed", done)

	resp := <-respCh
	if !responseIsError(resp) {
		t.Fatalf("expected ws/do budget error, got %+v", resp)
	}
}

func TestRationaleQueryFastRepoThroughDoAndDirect(t *testing.T) {
	s, key := doTestServer(t)
	if s.rationaleRunner != nil {
		t.Fatalf("expected default nil rationaleRunner override, got %v", s.rationaleRunner)
	}
	commitDated(t, s.root, "2026-01-01", "seed\n\n## AI Context\n- wired real gitbatch streaming widget\n",
		map[string]string{"svc/widget.go": "package svc\n"})

	direct := toolText(t, callToolOnce(t, s, 2, "rationale.query", map[string]any{
		"session_key": key,
		"query":       "widget",
	}))
	if !strings.Contains(direct, "wired real gitbatch streaming widget") {
		t.Fatalf("direct rationale.query missing record: %s", direct)
	}

	val, ok := doValue(t, runDo(t, s, key, `return ws.rationale.query({query: "widget"});`)).(map[string]any)
	if !ok {
		t.Fatalf("ws/do rationale.query = %T, want object", val)
	}
	raw, err := json.Marshal(val)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "wired real gitbatch streaming widget") {
		t.Fatalf("ws/do rationale.query missing record: %s", raw)
	}
}

func TestRationaleQueryBeforeAndDetail(t *testing.T) {
	s, key := doTestServer(t)
	commitDated(t, s.root, "2026-01-01", "old\n\n## AI Context\n- older decision\n", map[string]string{"seed": "old"})
	commitDated(t, s.root, "2026-01-02", "new\n\n## AI Context\n- newer decision\n", map[string]string{"seed": "new"})
	resp := callToolOnce(t, s, 2, "rationale.query", map[string]any{"session_key": key, "before": "2026-01-02", "detail": "full"})
	text := toolText(t, resp)
	if toolIsError(t, resp) || !strings.Contains(text, "older decision") || strings.Contains(text, "newer decision") {
		t.Fatal(text)
	}
	invalid := s.handleRationaleQuery(context.Background(), json.RawMessage("1"), map[string]any{"session_key": key, "detail": "invalid"}, nil)
	if !responseIsError(invalid) || !strings.Contains(doResponseText(invalid), "detail must be") {
		t.Fatalf("invalid detail: %+v", invalid)
	}
}

func TestRationaleQueryRejectsWrongStringTypes(t *testing.T) {
	s := NewServer(t.TempDir(), "test")
	t.Cleanup(s.Close)
	for _, name := range []string{"before", "detail"} {
		for _, value := range []any{true, float64(42), []any{}, map[string]any{}, nil} {
			t.Run(name+"/"+jsonValueTypeName(value), func(t *testing.T) {
				resp := s.handleRationaleQuery(context.Background(), json.RawMessage("1"), map[string]any{name: value}, nil)
				raw, err := json.Marshal(resp)
				if err != nil {
					t.Fatal(err)
				}
				text := toolText(t, string(raw))
				if !strings.Contains(text, name+" must be a string") || !strings.Contains(text, "got "+jsonValueTypeName(value)) {
					t.Fatalf("wrong-type rejection: %s", text)
				}
			})
		}
	}
}

func TestRationaleQueryRawArrayPresence(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	commitDated(t, root, "2026-07-02", "seed\n\n## AI Context\n- stemless rationale\n", map[string]string{"source.go": "package source\n"})
	mustWrite(t, root, "ai-docs/tickets/todo/260701-feat-pathless.md", "---\ntitle: Pathless\n---\n# Pathless\n\n## Decisions\n- pathless rationale\n")
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"full", "compact"} {
		for _, transport := range []string{"direct", "do"} {
			t.Run(mode+"/"+transport, func(t *testing.T) {
				var raw string
				if transport == "direct" {
					raw = toolText(t, callToolOnce(t, s, 2, "rationale.query", map[string]any{"session_key": key, "detail": mode, "format": "json"}))
				} else {
					value := doValue(t, runDo(t, s, key, fmt.Sprintf("return JSON.stringify(ws.rationale.query({detail:%q}));", mode)))
					var ok bool
					raw, ok = value.(string)
					if !ok {
						t.Fatalf("JSON string: %v", value)
					}
				}
				var result struct {
					Threads []struct{ Records []map[string]json.RawMessage }
				}
				if err := json.Unmarshal([]byte(raw), &result); err != nil {
					t.Fatal(err)
				}
				seen := map[string]bool{}
				for _, thread := range result.Threads {
					for _, record := range thread.Records {
						var kind string
						if err := json.Unmarshal(record["kind"], &kind); err != nil {
							t.Fatal(err)
						}
						seen[kind] = true
						for _, field := range []string{"paths", "stems"} {
							value, present := record[field]
							if mode == "compact" && present {
								t.Fatalf("compact %s present: %s", field, raw)
							}
							if mode == "full" && !present {
								t.Fatalf("full %s absent: %s", field, raw)
							}
							if mode == "full" && ((kind == "commit" && field == "stems") || (kind == "ticket" && field == "paths")) && string(value) != "[]" {
								t.Fatalf("%s %s=%s, want []", kind, field, value)
							}
						}
					}
				}
				if !seen["commit"] || !seen["ticket"] {
					t.Fatalf("missing fixtures: %s", raw)
				}
			})
		}
	}
}
