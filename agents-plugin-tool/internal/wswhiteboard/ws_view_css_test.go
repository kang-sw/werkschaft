package wswhiteboard

import (
	"regexp"
	"strings"
	"testing"
)

func TestWsViewCamWorldDoesNotStaticallyPinTransform(t *testing.T) {
	css, err := assetFS.ReadFile("assets/ws-view.css")
	if err != nil {
		t.Fatal(err)
	}

	block := regexp.MustCompile(`(?s)\.wsv-cam-world\s*\{([^}]*)\}`).FindStringSubmatch(string(css))
	if len(block) != 2 {
		t.Fatal(".wsv-cam-world rule missing from ws-view.css")
	}
	if strings.Contains(block[1], "will-change: transform") {
		t.Error(".wsv-cam-world must not statically declare will-change: transform")
	}
}
