//go:build browser

package wsdashboard

import (
	"testing"
	"time"
)

func TestBoardSnapDeck0512Contracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-snap-deck-0512.test.cjs")
}

func TestBoardSnapDeck0512Browser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runSnapDeckBrowserSuite(t, "testdata/board-snap-deck-0512.browser.cjs", 120*time.Second)
}
