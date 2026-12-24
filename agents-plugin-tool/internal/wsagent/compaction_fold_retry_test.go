package wsagent

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

const retryFoldReply = `{"current_work":"recovered"}`

// retryFoldRun scripts one reply or error per attempt and records every
// prompt, attempt log, retry log and backoff request. Sleep never waits.
type retryFoldRun struct {
	prompts, logs []string
	delays        []time.Duration
}

func (h *retryFoldRun) fold(t *testing.T, script ...func() (string, error)) summaryFold {
	t.Helper()
	f := newFoldDriver(foldDriverRequest(BackendCodex), externalFoldInput(externalRotationInput{span: hintDeltaSpan("")}), 128_000,
		func(_ context.Context, r EphemeralRequest) (string, error) {
			h.prompts = append(h.prompts, r.Prompt)
			if len(h.prompts) > len(script) {
				t.Fatalf("unexpected attempt %d", len(h.prompts))
			}
			return script[len(h.prompts)-1]()
		})
	f.Log = func(step, detail string) {
		if step != "attempt" {
			h.logs = append(h.logs, step+":"+detail)
		}
	}
	f.Sleep = func(ctx context.Context, d time.Duration) error {
		h.delays = append(h.delays, d)
		return ctx.Err()
	}
	return f
}

func retryFail(err error) func() (string, error) { return func() (string, error) { return "", err } }
func retryReply(raw string) func() (string, error) {
	return func() (string, error) { return raw, nil }
}
func repeatStep(n int, step func() (string, error)) []func() (string, error) {
	return slices.Repeat([]func() (string, error){step}, n)
}

func checkRetryDelays(t *testing.T, got []time.Duration, want ...time.Duration) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("backoffs=%v want %v", got, want)
	}
}

func TestSummaryFoldRetryTransientBackoffRecovers(t *testing.T) {
	t.Parallel()
	for name, err := range map[string]error{
		"start_failed": ephemeralStartError{errors.New("spawn hiccup")},
		"turn_failed":  errors.New("backend hiccup"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var h retryFoldRun
			script := append(repeatStep(4, retryFail(err)), retryReply(retryFoldReply))
			r := runSummaryFold(context.Background(), h.fold(t, script...))
			if !r.Accepted || r.Attempts != 5 || len(h.prompts) != 5 || r.HadRejection {
				t.Fatalf("result=%+v calls=%d logs=%v", r, len(h.prompts), h.logs)
			}
			checkRetryDelays(t, h.delays, time.Second, 2*time.Second, 4*time.Second, 8*time.Second)
			for _, p := range h.prompts[1:] {
				if p != h.prompts[0] {
					t.Fatal("transient retry changed the prompt")
				}
			}
			joined := strings.Join(h.logs, "\n")
			if strings.Count(joined, "retry "+name) != 4 || strings.Contains(joined, "rule=nonempty_usable") {
				t.Fatalf("transient retries must log their class only: %s", joined)
			}
		})
	}
}

func TestSummaryFoldRetryPermanentAbortsFirstAttempt(t *testing.T) {
	t.Parallel()
	slotCodes := []string{
		claudeSlotUnauthenticated, "codex_slot_unauthenticated", "pirpc_slot_auth_corrupt",
		"pirpc_slot_provider_unauthenticated", "account_slot_not_found", "account_slot_unsupported", "slot_unauthenticated",
	}
	cases := map[string]error{
		"closed pool":         ephemeralStartError{fmt.Errorf("acquire: %w", ErrEphemeralPoolClosed)},
		"disabled harness":    ephemeralStartError{permanentStartCause{errEphemeralHarnessPolicy, fmt.Errorf("harness codex: %w", wsconfig.ErrDisabledHarness)}},
		"policy read failure": ephemeralStartError{permanentStartCause{errEphemeralHarnessPolicy, errors.New("read harness policy: io")}},
		"unknown harness":     ephemeralStartError{permanentStartCause{errEphemeralUnknownHarness, errors.New("no backend")}},
		"invalid schema":      ephemeralStartError{permanentStartCause{errEphemeralInvalidSchema, errors.New("bad schema")}},
		"werk http":           &werk.HTTPError{Status: 401},
		"werk failed":         &werk.FailedError{Code: "server_error"},
		"werk transient":      &werk.TransientError{Err: errors.New("reset")},
		"werk stream cut":     fmt.Errorf("turn: %w", werk.ErrStreamCut),
		"superseded":          fmt.Errorf("fold: %w", errSummarySuperseded),
	}
	for _, code := range slotCodes {
		cases["slot "+code] = ephemeralStartError{fmt.Errorf("start: %w", errors.New(code))}
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var h retryFoldRun
			r := runSummaryFold(context.Background(), h.fold(t, retryFail(err)))
			if r.Accepted || r.Outcome != "mechanical" || r.Attempts != 1 || len(h.prompts) != 1 || len(h.delays) != 0 {
				t.Fatalf("result=%+v calls=%d delays=%v", r, len(h.prompts), h.delays)
			}
			if strings.Contains(strings.Join(h.logs, "\n"), "retry ") {
				t.Fatalf("permanent failure retried: %v", h.logs)
			}
		})
	}
}

