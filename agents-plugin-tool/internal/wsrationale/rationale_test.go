package wsrationale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// --- fixture helpers ---

func initRepo(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "wsrat-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	runGit(t, root, "-c", "core.longpaths=true", "init", "--template=")
	runGit(t, root, "config", "core.autocrlf", "false")
	runGit(t, root, "config", "core.longpaths", "true")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test User")
	return root
}

func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitFixture writes files, stages everything, and commits with an explicit
// date and a verbatim message so the body is byte-exact. It returns the full
// commit hash.
func commitFixture(t *testing.T, root, date string, files map[string]string, message string) string {
	t.Helper()
	for rel, content := range files {
		writeFile(t, root, rel, content)
	}
	runGit(t, root, "add", "-A")
	cmd := exec.Command("git", "commit", "--cleanup=verbatim", "-m", message)
	cmd.Dir = root
	iso := date + "T12:00:00"
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+iso, "GIT_COMMITTER_DATE="+iso)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit failed: %v\n%s", err, string(out))
	}
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("rev-parse failed: %v\n%s", err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func query(t *testing.T, root string, opts Options) Result {
	t.Helper()
	res, err := Query(context.Background(), wsgit.ExecRunner{}, root, opts)
	if err != nil {
		t.Fatalf("Query error: %v", err)
	}
	return res
}

// allRecordTexts flattens every thread's record texts into a set.
func allRecordTexts(res Result) map[string]bool {
	out := map[string]bool{}
	for _, th := range res.Threads {
		for _, rec := range th.Records {
			out[rec.Text] = true
		}
	}
	return out
}

func threadByStem(res Result, stem string) (Thread, bool) {
	for _, th := range res.Threads {
		if th.Stem == stem {
			return th, true
		}
	}
	return Thread{}, false
}

func totalRecords(res Result) int {
	n := 0
	for _, th := range res.Threads {
		n += len(th.Records)
	}
	return n
}

// --- Test 1: bullet extraction ---

func TestBulletExtraction(t *testing.T) {
	root := initRepo(t)
	body := "subject line\n\n" +
		"Some prose that must not become a record.\n\n" +
		"## AI Context\n" +
		"- bullet one\n" +
		"  continued indented\n" +
		"- bullet two\n\n" +
		"## Ticket Updates\n" +
		"- 260101-feat-alpha: label\n" +
		"  > Forward: future finding\n"
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "x"}, body)

	res := query(t, root, Options{})
	if got := totalRecords(res); got != 3 {
		t.Fatalf("want 3 records, got %d: %+v", got, res.Threads)
	}
	texts := allRecordTexts(res)
	for _, want := range []string{
		"bullet one continued indented",
		"bullet two",
		"260101-feat-alpha: label > Forward: future finding",
	} {
		if !texts[want] {
			t.Fatalf("missing record %q; have %v", want, texts)
		}
	}
}

// --- Test 1b: ordered-list bullet extraction (Phase 3 tuning edition) ---
//
// Real `## Cross-Child Decisions` sections in this repository use an ordered
// list with no blank line between items (see
// 260909-epic-ws-worker-interpreter-refoundation). Without ordered-list
// support, the whole list has no top-level `- ` bullet, so it falls through
// to splitParagraphs and the entire numbered list becomes one oversized
// record instead of one record per item — Phase 3's finding for its
// `session.note` validation case.
func TestOrderedListBulletExtraction(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "x"},
		"seed\n\n## AI Context\n- seed record\n")
	ticket := "---\ntitle: delta\n---\n\n## Cross-Child Decisions\n" +
		"1. **First decision.** Some rationale that continues\n" +
		"   onto an indented line.\n" +
		"2. **Second decision.** Short.\n" +
		"21. **Twenty-first decision.** Double-digit marker.\n"
	writeFile(t, root, "ai-docs/tickets/.done/260103-feat-delta.md", ticket)

	res := query(t, root, Options{Kinds: []string{"ticket"}})
	th, ok := threadByStem(res, "260103-feat-delta")
	if !ok {
		t.Fatalf("no thread for 260103-feat-delta: %+v", res.Threads)
	}
	if len(th.Records) != 3 {
		t.Fatalf("want 3 ordered-list records, got %d: %+v", len(th.Records), th.Records)
	}
	texts := allRecordTexts(res)
	for _, want := range []string{
		"**First decision.** Some rationale that continues onto an indented line.",
		"**Second decision.** Short.",
		"**Twenty-first decision.** Double-digit marker.",
	} {
		if !texts[want] {
			t.Fatalf("missing ordered-list record %q; have %v", want, texts)
		}
	}
}

// TestBulletFlatContinuationPreserved pins a Phase 3 test-review finding: once
// ordered-list markers count as bullets, a numbered item's non-indented
// continuation line must still be preserved (merged into the record), not
// silently dropped. Before ordered-list recognition, a block with no `- `
// bullet went through splitParagraphs, which never drops a non-blank line;
// recognizing the numbered marker must not turn that into a content-loss
// regression. Also pins that a mixed `- ` and numbered list in one block
// still yields one record per item.
func TestBulletFlatContinuationPreserved(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "x"},
		"seed\n\n## AI Context\n- seed record\n")
	ticket := "---\ntitle: eta\n---\n\n## Cross-Child Decisions\n" +
		"1. First item.\n" +
		"a plain non-indented continuation line.\n" +
		"2. Second item.\n" +
		"- A dash bullet mixed into the same list.\n"
	writeFile(t, root, "ai-docs/tickets/.done/260104-feat-eta.md", ticket)

	res := query(t, root, Options{Kinds: []string{"ticket"}})
	th, ok := threadByStem(res, "260104-feat-eta")
	if !ok {
		t.Fatalf("no thread for 260104-feat-eta: %+v", res.Threads)
	}
	if len(th.Records) != 3 {
		t.Fatalf("want 3 records, got %d: %+v", len(th.Records), th.Records)
	}
	texts := allRecordTexts(res)
	for _, want := range []string{
		"First item. a plain non-indented continuation line.",
		"Second item.",
		"A dash bullet mixed into the same list.",
	} {
		if !texts[want] {
			t.Fatalf("missing record %q; have %v", want, texts)
		}
	}
}

