//go:build browser

package wsdashboard

import (
	"testing"
)

// TestBoardStubContracts runs the client's stub fill (dashboard-board-stub.js)
// against the production functions: batching, the failure stop and its reset
// on stream reopen, the data-th match, docked stubs, the stream's precedence.
func TestBoardStubContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-stub.test.cjs")
}

// TestEntriesFloorContracts runs the trimmed conversation box's floor against
// the production merge: rows the frame left out stay out, and a turn whose
// closing row is drawn keeps its summary from under the floor.
func TestEntriesFloorContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/entries-floor.test.cjs")
}
