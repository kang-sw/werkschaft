package wsdashboard

import (
	"regexp"
	"testing"
)

// trackerBlock returns the tracker.js source from the regexp start up to,
// not including, the regexp end.
func trackerBlock(t *testing.T, start, end string) string {
	t.Helper()
	data, err := dashboardTestAsset("assets/tracker.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)(` + start + `.*?)` + end).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatalf("tracker.js holds no block from %q to %q", start, end)
	}
	return m[1]
}
