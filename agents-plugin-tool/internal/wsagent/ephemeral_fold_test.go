package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func ephemeralFoldPool(t *testing.T, events []Event, meter func(TokenUsageDelta)) *EphemeralPool {
	t.Helper()
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:    map[string]Backend{BackendAgy: tokenUsageBackend(events...)},
		ScratchRoot: t.TempDir(), SweepInterval: -1,
		ResolveAccountSlot: func(string, string) (string, error) { return "", nil },
		OnTokenUsage:       meter,
	})
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	return pool
}

func ephemeralACPResult(reason string, usage any) []Event {
	m := newACPMapper("sid-1", agyDialect{})
	m.ephemeral = true
	m.promptSent("ws-p-e-1")
	return m.mapLine(agyPromptResultLine("ws-p-e-1", reason, usage), nopReplies{})
}

func checkEphemeralOutput(t *testing.T, u *EphemeralCallUsage, thought, visible int64) {
	t.Helper()
	if u == nil || u.ThoughtTokens == nil || u.VisibleOutputTokens == nil {
		t.Fatalf("missing output breakdown: %+v", u)
	}
	if *u.ThoughtTokens != thought || *u.VisibleOutputTokens != visible {
		t.Fatalf("thought/visible = %d/%d, want %d/%d", *u.ThoughtTokens, *u.VisibleOutputTokens, thought, visible)
	}
}

func TestEphemeralFoldConsumerBeforeSuccess(t *testing.T) {
	t.Parallel()
	const secret = "sk-ant-api03-1234567890abcdef1234567890abcdef"
	rejected := errors.New("rejected " + secret)
	schema := json.RawMessage(`{"type":"object","required":["answer"]}`)
	for _, tc := range []struct {
		name, raw string
		schema    json.RawMessage
		consumer  bool
		wantErr   error
	}{
		{"thought only", "", nil, true, rejected},
		{"empty object", "{}", schema, true, rejected},
		{"redaction", secret, nil, false, rejected},
		{"consumer overrides schema", "raw prose", schema, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := []Event{{Live: &wslive.Event{Kind: wslive.KindReply, Text: tc.raw, Final: true}}}
			events = append(events, ephemeralACPResult("end_turn", map[string]int{"outputTokens": 8, "thoughtTokens": 8})...)
			var metered []TokenUsageDelta
			pool := ephemeralFoldPool(t, events, func(d TokenUsageDelta) { metered = append(metered, d) })
			log := pool.CallLog()
			fold := EphemeralFoldDiagnostics{
				ObservedWindow: 1048576, EffectiveWindow: 500000, Source: "overflow",
				FixedBytes: 64, DeltaBytes: 25, DeltaBudget: 50, Pass: 2, Attempt: 1,
			}
			want := fold
			var captured *EphemeralCallUsage
			var validations int
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			reply, err := pool.Execute(ctx, EphemeralRequest{
				Acquire:        AcquireSpec{Harness: BackendAgy, summaryConsumer: tc.consumer},
				ResponseSchema: tc.schema, fold: &fold,
				captureUsage: func(u *EphemeralCallUsage) { captured = u },
				validateReply: func(raw string) error {
					validations++
					if raw != tc.raw {
						t.Fatalf("consumer got %q, want %q", raw, tc.raw)
					}
					fold.Attempt++
					active := log.List("").Calls[0]
					if active.Status != EphemeralStatusRunning || active.Fold == nil || *active.Fold != want {
						t.Fatalf("during validation: %+v", active)
					}
					active.Fold.Pass++
					detail, ok := log.Get(active.ID)
					if !ok || detail.Fold == nil || *detail.Fold != want {
						t.Fatalf("active snapshot was shared: %+v", detail)
					}
					detail.Fold.Pass++
					return tc.wantErr
				},
			})
			if err != tc.wantErr || validations != 1 || (err == nil && reply != tc.raw) || (err != nil && reply != "") {
				t.Fatalf("Execute = (%q, %v), validations = %d", reply, err, validations)
			}
			checkEphemeralOutput(t, captured, 8, 0)
			if len(metered) != 1 || metered[0].Output != 8 {
				t.Fatalf("metered %+v, captured %+v", metered, captured)
			}
			*captured.ThoughtTokens = 0
			want.Validation = "accepted"
			row := log.List("").Calls[0]
			if err != nil {
				want.Validation = "rejected"
				if row.Status != EphemeralStatusFailed || !row.Flags.Rejected || row.ErrorCode == nil || *row.ErrorCode != "rejected_summary" {
					t.Fatalf("rejection = %+v", row)
				}
			} else if row.Status != EphemeralStatusSucceeded || row.Flags.Rejected || row.ErrorCode != nil {
				t.Fatalf("success = %+v", row)
			}
			checkEphemeralOutput(t, row.Usage, 8, 0)
			if row.Fold == nil || *row.Fold != want {
				t.Fatalf("fold %+v usage %+v", row.Fold, row.Usage)
			}
			row.Fold.Pass++
			*row.Usage.VisibleOutputTokens = 1
			detail, ok := log.Get(row.ID)
			checkEphemeralOutput(t, detail.Usage, 8, 0)
			if !ok || detail.Fold == nil || *detail.Fold != want {
				t.Fatalf("completed snapshot was shared: %+v", detail)
			}
			if tc.raw == secret && (!detail.Flags.Redacted || detail.Output == nil || detail.Error == nil || strings.Contains(detail.Output.Text, secret) || strings.Contains(detail.Error.Text, secret)) {
				t.Fatalf("rejection was not redacted")
			}
		})
	}
}

