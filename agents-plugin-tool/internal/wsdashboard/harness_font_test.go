package wsdashboard

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"testing"
)

func TestHarnessFontCmap(t *testing.T) {
	runNodeTestSuite(t, "harness-font.test.js")
}

func TestHarnessFontName(t *testing.T) {
	name := harnessFontName()
	if !regexp.MustCompile(`^harness-badge-[0-9a-f]{12}\.woff2$`).MatchString(name) {
		t.Fatalf("unexpected font name: %q", name)
	}
	sum := sha256.Sum256(harnessFontWOFF2)
	if want := fmt.Sprintf("harness-badge-%x.woff2", sum[:6]); name != want {
		t.Fatalf("font name %q, want %q", name, want)
	}
}
