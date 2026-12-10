package wsdashboard

import (
	"strings"
	"testing"
)

func TestDashboardFuncsOneLine(t *testing.T) {
	src := dashboardFuncs(t, "keyedSame")
	if strings.Count(src, "\n") != 2 || strings.Contains(src, "keyedInputPatch") {
		t.Fatalf("one-line extraction swallowed another declaration: %q", src)
	}
}
