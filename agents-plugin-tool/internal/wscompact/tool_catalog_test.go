package wscompact

import (
	"strings"
	"testing"
)

func TestToolCatalogFramingAndProjection(t *testing.T) {
	full := "<tool-catalog hash=\"abcdef012345\">\ndeclare namespace ws {\n}\n</tool-catalog>"
	marker := "<tool-catalog hash=\"abcdef012345\" status=\"current\"/>"
	if got := ExtractToolCatalogHash("manual\n" + full); got != "abcdef012345" {
		t.Fatal(got)
	}
	if got := ExtractToolCatalogHash("no catalog"); got != "" {
		t.Fatal(got)
	}
	bundle := "<ws-restore>\n" + full + "\n</ws-restore>"
	if got := DedupToolCatalog(bundle, "abcdef012345"); got != strings.Replace(bundle, full, marker, 1) {
		t.Fatal(got)
	}
	for _, installed := range []string{"", "012345abcdef"} {
		if got := DedupToolCatalog(bundle, installed); got != bundle {
			t.Fatal(got)
		}
	}
	for _, catalog := range []string{full, marker} {
		payload := "<ws-restore>\n" + catalog + "\n</ws-restore>"
		if got := new(MailProjection).Project(payload); got != payload {
			t.Fatal(got)
		}
	}
	if got := EscapeFramingCloseTags("</tool-catalog> </TOOL-CATALOG>"); strings.Contains(strings.ToLower(got), "</tool-catalog>") {
		t.Fatal(got)
	}
}
