package wsreview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func TestIsAncestorLocal(t *testing.T) {
	root, base := checkpointStatusSeed(t, "main")
	head := checkpointTestCommit(t, root, "next")
	for _, tc := range []struct {
		a, b string
		want bool
	}{{base, head, true}, {head, base, false}, {head, head, true}} {
		got, err := IsAncestorLocal(context.Background(), wsgit.ExecRunner{}, root, tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Fatalf("%s <= %s = %v, %v", tc.a, tc.b, got, err)
		}
	}
	if _, err := IsAncestorLocal(context.Background(), wsgit.ExecRunner{}, root, "missing", head); err == nil {
		t.Fatal("unresolvable commit accepted")
	}
	sentinel := errors.New("inspection failed")
	if _, err := IsAncestorLocal(context.Background(), ancestryFailureRunner{sentinel}, root, base, head); !errors.Is(err, sentinel) {
		t.Fatalf("inspection failure lost: %v", err)
	}
}

type ancestryFailureRunner struct{ err error }

func (r ancestryFailureRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	if args[0] == "rev-parse" {
		return []byte("0123456789012345678901234567890123456789"), nil
	}
	return nil, r.err
}

// TestAncestryOracleMatchesGit checks the in-memory graph answers against
// `git merge-base --is-ancestor` for every pair on a non-linear history with
// commits below, at, above, and off the lower bound.
func TestAncestryOracleMatchesGit(t *testing.T) {
	root, a := ledgerStateRepo(t)
	x1 := checkpointTestCommit(t, root, "x1")
	reviewTestRunGit(t, root, "checkout", "-b", "f1", a)
	f1a := checkpointTestCommit(t, root, "f1a")
	f1b := checkpointTestCommit(t, root, "f1b")
	reviewTestRunGit(t, root, "checkout", "main")
	reviewTestRunGit(t, root, "merge", "--no-ff", "f1", "-m", "merge f1")
	mA := strings.TrimSpace(string(reviewTestRunGitOutput(t, root, "rev-parse", "HEAD")))
	reviewTestRunGit(t, root, "checkout", "-b", "f2", x1)
	f2a := checkpointTestCommit(t, root, "f2a")
	reviewTestRunGit(t, root, "checkout", "main")
	reviewTestRunGit(t, root, "merge", "--no-ff", "f2", "-m", "merge f2")
	mB := strings.TrimSpace(string(reviewTestRunGitOutput(t, root, "rev-parse", "HEAD")))
	y := checkpointTestCommit(t, root, "y")
	reviewTestRunGit(t, root, "checkout", "-b", "side", a)
	s1 := checkpointTestCommit(t, root, "s1")
	reviewTestRunGit(t, root, "checkout", "main")

	commits := []string{a, x1, f1a, f1b, mA, f2a, mB, y, s1}
	truth := map[[2]string]bool{}
	for _, x := range commits {
		for _, yy := range commits {
			want, err := IsAncestorLocal(context.Background(), wsgit.ExecRunner{}, root, x, yy)
			if err != nil {
				t.Fatal(err)
			}
			truth[[2]string{x, yy}] = want
		}
	}
	for _, lower := range []string{x1, f1a, a, s1} {
		counter := &countingGitRunner{inner: wsgit.ExecRunner{}}
		o, err := newAncestryOracle(context.Background(), counter, root, "main", lower)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range commits {
			for _, yy := range commits {
				want := truth[[2]string{x, yy}]
				if got := o.isAncestor(o.resolve(x), o.resolve(yy)); got != want || o.err != nil {
					t.Fatalf("lower %s: %s <= %s = %v (err %v), want %v", lower, x, yy, got, o.err, want)
				}
			}
		}
	}
}
