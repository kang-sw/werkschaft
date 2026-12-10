package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// TestTrackerNoFrameMessages pins that tracker.js takes no messages from a
// frame (an HTML wiki page's frame must reach no host action) and builds no
// sandbox attribute of its own: the host's markup is inserted as given.
func TestTrackerNoFrameMessages(t *testing.T) {
	data, err := dashboardTestAsset("assets/tracker.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	if regexp.MustCompile(`addEventListener\(\s*['"]message['"]|onmessage`).MatchString(src) {
		t.Error("tracker.js registers a message listener")
	}
	for _, s := range []string{"allow-scripts", "allow-same-origin", "sandbox="} {
		if strings.Contains(src, s) {
			t.Errorf("tracker.js builds frame sandbox markup (%q)", s)
		}
	}
}
