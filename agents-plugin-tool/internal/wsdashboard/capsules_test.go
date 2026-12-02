package wsdashboard

import (
	"strings"
	"testing"
)

func TestInlineCapsulesPageAndDraftOwners(t *testing.T) {
	script, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"window.WsCapsules.attach(ctext)", "bindCapsuleNotes();", "s.capsules = note.wsc.snapshot()",
		"capsules: ctext && ctext.wsc ? ctext.wsc.snapshot().map(shift) : []",
		"var capStripped0 = window.WsCapsules.stripMarkers(d.text, d.capsules, lost).ranges;",
		"ctext.wsc.restore(stripLostTxtCap(imgStripped0, capStripped0, lostTF));",
		"window.WsCapsules.attach(note).restore(s.capsules)", "a.isContentEditable",
		"after.parentNode.insertBefore(rows[h], after.nextSibling)",
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("missing capsule owner hook %q", want)
		}
	}
	page, err := dashboardFS.ReadFile("assets/dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	// Session, shell memo pad, and empty/index page all need the same module.
	if got := strings.Count(string(page), "<script>{{.Assets.MentionScript}}</script>"); got != 3 {
		t.Errorf("mention/capsule module has %d page mounts, want 3", got)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(assets.data.MentionScript), "window.WsCapsules =") {
		t.Error("embedded mention bundle omits the capsule module")
	}
}
