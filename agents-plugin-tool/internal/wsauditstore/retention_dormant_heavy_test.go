//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in retention_dormant_test.go.

func TestDormantHundredSingleTailsFreezeAndRevive(t *testing.T) {
	testDormantHundredSingleTailsFreezeAndRevive(t, fullStress)
}
