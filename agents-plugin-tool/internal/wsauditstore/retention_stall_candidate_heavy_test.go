//go:build heavy

package wsauditstore

import "testing"

// Full-scale stress fixtures; the default lane runs each body at reduced
// scale as <Name>Small in retention_stall_candidate_test.go.

func TestRawCapDeleteSamplesEpisodeBeforeNextAppend(t *testing.T) {
	testRawCapDeleteSamplesEpisodeBeforeNextAppend(t, fullStress)
}

func TestRetentionStallProtectedRotationsPreserveLatch(t *testing.T) {
	testRetentionStallProtectedRotationsPreserveLatch(t, fullStress)
}
