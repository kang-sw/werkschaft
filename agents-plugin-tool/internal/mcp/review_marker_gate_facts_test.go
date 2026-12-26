package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsreview"
)

// gateFactsEnv is a self-contained review.marker fixture: a fresh repo on
// "main" with one root commit, its own server, and a logged-in session key.
type gateFactsEnv struct {
	t    *testing.T
	s    *Server
	key  string
	root string
}

func newGateFactsEnv(t *testing.T) *gateFactsEnv {
	t.Helper()
	root := t.TempDir()
	reviewNudgeTestRepo(t, root)
	s := reviewNudgeServer(t, root)
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	return &gateFactsEnv{t: t, s: s, key: key, root: root}
}

func (e *gateFactsEnv) head() string {
	e.t.Helper()
	return strings.TrimSpace(string(runGitOutput(e.t, e.root, "rev-parse", "HEAD")))
}

func (e *gateFactsEnv) revCount(spec string) int {
	e.t.Helper()
	n, err := strconv.Atoi(strings.TrimSpace(string(runGitOutput(e.t, e.root, "rev-list", "--count", spec))))
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *gateFactsEnv) appendEntry(entry wsreview.Entry) {
	e.t.Helper()
	if err := wsreview.Append(e.root, entry); err != nil {
		e.t.Fatalf("append %+v: %v", entry, err)
	}
}

// call runs review.marker and returns its text and error flag.
func (e *gateFactsEnv) call(args map[string]any) (string, bool) {
	e.t.Helper()
	full := map[string]any{"session_key": e.key}
	for k, v := range args {
		full[k] = v
	}
	out := callToolOnce(e.t, e.s, 2, "review.marker", full)
	return toolText(e.t, out), toolIsError(e.t, out)
}

// markerJSON runs review.marker(format: json) and decodes both the struct
// and the raw key set.
func (e *gateFactsEnv) markerJSON(args map[string]any) (reviewMarkerJSON, map[string]json.RawMessage) {
	e.t.Helper()
	full := map[string]any{"format": "json"}
	for k, v := range args {
		full[k] = v
	}
	text, failed := e.call(full)
	if failed {
		e.t.Fatalf("review.marker(%v) failed: %s", args, text)
	}
	var v reviewMarkerJSON
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		e.t.Fatalf("decode %s: %v", text, err)
	}
	if err := json.Unmarshal([]byte(text), &keys); err != nil {
		e.t.Fatal(err)
	}
	return v, keys
}

func gateFactsCount(t *testing.T, v reviewMarkerJSON) int {
	t.Helper()
	if v.UnreviewedCount == nil {
		t.Fatalf("unreviewed_count missing with candidate: %+v", v)
	}
	return *v.UnreviewedCount
}

func gateFactsLines(text string) []string {
	var out []string
	for _, ln := range strings.Split(text, "\n") {
		if strings.HasPrefix(ln, "gate facts:") {
			out = append(out, ln)
		}
	}
	return out
}

func gateFactsLine(candidate string, count int, cut string) string {
	if cut == "" {
		cut = "none"
	}
	return fmt.Sprintf("gate facts: candidate %s, unreviewed_count %d, eligible_cut %s", candidate, count, cut)
}

func TestServeStdioReviewMarkerGateFactsEmptyLedgerCountsAllHistory(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	reviewNudgeTestCommit(t, e.root, "gf-empty")
	cand := e.head()
	want := e.revCount(cand)
	if want < 2 {
		t.Fatalf("fixture history too short: %d", want)
	}

	v, keys := e.markerJSON(map[string]any{"candidate": "HEAD"})
	if v.Found || v.Candidate != cand || gateFactsCount(t, v) != want {
		t.Fatalf("empty ledger facts = %+v, want candidate %s count %d", v, cand, want)
	}
	if _, ok := keys["eligible_cut"]; ok {
		t.Fatalf("empty ledger must omit eligible_cut: %v", reviewMarkerKeys(keys))
	}
}