// TestBulletBlockLeadingParagraphPreserved pins a Phase 3 correctness-review
// Critical finding measured against this repository's own real tickets: a
// section that opens with plain intro prose before its first list item (a
// real pattern — e.g. .done/260622-chore-windows-shipping-hardening.md's
// `### Result` section: a lead paragraph, a blank line, then "Per-item
// outcome:" touching item 1 with no blank line before it) must keep that
// leading prose as its own paragraph record(s), not drop it just because no
// bullet is open yet when it is scanned.
func TestBulletBlockLeadingParagraphPreserved(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "x"},
		"seed\n\n## AI Context\n- seed record\n")
	ticket := "---\ntitle: theta\n---\n\n### Result (aaaa111) - 2026-01-05\n\n" +
		"Lead paragraph line one.\nLead paragraph line two.\n\n" +
		"Per-item outcome:\n" +
		"1. First outcome item.\n" +
		"2. Second outcome item.\n"
	writeFile(t, root, "ai-docs/tickets/.done/260105-feat-theta.md", ticket)

	res := query(t, root, Options{Kinds: []string{"ticket"}})
	th, ok := threadByStem(res, "260105-feat-theta")
	if !ok {
		t.Fatalf("no thread for 260105-feat-theta: %+v", res.Threads)
	}
	if len(th.Records) != 4 {
		t.Fatalf("want 4 records (2 leading paragraphs + 2 items), got %d: %+v", len(th.Records), th.Records)
	}
	texts := allRecordTexts(res)
	for _, want := range []string{
		"Lead paragraph line one. Lead paragraph line two.",
		"Per-item outcome:",
		"First outcome item.",
		"Second outcome item.",
	} {
		if !texts[want] {
			t.Fatalf("missing record %q; have %v", want, texts)
		}
	}
}

// TestBulletBlockUnrecognizedMarkerPreserved pins a second Phase 3
// correctness-review Critical finding: a real dropped ticket
// (.dropped/260801-feat-ws-opencode-adapter.md) writes one decision's marker
// with a one-space indent (" 8. **Tier-agent…**") after a blank line
// separating it from the prior decision. isBulletStart requires column 0 (by
// the same rule `- ` already uses), so this line is not recognized as a new
// bullet; because the preceding blank line closed the prior record, this line
// must still surface as its own (merged, paragraph-shaped) record instead of
// being silently dropped on the floor.
func TestBulletBlockUnrecognizedMarkerPreserved(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "x"},
		"seed\n\n## AI Context\n- seed record\n")
	ticket := "---\ntitle: iota\n---\n\n## Decisions\n\n" +
		"1. First decision.\n\n" +
		" 8. Irregular one-space-indented decision.\n" +
		"    Continuation of the irregular decision.\n"
	writeFile(t, root, "ai-docs/tickets/.dropped/260106-feat-iota.md", ticket)

	res := query(t, root, Options{Kinds: []string{"ticket"}})
	th, ok := threadByStem(res, "260106-feat-iota")
	if !ok {
		t.Fatalf("no thread for 260106-feat-iota: %+v", res.Threads)
	}
	if len(th.Records) != 2 {
		t.Fatalf("want 2 records, got %d: %+v", len(th.Records), th.Records)
	}
	texts := allRecordTexts(res)
	for _, want := range []string{
		"First decision.",
		"8. Irregular one-space-indented decision. Continuation of the irregular decision.",
	} {
		if !texts[want] {
			t.Fatalf("missing record %q; have %v", want, texts)
		}
	}
}

// --- Test 2: paragraph fallback ---

func TestParagraphFallback(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "x"}, "seed\n\n## AI Context\n- seed record\n")
	ticket := "---\ntitle: gamma\n---\n\n### Result (abc1234) - 2026-01-02\n\n" +
		"First paragraph line one.\nFirst paragraph line two.\n\n" +
		"Second paragraph.\n"
	writeFile(t, root, "ai-docs/tickets/.done/260102-feat-beta.md", ticket)

	res := query(t, root, Options{Kinds: []string{"ticket"}})
	th, ok := threadByStem(res, "260102-feat-beta")
	if !ok {
		t.Fatalf("no thread for 260102-feat-beta: %+v", res.Threads)
	}
	if len(th.Records) != 2 {
		t.Fatalf("want 2 paragraph records, got %d: %+v", len(th.Records), th.Records)
	}
	texts := allRecordTexts(res)
	if !texts["First paragraph line one. First paragraph line two."] || !texts["Second paragraph."] {
		t.Fatalf("paragraph texts wrong: %v", texts)
	}
}

// --- Test 3: stem linkage ---

func TestStemLinkage(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1"},
		"multi\n\n## AI Context\n- did work spanning 260101-feat-alpha and 260102-feat-beta\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"b.txt": "2"},
		"solo\n\n## AI Context\n- an unlinked decision\n")

	res := query(t, root, Options{})
	// A multi-stem commit lands once, under its first-mentioned stem, with
	// the sibling stem in OtherStems rather than a cloned beta thread.
	alpha, ok := threadByStem(res, "260101-feat-alpha")
	if !ok || len(alpha.Records) != 1 || !reflect.DeepEqual(alpha.Records[0].OtherStems, []string{"260102-feat-beta"}) {
		t.Fatalf("alpha thread wrong: %+v", res.Threads)
	}
	if _, ok := threadByStem(res, "260102-feat-beta"); ok {
		t.Fatalf("multi-stem record cloned into a beta thread: %+v", res.Threads)
	}
	none, ok := threadByStem(res, "")
	if !ok || len(none.Records) != 1 {
		t.Fatalf("(no ticket) thread wrong: %+v", res.Threads)
	}
}

// --- Test 4: path filter ---

func TestPathFilter(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01",
		map[string]string{"internal/mcp/server.go": "package mcp\n"},
		"impl\n\n## AI Context\n- wired dispatch for 260103-feat-gamma\n")
	// A ticket whose body names no path; its only path link is the commit.
	writeFile(t, root, "ai-docs/tickets/ready/260103-feat-gamma.md",
		"---\ntitle: gamma\n---\n\n## Decisions\n\n- decided the shape\n")
	// A commit + ticket on an unrelated path, to prove the filter excludes.
	commitFixture(t, root, "2026-01-02",
		map[string]string{"docs/guide.md": "# guide\n"},
		"docs\n\n## AI Context\n- rewrote the guide for 260199-feat-other\n")
	writeFile(t, root, "ai-docs/tickets/ready/260199-feat-other.md",
		"---\ntitle: other\n---\n\n## Decisions\n\n- an off-path decision\n")

	res := query(t, root, Options{Paths: []string{"internal/mcp"}})
	texts := allRecordTexts(res)
	if !texts["wired dispatch for 260103-feat-gamma"] {
		t.Fatalf("commit record missing under path filter: %v", texts)
	}
	if !texts["decided the shape"] {
		t.Fatalf("ticket record not matched via thread commit path: %v", texts)
	}
	// The unrelated-path records must be excluded.
	if texts["rewrote the guide for 260199-feat-other"] {
		t.Fatalf("path filter wrongly kept an off-path commit record: %v", texts)
	}
	if texts["an off-path decision"] {
		t.Fatalf("path filter wrongly kept an off-path ticket record: %v", texts)
	}
}

// --- Test 5: exclude_stem ---

