//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in view_test.go.

func TestViewReportsCapacityCutNotWholeRingRemoval(t *testing.T) {
	testViewReportsCapacityCutNotWholeRingRemoval(t, fullStress)
}

func TestViewSnapshotNeverHoldsUpTheWriter(t *testing.T) {
	testViewSnapshotNeverHoldsUpTheWriter(t, fullStress)
}