func TestServeStdioReviewMarkerGateFactsBootstrapSeedNeverEligible(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	seed := e.head()

	// resolve candidate -> bootstrap -> fold -> facts in one call.
	v, keys := e.markerJSON(map[string]any{"candidate": seed, "bootstrap": true})
	if !v.Found || v.Verdict != wsreview.VerdictBootstrap || v.Head != seed || v.Candidate != seed || gateFactsCount(t, v) != 0 {
		t.Fatalf("just-bootstrapped facts = %+v", v)
	}
	if _, ok := keys["eligible_cut"]; ok {
		t.Fatalf("bootstrap seed must not yield eligible_cut: %v", reviewMarkerKeys(keys))
	}

	reviewNudgeTestCommit(t, e.root, "gf-seed-1")
	cand := reviewNudgeTestCommit(t, e.root, "gf-seed-2")
	v, keys = e.markerJSON(map[string]any{"candidate": cand})
	if v.Verdict != wsreview.VerdictBootstrap || gateFactsCount(t, v) != 2 || gateFactsCount(t, v) != e.revCount(seed+".."+cand) {
		t.Fatalf("bootstrap facts after commits = %+v", v)
	}
	if _, ok := keys["eligible_cut"]; ok {
		t.Fatalf("bootstrap seed must not yield eligible_cut: %v", reviewMarkerKeys(keys))
	}
}

func TestServeStdioReviewMarkerGateFactsTrailingBlockKeepsPrefixCut(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	base := e.head()
	passHead := reviewNudgeTestCommit(t, e.root, "gf-pass")
	e.appendEntry(wsreview.Entry{Base: base, Head: passHead, Verdict: wsreview.VerdictPass})
	blockHead := reviewNudgeTestCommit(t, e.root, "gf-block")
	e.appendEntry(wsreview.Entry{Base: passHead, Head: blockHead, Verdict: wsreview.VerdictBlock, Ref: "260901-bug-example"})

	v, _ := e.markerJSON(map[string]any{"candidate": blockHead})
	if v.Head != passHead || v.EligibleCut != passHead || v.Candidate != blockHead {
		t.Fatalf("trailing block facts = %+v, want cut %s", v, passHead)
	}
	if got := gateFactsCount(t, v); got != e.revCount(passHead+".."+blockHead) || got != 1 {
		t.Fatalf("unreviewed_count = %d", got)
	}
}

func TestServeStdioReviewMarkerGateFactsZeroCommitFrontier(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	base := e.head()
	head := reviewNudgeTestCommit(t, e.root, "gf-zero")
	e.appendEntry(wsreview.Entry{Base: base, Head: head, Verdict: wsreview.VerdictConcern, Ref: "note"})

	v, keys := e.markerJSON(map[string]any{"candidate": head})
	raw, ok := keys["unreviewed_count"]
	if !ok || string(raw) != "0" {
		t.Fatalf("unreviewed_count key = %q (present=%v), want literal 0", raw, ok)
	}
	if v.EligibleCut != head || v.Candidate != head {
		t.Fatalf("zero-commit facts = %+v, want cut %s", v, head)
	}
}

func TestServeStdioReviewMarkerGateFactsPendingFixWitnessNoCut(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	base := e.head()
	b := reviewNudgeTestCommit(t, e.root, "gf-fix-b")
	d := reviewNudgeTestCommit(t, e.root, "gf-fix-d")
	e.appendEntry(wsreview.Entry{Base: base, Head: b, Verdict: wsreview.VerdictPass, Ref: "fix:" + d})

	v, keys := e.markerJSON(map[string]any{"candidate": d})
	if !v.Found || v.Head != b || !slices.Equal(v.PendingFixHeads, []string{d}) {
		t.Fatalf("fixture did not produce a pending fix witness: %+v", v)
	}
	if _, ok := keys["eligible_cut"]; ok {
		t.Fatalf("pending fix witness must omit eligible_cut: %v", reviewMarkerKeys(keys))
	}
	if got := gateFactsCount(t, v); got != e.revCount(b+".."+d) {
		t.Fatalf("unreviewed_count = %d", got)
	}
}

