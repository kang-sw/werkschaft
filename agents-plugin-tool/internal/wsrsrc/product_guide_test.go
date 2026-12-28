package wsrsrc

import (
	"os"
	"strings"
	"testing"
)

// TestShippedProductGuidesAreIndexed: the shipped manifest lists both product
// guides, and the guide agent's rendered index offers them.
func TestShippedProductGuidesAreIndexed(t *testing.T) {
	root := os.DirFS(shippedRsrcRoot())
	manifest, err := ReadManifestFS(root)
	if err != nil {
		t.Fatal(err)
	}
	topics, err := GuideTopics(root)
	if err != nil {
		t.Fatal(err)
	}
	summaries := map[string]string{}
	for _, topic := range topics {
		summaries[topic.Stem] = topic.Summary
	}
	vars := GuideVars(topics)
	stems := map[string]int{}
	for _, stem := range strings.Split(vars[GuideTopicsVar], ", ") {
		stems[stem]++
	}
	agent, err := LoadFS(root, "wsflow-guide", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Delivery fills the index into the loaded body, so do the same here.
	agentBody := strings.ReplaceAll(agent.Body, "{{."+GuideIndexVar+"}}", vars[GuideIndexVar])

	for _, stem := range []string{"wsflow-guide-werkschaft-product", "wsflow-guide-companion-and-vrm"} {
		if manifest.Files[stem+".md"] == "" {
			t.Errorf("manifest lacks %s.md", stem)
		}
		summary := summaries[stem]
		if summary == "" || stems[stem] != 1 {
			t.Errorf("%s: summary %q, listed %d times in %s", stem, summary, stems[stem], GuideTopicsVar)
			continue
		}
		line := "- `" + stem + "`: " + summary
		for name, text := range map[string]string{GuideIndexVar: vars[GuideIndexVar], "guide agent": agentBody} {
			if strings.Count(text, line) != 1 {
				t.Errorf("%s does not list %s once", name, stem)
			}
		}
		doc, err := LoadFS(root, stem, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Body == "" || strings.Contains(doc.Body, "guide_summary") || strings.Contains(doc.Body, "{{") {
			t.Errorf("%s does not load as a clean body", stem)
		}
	}
}
