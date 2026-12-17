package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"testing"
)

func TestWhiteboardToggleRendersOnlyOnACapableSession(t *testing.T) {
	render := func(capable, wbOnly bool) (string, string) {
		now := testNow
		lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
		v := buildSessionView(pageInputs{
			Session:           liveSession("self", "/proj", now),
			Snapshot:          liveSnap(now, lead),
			Now:               now,
			WhiteboardCapable: capable,
			WhiteboardOnly:    wbOnly,
		})
		v.Hosted = true
		regions := mustRegions(t, v)
		page, err := renderSessionPage(v, regions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		return page, string(regions[regionConvLive].HTML)
	}
	off, convOff := render(true, false)
	if !strings.Contains(off, `id="session-controls-trigger" data-wbonly="0"`) || !strings.Contains(convOff, `data-wbonly="0"`) {
		t.Errorf("capable session default OFF must render #session-controls-trigger data-wbonly=0 and data-wbonly=0")
	}
	if strings.Contains(off, "wbonly-hint") {
		t.Errorf("capable session must not render #wbonly-hint")
	}
	if strings.Contains(off, `id="wbonly"`) {
		t.Errorf("capable session must not render the retired #wbonly toggle")
	}
	on, convOn := render(true, true)
	if !strings.Contains(on, `id="session-controls-trigger" data-wbonly="1"`) || !strings.Contains(convOn, `data-wbonly="1"`) {
		t.Errorf("capable session ON must render #session-controls-trigger data-wbonly=1 and data-wbonly=1")
	}
	if incap, convIncap := render(false, true); strings.Contains(incap, `id="session-controls-trigger"`) || strings.Contains(convIncap, `data-wbonly`) {
		t.Errorf("a session with no ambient must not render the trigger or data-wbonly")
	}
}

func mustRegions(t *testing.T, v SessionView) regionSet {
	t.Helper()
	set, err := renderSessionRegions(v, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	return set
}
