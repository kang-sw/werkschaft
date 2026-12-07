package wslockremote

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
)

func TestSafeSegmentAndWorktreeKey(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"A.b / C---D", "a-b-c-d"}, {"...", ""}, {"CON", "x-con"}, {"LPT1", "x-lpt1"},
		{"a__b", "a__b"}, {"Hello世界.World", "hello-world"},
		{strings.Repeat("A", 80), strings.Repeat("a", 64)},
	} {
		got := SafeSegment(tc.in)
		if got != tc.want {
			t.Errorf("%q -> %q want %q", tc.in, got, tc.want)
		}
		if got != "" {
			if err := wslock.ValidateLane(got); err != nil {
				t.Fatal(err)
			}
		}
	}
	a := filepath.Join(t.TempDir(), "same")
	b := filepath.Join(t.TempDir(), "same")
	if WorktreeKey(a) == WorktreeKey(b) {
		t.Fatal("same-named worktrees collided")
	}
	for _, p := range []string{a, b, filepath.Join(t.TempDir(), strings.Repeat("a", 100)), filepath.Join(t.TempDir(), "...")} {
		got := WorktreeKey(p)
		if err := wslock.ValidateLane(got); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte(filepath.Clean(p)))
		if !strings.HasSuffix(got, fmt.Sprintf("-%x", hash[:4])) {
			t.Fatalf("hash missing: %q", got)
		}
		if WorktreeKey(p) != got {
			t.Fatal("unstable key")
		}
	}
}