func TestExcludeStem(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1"},
		"only\n\n## AI Context\n- change that names only 260104-feat-delta\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"b.txt": "2"},
		"both\n\n## AI Context\n- change naming 260104-feat-delta and 260105-feat-epsilon\n")
	writeFile(t, root, "ai-docs/tickets/ready/260104-feat-delta.md",
		"---\ntitle: delta\n---\n\n## Decisions\n\n- delta's own decision\n")

	res := query(t, root, Options{ExcludeStem: "260104-feat-delta"})
	texts := allRecordTexts(res)
	if texts["delta's own decision"] {
		t.Fatalf("exclude_stem did not drop the ticket's own record: %v", texts)
	}
	if texts["change that names only 260104-feat-delta"] {
		t.Fatalf("exclude_stem did not drop the commit naming only it: %v", texts)
	}
	if !texts["change naming 260104-feat-delta and 260105-feat-epsilon"] {
		t.Fatalf("exclude_stem wrongly dropped a multi-stem commit: %v", texts)
	}

	// Self-referential ticket-path cases: a drafting/move commit whose message
	// never spells out the stem still belongs to the excluded ticket when every
	// path it touches is that ticket's own document. Rename detection is off so
	// the move commit records both its old and new status paths.
	runGit(t, root, "config", "diff.renames", "false")
	// Track the delta ticket doc first so later fixture commits stage only
	// their own files.
	commitFixture(t, root, "2026-01-03", map[string]string{},
		"track\n\n## AI Context\n- tracking the ticket document\n")
	// 1. Stem-free drafting commit touching only the excluded ticket doc.
	commitFixture(t, root, "2026-01-04",
		map[string]string{"ai-docs/tickets/idea/260104-feat-delta.md": "---\ntitle: delta\n---\n"},
		"draft\n\n## AI Context\n- drafted the ticket skeleton\n")
	// 2. Stem-free move commit touching both status paths of the same stem.
	if err := os.MkdirAll(filepath.Join(root, "ai-docs", "tickets", "todo"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "mv", "ai-docs/tickets/idea/260104-feat-delta.md",
		"ai-docs/tickets/todo/260104-feat-delta.md")
	commitFixture(t, root, "2026-01-05", map[string]string{},
		"promote\n\n## AI Context\n- promoted the ticket to todo\n")
	// 3. Stem-free commit touching the ticket doc plus a code file: kept.
	commitFixture(t, root, "2026-01-06",
		map[string]string{
			"ai-docs/tickets/todo/260104-feat-delta.md": "---\ntitle: delta\n---\n\n## Decisions\n\n- refined\n",
			"internal/foo/bar.go":                       "package foo\n",
		},
		"mixed\n\n## AI Context\n- refined the ticket alongside the code\n")
	// 4. Ticket-only commit whose body names another stem: excluded.
	commitFixture(t, root, "2026-01-07",
		map[string]string{"ai-docs/tickets/todo/260104-feat-delta.md": "---\ntitle: delta\n---\n\n## Decisions\n\n- cross-ticket note\n"},
		"cross\n\n## AI Context\n- decided while working 260105-feat-epsilon\n")
	// 5. Prefix-only basename collision: kept (exact <exclude>.md match).
	commitFixture(t, root, "2026-01-08",
		map[string]string{"ai-docs/tickets/todo/260104-feat-delta-extra.md": "---\ntitle: extra\n---\n"},
		"extra\n\n## AI Context\n- drafted a different ticket\n")

	// 6. Ticket-only drafting commit naming both excluded and related stems.
	commitFixture(t, root, "2026-01-09",
		map[string]string{"ai-docs/tickets/todo/260104-feat-delta.md": `---
title: delta
---

## Decisions

- related draft
`},
		`related draft

## AI Context
- drafted 260104-feat-delta following 260105-feat-epsilon
`)

	res = query(t, root, Options{ExcludeStem: "260104-feat-delta"})
	texts = allRecordTexts(res)
	if texts["drafted the ticket skeleton"] {
		t.Fatalf("exclude_stem did not drop a stem-free drafting commit of the excluded ticket: %v", texts)
	}
	if texts["promoted the ticket to todo"] {
		t.Fatalf("exclude_stem did not drop a stem-free move commit of the excluded ticket: %v", texts)
	}
	if !texts["refined the ticket alongside the code"] {
		t.Fatalf("exclude_stem wrongly dropped a commit mixing the ticket doc with code: %v", texts)
	}
	for _, text := range []string{
		"decided while working 260105-feat-epsilon",
		"drafted 260104-feat-delta following 260105-feat-epsilon",
	} {
		if texts[text] {
			t.Fatalf("exclude_stem did not drop a ticket-only commit citing related stems: %q", text)
		}
		for _, stem := range []string{"260104-feat-delta", "260105-feat-epsilon"} {
			th, _ := threadByStem(res, stem)
			for _, rec := range th.Records {
				if rec.Text == text {
					t.Fatalf("excluded ticket-only commit leaked into thread %s: %q", stem, text)
				}
			}
		}
	}
	if !texts["drafted a different ticket"] {
		t.Fatalf("exclude_stem wrongly dropped a prefix-only basename collision: %v", texts)
	}
}

// --- Test 6: ranking ---

func TestRanking(t *testing.T) {
	root := initRepo(t)
	// Distinct stems put the two records in distinct threads, so relevance-driven
	// thread ordering is observable (intra-thread order is always date desc).
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1"},
		"older\n\n## AI Context\n- a decision about the elephant migration path for 260201-feat-one\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"b.txt": "2"},
		"newer\n\n## AI Context\n- an unrelated cleanup of whitespace for 260202-feat-two\n")

	// With query, the elephant thread outranks the one without the term.
	res := query(t, root, Options{Query: "elephant"})
	if len(res.Threads) == 0 || len(res.Threads[0].Records) == 0 {
		t.Fatalf("no records: %+v", res.Threads)
	}
	if got := res.Threads[0].Records[0].Text; !strings.Contains(got, "elephant") {
		t.Fatalf("top thread record should contain query term, got %q", got)
	}

	// Without query, newest first.
	res2 := query(t, root, Options{})
	if got := res2.Threads[0].Records[0].Text; !strings.Contains(got, "whitespace") {
		t.Fatalf("without query, newest record should be first, got %q", got)
	}
}

// --- Test 7: site mode ---

