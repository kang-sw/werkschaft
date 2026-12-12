package wsreview

import (
	"context"
	"errors"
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