// Deterministic pre-send refusals from a real pool abort without a retry.
func TestSummaryFoldRetryRealPoolStartRefusals(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"invalid schema", "unknown harness", "closed pool"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool := scriptedFoldPool(t)
			req := foldDriverRequest(BackendAgy)
			switch name {
			case "invalid schema":
				req.ResponseSchema = []byte(`{`)
			case "unknown harness":
				req.Acquire.Harness = "no-such-harness"
			case "closed pool":
				if err := pool.Close(); err != nil {
					t.Fatal(err)
				}
			}
			pool.summaryWindowCache().Observe(summaryWindowKey(req.Acquire), 128_000)
			var delays []time.Duration
			r := runSummaryFold(context.Background(), summaryFold{
				Pool: pool, Request: req, Input: externalFoldInput(externalRotationInput{span: hintDeltaSpan("")}),
				Sleep: func(_ context.Context, d time.Duration) error { delays = append(delays, d); return nil },
			})
			if r.Accepted || r.Class != "start_failed" || r.Attempts != 1 || len(delays) != 0 ||
				!isPermanentSummaryError(context.Background(), r.Err) || !errors.Is(r.Err, ErrEphemeralStartFailed) {
				t.Fatalf("result=%+v delays=%v", r, delays)
			}
		})
	}
}

func TestSummaryFoldRetryTimeoutCeilings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		class string
		err   error
		calls int
		waits []time.Duration
	}{
		{"phase1_timeout", ErrResponseStartTimeout, summaryFoldResponseStartMaxAttempts, []time.Duration{time.Second, 2 * time.Second}},
		{"phase2_timeout", ErrInferenceTimeout, summaryFoldInferenceMaxAttempts, []time.Duration{2 * time.Second}},
	} {
		t.Run(tc.class, func(t *testing.T) {
			t.Parallel()
			var h retryFoldRun
			r := runSummaryFold(context.Background(), h.fold(t, repeatStep(tc.calls, retryFail(tc.err))...))
			if r.Accepted || r.Class != tc.class || r.Attempts != tc.calls || len(h.prompts) != tc.calls {
				t.Fatalf("result=%+v calls=%d", r, len(h.prompts))
			}
			checkRetryDelays(t, h.delays, tc.waits...)
			for _, p := range h.prompts[1:] {
				if p != h.prompts[0] {
					t.Fatal("timeout retry gained a repair suffix")
				}
			}
		})
	}
}

func TestSummaryFoldRetryUnknownKeyCarriesCanonicalKeys(t *testing.T) {
	t.Parallel()
	var h retryFoldRun
	bad := `{"current_work":"new","bogusSECRET":"v"}`
	script := append(repeatStep(4, retryReply(bad)), retryReply(retryFoldReply))
	r := runSummaryFold(context.Background(), h.fold(t, script...))
	if !r.Accepted || r.Attempts != 5 || !r.HadRejection || len(h.delays) != 0 {
		t.Fatalf("result=%+v delays=%v logs=%v", r, h.delays, h.logs)
	}
	for _, p := range h.prompts[1:] {
		base, suffix, found, valid := parseFoldRetrySuffix(p)
		if !found || !valid || base != h.prompts[0] || !strings.HasSuffix(suffix, foldCanonicalKeyClause) ||
			!strings.Contains(suffix, "reason=unknown_key") || strings.Contains(suffix, "bogusSECRET") {
			t.Fatalf("retry suffix lacks canonical key guidance: %q", suffix)
		}
	}
	if len(foldCanonicalKeyClause) == 0 || strings.Contains(foldCanonicalKeyClause, "bogus") {
		t.Fatalf("clause=%q", foldCanonicalKeyClause)
	}
}

