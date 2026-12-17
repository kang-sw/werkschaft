package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestExclusiveWaitHeldAndHistoryPresentation(t *testing.T) {
	const body = "[ws exec] exec_queued is still queued after 95m. Use ws/exec.stop and resubmit without exclusive: true."
	notice := wsinbox.Entry{
		Parts: []string{body}, SentAt: 1800000000000, Steer: true, SystemNotice: true,
		EventID: "system:exec:exec_queued:exclusive-wait-nudge:3",
	}
	ordinary := notice
	ordinary.EventID = ""
	spoof := wsinbox.Entry{Parts: []string{body}, User: true}
	views := heldViews([]wsinbox.Record{
		{Name: "wait.json", Entry: notice},
		{Name: "user.json", Entry: spoof},
	}, "", "")
	if len(views) != 2 || !views[0].Steer || !views[0].SystemNotice || views[0].ExecNotice != nil ||
		views[1].SystemNotice || views[1].ExecNotice != nil {
		t.Fatalf("held views = %+v", views)
	}
	raw := renderNamed(t, "held", views[0])
	if !strings.Contains(raw, `class="src">system`) || !strings.Contains(raw, body) ||
		strings.Contains(raw, "exec-notice") || strings.Contains(raw, "ended") {
		t.Fatalf("held system notice = %s", raw)
	}

	// Replaying a reminder uses the same envelope and presentation as any
	// daemon system notice. Legacy exec parsing must not consume the advice.
	if notice.Text() != ordinary.Text() {
		t.Fatalf("unexpected reminder envelope: %q", notice.Text())
	}
	ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{
		Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: notice.Text(),
	})}
	entries, page := renderMailWakePage(t, ring, PageContent{}, nil)
	if entries[0].ExecNotice != nil || entries[0].Text != body || !strings.Contains(page, body) ||
		strings.Contains(page, "background_exit") || strings.Contains(page, "exec-notice") || strings.Contains(page, "ended") {
		t.Fatalf("history = %+v\n%s", entries, page)
	}
}

func TestExclusiveWaitTerminalRows(t *testing.T) {
	for _, tc := range []struct{ suffix, header, state string }{
		{"exit", "exited with code 0 after 1s.", "exited"},
		{"stopped-by-user", "was stopped after 1s.\nstopped by user: ran 1s.", "stopped"},
	} {
		t.Run(tc.suffix, func(t *testing.T) {
			body := "[ws exec] exec_queued " + tc.header + "\nno output.\nRead more with exec.tail (exec_id exec_queued)."
			e := wsinbox.Entry{EventID: "exec:exec_queued:" + tc.suffix, Parts: []string{body}, Steer: true}
			view := heldViews([]wsinbox.Record{{Name: "terminal.json", Entry: e}}, "", "")[0]
			if view.SystemNotice || view.ExecNotice == nil || view.ExecNotice.ID != "exec_queued" || view.ExecNotice.State != tc.state {
				t.Fatalf("held terminal = %+v", view.ExecNotice)
			}
			ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{
				Kind: wslive.RingWake, Cause: "background_exit", Source: "exec_queued", Text: body,
			})}
			entries, page := renderMailWakePage(t, ring, PageContent{}, nil)
			if ev := entries[0].ExecNotice; ev == nil || ev.ID != "exec_queued" || ev.State != tc.state ||
				!strings.Contains(page, `data-wake-cause="background_exit"`) {
				t.Fatalf("terminal replay = %+v\n%s", ev, page)
			}
		})
	}
}
