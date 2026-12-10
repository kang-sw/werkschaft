//go:build browser

package wsdashboard

import (
	"testing"
)

func TestHarnessFontCmap(t *testing.T) {
	runNodeTestSuite(t, "harness-font.test.js")
}
