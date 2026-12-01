package wsdashboard

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCompanionReplyRendersDogfoodViewWithoutPersistedHTML(t *testing.T) {
	d := &Daemon{}
	source, err := os.ReadFile("../wswhiteboard/testdata/dogfood-reply.md")
	if err != nil {
		t.Fatal(err)
	}
	d.companionPhone.messages = []CompanionPhoneMessage{{ID: "assistant", Sender: "companion", Text: string(source)}, {ID: "user", Sender: "user", Text: string(source)}}
	for _, id := range []string{"assistant", "user", "missing"} {
		req := httptest.NewRequest("GET", companionReplyRoute+"?message="+id, nil)
		rec := httptest.NewRecorder()
		d.handleCompanionReply(rec, req)
		if id != "assistant" {
			if rec.Code != 404 {
				t.Fatal(rec.Code)
			}
			continue
		}
		var result struct{ HTML string }
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || len(conversationViewDocs(result.HTML)) != 1 || !strings.Contains(result.HTML, "allow-scripts") {
			t.Fatal(rec.Body.String())
		}
	}
	if d.companionPhone.messages[0].Text != string(source) {
		t.Fatal("derived HTML changed message")
	}
}
