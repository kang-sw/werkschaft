package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// dashboardJSBlock returns the part of dashboard.js from start up to (not
// including) end, both regexp-quoted literals.
func dashboardJSBlock(t *testing.T, start, end string) string {
	t.Helper()
	data, err := dashboardTestAsset("assets/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(start) + `.*?` + regexp.QuoteMeta(end)).FindString(string(data))
	if block == "" {
		t.Fatalf("dashboard.js holds no %q ... %q block", start, end)
	}
	return strings.TrimSuffix(block, end)
}