func TestSummaryFoldRetryMixedSequenceCapped(t *testing.T) {
	t.Parallel()
	var h retryFoldRun
	r := runSummaryFold(context.Background(), h.fold(t,
		retryFail(ErrResponseStartTimeout), retryReply(`{}`), retryFail(errors.New("hiccup")),
		retryFail(ErrInferenceTimeout), retryFail(ErrResponseStartTimeout),
	))
	if r.Accepted || r.Attempts != summaryFoldMaxAttemptsPerWindow || len(h.prompts) != summaryFoldMaxAttemptsPerWindow {
		t.Fatalf("result=%+v calls=%d", r, len(h.prompts))
	}
	// Each class indexes its own schedule; the rejection waits for nothing,
	// and the fifth attempt ends the window before the second phase1 wait.
	checkRetryDelays(t, h.delays, time.Second, time.Second, 2*time.Second)
}

func TestSummaryFoldRetrySuffixFollowsLatestRejection(t *testing.T) {
	t.Parallel()
	var h retryFoldRun
	dup := `{"current_work":"a","current_work":"b"}`
	r := runSummaryFold(context.Background(), h.fold(t,
		retryFail(ErrResponseStartTimeout), retryReply(dup), retryFail(errors.New("hiccup")), retryReply(retryFoldReply),
	))
	if !r.Accepted || r.Attempts != 4 {
		t.Fatalf("result=%+v logs=%v", r, h.logs)
	}
	if h.prompts[1] != h.prompts[0] {
		t.Fatal("a pure timeout retry must carry no suffix")
	}
	_, after, found, valid := parseFoldRetrySuffix(h.prompts[2])
	_, again, found2, valid2 := parseFoldRetrySuffix(h.prompts[3])
	if !found || !valid || !found2 || !valid2 || after != again ||
		!strings.Contains(after, "reason=duplicate_key") || !strings.HasSuffix(after, foldCanonicalKeyClause) {
		t.Fatalf("turn_failed retry lost the latest rejection suffix: %q vs %q", after, again)
	}
	joined := strings.Join(h.logs, "\n")
	if strings.Count(joined, "rule=nonempty_usable") != 1 || !strings.Contains(joined, "retry phase1_timeout") ||
		!strings.Contains(joined, "retry turn_failed") {
		t.Fatalf("retry logs=%s", joined)
	}
}

func TestSummaryFoldRetryBackoffCancelAbortsImmediately(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var h retryFoldRun
	f := h.fold(t, retryFail(errors.New("hiccup")))
	f.Sleep = func(ctx context.Context, d time.Duration) error {
		h.delays = append(h.delays, d)
		cancel()
		return ctx.Err()
	}
	r := runSummaryFold(ctx, f)
	if r.Accepted || r.Class != "canceled" || r.Outcome != "mechanical" || r.Attempts != 1 || len(h.prompts) != 1 {
		t.Fatalf("result=%+v calls=%d", r, len(h.prompts))
	}
	checkRetryDelays(t, h.delays, time.Second)

	// A Sleep that fails on its own also ends the fold as canceled.
	var h2 retryFoldRun
	f2 := h2.fold(t, retryFail(errors.New("hiccup")))
	f2.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if r := runSummaryFold(context.Background(), f2); r.Class != "canceled" || r.Attempts != 1 {
		t.Fatalf("result=%+v", r)
	}
}

func TestSummaryFoldRetryOuterDeadlineFallsBack(t *testing.T) {
	t.Parallel()
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	var h retryFoldRun
	r := runSummaryFold(foldDeadlineContext{base}, h.fold(t, func() (string, error) {
		cancel()
		return "", ErrResponseStartTimeout
	}))
	if r.Accepted || r.Outcome != "mechanical" || r.Class != "canceled" || r.Attempts != 1 || len(h.delays) != 0 ||
		!strings.Contains(strings.Join(h.logs, "\n"), "stopped:fold_deadline") {
		t.Fatalf("result=%+v logs=%v", r, h.logs)
	}
}

