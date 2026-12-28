package wsdoc

import (
	"strings"
	"testing"
)

// TestReadInfraProductGuides: both product guides load by bare name from the
// packaged resources and point the reader at each other and at the authoring
// guide. That guide belongs to the dashboard, so this loader refuses its stem.
func TestReadInfraProductGuides(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	const (
		product   = "wsflow-guide-werkschaft-product"
		companion = "wsflow-guide-companion-and-vrm"
		authoring = "companion-pack-authoring-guide"
	)
	for stem, pointers := range map[string][]string{
		product:   {companion},
		companion: {product, authoring, "ws-companion-anim-clip"},
	} {
		body, err := ReadInfraForPackage(stem, "wsflow")
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(body) == "" || strings.Contains(body, "guide_summary") || strings.Contains(body, "{{") {
			t.Errorf("%s is not a clean body", stem)
		}
		for _, pointer := range pointers {
			if !strings.Contains(body, `"`+pointer+`"`) {
				t.Errorf("%s does not point to %s", stem, pointer)
			}
		}
		for _, namespace := range []string{"ws", "wsflow"} {
			for _, name := range []string{stem, stem + ".md", " " + stem + ".md\n"} {
				if got, err := ReadInfraForPackage(name, namespace); err != nil || got != body {
					t.Errorf("ReadInfraForPackage(%q, %q): %v, same body: %v", name, namespace, err, got == body)
				}
			}
		}
		for _, name := range []string{"../" + stem, "rsrc/" + stem, `..\` + stem, stem + "/.."} {
			if _, err := ReadInfraForPackage(name, "wsflow"); err == nil {
				t.Errorf("ReadInfraForPackage(%q) was accepted", name)
			}
		}
	}
	if _, err := ReadInfraForPackage(authoring, "wsflow"); err == nil {
		t.Errorf("%s has a second copy in the packaged resources", authoring)
	}
}
