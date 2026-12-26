package wscompact

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Every value here is synthetic, and no failure message prints one.

func liveSurfaceValue(name string) string {
	sum := sha256.Sum256([]byte("synthetic checkpoint surface " + name))
	return hex.EncodeToString(sum[:])
}

func liveSurfaceLookup(values ...string) wsredact.LiveLookup {
	live := wsredact.NewLiveTokens(values, nil, nil)
	return func() *wsredact.LiveTokens { return live }
}

// liveSurfaceLeak reports whether text holds the value or any 12 digits of it,
// which is what a cut through an unmasked value would leave.
func liveSurfaceLeak(text, value string) bool {
	for from := 0; from+12 <= len(value); from++ {
		if strings.Contains(text, value[from:from+12]) {
			return true
		}
	}
	return false
}

// Each text of a checkpoint is masked on its own, so that a missed one names
// itself. The same text keeps an unrelated digest.
func TestLiveTokenCheckpointMasksEverySection(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	text := "sum " + digest + " value " + token + " end"
	masked := "sum " + digest + " value " + wsredact.Mask + " end"
	prose := make([]string, len(ProseFields()))
	for i := range prose {
		prose[i] = text
	}
	failed := []ToolEvidence{
		{Kind: ToolEvidenceCall, ID: "call", CallID: "c1", Tool: "exec"},
		{Kind: ToolEvidenceResult, ID: "result", CallID: "c1", Failed: true, Body: text},
	}
	for _, c := range []struct {
		name  string
		in    CheckpointInput
		count int
	}{
		{"ticket", CheckpointInput{Lead: true, Ticket: text}, 1},
		{"phase", CheckpointInput{Lead: true, Ticket: "none", Phase: "value " + token}, 0},
		{"playbook", CheckpointInput{Lead: true, Playbook: text}, 1},
		{"original prompt", CheckpointInput{InitialPrompt: text}, 1},
		{"latest instruction", CheckpointInput{InitialPrompt: "start", LatestInstruction: text}, 1},
		{"lead prose", CheckpointInput{Lead: true, Prose: prose}, len(prose)},
		{"worker prose", CheckpointInput{Prose: prose}, len(prose)},
		{"hint", CheckpointInput{Hint: text}, 1},
		{"omitted notice", CheckpointInput{OmittedNotice: text}, 1},
		{"children in flight", CheckpointInput{LiveStateOnly: true, State: CompactionState{ChildrenInFlight: []string{text}}}, 1},
		{"children finished", CheckpointInput{State: CompactionState{ChildrenFinished: []string{text}}}, 1},
		{"exec jobs", CheckpointInput{LiveStateOnly: true, State: CompactionState{ExecJobs: []string{text}}}, 1},
		{"exec jobs after a restart", CheckpointInput{State: CompactionState{ExecJobs: []string{text}}}, 1},
		{"rereads", CheckpointInput{Rereads: "<rereads>\n- " + text + "\n</rereads>"}, 1},
		{"failed tools", CheckpointInput{FailedTools: failed}, 1},
		{"dialog", CheckpointInput{Dialog: "<dialog>\n" + text + "\n</dialog>"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			plain := BuildCheckpoint(c.in)
			if !strings.Contains(plain, token) {
				t.Fatal("the fixture does not render this text")
			}
			c.in.LiveTokens = liveSurfaceLookup(token)
			got := BuildCheckpoint(c.in)
			if liveSurfaceLeak(got, token) {
				t.Error("the live value is in the checkpoint")
			}
			if n := strings.Count(got, masked); n != c.count {
				t.Errorf("the masked text with its digest is there %d times, want %d", n, c.count)
			}
			if got != strings.ReplaceAll(plain, token, wsredact.Mask) {
				t.Error("more than the live value changed")
			}
		})
	}
}

