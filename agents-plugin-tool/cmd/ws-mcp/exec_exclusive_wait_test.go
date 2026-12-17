package main

import (
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestExclusiveWaitNotifyBridge(t *testing.T) {
	for _, terminal := range []struct{ suffix, body string }{
		{"exit", "[ws exec] exec_queued exited with code 0."},
		{"stopped-by-user", "[ws exec] exec_queued was stopped after 2h."},
	} {
		t.Run(terminal.suffix, func(t *testing.T) {
			f := newAlarmE2E(t)
			owner, err := f.runner.ExecOwner(f.id)
			if err != nil {
				t.Fatal(err)
			}
			const event = "exec:exec_queued:exclusive-wait-nudge:"
			const advice = "\nNon-exclusive active: 1, non-exclusive queued: 2, exclusive ahead: 0. Use ws/exec.stop and resubmit without exclusive: true."
			calls := 0
			s := execSessions{r: f.runner, notice: func(id, job, body string) string {
				calls++
				if id != f.id || job != "exec_queued" || body != terminal.body {
					t.Errorf("unexpected rewrite of %q / %q / %q", id, job, body)
				}
				return "enriched\n" + body
			}}
			deliver := func(key, text string) string {
				t.Helper()
				if out, err := s.Notify(f.id, owner.Gen, key, text); err != nil || out != execjob.NoticeAccepted {
					t.Fatalf("Notify(%q) = %v, %v", key, out, err)
				}
				alarmE2EReceive(t, "lead wakes", f.busy)
				sent := alarmE2EReceive(t, "notice reaches the harness", f.sends)
				f.finish("seen", true)
				return sent
			}
			for _, step := range []struct{ n, elapsed string }{{"3", "95m"}, {"4", "120m"}} {
				body := "[ws exec] exec_queued is still queued after " + step.elapsed + "." + advice
				text := deliver(event+step.n, body)
				msgs, ok := wsinbox.ParseUserMessages(text)
				if calls != 0 || !ok || len(msgs) != 1 || msgs[0].At == "" || msgs[0].Text != body {
					t.Fatalf("step %s: rewrites=%d, input=%q", step.n, calls, text)
				}
				if out, err := s.Notify(f.id, owner.Gen, event+step.n, "updated counts"); err != nil || out != execjob.NoticeDuplicate {
					t.Fatalf("retry = %v, %v", out, err)
				}
			}
			key := "exec:exec_queued:" + terminal.suffix
			text := deliver(key, terminal.body)
			if b, ok := wsinbox.ParseExecBlock(text); calls != 1 || !ok || b.ID != "exec_queued" || b.Body != "enriched\n"+terminal.body {
				t.Fatalf("terminal rewrites=%d, input=%q", calls, text)
			}
			want := []string{"system:" + event + "3", "system:" + event + "4", key}
			if rec, ok := f.runner.RecordByReplyID(f.id); !ok || !slices.Equal(rec.AcceptedEvents, want) {
				t.Fatalf("accepted events = %q, want %q", rec.AcceptedEvents, want)
			}
		})
	}
}
