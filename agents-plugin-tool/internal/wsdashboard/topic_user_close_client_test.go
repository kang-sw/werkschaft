//go:build browser

package wsdashboard

import "testing"

func TestTopicUserCloseUnderNode(t *testing.T) {
	runNode(t, "direct topic close UI", `require("./testdata/topic-user-close.test.cjs")().catch(err => { console.error(err); process.exitCode = 1; });`)
}
