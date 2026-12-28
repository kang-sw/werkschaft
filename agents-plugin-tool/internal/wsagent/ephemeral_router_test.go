package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Classifications through a real pool: the accepted verdict reaches only its
// own finished detail, next to the unchanged redacted reply.
func TestEphemeralCallLogRouterRealPoolVerdict(t *testing.T) {
	f := newSilentFixture(t)
	r, id := f.runner, f.lead.ReplyID
	token, _ := r.issueToken("synthetic-worker", "")
	if token == "" {
		t.Fatal("no live token")
	}
	var pool *EphemeralPool
	replies := make(chan string, 1)
	backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(idx, true)
		p.onSend = func(fp *fakeEphemeralProcess, _ string) {
			open := pool.CallLog().List("").Calls[0]
			if d, ok := pool.CallLog().Get(open.ID); !ok || d.Status != EphemeralStatusRunning || d.RouterVerdict != nil {
				t.Errorf("open call = %s, verdict %+v", d.Status, d.RouterVerdict)
			}
			fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: <-replies, Final: true}}
			fp.events <- Event{TurnEnd: true}
		}
		return p
	}}
	pool = NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
		LiveTokens: r.LiveTokens,
	})
	defer func() { _ = pool.Close() }()
	enableRouter(t, r, id, true)
	r.SetUserRouter(pool, nil)

	const rationale = "파서 위치 조회 "
	var ids []string
	cases := []struct {
		name, raw string
		want      *wsdashboard.RouterVerdict
	}{
		{"explore", withRouterReason(routerDecision("explore_new"), `"`+rationale+token+`"`),
			&wsdashboard.RouterVerdict{Route: "explore_new", Confidence: "high", RouteReason: rationale + wsredact.Mask}},
		{"no reason", routerDecision("explore_new"),
			&wsdashboard.RouterVerdict{Route: "explore_new", Confidence: "high"}},
		{"both overrides", withRouterReason(routerDelivery("explore_new", "low", true, "steer"), `"why"`),
			&wsdashboard.RouterVerdict{Route: "lead", Confidence: "low", Mixed: true, OverrideReason: []string{"mixed", "non_high_confidence"}, RouteReason: "why"}},
		{"rejected", strings.TrimSuffix(withRouterReason(routerDecision("explore_new"), `"`+rationale+token+`"`), "}"), nil},
		{"lead", routerDecision("lead"), &wsdashboard.RouterVerdict{Route: "lead", Confidence: "high"}},
	}
	for _, tc := range cases {
		replies <- tc.raw
		route := r.ClassifyPageInput(context.Background(), id, routerQuestion("Where is the parser?"))
		if (route != nil) != (tc.want != nil) {
			t.Fatalf("%s: route = %T", tc.name, route)
		}
		callID := pool.CallLog().List(id).Calls[0].ID
		ids = append(ids, callID)
		d, ok := pool.CallLog().Get(callID)
		if !ok || !reflect.DeepEqual(d.RouterVerdict, tc.want) {
			t.Fatalf("%s: verdict = %+v, want %+v", tc.name, d.RouterVerdict, tc.want)
		}
		wantStatus := EphemeralStatusSucceeded
		if tc.want == nil {
			wantStatus = EphemeralStatusFailed
		}
		if d.Status != wantStatus || d.Flags.Rejected != (tc.want == nil) {
			t.Fatalf("%s: status = %s, rejected = %t", tc.name, d.Status, d.Flags.Rejected)
		}
		if output := strings.ReplaceAll(tc.raw, token, wsredact.Mask); d.Output == nil || d.Output.Text != output {
			t.Fatalf("%s: output is not the redacted reply", tc.name)
		}
	}

	// A reader owns its copy, including the override list.
	d, _ := pool.CallLog().Get(ids[2])
	d.RouterVerdict.Route, d.RouterVerdict.OverrideReason[0] = "changed", "changed"
	for i, tc := range cases {
		if d, ok := pool.CallLog().Get(ids[i]); !ok || !reflect.DeepEqual(d.RouterVerdict, tc.want) {
			t.Fatalf("%s: retained verdict changed to %+v", tc.name, d.RouterVerdict)
		}
	}

	list, err := json.Marshal(pool.CallLog().List(""))
	if err != nil {
		t.Fatal(err)
	}
	skips, err := json.Marshal(r.RouterPreExecute(id))
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"list": string(list), "skips": string(skips)} {
		for _, leak := range []string{"router_verdict", "route_reason", "override_reason", strings.TrimSpace(rationale), token} {
			if strings.Contains(raw, leak) {
				t.Errorf("%s holds verdict data", name)
			}
		}
	}
}

