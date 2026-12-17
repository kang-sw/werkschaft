//go:build browser

package wsdashboard

import (
	"testing"
)

func TestTextFileComposerClientSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	runNodeTestSuite(t, "testdata/textfiles.test.cjs")
}

func TestBinFileComposerClientSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	runNodeTestSuite(t, "testdata/binfiles.test.cjs")
}
