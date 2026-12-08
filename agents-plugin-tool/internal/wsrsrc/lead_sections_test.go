package wsrsrc

import (
	"crypto/sha256"
	"strings"
	"testing"
)

func TestLoaderEmptyPrimaryWithIncludes(t *testing.T) {
	for _, primary := range []string{"", "Primary."} {
		t.Run(primary, func(t *testing.T) {
			root := buildTreeWithIncludes(t)
			writeFile(t, root, "pb/pb.md", "---\nkind: print\nincludes:\n  - shared\n---\n"+primary)
			manifest, err := GenerateManifest(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := WriteManifest(root, manifest); err != nil {
				t.Fatal(err)
			}
			pb, err := Load(root, "pb", "", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			want := "Shared content."
			if primary != "" {
				want = primary + "\n\n" + want
			}
			if pb.Body != want {
				t.Fatalf("body = %q, want %q", pb.Body, want)
			}
		})
	}
}

func TestLeadSectionHashes(t *testing.T) {
	for _, reference := range []string{"/lead-run", "wsflow:lead-run", "custom:lead-run"} {
		body := "## Run (" + reference + ")\n\nRun rules.\n\n### Risk Rubric\n\nAll axes."
		manual := "# Manual\n\n" + body + "\n\n## Review (/lead-review)\n\nReview rules."
		hashes := LeadSectionHashes(manual)
		if hashes["lead-run"] != sha256.Sum256([]byte(body)) {
			t.Fatal("Run snapshot must include its whole risk rubric")
		}
		if _, ok := hashes["lead-ticket"]; ok {
			t.Fatal("missing section was confirmed")
		}
		if LeadSectionHashes(body)["lead-run"] != hashes["lead-run"] {
			t.Fatal("a section at the beginning was not captured")
		}
		if strings.Contains(LeadSectionPointer("lead-run", reference), "{{") {
			t.Fatal("pointer contains unresolved namespace")
		}
	}
	if LeadSectionPointer("lead-ship", "/lead-ship") != "" || len(LeadSectionHashes("## Run\nOld manual.")) != 0 {
		t.Fatal("unsupported or unconfirmed sections must not get a shortcut")
	}
}
