//go:build heavy

package wsdashboard

import "testing"

// TestArchiveMigration7515ResumeAndBoundedRestart keeps the observed 7,515
// session scale in the heavy lane; TestArchiveMigrationResumeAndBoundedRestart
// asserts the identical contract at n = 700 in the default lane.
func TestArchiveMigration7515ResumeAndBoundedRestart(t *testing.T) {
	runArchiveMigrationResumeAndBoundedRestart(t, 7515)
}
