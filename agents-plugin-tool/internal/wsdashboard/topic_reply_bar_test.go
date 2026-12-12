//go:build browser

package wsdashboard

import "testing"

func TestTopicReplyBarContract(t *testing.T) {
	runNodeTestSuite(t, "testdata/topic-reply-bar.test.cjs")
}

func TestBoardTypingHotpath(t *testing.T) {
	runNodeTestSuite(t, "testdata/board-typing-hotpath.test.cjs")
}
