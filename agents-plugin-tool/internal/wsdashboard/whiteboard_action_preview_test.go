package wsdashboard

import (
	"strings"
	"testing"
)

func TestWhiteboardActionPreviewPlainLabels(t *testing.T) {
	for _, action := range []string{
		`<ws:act name="demo.item.focus">Focus item</ws:act>`,
		`<ws:act name="demo.item.focus" label="Focus item"/>`,
		`<ws:act name="INVALID" label="Focus item"/>`,
	} {
		out := string(whiteboardPanelPreview("Before "+action+" after", "en"))
		if !strings.Contains(out, "Before Focus item after") || strings.Contains(out, "[HTML]") || strings.Contains(out, "wbupdate-preview-badge") || strings.Contains(out, "WSWACTTOKEN") || strings.Contains(out, "<button") {
			t.Errorf("action preview: %s", out)
		}
		source := `<ws:view><v:article><v:lead>Before ` + action + ` after</v:lead></v:article></ws:view>`
		got := previewViewSummary(source)
		want := previewViewSummary(strings.Replace(source, action, "Focus item", 1))
		if got != want || strings.Contains(got, "WSWACTTOKEN") {
			t.Errorf("view preview: %q want %q", got, want)
		}
		out = string(whiteboardPanelPreview(source, "en"))
		if !strings.Contains(out, "Before Focus item after") || strings.Contains(out, "WSWACTTOKEN") || strings.Contains(out, "<button") {
			t.Errorf("panel view preview: %s", out)
		}
	}
}