func TestIsPermanentSummaryError(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	bg := context.Background()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"nil", bg, nil, false},
		{"plain", bg, errors.New("hiccup"), false},
		{"start failed", bg, ephemeralStartError{errors.New("spawn")}, false},
		{"response start timeout", bg, ErrResponseStartTimeout, false},
		{"inference timeout", bg, ErrInferenceTimeout, false},
		{"wrapped deadline", bg, fmt.Errorf("attempt: %w", context.DeadlineExceeded), false},
		{"caller ctx ended", canceled, errors.New("hiccup"), true},
		{"superseded", bg, errSummarySuperseded, true},
		{"pool closed", bg, ErrEphemeralPoolClosed, true},
		{"disabled harness", bg, fmt.Errorf("x: %w", wsconfig.ErrDisabledHarness), true},
		{"policy", bg, permanentStartCause{errEphemeralHarnessPolicy, errors.New("read")}, true},
		{"unknown harness", bg, ephemeralStartError{permanentStartCause{errEphemeralUnknownHarness, errors.New("x")}}, true},
		{"invalid schema", bg, ephemeralStartError{permanentStartCause{errEphemeralInvalidSchema, errors.New("x")}}, true},
		{"budget", bg, errSummaryFoldBudget, true},
		{"werk unavailable", bg, errWerkSummaryUnavailable, true},
		{"werk turn", bg, &werk.HTTPError{Status: 500}, true},
		{"fixed code", bg, fmt.Errorf("start: %w", errors.New("codex_slot_auth_corrupt")), true},
		{"code substring only", bg, errors.New("provider says codex_slot_auth_corrupt"), false},
	} {
		if got := isPermanentSummaryError(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: isPermanentSummaryError=%t want %t", tc.name, got, tc.want)
		}
	}
}

func TestPooledSummaryFailureDetailSharesFixedCodes(t *testing.T) {
	t.Parallel()
	for code := range summaryFixedErrorCodes {
		err := ephemeralStartError{fmt.Errorf("start: %w", errors.New(code))}
		if got := pooledSummaryFailureDetail("start_failed", err); got != "start_failed reason="+code {
			t.Errorf("detail=%q for %s", got, code)
		}
		if !isPermanentSummaryError(context.Background(), err) {
			t.Errorf("fixed code %s not permanent", code)
		}
	}
	for _, code := range []string{"codex_slot_unauthenticated", "pirpc_slot_unauthenticated", claudeSlotAuthCorrupt, "account_slot_unsupported"} {
		if !summaryFixedErrorCodes[code] {
			t.Errorf("fixed table lacks %s", code)
		}
	}
	if got := pooledSummaryFailureDetail("turn_failed", errors.New("secret provider text")); got != "turn_failed reason=unclassified_error" {
		t.Fatalf("detail=%q", got)
	}
}

func TestSummaryFoldSleepCanceledReturnsImmediately(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A canceled context must return before any timer could fire.
	if err := summaryFoldSleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("summaryFoldSleep=%v", err)
	}
	if err := summaryFoldSleep(context.Background(), 0); err != nil {
		t.Fatalf("zero wait=%v", err)
	}
}

func TestSummaryFoldBudgetFormula(t *testing.T) {
	t.Parallel()
	rs, inf := 30*time.Second, 3*time.Minute
	perPass := summaryFoldInferenceMaxAttempts*(rs+inf) + summaryFoldFastRetryHeadroom
	if got, want := summaryFoldBudget(0, rs, inf), summaryProbeTimeout+summaryFoldMaxPasses*perPass; got != want {
		t.Fatalf("budget=%v want %v", got, want)
	}
	if got, want := summaryFoldBudget(3, rs, inf), summaryProbeTimeout+3*perPass; got != want {
		t.Fatalf("3-pass budget=%v want %v", got, want)
	}
	if summaryFoldFastRetryHeadroom != 2*time.Minute || summaryFoldMaxAttemptsPerWindow != 5 ||
		summaryFoldResponseStartMaxAttempts != 3 || summaryFoldInferenceMaxAttempts != 2 {
		t.Fatal("retry constants drifted")
	}
}

// Every production summaryFold literal must wire a backoff Sleep: the zero
// value retries without waiting and is reserved for tests.
func TestSummaryFoldProductionSitesWireSleep(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var sites []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			if id, ok := lit.Type.(*ast.Ident); !ok || id.Name != "summaryFold" {
				return true
			}
			pos := fset.Position(lit.Pos()).String()
			sites = append(sites, pos)
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, isIdent := kv.Key.(*ast.Ident); isIdent && key.Name == "Sleep" {
					if v, isIdent := kv.Value.(*ast.Ident); !isIdent || v.Name != "nil" {
						return true
					}
				}
			}
			t.Errorf("%s: summaryFold literal lacks a non-nil Sleep", pos)
			return true
		})
	}
	if len(sites) != 3 {
		t.Fatalf("expected the three production fold sites, found %v", sites)
	}
}