func TestServeStdioReviewMarkerGateFactsReportedWithOpenClaims(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	base := e.head()
	b := reviewNudgeTestCommit(t, e.root, "gf-claim-b")
	c := reviewNudgeTestCommit(t, e.root, "gf-claim-c")
	e.appendEntry(wsreview.Entry{Base: base, Head: b, Verdict: wsreview.VerdictPass})
	e.appendEntry(wsreview.Entry{Base: b, Head: c, Verdict: wsreview.VerdictClaimed})

	v, keys := e.markerJSON(map[string]any{"candidate": c})
	if len(v.OpenClaims) == 0 {
		t.Fatalf("fixture did not produce open claims: %+v", v)
	}
	for _, k := range []string{"candidate", "unreviewed_count", "open_claims"} {
		if _, ok := keys[k]; !ok {
			t.Fatalf("open claims must not suppress %s: %v", k, reviewMarkerKeys(keys))
		}
	}
	if v.Candidate != c || gateFactsCount(t, v) != e.revCount(b+".."+c) || v.EligibleCut != b {
		t.Fatalf("facts with open claims = %+v, want eligible_cut at the pass frontier %s", v, b)
	}
}

func TestServeStdioReviewMarkerGateFactsNonAncestorFrontierNoCut(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	base := e.head()
	head := reviewNudgeTestCommit(t, e.root, "gf-main-head")
	e.appendEntry(wsreview.Entry{Base: base, Head: head, Verdict: wsreview.VerdictPass})
	runGit(t, e.root, "checkout", "-b", "gf-side", base)
	side := reviewNudgeTestCommit(t, e.root, "gf-side-1")
	runGit(t, e.root, "checkout", "main")

	v, keys := e.markerJSON(map[string]any{"candidate": side})
	if _, ok := keys["eligible_cut"]; ok {
		t.Fatalf("non-ancestor frontier must omit eligible_cut: %+v", v)
	}
	if got := gateFactsCount(t, v); got != e.revCount(head+".."+side) || got != 1 {
		t.Fatalf("unreviewed_count = %d, want head..candidate", got)
	}
}

func TestServeStdioReviewMarkerGateFactsUnresolvableCandidateFailsBeforeBootstrap(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	for _, cand := range []string{"gf-no-such-rev", "--all", "-h"} {
		for _, format := range []string{"", "json"} {
			args := map[string]any{"candidate": cand, "bootstrap": true}
			if format != "" {
				args["format"] = format
			}
			text, failed := e.call(args)
			if !failed || !strings.Contains(text, strconv.Quote(cand)) {
				t.Fatalf("candidate %q format %q: isError=%v text=%q, want visible error naming it", cand, format, failed, text)
			}
			if _, err := os.Stat(wsreview.LedgerPath(e.root)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("candidate %q: ledger created or unreadable (%v); candidate must resolve before bootstrap", cand, err)
			}
		}
	}
	// A present non-string candidate is a visible error, never the legacy shape.
	for _, cand := range []any{123, true} {
		text, failed := e.call(map[string]any{"candidate": cand, "bootstrap": true, "format": "json"})
		if !failed || !strings.Contains(text, "candidate") {
			t.Fatalf("non-string candidate %v: isError=%v text=%q, want visible error", cand, failed, text)
		}
		if _, err := os.Stat(wsreview.LedgerPath(e.root)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("non-string candidate %v: ledger created (%v)", cand, err)
		}
	}
}

