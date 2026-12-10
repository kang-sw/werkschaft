package wsdashboard

import (
	"strings"
	"testing"
)

func TestTrackerRangeDrawFollowsDrag(t *testing.T) {
	if !strings.Contains(trackerFn(t, `function rangeDraw\(src\)`, false), "if (i !== src && i.value !== r[side]) i.value = r[side];") {
		t.Error("rangeDraw no longer updates every input but the typing source")
	}
	if !strings.Contains(trackerFn(t, `function rangeInput\(t\)`, false), "rangeFit(r); rangeDraw(t);") {
		t.Error("rangeInput no longer passes its own input as the redraw source")
	}
	if !strings.Contains(trackerFn(t, `function closeMenu\(refocus, quiet\)`, false), "if (m.rg && m.rg.drag) clearInterval(m.rg.drag.tm);") {
		t.Error("a menu closed mid-drag no longer stops the drag's edge timer")
	}
}
