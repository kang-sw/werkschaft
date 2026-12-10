//go:build browser

package wsdashboard

import (
	"os"
	"testing"
)

func TestMemoScript(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	harness, err := os.ReadFile("testdata/memo_test.cjs")
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "memo panel", string(harness))
}
