//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in window_rotation_test.go.

func TestCompactionSizeRotationKeepsWindowUntilNextCut(t *testing.T) {
	testCompactionSizeRotationKeepsWindowUntilNextCut(t, fullStress)
}
