package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsreview"
)

func TestReviewStampOrdering(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"first", "contiguous", "prefix-retry", "block-accept", "release", "debt-reset", "rewritten-bootstrap", "duplicate-old", "duplicate-prefix-pair", "superseded", "same-head", "gap", "diverged", "off-track", "regressing-bootstrap", "missing-head", "missing-base", "missing-frontier", "shape-only", "marker-bootstrap"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := reviewStampTestRepo(t, "develop")
			commit := func(label string) string {
				runGit(t, root, "commit", "--allow-empty", "-m", label)
				return strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			}
			a := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			b, c, d := commit("b"), commit("c"), commit("d")
			runGit(t, root, "checkout", "-b", "side", a)
			side := commit("side")
			runGit(t, root, "checkout", "develop")
			s, key := reviewStampTestServer(t, root)
			defer s.Close()
			stamp := func(base, head, verdict, ref string) string {
				return callToolWithKey(t, s, 1, key, "review.stamp", map[string]any{"base": base, "head": head, "verdict": verdict, "ref": ref})
			}
			accept := func(base, head, verdict, ref string) {
				t.Helper()
				if out := stamp(base, head, verdict, ref); !strings.Contains(out, "stamped review ledger:") {
					t.Fatalf("stamp: %s", out)
				}
			}
			bytes := func() string {
				raw, err := os.ReadFile(wsreview.LedgerPath(root))
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				return string(raw)
			}
			unchanged := func(base, head, verdict, ref, want string) {
				t.Helper()
				before := bytes()
				out := stamp(base, head, verdict, ref)
				if !strings.Contains(out, want) {
					t.Fatalf("want %q: %s", want, out)
				}
				if strings.Contains(want, "refused") {
					hints := map[string]string{
						"superseded":                    "The frontier already covers this head; drop this stamp.",
						"off-track":                     "Stamp from the review-track checkout whose HEAD contains this head.",
						"gap":                           "Re-run the sweep from the current frontier (review.marker shows it).",
						"diverged":                      "Re-run the sweep from the current frontier (review.marker shows it).",
						"frontier-regressing bootstrap": "Bootstrap at or after the frontier head.",
						"unresolvable object":           "Make the object and ledger locally readable, then retry, or re-run the sweep from the current frontier (review.marker shows it).",
					}
					hint := hints[strings.TrimPrefix(want, "review.stamp refused: ")]
					if hint == "" {
						t.Fatalf("missing hint for %q", want)
					}
					for _, recovery := range []string{hint, "Otherwise, only on the user's approval, record a debt-reset bootstrap: review.stamp(base: <frontier head>, head: <track tip>, verdict: \"bootstrap\", ref: \"debt-reset\").", "nothing written"} {
						if !strings.Contains(out, recovery) {
							t.Fatalf("missing recovery %q: %s", recovery, out)
						}
					}
				}
				if bytes() != before {
					t.Fatal("stamp changed ledger bytes")
				}
			}
			if name == "first" {
				accept(a, b, "pass", "")
				return
			}
			if name == "marker-bootstrap" {
				out := callToolWithKey(t, s, 1, key, "review.marker", map[string]any{"bootstrap": true})
				if !strings.Contains(out, "bootstrapped review ledger baseline") {
					t.Fatal(out)
				}
				return
			}
			if name == "shape-only" {
				accept("abcdef0", "abcdef1", "block", "ticket")
				accept("abcdef0", "abcdef1", "routed", "ticket")
				if _, found, err := wsreview.Frontier(root); err != nil || found {
					t.Fatalf("frontier found=%v err=%v", found, err)
				}
				return
			}
			if name == "rewritten-bootstrap" || name == "diverged" {
				if err := wsreview.Append(root, wsreview.Entry{Base: a, Head: side, Verdict: "pass"}); err != nil {
					t.Fatal(err)
				}
				if name == "rewritten-bootstrap" {
					accept(side, d, "bootstrap", "debt-reset")
				} else {
					unchanged(a, d, "pass", "", "review.stamp refused: diverged")
				}
				return
			}
			if name == "missing-frontier" {
				if err := wsreview.Append(root, wsreview.Entry{Base: a, Head: strings.Repeat("f", 40), Verdict: "pass"}); err != nil {
					t.Fatal(err)
				}
				unchanged(a, d, "pass", "", "review.stamp refused: unresolvable object")
				return
			}
			accept(a, b, "pass", "")
			switch name {
			case "contiguous":
				accept(b, c, "concern", "")
			case "prefix-retry", "duplicate-prefix-pair":
				accept(a, c, "pass", "")
				accept(a, d, "block", "ticket")
				if name == "prefix-retry" {
					accept(a, d, "pass", "")
				} else {
					unchanged(a, c, "pass", "", "review ledger already records")
					unchanged(a, d, "block", "ticket", "review ledger already records")
				}
			case "block-accept":
				accept(a, d, "block", "ticket")
				accept(a, d, "pass", "")
			case "release":
				accept(b, d, "pass", "")
			case "debt-reset":
				accept(b, d, "bootstrap", "debt-reset")
			case "duplicate-old":
				accept(b, c, "pass", "")
				unchanged(a, b, "pass", "", "review ledger already records")
			case "superseded":
				unchanged(a, a, "pass", "", "review.stamp refused: superseded")
			case "same-head":
				unchanged(b, b, "pass", "", "review.stamp refused: superseded")
			case "gap":
				unchanged(c, d, "pass", "", "review.stamp refused: gap")
			case "off-track":
				unchanged(a, side, "pass", "", "review.stamp refused: off-track")
			case "regressing-bootstrap":
				unchanged(a, a, "bootstrap", "debt-reset", "review.stamp refused: frontier-regressing bootstrap")
			case "missing-head":
				unchanged(a, strings.Repeat("f", 40), "pass", "", "review.stamp refused: unresolvable object")
			case "missing-base":
				unchanged(strings.Repeat("f", 40), d, "pass", "", "review.stamp refused: unresolvable object")
			}
		})
	}
}
