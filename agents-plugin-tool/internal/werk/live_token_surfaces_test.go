package werk

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Every value here is synthetic, and no failure message prints one.

func liveSurfaceValue(name string) string {
	sum := sha256.Sum256([]byte("synthetic werk surface " + name))
	return hex.EncodeToString(sum[:])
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

func assertLiveSurface(t *testing.T, name, text, token, digest string) {
	t.Helper()
	if liveSurfaceLeak(text, token) {
		t.Errorf("%s: the live value is readable", name)
	}
	if !strings.Contains(text, digest) {
		t.Errorf("%s: the unrelated digest is gone", name)
	}
}

// Every way Werk writes a checkpoint masks the live value: accepted summary
// prose, the no-model fallback with its dialog, a caller's draft, and a carried
// prior summary. The summary model's own request is masked too.
func TestLiveTokenWerkCheckpointPaths(t *testing.T) {
	token, digest := liveSurfaceValue("token"), liveSurfaceValue("digest")
	text := "sum " + digest + " value " + token + " end"
	live := wsredact.NewLiveTokens([]string{token}, nil, nil)
	args, _ := json.Marshal(map[string]string{"path": "a.go", "note": text})
	evidence := func(a *Agent) {
		a.append(userItem("task " + text))
		a.append(json.RawMessage(callOf("c1", "read_file", string(args))))
		a.append(functionOutputItem("c1", "output "+text))
		a.append(json.RawMessage(msgItem("answer " + text)))
	}
	var request CompactionSummaryRequest
	accept := func(_ context.Context, req CompactionSummaryRequest) (CompactionSummaryResult, error) {
		request = req
		return CompactionSummaryResult{Prose: fullProse("summary " + text)}, nil
	}
	refuse := func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error) {
		return CompactionSummaryResult{}, errors.New("no summary model")
	}
	draft := wscompact.DraftFromSummary(&wscompact.LeadSummary{
		Prose: fullProse("draft " + text), Paths: []string{"a.go", "docs/" + token, "docs/" + digest},
	})
	state := func() CompactionState {
		return CompactionState{ChildrenInFlight: []string{"child " + text}, ExecJobs: []string{"job " + text}}
	}
	for _, c := range []struct {
		name  string
		hook  func(context.Context, CompactionSummaryRequest) (CompactionSummaryResult, error)
		run   func(*Agent) error
		wants []string // Texts that prove this path wrote the checkpoint.
	}{
		{"accepted summary", accept, func(a *Agent) error {
			evidence(a)
			return a.compactWithHint(context.Background(), nil, "hint "+text)
		}, []string{"summary sum ", "hint sum "}},
		{"fallback", refuse, func(a *Agent) error {
			evidence(a)
			return a.compactWithHint(context.Background(), nil, "hint "+text)
		}, []string{"<dialog>", "task sum ", "answer sum ", "hint sum "}},
		{"draft", refuse, func(a *Agent) error {
			evidence(a)
			return a.compactWithSummary(context.Background(), draft)
		}, []string{"draft sum "}},
		{"draft carried without new evidence", refuse, func(a *Agent) error {
			evidence(a)
			if err := a.compactWithSummary(context.Background(), draft); err != nil {
				return err
			}
			return a.compact(context.Background())
		}, []string{"draft sum "}},
	} {
		for _, lead := range []bool{false, true} {
			t.Run(c.name+map[bool]string{false: " worker", true: " lead"}[lead], func(t *testing.T) {
				a, lines := newTrimAgent(t, lead, c.hook, state)
				a.cfg.LiveTokens = func() *wsredact.LiveTokens { return live }
				must(t, c.run(a))
				got := lastCheckpoint(t, lines)
				for _, want := range append([]string{"child sum ", "job sum "}, c.wants...) {
					if !strings.Contains(got.Text, want) {
						t.Errorf("the checkpoint lacks %q", want)
					}
				}
				assertLiveSurface(t, "checkpoint", got.Text, token, digest)
				line, err := json.Marshal(got)
				must(t, err)
				assertLiveSurface(t, "checkpoint line", string(line), token, digest)
				snapshot, err := json.Marshal(got.CompactionSummary)
				must(t, err)
				if liveSurfaceLeak(string(snapshot), token) {
					t.Error("the live value is in the structured summary")
				}
			})
		}
	}

	t.Run("summary request", func(t *testing.T) {
		a, _ := newTrimAgent(t, true, accept, state)
		a.cfg.LiveTokens = func() *wsredact.LiveTokens { return live }
		evidence(a)
		must(t, a.compactWithHint(context.Background(), nil, "hint "+text))
		for name, body := range map[string]string{
			"evidence": request.Evidence, "dialog": request.Dialog, "hint": request.Hint,
			"transcript": request.Transcript.Stream(100),
		} {
			assertLiveSurface(t, name, body, token, digest)
		}
	})
}

// Werk reads tool output and dialog under byte limits. Values are masked first,
// so no limit leaves a piece of one.
func TestLiveTokenWerkMasksBeforeEvidenceCuts(t *testing.T) {
	token := liveSurfaceValue("token")
	live := wsredact.NewLiveTokens([]string{token}, nil, nil)
	many := strings.Repeat(token+"\nword ", 2<<10)
	for _, lead := range []bool{false, true} {
		var request CompactionSummaryRequest
		a, lines := newTrimAgent(t, lead, func(_ context.Context, req CompactionSummaryRequest) (CompactionSummaryResult, error) {
			request = req
			return CompactionSummaryResult{}, errors.New("no summary model")
		}, nil)
		a.cfg.LiveTokens = func() *wsredact.LiveTokens { return live }
		a.append(userItem(many))
		a.append(json.RawMessage(callOf("c1", "exec", `{"cmd":"`+strings.Repeat(token+" ", 100)+`"}`)))
		a.append(functionOutputItem("c1", many))
		a.append(json.RawMessage(msgItem(many)))
		must(t, a.compact(context.Background()))
		if liveSurfaceLeak(lastCheckpoint(t, lines).Text, token) {
			t.Errorf("lead %v: a cut left a piece in the checkpoint", lead)
		}
		for name, body := range map[string]string{
			"evidence": request.Evidence, "transcript": request.Transcript.Stream(100), "short transcript": request.Transcript.Stream(10),
		} {
			if liveSurfaceLeak(body, token) {
				t.Errorf("lead %v: a cut left a piece in the %s", lead, name)
			}
		}
	}
}
