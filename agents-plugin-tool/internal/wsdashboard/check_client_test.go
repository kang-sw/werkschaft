package wsdashboard

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestTabLabelAsksAreThePillsItems pins that the tab label's open asks
// (TL_ASK) are the items the board's open-question pill counts: on the
// dashboard the pill hands its count to the tab label, and a hidden tab
// counts a held board with TL_ASK in its place, so the two must select the
// same items, check rows included and assumed ones left out.
func TestTabLabelAsksAreThePillsItems(t *testing.T) {
	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`var TL_ASK = '([^'\n]*)';`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatal("dashboard.js holds no TL_ASK")
	}
	if !strings.Contains(m[1], ".ckrow[data-id]:not([data-assumed])") {
		t.Errorf("TL_ASK %q leaves out open check rows", m[1])
	}
	wb, err := wswhiteboard.PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	if want := "var ASK_SELECTOR = '" + m[1] + "';"; !strings.Contains(string(wb.FormScript), want) || !strings.Contains(string(wb.FormScript), "d.querySelectorAll(ASK_SELECTOR)") {
		t.Errorf("the pill's items are not TL_ASK: the board script lacks %s", want)
	}
}
