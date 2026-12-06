package wsdashboard

import (
	"strings"
	"testing"
)

func TestPolicyChipPresentationKeepsDetailedIndicators(t *testing.T) {
	noAcks := renderDashboardTemplate(t, "r-head", SessionView{
		ReplyID:     "session-no-acks",
		CountPolicy: 2,
	})
	if strings.Contains(noAcks, `class="chip policy"`) {
		t.Fatal("session topbar renders the aggregate policy chip")
	}
	if strings.Contains(noAcks, `class="counts"`) {
		t.Fatal("session topbar renders an empty counts span without acknowledgements")
	}

	withAcks := renderDashboardTemplate(t, "r-head", SessionView{
		ReplyID:     "session-with-acks",
		CountPolicy: 2,
		CountAcks:   1,
	})
	if strings.Contains(withAcks, `class="chip policy"`) {
		t.Fatal("session topbar renders the aggregate policy chip with acknowledgements")
	}
	if !strings.Contains(withAcks, `class="counts"`) || !strings.Contains(withAcks, `class="chip ok"`) {
		t.Fatal("session topbar dropped the acknowledgement counts")
	}

	region, err := renderRailRegion(RailView{
		CountPolicy: 3,
		Workspaces: []RailWorkspace{{
			Name: "repo",
			Path: "/repo",
			Sessions: []RailRow{{
				ReplyID:     "rail-session",
				CountPolicy: 3,
				Live:        true,
			}},
		}},
	}, "en")
	if err != nil {
		t.Fatalf("render rail: %v", err)
	}
	rail := string(region.HTML)
	head, _, _ := strings.Cut(rail, `<div class="rlist"`)
	if strings.Contains(head, `class="chip policy"`) {
		t.Fatal("rail header renders the aggregate policy chip")
	}
	if !strings.Contains(rail, `class="drtail"`) || !strings.Contains(rail, `class="qbn"`) {
		t.Fatal("rail row dropped its per-session question badge")
	}
}
