package wswhiteboard

import (
	"strings"
	"testing"
)

func TestTopicHeaderActions(t *testing.T) {
	st := &State{}
	mustApply(t, st, topicXML("hover", "body"))
	out := render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "hover"}))
	wantAll(t, out, "wb-tbar-actions", "wb-tbar-toggle", "Topic actions")
	if strings.Index(out, "wb-tbar-actions") > strings.Index(out, "btn mini tnote-toggle") {
		t.Fatal("note outside action wrapper")
	}
}
