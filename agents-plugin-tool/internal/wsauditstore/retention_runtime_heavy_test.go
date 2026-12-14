//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in retention_runtime_test.go.

func TestRetentionRuntimeHardSessionCapWithTiers(t *testing.T) {
	testRetentionRuntimeHardSessionCapWithTiers(t, fullStress)
}