// A checkpoint cuts these texts. The value is masked first, so no cut leaves a
// piece of it, whatever digit the cut falls on.
func TestLiveTokenCheckpointMasksBeforeItCuts(t *testing.T) {
	token := liveSurfaceValue("token")
	live := liveSurfaceLookup(token)
	for _, c := range []struct {
		name  string
		limit int
		in    func(string) CheckpointInput
	}{
		{"phase", 128, func(s string) CheckpointInput { return CheckpointInput{Phase: s} }},
		{"child", 256, func(s string) CheckpointInput {
			return CheckpointInput{State: CompactionState{ChildrenInFlight: []string{s}, ChildrenFinished: []string{s}}}
		}},
		{"exec job", 256, func(s string) CheckpointInput {
			return CheckpointInput{State: CompactionState{ExecJobs: []string{s}}}
		}},
		{"failed tool", FailedToolOutputBytes, func(s string) CheckpointInput {
			return CheckpointInput{FailedTools: []ToolEvidence{{Kind: ToolEvidenceResult, ID: "r", Tool: "exec", Failed: true, Body: s}}}
		}},
	} {
		plainLeaks := false
		for lead := c.limit - 80; lead <= c.limit; lead += 4 {
			in := c.in(strings.Repeat("w ", lead/2) + token + strings.Repeat(" tail", 200))
			plainLeaks = plainLeaks || liveSurfaceLeak(BuildCheckpoint(in), token)
			in.LiveTokens = live
			if liveSurfaceLeak(BuildCheckpoint(in), token) {
				t.Errorf("%s: a value %d bytes in left a piece", c.name, lead)
			}
		}
		if !plainLeaks {
			t.Errorf("%s: the fixture never reaches the cut", c.name)
		}
	}
}

// The dialog is cut while it is built, so its ring source is masked as a copy.
func TestLiveTokenMaskRingCopiesEveryRenderedText(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	text := "sum " + digest + " value " + token
	records := func(text string) []wslive.RingRecord {
		return []wslive.RingRecord{
			{Name: "1", RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: text, Cause: text, Source: text, Caption: text}},
			{Name: "2", RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Peer: text, Title: text, Text: text}},
			{Name: "3", RingEntry: wslive.RingEntry{Kind: wslive.RingCommand, Command: text}},
			{Name: "4", RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
				Calls: 1, Tools: []wslive.ToolTally{{Name: text, Calls: 1}},
				Batches: []wslive.ToolBatch{{Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "c1", Name: text, ArgsPreview: text}}}},
			}}},
			{Name: "5", RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: text}},
		}
	}
	raw := records(text)
	got := MaskRing(raw, liveSurfaceLookup(token))
	if !reflect.DeepEqual(got, records("sum "+digest+" value "+wsredact.Mask)) {
		t.Error("the copy is not the ring with only the live value masked")
	}
	if !reflect.DeepEqual(raw, records(text)) {
		t.Error("the ring itself changed")
	}

	plainLeaks := false
	for lead := DialogBytes - 480; lead <= DialogBytes; lead += 16 {
		long := []wslive.RingRecord{{Name: "1", RingEntry: wslive.RingEntry{
			Kind: wslive.RingReply, Text: strings.Repeat("w ", lead/2) + token + strings.Repeat(" tail", 400),
		}}}
		plainLeaks = plainLeaks || liveSurfaceLeak(BuildRingDialog(long, "ring").Dialog, token)
		if liveSurfaceLeak(BuildRingDialog(MaskRing(long, liveSurfaceLookup(token)), "ring").Dialog, token) {
			t.Errorf("a value %d bytes in left a piece in the cut dialog", lead)
		}
	}
	if !plainLeaks {
		t.Error("the fixture never reaches the dialog cut")
	}
}

func TestLiveTokenMaskAllLeavesItsInput(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	paths := []string{"docs/" + token, "docs/" + digest}
	got := MaskAll(paths, liveSurfaceLookup(token))
	if !reflect.DeepEqual(got, []string{"docs/" + wsredact.Mask, "docs/" + digest}) {
		t.Error("the copy is not the list with only the live value masked")
	}
	if paths[0] != "docs/"+token {
		t.Error("the input list changed")
	}
}
