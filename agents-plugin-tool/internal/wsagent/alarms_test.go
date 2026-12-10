package wsagent

import (
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestTopLevelLeadTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		rec    Record
		closed bool
		want   bool
	}{
		{name: "lead", rec: Record{Lead: true}, want: true},
		{name: "worker", rec: Record{}},
		{name: "child lead", rec: Record{Lead: true, Parent: &ParentRef{}}},
		{name: "closed", rec: Record{Lead: true}, closed: true},
		{name: "handed off", rec: Record{Lead: true, HandedOffAt: "2026-12-04T00:00:00Z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.rec.Root = filepath.Join(t.TempDir(), "worktree")
			dir := filepath.Join(t.TempDir(), "session")
			r := &Runner{convs: map[string]*conv{"lead": {rec: tc.rec, dir: dir, closed: tc.closed}}}
			root, ring, ok := r.TopLevelLeadTarget("lead")
			if ok != tc.want {
				t.Fatalf("target = %q %q %v, want ok=%v", root, ring, ok, tc.want)
			}
			if ok && (root != tc.rec.Root || ring != wslive.RingDir(dir)) {
				t.Fatalf("target = %q %q", root, ring)
			}
			if !ok && (root != "" || ring != "") {
				t.Fatal("refused target disclosed paths")
			}
		})
	}
	// A parked child has no live loop. Inspecting it must not unpark it or
	// open its recovery files (a zero-value runner cannot perform an unpark).
	r := &Runner{parked: map[string]bool{"parked": true}}
	for _, id := range []string{"unknown", "parked"} {
		if _, _, ok := r.TopLevelLeadTarget(id); ok {
			t.Fatalf("accepted %s", id)
		}
	}
}
