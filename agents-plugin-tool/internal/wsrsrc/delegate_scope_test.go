package wsrsrc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDelegateScopeFrontmatter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fm string
		want     *DelegateScope
	}{
		{"both", "delegate-min-tier: medium\ndelegate-target: explore:small", &DelegateScope{MinTier: "medium", Target: "explore:small"}},
		{"trimmed", "delegate-min-tier: ' large '\ndelegate-target: ' explore:small '", &DelegateScope{MinTier: "large", Target: "explore:small"}},
		{"absent", "", nil},
		{"lone-min", "delegate-min-tier: medium", nil},
		{"lone-target", "delegate-target: explore:small", nil},
		{"true-target", "delegate-min-tier: medium\ndelegate-target: true", nil},
		{"true-min", "delegate-min-tier: true\ndelegate-target: explore:small", nil},
		{"alias-size", "delegate-min-tier: sonnet\ndelegate-target: explore:small", nil},
		{"bare-target", "delegate-min-tier: medium\ndelegate-target: explore", nil},
		{"target-size", "delegate-min-tier: medium\ndelegate-target: explore:haiku", nil},
		{"empty-stem", "delegate-min-tier: medium\ndelegate-target: :small", nil},
		{"path-stem", "delegate-min-tier: medium\ndelegate-target: a/explore:small", nil},
		{"nested-target", "delegate-min-tier: medium\ndelegate-target: explore:small:small", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fm, _ := parseFrontmatter("---\nkind: render\ndelegates: false\n" + tc.fm + "\n---\nbody\n")
			meta := metaFromFrontmatter(fm)
			if meta.Delegates {
				t.Fatal("a delegate scope set Delegates")
			}
			if (meta.DelegateScope == nil) != (tc.want == nil) || tc.want != nil && *meta.DelegateScope != *tc.want {
				t.Fatalf("DelegateScope = %+v, want %+v", meta.DelegateScope, tc.want)
			}
			for _, key := range []string{"delegate-min-tier", "delegate-target"} {
				if _, ok := meta.Extra[key]; ok {
					t.Errorf("%s leaked into Extra", key)
				}
			}
		})
	}
}

// The shipped explore playbook stays `delegates: false` (older binaries read
// it as a leaf) and declares the additive one-depth scope.
func TestShippedExploreDelegateScope(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", "explore", "explore.md"))
	if err != nil {
		t.Fatal(err)
	}
	fm, _ := parseFrontmatter(string(raw))
	if fm["delegates"] != "false" {
		t.Fatalf("delegates = %v, want false", fm["delegates"])
	}
	meta := metaFromFrontmatter(fm)
	want := DelegateScope{MinTier: "medium", Target: "explore:small"}
	if meta.Delegates || meta.DelegateScope == nil || *meta.DelegateScope != want {
		t.Fatalf("explore meta Delegates=%v DelegateScope=%+v, want false %+v", meta.Delegates, meta.DelegateScope, want)
	}
}
