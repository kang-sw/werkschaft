package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsreview"
)

// reviewClaimFixture is a review track a..b..c..d with a dispatcher bound to
// it; d is the commit later named as a fix witness.
type reviewClaimFixture struct {
	t          *testing.T
	s          *Server
	key, root  string
	a, b, c, d string
}

func newReviewClaimFixture(t *testing.T) *reviewClaimFixture {
	t.Helper()
	root := reviewStampTestRepo(t, "develop")
	commit := func(label string) string {
		runGit(t, root, "commit", "--allow-empty", "-m", label)
		return strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	}
	a := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	b, c, d := commit("b"), commit("c"), commit("d")
	s, key := reviewStampTestServer(t, root)
	t.Cleanup(s.Close)
	return &reviewClaimFixture{t: t, s: s, key: key, root: root, a: a, b: b, c: c, d: d}
}

func (f *reviewClaimFixture) ledger() string {
	f.t.Helper()
	raw, err := os.ReadFile(wsreview.LedgerPath(f.root))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return string(raw)
}

// stamp returns the tool text and error flag.
func (f *reviewClaimFixture) stamp(base, head, verdict, ref string) (string, bool) {
	f.t.Helper()
	out := callToolOnce(f.t, f.s, 1, "review.stamp", map[string]any{"session_key": f.key, "base": base, "head": head, "verdict": verdict, "ref": ref})
	return toolText(f.t, out), toolIsError(f.t, out)
}

func (f *reviewClaimFixture) accept(base, head, verdict, ref string) {
	f.t.Helper()
	if text, failed := f.stamp(base, head, verdict, ref); failed || !strings.Contains(text, "stamped review ledger:") {
		f.t.Fatalf("stamp %s..%s %s %s: %s", base, head, verdict, ref, text)
	}
}

func (f *reviewClaimFixture) marker(format string) string {
	f.t.Helper()
	args := map[string]any{"session_key": f.key}
	if format != "" {
		args["format"] = format
	}
	out := callToolOnce(f.t, f.s, 2, "review.marker", args)
	if toolIsError(f.t, out) {
		f.t.Fatal(out)
	}
	return toolText(f.t, out)
}

func (f *reviewClaimFixture) markerJSON() (reviewMarkerJSON, map[string]json.RawMessage) {
	f.t.Helper()
	text := f.marker("json")
	var v reviewMarkerJSON
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		f.t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(text), &keys); err != nil {
		f.t.Fatal(err)
	}
	return v, keys
}

func reviewMarkerKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestReviewStampClaimedIdempotentAndDisjoint(t *testing.T) {
	t.Parallel()

	f := newReviewClaimFixture(t)
	f.accept(f.a, f.b, "claimed", "")
	before := f.ledger()
	if text, failed := f.stamp(f.a, f.b, "claimed", ""); failed || !strings.Contains(text, "already records") || !strings.Contains(text, "nothing written") {
		t.Fatalf("exact re-claim: failed=%v %s", failed, text)
	}
	if f.ledger() != before {
		t.Fatal("exact re-claim rewrote the ledger")
	}
	f.accept(f.b, f.c, "claimed", "")
	m, _ := f.markerJSON()
	want := []reviewClaimJSON{{Base: f.a, Head: f.b}, {Base: f.b, Head: f.c}}
	if m.Found || m.ClaimedHead != f.c || !slices.Equal(m.OpenClaims, want) || len(m.PendingFixHeads) != 0 {
		t.Fatalf("marker=%+v", m)
	}
}

// An out-of-order pass over the later claim does not move the frontier; the
// prefix pass closed by a fix witness then folds both slices, and the frontier
// head stays a non-standalone cut until the fix commit is contained.
func TestReviewStampOutOfOrderPassThenFixWitness(t *testing.T) {
	t.Parallel()

	f := newReviewClaimFixture(t)
	f.accept(f.a, f.b, "claimed", "")
	f.accept(f.b, f.c, "claimed", "")
	f.accept(f.b, f.c, "pass", "")
	m, _ := f.markerJSON()
	if m.Found || m.Head != "" || m.ClaimedHead != f.c || !slices.Equal(m.OpenClaims, []reviewClaimJSON{{Base: f.a, Head: f.b}}) {
		t.Fatalf("out-of-order marker=%+v", m)
	}
	text := f.marker("")
	if !strings.HasPrefix(text, "review ledger has no entry yet;") || !strings.Contains(text, "open claims: "+f.a+".."+f.b+" ") || strings.Contains(text, "pending fix witnesses") {
		t.Fatalf("out-of-order text: %s", text)
	}

	f.accept(f.a, f.b, "pass", "fix:"+f.d)
	m, keys := f.markerJSON()
	if !m.Found || m.Base != f.b || m.Head != f.c || m.Verdict != "pass" || m.ClaimedHead != "" || len(m.OpenClaims) != 0 || !slices.Equal(m.PendingFixHeads, []string{f.d}) {
		t.Fatalf("folded marker=%+v", m)
	}
	if got := reviewMarkerKeys(keys); !slices.Equal(got, []string{"base", "found", "head", "pending_fix_heads", "verdict"}) {
		t.Fatalf("folded marker keys=%v", got)
	}
	text = f.marker("")
	if !strings.HasPrefix(text, "review ledger latest entry: "+f.b+".."+f.c+": pass\n") || strings.Contains(text, "open claims") || !strings.Contains(text, "pending fix witnesses: "+f.d+" (") {
		t.Fatalf("folded text: %s", text)
	}
}