func TestSiteMode(t *testing.T) {
	root := initRepo(t)
	fn := func(ret int) string {
		return fmt.Sprintf("package sample\n\nfunc target() int {\n\treturn %d\n}\n", ret)
	}
	c1 := commitFixture(t, root, "2026-01-01",
		map[string]string{"sample.go": fn(1), "dup.go": "// foo one\n// foo two\n"},
		"create\n\n## AI Context\n- created target\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"sample.go": fn(2)},
		"edit1\n\n## AI Context\n- bumped target to 2\n")
	c3 := commitFixture(t, root, "2026-01-03", map[string]string{"sample.go": fn(3)},
		"edit2\n\n## AI Context\n- bumped target to 3\n")

	res := query(t, root, Options{Site: "sample.go:/func target/,+3"})
	if res.Site == nil || res.Site.Changes != 3 {
		t.Fatalf("want 3 chain changes, got %+v", res.Site)
	}
	if res.Site.LastChanged == nil || res.Site.LastChanged.Hash != c3 {
		t.Fatalf("last_changed should be newest %s: %+v", c3, res.Site.LastChanged)
	}
	if res.Site.Introduced == nil || res.Site.Introduced.Hash != c1 {
		t.Fatalf("introduced should be oldest %s: %+v", c1, res.Site.Introduced)
	}
	if !containsOmit(res.Omitted, "renames not followed") {
		t.Fatalf("omitted should note renames not followed: %v", res.Omitted)
	}
	// Records newest first.
	none, ok := threadByStem(res, "")
	if !ok || len(none.Records) != 3 {
		t.Fatalf("chain should yield 3 records: %+v", res.Threads)
	}
	if none.Records[0].Date != "2026-01-03" {
		t.Fatalf("records not newest first: %+v", none.Records)
	}

	// A regex with two matches and no occurrence reports the K-locations line.
	res2 := query(t, root, Options{Site: "dup.go:/foo/,+1"})
	if !containsOmit(res2.Omitted, "site matched 2 locations; used occurrence 1") {
		t.Fatalf("expected K-locations omit note: %v", res2.Omitted)
	}
}

func containsOmit(omitted []string, want string) bool {
	for _, o := range omitted {
		if o == want {
			return true
		}
	}
	return false
}

// --- Test 8: pickaxe mode ---

func TestPickaxeMode(t *testing.T) {
	root := initRepo(t)
	c1 := commitFixture(t, root, "2026-01-01", map[string]string{"magic.go": "const K = \"MAGICTOKEN\"\n"},
		"introduce\n\n## AI Context\n- introduced the token\n")
	c2 := commitFixture(t, root, "2026-01-02", map[string]string{"magic.go": "const K = \"\"\n"},
		"remove\n\n## AI Context\n- removed the token\n")
	commitFixture(t, root, "2026-01-03", map[string]string{"other.go": "package other\n"},
		"unrelated\n\n## AI Context\n- something else entirely\n")

	res := query(t, root, Options{Pickaxe: "MAGICTOKEN"})
	hashes := map[string]bool{}
	for _, th := range res.Threads {
		for _, rec := range th.Records {
			hashes[rec.Hash] = true
		}
	}
	if !hashes[c1] || !hashes[c2] {
		t.Fatalf("pickaxe should return introducing and removing commits: %v", hashes)
	}
	if totalRecords(res) != 2 {
		t.Fatalf("pickaxe should return exactly the 2 touching commits, got %d: %+v", totalRecords(res), res.Threads)
	}
}

// --- Test 9: limit cap ---

func TestLimitCap(t *testing.T) {
	root := initRepo(t)
	body := func(prefix string, n int) string {
		var b strings.Builder
		b.WriteString(prefix + "\n\n## AI Context\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "- %s decision number %d\n", prefix, i)
		}
		return b.String()
	}
	// Three separate pointer groups share the no-ticket thread. Even a
	// limit above the maximum must leave all 150 records on one page.
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1"}, body("a", 50))
	commitFixture(t, root, "2026-01-02", map[string]string{"b.txt": "2"}, body("b", 50))
	commitFixture(t, root, "2026-01-03", map[string]string{"c.txt": "3"}, body("c", 50))

	res := query(t, root, Options{Limit: 500})
	if len(res.Threads) != 1 || res.Threads[0].Stem != "" || totalRecords(res) != 150 || res.Truncated || len(res.Omitted) != 0 || res.NextBefore != "" {
		t.Fatalf("single thread: threads=%d records=%d truncated=%t omitted=%v cursor=%q", len(res.Threads), totalRecords(res), res.Truncated, res.Omitted, res.NextBefore)
	}
	var got jsonResult
	data := FormatJSONBounded(res, CompactByteCeiling-1)
	if json.Unmarshal([]byte(data), &got) != nil || got.Truncated || got.NextBefore != "" || len(got.Omitted) != 0 ||
		len(got.Threads) != 1 || got.Threads[0].TotalRecords != 150 || len(got.Threads[0].Records) != 3 {
		t.Fatalf("quote cap must only affect displayed records: %s", data)
	}
	if res.ScannedCommits != 3 {
		t.Fatalf("scanned commits should be 3, got %d", res.ScannedCommits)
	}
}

// --- Test 10: errors ---

func TestErrors(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1"}, "seed\n\n## AI Context\n- seed\n")

	cases := []struct {
		name string
		opts Options
	}{
		{"site with paths", Options{Site: "a.txt#L1-L2", Paths: []string{"a.txt"}}},
		{"malformed site", Options{Site: "no-delimiters-here"}},
		{"bad since", Options{Since: "not-a-date"}},
		{"invalid glob", Options{Paths: []string{"[invalid"}}},
	}
	for _, tc := range cases {
		if _, err := Query(context.Background(), wsgit.ExecRunner{}, root, tc.opts); err == nil {
			t.Fatalf("%s: expected error, got nil", tc.name)
		}
	}
}

// --- Test 11: output shape ---