// Next to the unresolvable-candidate case: a resolvable candidate does not
// bypass the fail-closed fold error, and no facts surface.
func TestServeStdioReviewMarkerGateFactsFoldErrorFailsClosed(t *testing.T) {
	t.Parallel()

	f := newReviewClaimFixture(t)
	outOfOrder := fmt.Sprintf("%s..%s: bootstrap\n%s..%s: claimed\n%s..%s: pass\n", f.b, f.b, f.b, f.c, f.c, f.d)
	if err := os.MkdirAll(filepath.Dir(wsreview.LedgerPath(f.root)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wsreview.LedgerPath(f.root), []byte(outOfOrder), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, f.root, "symbolic-ref", "HEAD", "refs/heads/unborn")
	for _, format := range []string{"", "json"} {
		args := map[string]any{"session_key": f.key, "candidate": f.d}
		if format != "" {
			args["format"] = format
		}
		out := callToolOnce(t, f.s, 3, "review.marker", args)
		text := toolText(t, out)
		if !toolIsError(t, out) || !strings.Contains(text, "review ledger fold failed at HEAD:") || len(gateFactsLines(text)) != 0 || strings.Contains(text, "unreviewed_count") {
			t.Fatalf("format %q: isError=%v text=%q, want fail-closed fold error without facts", format, toolIsError(t, out), text)
		}
	}
}

func TestServeStdioReviewMarkerGateFactsNoCandidateKeepsLegacyShape(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	base := e.head()
	head := reviewNudgeTestCommit(t, e.root, "gf-legacy")
	e.appendEntry(wsreview.Entry{Base: base, Head: head, Verdict: wsreview.VerdictPass})

	legacyJSON, failed := e.call(map[string]any{"format": "json"})
	if failed {
		t.Fatal(legacyJSON)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(legacyJSON), &keys); err != nil {
		t.Fatal(err)
	}
	if got := reviewMarkerKeys(keys); !slices.Equal(got, []string{"base", "found", "head", "verdict"}) {
		t.Fatalf("legacy keys = %v", got)
	}
	blankJSON, _ := e.call(map[string]any{"format": "json", "candidate": "  "})
	if blankJSON != legacyJSON {
		t.Fatalf("blank candidate changed JSON:\n%s\nvs\n%s", blankJSON, legacyJSON)
	}
	legacyText, _ := e.call(nil)
	blankText, _ := e.call(map[string]any{"candidate": ""})
	if blankText != legacyText || len(gateFactsLines(legacyText)) != 0 {
		t.Fatalf("blank candidate changed text: %q vs %q", blankText, legacyText)
	}
}

func TestServeStdioReviewMarkerGateFactsTextModeOneLine(t *testing.T) {
	t.Parallel()

	e := newGateFactsEnv(t)
	seed := e.head()

	// found:false "no entry yet" branch.
	text, failed := e.call(map[string]any{"candidate": seed})
	if lines := gateFactsLines(text); failed || !slices.Equal(lines, []string{gateFactsLine(seed, e.revCount(seed), "")}) {
		t.Fatalf("no-entry text = %q", text)
	}
	// Bootstrapped branch.
	text, failed = e.call(map[string]any{"candidate": seed, "bootstrap": true})
	if lines := gateFactsLines(text); failed || !slices.Equal(lines, []string{gateFactsLine(seed, 0, "")}) {
		t.Fatalf("bootstrap text = %q", text)
	}
	// Normal branch with a clearing frontier.
	head := reviewNudgeTestCommit(t, e.root, "gf-text-head")
	e.appendEntry(wsreview.Entry{Base: seed, Head: head, Verdict: wsreview.VerdictPass})
	cand := reviewNudgeTestCommit(t, e.root, "gf-text-cand")
	text, failed = e.call(map[string]any{"candidate": cand})
	if lines := gateFactsLines(text); failed || !slices.Equal(lines, []string{gateFactsLine(cand, 1, head)}) {
		t.Fatalf("normal text = %q", text)
	}
}
