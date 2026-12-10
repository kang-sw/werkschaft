package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"testing"
)

func TestCommitProvenanceMode(t *testing.T) {
	f := roleRenderFixture(t)
	if got := f.s.commitProvenanceMode(f.leadKey); got != "off" {
		t.Fatalf("unset = %q", got)
	}
	resolver := f.s.sessionResolver(f.leadKey, builtinConfigDefaults())
	for _, value := range []string{"commit", "all", "invalid", "off"} {
		if err := resolver.Set(wsconfig.ItemGitCommitProvenance, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
			t.Fatal(err)
		}
		want := value
		if value == "invalid" {
			want = "off"
		}
		if got := f.s.commitProvenanceMode(f.leadKey); got != want {
			t.Fatalf("%s = %q, want %q", value, got, want)
		}
	}
	if got := f.s.commitProvenanceMode(""); got != "off" {
		t.Fatalf("empty key = %q", got)
	}
}