func TestOutputShape(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"internal/mcp/x.go": "package mcp\n"},
		"seed\n\n## AI Context\n- a recorded decision for 260106-feat-zeta\n")

	// Non-empty case: compact text ends with an omitted line.
	res := query(t, root, Options{})
	assertEndsWithOmitted(t, FormatText(res))

	// Empty case: still ends with omitted line.
	empty := query(t, root, Options{Paths: []string{"nonexistent/path"}})
	if totalRecords(empty) != 0 {
		t.Fatalf("expected empty result, got %+v", empty.Threads)
	}
	assertEndsWithOmitted(t, FormatText(empty))

	// JSON shape matches the documented schema, top-level and nested.
	raw, err := json.Marshal(JSON(res))
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Threads []struct {
			Stem    *string `json:"stem"`
			Status  *string `json:"status"`
			Title   *string `json:"title"`
			Records []struct {
				Kind    string   `json:"kind"`
				Pointer string   `json:"pointer"`
				Date    string   `json:"date"`
				Text    string   `json:"text"`
				Paths   []string `json:"paths"`
				Stems   []string `json:"stems"`
				Score   float64  `json:"score"`
			} `json:"records"`
		} `json:"threads"`
		ScannedCommits int      `json:"scanned_commits"`
		Omitted        []string `json:"omitted"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json does not match documented shape: %v\n%s", err, raw)
	}
	// Verify a top-level "site" key exists (null is valid in non-site mode).
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if _, ok := envelope["site"]; !ok {
		t.Fatalf("json missing site key: %s", raw)
	}
	if len(decoded.Threads) == 0 || len(decoded.Threads[0].Records) == 0 {
		t.Fatalf("expected at least one record to validate nested shape: %s", raw)
	}
	rec := decoded.Threads[0].Records[0]
	if rec.Kind == "" || rec.Pointer == "" || rec.Date == "" || rec.Text == "" {
		t.Fatalf("nested record missing required fields: %+v", rec)
	}
}

func assertEndsWithOmitted(t *testing.T, text string) {
	t.Helper()
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "omitted: scanned ") {
		t.Fatalf("output must end with omitted line, got last line %q\nfull:\n%s", last, text)
	}
}

func TestBoundedFormats(t *testing.T) {
	small := Result{Threads: []Thread{{Stem: "ticket", Records: []Record{{Kind: "commit", Hash: "abcdef012345", Text: "small"}}}}}
	raw, _ := json.Marshal(JSON(small))
	if FormatTextBounded(small, 32768) != FormatText(small) || FormatJSONBounded(small, 32768) != string(raw) {
		t.Fatal("small response changed")
	}
	huge := strings.Repeat("界\"\n", 5000)
	large := Result{}
	for i := 0; i < 120; i++ {
		// Distinct pointers: each record is its own (date, pointer) unit.
		large.Threads = append(large.Threads, Thread{Stem: fmt.Sprintf("260101-feat-t%d", i), Records: []Record{{Kind: "commit", Hash: fmt.Sprintf("%012d", i), Text: huge}}})
	}
	for _, detail := range []string{DetailCompact, DetailFull} {
		t.Run(detail, func(t *testing.T) {
			large.detail = detail
			text := FormatTextBounded(large, 32768)
			if len(text) > 32768 || !utf8.ValidString(text) {
				t.Fatal("text budget/UTF-8")
			}
			lines := strings.Split(strings.TrimSpace(text), "\n")
			kept := strings.Count(text, "thread:")
			if kept == 0 || !strings.Contains(text, "00000000") {
				t.Fatalf("text budget kept %d of 120 records; want at least one retained record with content", kept)
			}
			if 120-kept == 0 {
				t.Fatal("text budget omitted nothing; want trimming to actually drop records")
			}
			if !strings.HasPrefix(lines[len(lines)-1], "omitted:") || !strings.Contains(lines[len(lines)-1], fmt.Sprintf("%d threads omitted by byte budget", 120-kept)) {
				t.Fatalf("footer: %s", lines[len(lines)-1])
			}
			if want := fmt.Sprintf("next_before: |0|%012d\n", kept-1); !strings.Contains(text, want) {
				t.Fatalf("text cursor: want %q", want)
			}
			data := FormatJSONBounded(large, 32768)
			var got jsonResult
			if len(data) > 32768 || !utf8.ValidString(data) || json.Unmarshal([]byte(data), &got) != nil || !got.Truncated {
				t.Fatal("JSON budget/shape")
			}
			count := 0
			clipped := 0
			for _, th := range got.Threads {
				for _, rec := range th.Records {
					count++
					if len(rec.Text) > fullJSONTextCap {
						t.Fatal("record ceiling")
					}
					if strings.HasSuffix(rec.Text, "…") {
						clipped++
					}
				}
			}
			if count == 0 {
				t.Fatal("JSON budget kept no records")
			}
			if 120-count == 0 {
				t.Fatal("JSON budget omitted nothing; want trimming to actually drop records")
			}
			if detail == DetailFull && clipped == 0 {
				t.Fatal("JSON budget kept no clipped record; want the oversized fixture text clipped to the 4096-byte cap with the ellipsis marker")
			}
			if !strings.Contains(strings.Join(got.Omitted, ";"), fmt.Sprintf("%d threads omitted by byte budget", 120-count)) {
				t.Fatalf("omission count: %v", got.Omitted)
			}
			if got.NextBefore != fmt.Sprintf("|0|%012d", count-1) {
				t.Fatalf("JSON cursor: %q", got.NextBefore)
			}
			if large.Threads[0].Records[0].Text != huge {
				t.Fatal("input mutated")
			}
			for _, budget := range []int{1, 2, 4, 12, 128} {
				data := FormatJSONBounded(large, budget)
				if len(data) > budget || !json.Valid([]byte(data)) {
					t.Fatalf("tiny JSON %d: %q", budget, data)
				}
				if len(FormatTextBounded(large, budget)) > budget {
					t.Fatal("tiny text budget")
				}
			}
		})
	}
}

func TestSinceScanCap(t *testing.T) {
	oldCap := scanCap
	scanCap = 3
	t.Cleanup(func() { scanCap = oldCap })
	for _, pickaxe := range []string{"", "TOKEN"} {
		t.Run("pickaxe="+pickaxe, func(t *testing.T) {
			root := initRepo(t)
			add := func(date string, n int) {
				commitFixture(t, root, date, map[string]string{"a.txt": strings.Repeat("TOKEN\n", n)},
					fmt.Sprintf("change %d\n\n## AI Context\n- decision %d\n", n, n))
			}
			for i := 1; i <= 4; i++ {
				add("2026-01-01", i)
			}
			add("2026-12-04", 5) // Inside the cushion, outside the exact bound.
			add("2026-12-05", 6)
			// Author-local boundary date, with committer timestamp two days earlier.
			cmd := exec.Command("git", "commit", "--amend", "--no-edit", "--date=2026-12-05T00:00:00+1400")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2026-12-03T00:00:00-1200")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("amend: %v: %s", err, out)
			}
			check := func(since string, wantCount int, truncated bool) {
				t.Helper()
				res := query(t, root, Options{Since: since, Pickaxe: pickaxe})
				if totalRecords(res) != wantCount || res.Truncated != truncated || containsOmit(res.Omitted, "truncated at 3") != truncated {
					t.Fatalf("since %q: records=%d truncated=%v omitted=%v", since, totalRecords(res), res.Truncated, res.Omitted)
				}
			}
			check("", 3, true)
			check("2026-12-05", 1, false)
			add("2026-12-06", 7)
			add("2026-12-07", 8)
			add("2026-12-08", 9)
			check("2026-12-05", 3, true)
			if _, err := Query(context.Background(), wsgit.ExecRunner{}, root, Options{Since: "--all", Pickaxe: pickaxe}); err == nil {
				t.Fatal("malformed since accepted")
			}
		})
	}
}

func TestSinceNonMonotonicHistory(t *testing.T) {
	for _, pickaxe := range []string{"", "TOKEN"} {
		t.Run("pickaxe="+pickaxe, func(t *testing.T) {
			root := initRepo(t)
			for i, date := range []string{"2026-12-06", "2026-11-01", "2026-12-08"} {
				commitFixture(t, root, date, map[string]string{"a.txt": strings.Repeat("TOKEN\n", i+1)},
					fmt.Sprintf("change\n\n## AI Context\n- decision %d\n", i))
			}
			res := query(t, root, Options{Since: "2026-12-05", Pickaxe: pickaxe})
			texts := allRecordTexts(res)
			if totalRecords(res) != 2 || !texts["decision 0"] || !texts["decision 2"] || res.Truncated {
				t.Fatalf("lost matching ancestor: %+v", res)
			}
		})
	}
}

func TestSinceHistoricalTicketPaths(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"internal/foo.go": "package foo"},
		"historical\n\n## AI Context\n- linked 260101-feat-foo\n")
	writeFile(t, root, "ai-docs/tickets/ready/260101-feat-foo.md",
		"---\ntitle: foo\n---\n\n## Phases\n\n### Phase 1: Work\n\n### Result (abc1234) - 2026-12-06\n\n- recent outcome\n")
	res := query(t, root, Options{Since: "2026-12-05", Paths: []string{"internal/foo.go"}})
	if !allRecordTexts(res)["recent outcome"] {
		t.Fatalf("historical ticket path lost: %+v", res)
	}
	oldCap := scanCap
	scanCap = 1
	t.Cleanup(func() { scanCap = oldCap })
	commitFixture(t, root, "2026-12-06", map[string]string{"internal/foo.go": "package foo\n// recent"},
		"recent\n\n## AI Context\n- recent change\n")
	res = query(t, root, Options{Since: "2026-12-05", Paths: []string{"internal/foo.go"}, Kinds: []string{"commit"}})
	if res.Truncated || res.ScannedCommits != 1 || !allRecordTexts(res)["recent change"] {
		t.Fatalf("commit-only path query did not push down: %+v", res)
	}
}

func TestSincePreservesRankingCorpus(t *testing.T) {
	for _, tickets := range []bool{false, true} {
		if got := scanSince(Options{Query: "term"}, "2026-12-05", tickets); got != "" {
			t.Fatalf("ranking corpus narrowed: %q", got)
		}
	}
}

func formatStreamCommit(hash, date, subject, body string, paths ...string) string {
	var b strings.Builder
	b.WriteString(recSep)
	b.WriteString(hash)
	b.WriteString(fieldSep)
	b.WriteString("1111111111111111111111111111111111111111") // %P: one parent
	b.WriteString(fieldSep)
	b.WriteString(date)
	b.WriteString(fieldSep)
	b.WriteString("1767225600") // %ct
	b.WriteString(fieldSep)
	b.WriteString(subject)
	b.WriteString(fieldSep)
	b.WriteString(body)
	b.WriteString(bodyEnd)
	for _, p := range paths {
		b.WriteString(p)
		b.WriteByte('\n')
	}
	return b.String()
}

type pipeEarlyStopStreamRunner struct {
	headPayload   string
	tailPayload   string
	consumeErr    error
	tailWriteErr  error
	tailWriteDone chan struct{}
}

func (r *pipeEarlyStopStreamRunner) RunGit(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("unexpected RunGit call on StreamRunner")
}

func (r *pipeEarlyStopStreamRunner) StreamGit(_ context.Context, _ string, consume func(io.Reader) error, _ ...string) error {
	pr, pw := io.Pipe()
	r.tailWriteDone = make(chan struct{})
	go func() {
		defer close(r.tailWriteDone)
		defer pw.Close()
		if _, err := io.WriteString(pw, r.headPayload); err != nil {
			r.tailWriteErr = err
			return
		}
		_, r.tailWriteErr = io.WriteString(pw, r.tailPayload)
	}()
	r.consumeErr = consume(pr)
	_ = pr.Close()
	<-r.tailWriteDone
	if errors.Is(r.consumeErr, wsgit.ErrStopStream) {
		return nil
	}
	return r.consumeErr
}

type plainLogRunner struct {
	out []byte
	err error
}

func (r plainLogRunner) RunGit(context.Context, string, ...string) ([]byte, error) {
	return r.out, r.err
}

type blockingMockRunner struct {
	mu           sync.Mutex
	startedOnce  sync.Once
	started      chan struct{}
	streamCalled bool
	runGitCalled bool
}

func (r *blockingMockRunner) markStarted() {
	if r.started != nil {
		r.startedOnce.Do(func() { close(r.started) })
	}
}

func (r *blockingMockRunner) RunGit(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	r.mu.Lock()
	r.runGitCalled = true
	r.mu.Unlock()
	r.markStarted()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (r *blockingMockRunner) StreamGit(ctx context.Context, _ string, _ func(io.Reader) error, _ ...string) error {
	r.mu.Lock()
	r.streamCalled = true
	r.mu.Unlock()
	r.markStarted()
	<-ctx.Done()
	return ctx.Err()
}

func TestScanCommitsStreamEarlyStop(t *testing.T) {
	oldCap := scanCap
	scanCap = 2
	t.Cleanup(func() { scanCap = oldCap })

	c1 := formatStreamCommit("1111111111111111111111111111111111111111", "2026-01-03", "c1", "## AI Context\n- record one\n", "a.go")
	c2 := formatStreamCommit("2222222222222222222222222222222222222222", "2026-01-02", "c2", "## AI Context\n- record two\n", "b.go")
	c3 := formatStreamCommit("3333333333333333333333333333333333333333", "2026-01-01", "c3", "## AI Context\n- record three\n", "c.go")
	c4 := formatStreamCommit("4444444444444444444444444444444444444444", "2025-12-31", "c4", "## AI Context\n- record four\n", "d.go")

	// Trailing recSep terminates commit 3 inside the initial read without delivering commit 4.
	runner := &pipeEarlyStopStreamRunner{
		headPayload: c1 + c2 + c3 + recSep,
		tailPayload: strings.TrimPrefix(c4, recSep),
	}
	root := t.TempDir()
	res, err := Query(context.Background(), runner, root, Options{Kinds: []string{"commit"}})
	if err != nil {
		t.Fatalf("Query error = %v", err)
	}
	if !errors.Is(runner.consumeErr, wsgit.ErrStopStream) {
		t.Fatalf("consumeErr = %v, want wsgit.ErrStopStream", runner.consumeErr)
	}
	if !errors.Is(runner.tailWriteErr, io.ErrClosedPipe) {
		t.Fatalf("tailWriteErr = %v, want io.ErrClosedPipe (commit 4 must not be read)", runner.tailWriteErr)
	}
	if !res.Truncated || res.ScannedCommits != 2 {
		t.Fatalf("res truncated=%v scanned=%d, want true, 2", res.Truncated, res.ScannedCommits)
	}
	texts := allRecordTexts(res)
	if !texts["record one"] || !texts["record two"] || texts["record three"] || texts["record four"] {
		t.Fatalf("unexpected records: %v", texts)
	}
}

func TestScanSiteChainStreamEarlyStop(t *testing.T) {
	oldCap := siteChainCap
	siteChainCap = 2
	t.Cleanup(func() { siteChainCap = oldCap })

	c1 := formatStreamCommit("1111111111111111111111111111111111111111", "2026-01-03", "c1", "## AI Context\n- site one\n")
	c2 := formatStreamCommit("2222222222222222222222222222222222222222", "2026-01-02", "c2", "## AI Context\n- site two\n")
	c3 := formatStreamCommit("3333333333333333333333333333333333333333", "2026-01-01", "c3", "## AI Context\n- site three\n")
	c4 := formatStreamCommit("4444444444444444444444444444444444444444", "2025-12-31", "c4", "## AI Context\n- site four\n")

	runner := &pipeEarlyStopStreamRunner{
		headPayload: c1 + c2 + c3 + recSep,
		tailPayload: strings.TrimPrefix(c4, recSep),
	}
	res, err := Query(context.Background(), runner, t.TempDir(), Options{Site: "sample.go#L1-L2"})
	if err != nil {
		t.Fatalf("Query error = %v", err)
	}
	if !errors.Is(runner.consumeErr, wsgit.ErrStopStream) {
		t.Fatalf("consumeErr = %v, want wsgit.ErrStopStream", runner.consumeErr)
	}
	if !errors.Is(runner.tailWriteErr, io.ErrClosedPipe) {
		t.Fatalf("tailWriteErr = %v, want io.ErrClosedPipe", runner.tailWriteErr)
	}
	if res.Site == nil || !res.Site.Truncated || res.Site.Changes != 2 {
		t.Fatalf("res.Site = %+v, want Truncated=true Changes=2", res.Site)
	}
	if res.Site.Introduced != nil || res.Site.LastChanged == nil {
		t.Fatalf("truncated site summary endpoints wrong: %+v", res.Site)
	}
	texts := allRecordTexts(res)
	if !texts["site one"] || !texts["site two"] || texts["site three"] {
		t.Fatalf("unexpected site records: %v", texts)
	}
}

func TestLegacyNonStreamRunnerFallback(t *testing.T) {
	oldCap := scanCap
	scanCap = 2
	t.Cleanup(func() { scanCap = oldCap })

	c1 := formatStreamCommit("1111111111111111111111111111111111111111", "2026-01-03", "c1", "## AI Context\n- legacy one\n", "a.go")
	c2 := formatStreamCommit("2222222222222222222222222222222222222222", "2026-01-02", "c2", "## AI Context\n- legacy two\n", "b.go")
	c3 := formatStreamCommit("3333333333333333333333333333333333333333", "2026-01-01", "c3", "## AI Context\n- legacy three\n", "c.go")

	runner := plainLogRunner{out: []byte(c1 + c2 + c3)}
	res, err := Query(context.Background(), runner, t.TempDir(), Options{Kinds: []string{"commit"}})
	if err != nil {
		t.Fatalf("Query error = %v", err)
	}
	if !res.Truncated || res.ScannedCommits != 2 {
		t.Fatalf("res truncated=%v scanned=%d, want true, 2", res.Truncated, res.ScannedCommits)
	}
	texts := allRecordTexts(res)
	if !texts["legacy one"] || !texts["legacy two"] || texts["legacy three"] {
		t.Fatalf("unexpected records: %v", texts)
	}
}

func TestQueryInternalScanTimeout(t *testing.T) {
	oldTimeout := scanTimeout
	scanTimeout = 50 * time.Millisecond
	t.Cleanup(func() { scanTimeout = oldTimeout })

	runner := &blockingMockRunner{}
	_, err := Query(context.Background(), runner, t.TempDir(), Options{})
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "timed out") || !strings.Contains(msg, "since") || !strings.Contains(msg, "paths") {
		t.Fatalf("timeout message missing expected advice: %q", msg)
	}
}

func TestQueryCallerTighterDeadline(t *testing.T) {
	ctx, cancel := wstestutil.ShortTimeoutContext(t, 50*time.Millisecond)
	defer cancel()

	runner := &blockingMockRunner{}
	_, err := Query(ctx, runner, t.TempDir(), Options{})
	if err == nil {
		t.Fatal("expected deadline error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "since") || !strings.Contains(msg, "paths") {
		t.Fatalf("deadline message missing narrowing advice: %q", msg)
	}
	if strings.Contains(msg, "20s") {
		t.Fatalf("caller deadline misreported internal 20s timeout: %q", msg)
	}
}

func TestQueryCallerCanceledNotMisreportedAsTimeout(t *testing.T) {
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	ctx, cancel := context.WithCancel(waitCtx)
	defer cancel()

	runner := &blockingMockRunner{started: make(chan struct{})}
	root := t.TempDir()
	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := Query(ctx, runner, root, Options{})
		errCh <- err
	}()

	wstestutil.WaitSignal(t, "scan started", runner.started)
	cancel()
	wstestutil.WaitSignal(t, "Query return", done)

	err := <-errCh
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Fatalf("canceled query misreported as timeout: %q", err.Error())
	}
}

func TestParseSiteRegexCancellationAndDeadlinePropagation(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		waitCtx, waitCancel := wstestutil.WaitContext(t)
		defer waitCancel()
		ctx, cancel := context.WithCancel(waitCtx)
		defer cancel()

		runner := &blockingMockRunner{started: make(chan struct{})}
		root := t.TempDir()
		errCh := make(chan error, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, err := Query(ctx, runner, root, Options{Site: "sample.go:/func foo/,+1"})
			errCh <- err
		}()

		wstestutil.WaitSignal(t, "parseSiteRegex RunGit started", runner.started)
		cancel()
		wstestutil.WaitSignal(t, "Query return", done)

		err := <-errCh
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if strings.Contains(err.Error(), "not found at HEAD") {
			t.Fatalf("canceled parseSiteRegex masked as not found at HEAD: %q", err.Error())
		}
	})

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := wstestutil.ShortTimeoutContext(t, 50*time.Millisecond)
		defer cancel()

		runner := &blockingMockRunner{}
		_, err := Query(ctx, runner, t.TempDir(), Options{Site: "sample.go:/func foo/,+1"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if strings.Contains(err.Error(), "not found at HEAD") {
			t.Fatalf("deadline parseSiteRegex masked as not found at HEAD: %q", err.Error())
		}
	})
}

func TestQueryExcludesZeroScore(t *testing.T) {
	root := initRepo(t)
	// Older matching record (higher term frequency), middle matching record
	// (lower term frequency), and newest non-matching record (score == 0).
	commitFixture(t, root, "2026-01-01", map[string]string{"a.txt": "1"},
		"older\n\n## AI Context\n- alpha elephant elephant elephant decision for 260201-feat-one\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"b.txt": "2"},
		"middle\n\n## AI Context\n- beta elephant decision for 260202-feat-two\n")
	commitFixture(t, root, "2026-01-03", map[string]string{"c.txt": "3"},
		"newest\n\n## AI Context\n- gamma unrelated whitespace cleanup for 260203-feat-three\n")

	// 1. Query + Order: "time" excludes non-matching newer record and orders
	// matching records newest-first.
	byTime := query(t, root, Options{Query: "elephant", Order: "time", Limit: 10})
	if got := totalRecords(byTime); got != 2 {
		t.Fatalf("order=time: want 2 matching records, got %d: %+v", got, byTime.Threads)
	}
	if len(byTime.Threads) != 2 ||
		byTime.Threads[0].Stem != "260202-feat-two" ||
		byTime.Threads[1].Stem != "260201-feat-one" {
		t.Fatalf("order=time: want [260202-feat-two, 260201-feat-one], got %+v", byTime.Threads)
	}

	// 2. Query + Order: "relevance" excludes score == 0 non-matches even when
	// total matches < Limit.
	byRel := query(t, root, Options{Query: "elephant", Order: "relevance", Limit: 10})
	if got := totalRecords(byRel); got != 2 {
		t.Fatalf("order=relevance: want 2 matching records, got %d: %+v", got, byRel.Threads)
	}
	if len(byRel.Threads) != 2 ||
		byRel.Threads[0].Stem != "260201-feat-one" ||
		byRel.Threads[1].Stem != "260202-feat-two" {
		t.Fatalf("order=relevance: want [260201-feat-one, 260202-feat-two], got %+v", byRel.Threads)
	}

	// 3. Non-empty Query with zero matching records (and untokenizable
	// non-blank Query) returns empty threads/records.
	for _, q := range []string{"nonexistentterm", "x", "---"} {
		for _, order := range []string{"", "time", "relevance"} {
			empty := query(t, root, Options{Query: q, Order: order, Limit: 10})
			if len(empty.Threads) != 0 || totalRecords(empty) != 0 {
				t.Fatalf("query=%q order=%q: want empty threads/records, got %+v", q, order, empty.Threads)
			}
		}
	}
}

func TestParseCommitStreamReaderBoundariesAndParity(t *testing.T) {
	t.Run("oversized body past 64KiB scanner boundary", func(t *testing.T) {
		largeBody := "## AI Context\n- " + strings.Repeat("x", 96<<10) + "\n"
		smallBody := "## AI Context\n- second small decision\n"
		raw := formatStreamCommit("aaaa1111", "2026-01-01", "large commit", largeBody, "a/large.go", "b/small.go") +
			formatStreamCommit("bbbb2222", "2026-01-02", "second commit", smallBody, "c/second.go")

		got, truncated, err := parseCommitStreamReader(strings.NewReader(raw), 0)
		if err != nil {
			t.Fatalf("parseCommitStreamReader err = %v, want nil", err)
		}
		if truncated {
			t.Fatalf("truncated = true, want false")
		}
		want := []rawCommit{
			{
				hash:          "aaaa1111",
				date:          "2026-01-01",
				committerUnix: 1767225600,
				parentCount:   1,
				subject:       "large commit",
				body:          largeBody,
				paths:         []string{"a/large.go", "b/small.go"},
			},
			{
				hash:          "bbbb2222",
				date:          "2026-01-02",
				committerUnix: 1767225600,
				parentCount:   1,
				subject:       "second commit",
				body:          smallBody,
				paths:         []string{"c/second.go"},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		if batch := parseCommitStream([]byte(raw)); !reflect.DeepEqual(got, batch) {
			t.Fatalf("stream vs batch mismatch: stream=%+v batch=%+v", got, batch)
		}
	})

	t.Run("malformed chunks skipped and uncounted against cap", func(t *testing.T) {
		v1 := formatStreamCommit("1111aaaa", "2026-01-01", "valid one", "## AI Context\n- one\n", "one.go")
		v2 := formatStreamCommit("2222bbbb", "2026-01-02", "valid two", "## AI Context\n- two\n", "two.go")
		v3 := formatStreamCommit("3333cccc", "2026-01-03", "valid three", "## AI Context\n- three\n", "three.go")

		leadingBlank := recSep + "   \n\t\n"
		tooFewFields := recSep + "deadbeef" + fieldSep + "1111111111111111111111111111111111111111" + fieldSep + "2026-01-01" + fieldSep + "1767225600" + fieldSep + "missing-body" + bodyEnd + "ignored.go\n"
		interleavedBlank := recSep + "\n  \n"
		emptyHash := formatStreamCommit("   ", "2026-01-02", "empty-hash", "## AI Context\n- skip\n", "skip.go")

		rawTwo := leadingBlank + v1 + tooFewFields + interleavedBlank + emptyHash + v2 + recSep + "  "
		wantTwo := parseCommitStream([]byte(rawTwo))
		if len(wantTwo) != 2 || wantTwo[0].hash != "1111aaaa" || wantTwo[1].hash != "2222bbbb" {
			t.Fatalf("parseCommitStream unexpected result: %+v", wantTwo)
		}

		gotUnbounded, trunc0, err0 := parseCommitStreamReader(strings.NewReader(rawTwo), 0)
		if err0 != nil || trunc0 {
			t.Fatalf("cap=0: truncated=%v err=%v, want false/nil", trunc0, err0)
		}
		if !reflect.DeepEqual(gotUnbounded, wantTwo) {
			t.Fatalf("cap=0 mismatch: got=%+v want=%+v", gotUnbounded, wantTwo)
		}

		gotCapped, trunc2, err2 := parseCommitStreamReader(strings.NewReader(rawTwo), 2)
		if err2 != nil || trunc2 {
			t.Fatalf("cap=2 with 2 valid: truncated=%v err=%v, want false/nil", trunc2, err2)
		}
		if !reflect.DeepEqual(gotCapped, wantTwo) {
			t.Fatalf("cap=2 with 2 valid mismatch: got=%+v want=%+v", gotCapped, wantTwo)
		}

		rawThree := rawTwo + v3
		gotStopped, trunc3, err3 := parseCommitStreamReader(strings.NewReader(rawThree), 2)
		if !errors.Is(err3, wsgit.ErrStopStream) || !trunc3 {
			t.Fatalf("cap=2 with 3 valid: truncated=%v err=%v, want true/ErrStopStream", trunc3, err3)
		}
		if !reflect.DeepEqual(gotStopped, wantTwo) {
			t.Fatalf("cap=2 with 3 valid mismatch: got=%+v want=%+v", gotStopped, wantTwo)
		}
	})

	t.Run("EOF parity with and without trailing recSep and empty input", func(t *testing.T) {
		c1 := formatStreamCommit("aaaa0001", "2026-01-01", "first", "## AI Context\n- first\n", "f1.go")
		c2 := formatStreamCommit("bbbb0002", "2026-01-02", "second", "## AI Context\n- second\n")

		normalize := func(s []rawCommit) []rawCommit {
			if s == nil {
				return []rawCommit{}
			}
			return s
		}

		for _, tc := range []struct {
			name string
			raw  string
		}{
			{name: "empty", raw: ""},
			{name: "without trailing recSep", raw: c1 + c2},
			{name: "with trailing recSep", raw: c1 + c2 + recSep},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, truncated, err := parseCommitStreamReader(strings.NewReader(tc.raw), 0)
				if err != nil {
					t.Fatalf("parseCommitStreamReader err = %v, want nil", err)
				}
				if truncated {
					t.Fatalf("truncated = true, want false")
				}
				want := parseCommitStream([]byte(tc.raw))
				if !reflect.DeepEqual(normalize(got), normalize(want)) {
					t.Fatalf("stream vs batch mismatch: stream=%+v batch=%+v", got, want)
				}
			})
		}
	})
}
