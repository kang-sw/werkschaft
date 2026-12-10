package wsdashboard

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsprovenance"
)

// TestGitLogProvenance pins the drawer's provenance enrichment: one batch
// lookup per page with every page OID, a row attached only to its commit,
// and an off, empty, or failing lookup leaving the payload unchanged.
func TestGitLogProvenance(t *testing.T) {
	work, _, _ := graphRepo(t)
	base, err := readGitLog(work, 0, gitLogPage)
	if err != nil || len(base.Commits) < 2 {
		t.Fatalf("base log: %v %d", err, len(base.Commits))
	}
	want := base.Commits[1].OID

	var calls int
	var got []string
	d := &Daemon{commitProvenance: func(_ context.Context, root string, oids []string) map[string]wsprovenance.Provenance {
		calls++
		got = append([]string(nil), oids...)
		return map[string]wsprovenance.Provenance{want: {Harness: "claude", Model: "opus-x", Tier: "t1"}}
	}}
	g, err := d.readGitLogPage(work, 0)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(got) != len(base.Commits) {
		t.Fatalf("calls=%d oids=%d want 1/%d", calls, len(got), len(base.Commits))
	}
	for i, c := range g.Commits {
		if got[i] != c.OID {
			t.Errorf("oid %d = %s want %s", i, got[i], c.OID)
		}
		if c.OID == want {
			if c.Provenance == nil || c.Provenance.Harness != "claude" || c.Provenance.Model != "opus-x" || c.Provenance.Tier != "t1" {
				t.Errorf("provenance = %+v", c.Provenance)
			}
		} else if c.Provenance != nil {
			t.Errorf("commit %s has unexpected provenance", c.OID)
		}
	}
	raw, _ := json.Marshal(g)
	if n := strings.Count(string(raw), `"provenance"`); n != 1 {
		t.Errorf("provenance keys = %d", n)
	}

	baseRaw, _ := json.Marshal(base)
	for name, fn := range map[string]func(context.Context, string, []string) map[string]wsprovenance.Provenance{
		"nil":   nil,
		"empty": func(context.Context, string, []string) map[string]wsprovenance.Provenance { return nil },
	} {
		g, err := (&Daemon{commitProvenance: fn}).readGitLogPage(work, 0)
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(g); string(raw) != string(baseRaw) {
			t.Errorf("%s lookup changed the payload", name)
		}
	}
}
