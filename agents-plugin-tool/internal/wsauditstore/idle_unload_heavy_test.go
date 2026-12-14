//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in idle_unload_test.go.

func TestConcurrentColdReloadUnloadUnderTotalPressure(t *testing.T) {
	testConcurrentColdReloadUnloadUnderTotalPressure(t, fullStress)
}
