package wsdashboard

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestConversationDogfoodReply(t *testing.T) {
	source, err := os.ReadFile("../wswhiteboard/testdata/dogfood-reply.md")
	if err != nil {
		t.Fatal(err)
	}
	finished := leadMarkdownView(t, []wslive.RingEntry{{Kind: wslive.RingReply, Text: string(source)}}, "")
	if len(conversationViewDocs(finished)) != 1 {
		t.Fatalf("finished reply lacks frame: %s", finished)
	}
	live := leadMarkdownView(t, nil, string(source))
	if len(conversationViewDocs(live)) != 0 || !strings.Contains(live, "&lt;ws:view") {
		t.Fatal("streaming trust boundary")
	}
}

func TestConversationDogfoodFinalEventHandoff(t *testing.T) {
	source, err := os.ReadFile("../wswhiteboard/testdata/dogfood-reply.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{wslive.KindReply, wslive.KindTurnEnd} {
		t.Run(kind, func(t *testing.T) {
			st := wslive.NewState("dogfood-handoff")
			now := time.Now().UnixMilli()
			if _, err := st.Apply(wslive.Event{Kind: wslive.KindTurnStart}, now); err != nil {
				t.Fatal(err)
			}
			if _, err := st.Apply(wslive.Event{Kind: wslive.KindReply, Text: string(source)}, now+1); err != nil {
				t.Fatal(err)
			}
			result, err := st.Apply(wslive.Event{Kind: kind, Final: kind == wslive.KindReply}, now+2)
			if err != nil {
				t.Fatal(err)
			}
			if st.Snapshot(now+3).Lead.Reply != nil {
				t.Fatal("finished turn retains streaming reply")
			}
			var replies []wslive.RingEntry
			for _, entry := range result.Ring {
				if entry.Kind == wslive.RingReply {
					replies = append(replies, entry)
				}
			}
			if len(replies) != 1 || len(conversationViewDocs(leadMarkdownView(t, replies, ""))) != 1 {
				t.Fatal("final event lost authored view", result)
			}
		})
	}
}
