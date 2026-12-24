package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
)

const hygieneLeakProse = "Carried note quoting a prior fallback:\n<dialog>\n<message role=\"user\">\nleaked turn\n</message>\n</dialog>\nstill summary prose"

func hygieneCheckpointInput(prose string) wscompact.CheckpointInput {
	return wscompact.CheckpointInput{
		Lead:  true,
		Prose: []string{"", "", "", prose},
		Hint:  "the <dialog> section may be stale",
	}
}

// The prior cut's fallback dialog is stripped before escaping so its raw
// <dialog> opening never reaches the summarizer seed, while summary prose
// (including a legacy line-start <dialog> leak) stays intact.
func TestPriorCompactionOutputBlockStripsCheckpointDialog(t *testing.T) {
	t.Parallel()
	dialog := wscompact.BuildDialog("Raw conversation log (relative to the session directory): log.jsonl", []wscompact.DialogItem{
		{Kind: wscompact.DialogUser, Text: "user turn"},
		{Kind: wscompact.DialogCommand, Command: "/compact", Text: "command output"},
		{Kind: wscompact.DialogAssistant, Text: "assistant turn"},
	}, wscompact.DialogBytes)
	if !strings.Contains(dialog, "<command ") {
		t.Fatal("fixture lacks a command entry", dialog)
	}
	for _, prose := range []string{"summary work", hygieneLeakProse} {
		for _, withDialog := range []bool{false, true} {
			t.Run(fmt.Sprintf("leak=%t/dialog=%t", prose == hygieneLeakProse, withDialog), func(t *testing.T) {
				t.Parallel()
				in := hygieneCheckpointInput(prose)
				want := wscompact.BuildCheckpoint(in)
				if withDialog {
					in.Dialog = dialog
				}
				cp := wscompact.BuildCheckpoint(in)
				prior := wsaudit.Envelope{ID: "cut-prev", Kind: wsaudit.KindCompaction, At: time.Unix(100, 0), Out: cp}
				span := flattenRotationAudit(rotationCaptureFixture(&prior), nil, "")
				if span.PriorOutput() != cp {
					t.Fatalf("prior output changed before framing:\n%s", span.PriorOutput())
				}
				got := priorCompactionOutputBlock(span)
				wantBlock := "<prior-compaction-output id=\"cut-prev\">\n" + wscompact.EscapeFramingCloseTags(want) + "\n</prior-compaction-output>\n"
				if got != wantBlock {
					t.Fatalf("prior block mismatch:\ngot:\n%s\nwant:\n%s", got, wantBlock)
				}
				for _, gone := range []string{"## Dialog", "<command ", "user turn", "log.jsonl"} {
					if strings.Contains(got, gone) {
						t.Fatalf("dialog remnant %q in seed:\n%s", gone, got)
					}
				}
				if prose != hygieneLeakProse && strings.Contains(got, "\n<dialog>") {
					t.Fatalf("raw <dialog> opening reached the seed:\n%s", got)
				}
				if !strings.Contains(got, wscompact.EscapeFramingCloseTags(prose)) || !strings.Contains(got, "&lt;/compaction-checkpoint&gt;") {
					t.Fatalf("summary or checkpoint close lost:\n%s", got)
				}
			})
		}
	}
}

// A <dialog> mention in hint or summary prose must not trigger the
// agenda-vs-dialog notice; a structural dialog still does.
func TestCompactionRestoreAgendaNoticeNeedsStructuralDialog(t *testing.T) {
	t.Parallel()
	for _, withDialog := range []bool{false, true} {
		t.Run(fmt.Sprintf("dialog=%t", withDialog), func(t *testing.T) {
			t.Parallel()
			h := newLeadHarness(t)
			h.opts.RestoreBundle = func(_, _, key string, _ RestoreCause, _ []AgentChild) (string, error) {
				return fmt.Sprintf("<ws-restore cause=\"compaction\">\nYour ws session key is `%s`.\n<session-state>\n### agenda: work\nold agenda\n</session-state>\n</ws-restore>\n", key), nil
			}
			h.start()
			id, _ := h.runLead("task")
			in := hygieneCheckpointInput(hygieneLeakProse)
			if withDialog {
				in.Dialog = wscompact.BuildDialog("", []wscompact.DialogItem{{Kind: wscompact.DialogUser, Text: "newer activity"}}, wscompact.DialogBytes)
			}
			checkpoint := wscompact.BuildCheckpoint(in)
			var delivered string
			c := h.runner.conv(id)
			c.do(func() { delivered = c.renderPendingNote(compactionRestoreMarker + checkpoint) })
			const notice = "Agenda is carried state; the appended dialog contains newer activity."
			if strings.Contains(delivered, notice) != withDialog {
				t.Fatalf("agenda notice presence want %t:\n%s", withDialog, delivered)
			}
			for _, want := range []string{"### agenda: work", "still summary prose", "the <dialog> section may be stale"} {
				if !strings.Contains(delivered, want) {
					t.Fatalf("missing %q:\n%s", want, delivered)
				}
			}
		})
	}
}
