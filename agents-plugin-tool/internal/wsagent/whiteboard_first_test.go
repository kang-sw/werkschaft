package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestTurnInputWhiteboardDirectiveRidesTheAmbientBlockOnce(t *testing.T) {
	t.Parallel()
	block := ambientBlock(WorkflowLanguageInstruction("Korean"))
	lead := &conv{rec: Record{Lead: true, Backend: BackendClaude}, ambient: block}

	if got, want := lead.turnInput("hi"), "hi\n\n"+block; got != want {
		t.Fatalf("mode-off turn changed: %q", got)
	}
	lead.rec.WhiteboardOnly = true
	got := lead.turnInput("hi")
	if strings.Count(got, whiteboardFirstDirective) != 1 || strings.Count(got, "<"+ambientBlockName+">") != 1 {
		t.Fatalf("mode-on turn must carry the directive once inside one ambient block: %q", got)
	}
	if !strings.Contains(got, WorkflowLanguageInstruction("Korean")) || !strings.HasSuffix(got, "</"+ambientBlockName+">") {
		t.Fatalf("directive must join the existing block, not replace it: %q", got)
	}
	if got != lead.turnInput("hi") {
		t.Fatal("composing the same mode-on turn twice must be identical (retry safety)")
	}

	bare := &conv{rec: Record{Lead: true, Backend: BackendClaude, WhiteboardOnly: true}}
	if got := bare.turnInput("hi"); got != "hi\n\n"+ambientBlock(whiteboardFirstDirective) {
		t.Fatalf("mode-on turn with no ambient = %q", got)
	}

	worker := &conv{rec: Record{Backend: BackendClaude, WhiteboardOnly: true}}
	if got := worker.turnInput("hi"); got != "hi" {
		t.Fatalf("a non-lead has no ambient and must not gain the directive: %q", got)
	}
}

func TestSteerWithDirectiveIgnoresRecordFlags(t *testing.T) {
	t.Parallel()
	lead := &conv{rec: Record{Lead: true}}
	if got := lead.steerWithDirective("text"); got != "text" {
		t.Fatalf("mode-off steer changed: %q", got)
	}
	lead.rec.WhiteboardOnly = true
	got := lead.steerWithDirective("text")
	if strings.Count(got, whiteboardFirstDirective) != 1 || !strings.HasPrefix(got, "text\n\n<"+ambientBlockName+">") {
		t.Fatalf("mode-on steer must carry the directive once: %q", got)
	}
	worker := &conv{rec: Record{WhiteboardOnly: true}}
	if got := worker.steerWithDirective("text"); got != "text" {
		t.Fatalf("worker steer = %q", got)
	}
}

func TestAmbientWithDirectiveFallsBackToASecondBlock(t *testing.T) {
	t.Parallel()
	got := ambientWithDirective("custom ambient", whiteboardFirstDirective)
	if !strings.HasPrefix(got, "custom ambient\n\n<"+ambientBlockName+">") || strings.Count(got, whiteboardFirstDirective) != 1 {
		t.Fatalf("ambientWithDirective = %q", got)
	}
}

func TestDirectedSteerRequeuesWithoutTheDirective(t *testing.T) {
	t.Parallel()
	lead := &conv{rec: Record{Lead: true, WhiteboardOnly: true}}
	steer := lead.directedSteer("steer text", []wsinbox.Record{{}}, 3)
	if !strings.Contains(steer.Text, whiteboardFirstDirective) || steer.Clean != "steer text" {
		t.Fatalf("mode-on steer = %+v", steer)
	}
	off := &conv{rec: Record{Lead: true}}
	if plain := off.directedSteer("steer text", []wsinbox.Record{{Entry: wsinbox.Entry{WhiteboardFirst: true}}}, 3); plain.Clean != "" || plain.Text != "steer text" {
		t.Fatalf("a flagged record must not add the directive when the mode is off: %+v", plain)
	}
	rec := &Record{DurableSteers: []durableSteer{steer}}
	requeueDurableSteers(rec)
	if len(rec.Reports) != 1 || rec.Reports[0] != "steer text" || len(rec.DurableSteers) != 0 {
		t.Fatalf("requeued reports = %q", rec.Reports)
	}
}