func TestEphemeralFoldAbortDiscardsText(t *testing.T) {
	t.Parallel()
	typed := &backendTurnError{Message: "provider failure"}
	for _, tc := range []struct {
		name    string
		final   bool
		turnErr error
		status  EphemeralCallStatus
	}{
		{"partial", false, nil, EphemeralStatusFailed},
		{"final", true, nil, EphemeralStatusFailed},
		{"failure", true, typed, EphemeralStatusFailed},
		{"cancellation", false, context.Canceled, EphemeralStatusCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := []Event{{Live: &wslive.Event{Kind: wslive.KindReply, Text: "discard", Final: tc.final}}}
			events = append(events, ephemeralACPResult("cancelled", map[string]int{"outputTokens": 5, "thoughtTokens": 2})...)
			events[len(events)-1].TurnErrorVal = tc.turnErr
			pool := ephemeralFoldPool(t, events, nil)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			var captured *EphemeralCallUsage
			reply, err := pool.Execute(ctx, EphemeralRequest{
				Acquire: AcquireSpec{Harness: BackendAgy}, fold: &EphemeralFoldDiagnostics{},
				captureUsage:  func(u *EphemeralCallUsage) { captured = u },
				validateReply: func(string) error { t.Fatal("aborted reply reached validation"); return nil },
			})
			if err == nil || reply != "" || (tc.turnErr != nil && err != tc.turnErr) {
				t.Fatalf("Execute = (%q, %v)", reply, err)
			}
			row := pool.CallLog().List("").Calls[0]
			checkEphemeralOutput(t, captured, 2, 3)
			if row.Status != tc.status || row.Flags.Rejected || row.Fold == nil || row.Fold.Validation != "failed" || captured.Output != 5 {
				t.Fatalf("audit %+v, usage %+v", row, captured)
			}
		})
	}
}

func TestEphemeralACPTokenUsageBreakdown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                     string
		usage                    map[string]any
		output, thought, visible int64
	}{
		{"reported zero", map[string]any{"outputTokens": 0, "thoughtTokens": 0}, 0, 0, 0},
		{"visible only", map[string]any{"outputTokens": 8, "thoughtTokens": 0}, 8, 0, 8},
		{"mixed", map[string]any{"outputTokens": 8, "thoughtTokens": 5}, 8, 5, 3},
		{"unknown", map[string]any{"outputTokens": 8}, 8, -1, -1},
		{"null", map[string]any{"outputTokens": 8, "thoughtTokens": nil}, 8, -1, -1},
		{"malformed", map[string]any{"outputTokens": 8, "thoughtTokens": "bad"}, 8, -1, -1},
		{"inconsistent", map[string]any{"outputTokens": 8, "thoughtTokens": 9}, 8, -1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var metered []TokenUsageDelta
			pool := ephemeralFoldPool(t, ephemeralACPResult("end_turn", tc.usage), func(d TokenUsageDelta) { metered = append(metered, d) })
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if _, err := pool.Execute(ctx, EphemeralRequest{Acquire: AcquireSpec{Harness: BackendAgy}}); err != nil {
				t.Fatal(err)
			}
			row := pool.CallLog().List("").Calls[0]
			u := row.Usage
			if row.Fold != nil || u == nil || u.Output != tc.output || (tc.output == 0 && len(metered) != 0) || (tc.output > 0 && (len(metered) != 1 || metered[0].Output != tc.output)) {
				t.Fatalf("usage %+v, metered %+v", u, metered)
			}
			if tc.thought < 0 {
				if u.ThoughtTokens != nil || u.VisibleOutputTokens != nil {
					t.Fatalf("unexpected breakdown: %+v", u)
				}
			} else {
				checkEphemeralOutput(t, u, tc.thought, tc.visible)
			}
		})
	}
}
