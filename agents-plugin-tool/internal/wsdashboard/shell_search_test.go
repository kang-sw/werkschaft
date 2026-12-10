package wsdashboard

import (
	"strings"
	"testing"
)

func TestSessionOverlayLayerScale(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, rule := range []string{
		"--z-cards: 1; --z-panels: 40; --z-overview: 50; --z-popovers: 60; --z-modal: 70;",
		".doc-body.framed { position: relative; z-index: var(--z-cards); }",
		":root[data-shell][data-fpopover] .frames { z-index: var(--z-popovers); }",
		":root[data-shell][data-fdim] .frames { z-index: var(--z-modal); }",
		// A framed page's canvas is always see-through so a lifted frame never
		// wipes the shell header and rail beneath it (the hover card, harness
		// menu and modal-close regressions).
		".frames > iframe { position: absolute; inset: 0; width: 100%; height: 100%; border: 0; visibility: hidden; background: transparent; }",
		":root[data-frame], :root[data-frame] body, :root[data-frame] .dash { background: transparent; }",
	} {
		if !strings.Contains(css, rule) {
			t.Errorf("missing overlay layer rule: %s", rule)
		}
	}
}
