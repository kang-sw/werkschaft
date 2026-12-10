package wsdashboard

import (
	"strings"
	"testing"
)

func TestWsInputInMentionScript(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatalf("loadDashboardAssets: %v", err)
	}
	ms := string(a.data.MentionScript)
	mdParserIdx := strings.Index(ms, "window.WsMdParser =")
	mdEditorIdx := strings.Index(ms, "window.WsMdEditor =")
	wsInputIdx := strings.Index(ms, "window.WsInput =")
	if mdParserIdx < 0 {
		t.Fatalf("MentionScript missing window.WsMdParser export")
	}
	if mdEditorIdx < 0 {
		t.Fatalf("MentionScript missing window.WsMdEditor export")
	}
	if wsInputIdx < 0 {
		t.Fatalf("MentionScript missing window.WsInput export")
	}
	if !(mdParserIdx < mdEditorIdx && mdEditorIdx < wsInputIdx) {
		t.Fatalf("MentionScript load order must be WsMdParser < WsMdEditor < WsInput (got %d, %d, %d)", mdParserIdx, mdEditorIdx, wsInputIdx)
	}
}

func TestWsInputMigratedSurfaces(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatalf("loadDashboardAssets: %v", err)
	}
	script := string(a.data.Script)
	checks := []struct {
		name   string
		needle string
	}{
		{"main composer attach", "window.WsInput.attach(ctext"},
		{"board popup initialization", "if (window.BoardPopupComposer) ensureBoardPopup();"},
		{"unified popup editor adapter", "attachEditor: function (ta, target, api)"},
		{"unified popup input attach", "window.WsInput.attach(ta, {"},
		{"close-request reason attach", "WsInput.attach(input"},
		{"support chat attach", "window.WsInput.attach(c.ta"},
	}
	for _, tc := range checks {
		if !strings.Contains(script, tc.needle) {
			t.Errorf("dashboard Script missing %s (%q)", tc.name, tc.needle)
		}
	}
	if !strings.Contains(string(a.data.MemoScript), "window.WsInput.attach(area") {
		t.Errorf("MemoScript missing WsInput.attach wiring")
	}
}