func TestReviewStampRejectsPathAndMalformedFixRefs(t *testing.T) {
	t.Parallel()

	f := newReviewClaimFixture(t)
	f.accept(f.a, f.b, "pass", "")
	for _, tc := range []struct{ verdict, ref string }{
		{"pass", `C:\Users\x\f.md`},
		{"pass", "/Users/x/f.md"},
		{"concern", "fix:abc"},
		{"pass", "fix:" + strings.ToUpper(f.c)},
		{"claimed", "fix:" + f.c},
	} {
		before := f.ledger()
		text, failed := f.stamp(f.b, f.c, tc.verdict, tc.ref)
		if !failed || strings.Contains(text, "stamped review ledger") {
			t.Fatalf("%s %q accepted: %s", tc.verdict, tc.ref, text)
		}
		if f.ledger() != before {
			t.Fatalf("%s %q wrote the ledger", tc.verdict, tc.ref)
		}
	}
}

// A claim-free ledger keeps review.marker's legacy JSON keys and text.
func TestReviewMarkerClaimFreeUnchanged(t *testing.T) {
	t.Parallel()

	f := newReviewClaimFixture(t)
	f.accept(f.a, f.b, "pass", "")
	f.accept(f.b, f.c, "concern", "note")
	m, keys := f.markerJSON()
	if got := reviewMarkerKeys(keys); !slices.Equal(got, []string{"base", "found", "head", "ref", "verdict"}) {
		t.Fatalf("claim-free keys=%v", got)
	}
	if !reflect.DeepEqual(m, reviewMarkerJSON{Base: f.b, Head: f.c, Verdict: "concern", Ref: "note", Found: true}) {
		t.Fatalf("claim-free marker=%+v", m)
	}
	if text := f.marker(""); text != "review ledger latest entry: "+f.b+".."+f.c+": concern -> note\n" {
		t.Fatalf("claim-free text: %q", text)
	}
}

func TestReviewMarkerFailsClosedOnFoldErrorAndKeepsClaimFreeWorking(t *testing.T) {
	t.Parallel()

	f := newReviewClaimFixture(t)
	f.accept(f.a, f.b, "pass", "")

	// Break HEAD resolution without removing refs/heads/develop: claim-free
	// ledgers skip Git in ResolveLedgerState and still report normally, whereas
	// claimed/out-of-order ledgers require folding at HEAD and must fail closed.
	runGit(t, f.root, "symbolic-ref", "HEAD", "refs/heads/unborn")

	if text := f.marker(""); !strings.HasPrefix(text, "review ledger latest entry: "+f.a+".."+f.b+": pass\n") {
		t.Fatalf("claim-free text under broken HEAD: %q", text)
	}
	m, _ := f.markerJSON()
	if !m.Found || m.Base != f.a || m.Head != f.b || m.Verdict != "pass" {
		t.Fatalf("claim-free json under broken HEAD: %+v", m)
	}

	outOfOrder := fmt.Sprintf("%s..%s: bootstrap\n%s..%s: claimed\n%s..%s: pass\n", f.b, f.b, f.b, f.c, f.c, f.d)
	if err := os.WriteFile(wsreview.LedgerPath(f.root), []byte(outOfOrder), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{
		{"session_key": f.key},
		{"session_key": f.key, "format": "json"},
	} {
		out := callToolOnce(f.t, f.s, 3, "review.marker", args)
		text := toolText(f.t, out)
		if !toolIsError(f.t, out) || !strings.Contains(text, "review ledger fold failed at HEAD:") || !strings.Contains(text, "frontier, open claims, and pending fix witnesses are unknown") {
			f.t.Fatalf("review.marker(%v) = %q (isError=%v), want fail-closed fold error", args, text, toolIsError(f.t, out))
		}
	}

	// Direct readReviewLedgerState seam also verifies oracle errors return the conservative prefix seed.
	sentinel := errors.New("ancestry boom")
	runner := wsgitRunnerFunc(func(ctx context.Context, root string, args ...string) ([]byte, error) {
		if len(args) > 0 && (args[0] == "rev-list" || args[0] == "merge-base") {
			return nil, sentinel
		}
		return wsgit.ExecRunner{}.RunGit(ctx, root, args...)
	})
	state, foldErr, readErr := readReviewLedgerState(context.Background(), runner, f.root, "refs/heads/develop")
	if readErr != nil || !errors.Is(foldErr, sentinel) {
		t.Fatalf("readReviewLedgerState foldErr=%v readErr=%v", foldErr, readErr)
	}
	if !state.Found || state.EffectiveFrontier.Head != f.b || state.ClaimedHead != f.b || len(state.OpenClaims) != 0 {
		t.Fatalf("fallback state = %+v, want conservative prefix %s", state, f.b)
	}
}

type wsgitRunnerFunc func(ctx context.Context, root string, args ...string) ([]byte, error)

func (fn wsgitRunnerFunc) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	return fn(ctx, root, args...)
}
