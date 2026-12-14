//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in retention_stall_test.go.

func TestRetentionStallSweepAndObservedCloseRearm(t *testing.T) {
	testRetentionStallSweepAndObservedCloseRearm(t, fullStress)
}

func TestRetentionStallConfigAndDeleteRearm(t *testing.T) {
	testRetentionStallConfigAndDeleteRearm(t, fullStress)
}