// Only a router request whose own hook accepted the reply keeps a verdict,
// even when a caller filled one anyway.
func TestEphemeralCallLogRouterVerdictScope(t *testing.T) {
	t.Parallel()
	backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(idx, true)
		p.onSend = func(fp *fakeEphemeralProcess, text string) {
			if text == "fail" {
				fp.events <- Event{TurnEnd: true, TurnError: "failed"}
				return
			}
			fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "ok", Final: true}}
			fp.events <- Event{TurnEnd: true}
		}
		return p
	}}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
	})
	t.Cleanup(func() { _ = pool.Close() })
	accept := func(string) error { return nil }
	reject := func(string) error { return ErrSchemaViolation }
	for _, tc := range []struct {
		name, role, prompt string
		validate           func(string) error
		fails, kept        bool
	}{
		{"accepted", "user-message-router", "go", accept, false, true},
		{"other role", "tier-router", "go", accept, false, false},
		{"no role", "", "go", accept, false, false},
		{"not validated", "user-message-router", "go", nil, false, false},
		{"rejected", "user-message-router", "go", reject, true, false},
		{"failed turn", "user-message-router", "fail", accept, true, false},
	} {
		verdict := &wsdashboard.RouterVerdict{Route: "lead", Confidence: "high", Mixed: true, OverrideReason: []string{"mixed"}, RouteReason: "why"}
		_, err := pool.Execute(context.Background(), EphemeralRequest{
			Acquire: AcquireSpec{Harness: BackendClaude, Model: "haiku", Mode: PureOneShot}, Prompt: tc.prompt,
			Attribution: EphemeralAttribution{Role: tc.role}, validateReply: tc.validate, routerVerdict: verdict,
		})
		if (err != nil) != tc.fails || (tc.name == "rejected" && !errors.Is(err, ErrSchemaViolation)) {
			t.Fatalf("%s: Execute error = %v", tc.name, err)
		}
		// The request's own copy is no longer shared with the log.
		verdict.Route, verdict.OverrideReason[0] = "changed", "changed"
		d, ok := pool.CallLog().Get(pool.CallLog().List("").Calls[0].ID)
		if !ok || (d.RouterVerdict != nil) != tc.kept {
			t.Fatalf("%s: verdict = %+v, want kept %t", tc.name, d.RouterVerdict, tc.kept)
		}
		if tc.kept && (d.RouterVerdict.Route != "lead" || d.RouterVerdict.OverrideReason[0] != "mixed") {
			t.Fatalf("%s: log shares the request verdict: %+v", tc.name, d.RouterVerdict)
		}
		if !tc.kept {
			if raw, err := json.Marshal(d); err != nil || strings.Contains(string(raw), "router_verdict") {
				t.Fatalf("%s: detail JSON has a verdict field (%v)", tc.name, err)
			}
		}
	}
}

// Every verdict field counts toward the body-byte cap and leaves the total
// again on eviction.
func TestEphemeralCallLogRouterVerdictBytes(t *testing.T) {
	t.Parallel()
	verdict := &wsdashboard.RouterVerdict{
		Route: "lead", Confidence: "low", Mixed: true,
		OverrideReason: []string{"mixed", "non_high_confidence"}, RouteReason: strings.Repeat("가", 40),
	}
	const size = 2 + 4 + 3 + 1 + 5 + 19 + 120 // output, then each verdict field
	log := NewEphemeralCallLog(50, 400, time.Now)
	finish := func(output string, v *wsdashboard.RouterVerdict) string {
		id := log.begin(EphemeralRequest{})
		log.finish(id, ephemeralFinishSpec{status: EphemeralStatusSucceeded, output: output, routerVerdict: v})
		return id
	}
	check := func(when string, bytes int, evicted uint64) {
		t.Helper()
		if log.completedBodyBytes != bytes || log.evictedCount != evicted {
			t.Fatalf("%s: %d bytes, %d evicted, want %d and %d", when, log.completedBodyBytes, log.evictedCount, bytes, evicted)
		}
	}
	oldest := finish("ok", verdict)
	check("first", size, 0)
	finish("ok", verdict)
	check("second", 2*size, 0)
	finish("ok", verdict)
	check("third", 2*size, 1)
	if _, ok := log.Get(oldest); ok {
		t.Fatal("oldest verdict survived the byte cap")
	}
	plain := strings.Repeat("x", 200)
	finish(plain, nil)
	check("plain", size+200, 2)
	finish(plain, nil)
	check("only plain", 400, 3)
}
