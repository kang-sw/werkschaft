package wsrsrc

import (
	"strings"
	"testing"
)

// TestComposeSkillBodyInsertsThenReplacesRegion covers the whole happy path on
// a synthetic target, independent of the curated mapping: first generation
// inserts the region before the anchor heading, and a second generation locates
// it by its delimiter pair and replaces it in place rather than stacking
// another copy. Without the second half, every regeneration would append one
// more body to the target.
func TestComposeSkillBodyInsertsThenReplacesRegion(t *testing.T) {
	const target = "---\nname: fixture-target\n---\n\n# Fixture Target\n\n## Posture\n\nPosture body.\n\n## Select\n\nSelect body.\n"
	splice := SkillSplice{
		Target:        "fixture-target",
		Source:        "fixture-source",
		Title:         "Fixture Source",
		AnchorHeading: "## Select",
	}

	once, err := ComposeSkillBody(target, splice, "Source body.")
	if err != nil {
		t.Fatalf("first compose: %v", err)
	}
	if n := strings.Count(once, `<playbook name="fixture-source"`); n != 1 {
		t.Fatalf("expected exactly 1 spliced region after first compose, got %d:\n%s", n, once)
	}
	if !strings.Contains(once, "Source body.") {
		t.Fatalf("spliced region is missing the source body:\n%s", once)
	}
	regionIdx := strings.Index(once, `<playbook name="fixture-source"`)
	if anchorIdx := strings.Index(once, "\n## Select\n"); regionIdx < 0 || anchorIdx < 0 || regionIdx >= anchorIdx {
		t.Fatalf("region (index %d) must be inserted before the anchor heading (index %d):\n%s", regionIdx, anchorIdx, once)
	}
	if !strings.HasPrefix(once, "---\nname: fixture-target\n---\n") {
		t.Fatalf("frontmatter must be untouched:\n%s", once)
	}

	twice, err := ComposeSkillBody(once, splice, "Source body.")
	if err != nil {
		t.Fatalf("second compose: %v", err)
	}
	if once != twice {
		t.Fatalf("composing twice is not a no-op; region replacement is not idempotent")
	}

	updated, err := ComposeSkillBody(once, splice, "Replaced body.")
	if err != nil {
		t.Fatalf("compose with changed source: %v", err)
	}
	if n := strings.Count(updated, `<playbook name="fixture-source"`); n != 1 {
		t.Fatalf("expected the region to be replaced in place, got %d regions:\n%s", n, updated)
	}
	if strings.Contains(updated, "Source body.") || !strings.Contains(updated, "Replaced body.") {
		t.Fatalf("region was not replaced with the new source body:\n%s", updated)
	}
}

// TestComposeSkillBodyRejectsMissingAnchor covers the first-generation failure
// path: with no existing region and no anchor heading, composition must fail
// loudly rather than silently appending or dropping the region.
func TestComposeSkillBodyRejectsMissingAnchor(t *testing.T) {
	splice := SkillSplice{
		Target:        "fixture-target",
		Source:        "fixture-source",
		Title:         "Fixture Source",
		AnchorHeading: "## Absent",
	}
	if _, err := ComposeSkillBody("---\nname: fixture\n---\n\n# Fixture\n\nBody.\n", splice, "source body"); err == nil {
		t.Fatal("expected composition to fail when the anchor heading is absent")
	}
}

// Composition preserves its source body verbatim; package namespace policy
// belongs to rendering, not the generic concatenation boundary.
func TestComposeSkillBodyPreservesSourceText(t *testing.T) {
	splice := SkillSplice{Target: "fixture", Source: "source", Title: "Source", AnchorHeading: "## Anchor"}
	const body = "Use ws.example, lead-write-code, and <!-- ws:full-only: --> verbatim."
	got, err := ComposeSkillBody("# Fixture\n\n## Anchor\n", splice, body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\n"+body+"\n</playbook>") {
		t.Fatalf("source body changed: %s", got)
	}
}

func TestComposeSkillBodyRejectsMalformedRegions(t *testing.T) {
	splice := SkillSplice{Target: "fixture", Source: "source", Title: "Source", AnchorHeading: "## Anchor"}
	for name, target := range map[string]string{
		"duplicate":        "<playbook name=\"source\">a</playbook>\n<playbook name=\"source\">b</playbook>",
		"unclosed":         "<playbook name=\"source\">a",
		"duplicate anchor": "\n## Anchor\ntext\n## Anchor\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ComposeSkillBody(target, splice, "body"); err == nil {
				t.Fatal("expected malformed target to fail")
			}
		})
	}
}

func TestWrapForConcatenationEscapesAttributes(t *testing.T) {
	got := WrapForConcatenation("a\"&", "<Title>", "body\n\n")
	const want = "<playbook name=\"a&#34;&amp;\" title=\"&lt;Title&gt;\">\nbody\n</playbook>"
	if got != want {
		t.Fatalf("boundary = %q, want %q", got, want)
	}
}
