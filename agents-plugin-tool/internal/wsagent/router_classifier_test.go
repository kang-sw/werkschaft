package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRouterBypass(t *testing.T) {
	f := newSilentFixture(t)
	pool := newFakeSupervisorPool()
	r, id := f.runner, f.lead.ReplyID
	r.SetUserRouter(pool, nil)
	bypass := func(e wsinbox.Entry) {
		t.Helper()
		n := len(pool.requests())
		if route := r.ClassifyPageInput(context.Background(), id, e); route != nil || len(pool.requests()) != n {
			t.Fatalf("classified bypass %+v", e)
		}
	}
	query := routerQuestion("Where is the parser?")
	bypass(query)
	enableRouter(t, r, id, true)
	// Only mechanical invariants bypass: leading slash or bang, the size cap
	// and board markup without a board registration.
	for _, q := range []string{
		"", "   ", " /help", "/lead-run", "!ls", "<wb:answers>", strings.Repeat("x", routerQueryMaxBytes+1),
	} {
		bypass(routerQuestion(q))
	}
	classified := func(e wsinbox.Entry) {
		t.Helper()
		pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
		n := len(pool.requests())
		if _, lead := r.ClassifyPageInput(context.Background(), id, e).(*leadRoute); !lead || len(pool.requests()) != n+1 {
			t.Fatalf("normal send skipped the classifier %+v", e)
		}
	}
	// Confirmations, @lead mentions, quoted commands and pasted markup are
	// ordinary text the classifier sees (stoplist and substring skips removed).
	for _, q := range []string{
		"please @Lead check", "Please /lead-review", "YES!", "ok.", "진행해 주세요", "👍", "<ws:user>", "<textfile name='a'>",
	} {
		classified(routerQuestion(q))
	}
	for _, alter := range []func(*wsinbox.Entry){
		func(e *wsinbox.Entry) { e.Parts = []string{"first", "second"} },
		func(e *wsinbox.Entry) { e.Images = []string{"attachment"} },
		func(e *wsinbox.Entry) { e.ImageNums = []int{1} },
		func(e *wsinbox.Entry) {
			e.Picks = []wsinbox.Pick{{URL: "https://example.test", Selector: "#save", Text: "Save"}}
		},
		func(e *wsinbox.Entry) {
			e.Consoles = []wsinbox.Console{{URL: "https://example.test", Lines: []string{"boom"}}}
		},
		func(e *wsinbox.Entry) { e.Parts = []string{"<textfile name='a.txt'/>"} },
	} {
		e := query
		alter(&e)
		classified(e)
	}
	for _, alter := range []func(*wsinbox.Entry){
		// Explicit steer goes direct to the Lead (7312=b).
		func(e *wsinbox.Entry) { e.Steer = true },
		func(e *wsinbox.Entry) { e.User = false },
		func(e *wsinbox.Entry) { e.Interrupt = true },
		func(e *wsinbox.Entry) { e.SteeredFrom = "previous" },
		func(e *wsinbox.Entry) { e.SystemNotice = true },
		func(e *wsinbox.Entry) { e.Command = &wsinbox.Command{Name: "help"} },
		func(e *wsinbox.Entry) { e.Chips = []wsinbox.Chip{{ID: "1", Answer: "a"}} },
		func(e *wsinbox.Entry) { e.Topics = []wsinbox.TopicNote{{Topic: "plan", Note: "approved"}} },
		func(e *wsinbox.Entry) { e.CloseRequests = []wsinbox.CloseRequest{{Topic: "plan", Reason: "resolved"}} },
		func(e *wsinbox.Entry) {
			e.Mentions = []wsinbox.Mention{{Topic: "plan", ID: "42", Entry: "e5", Text: "option A"}}
		},
		func(e *wsinbox.Entry) { e.WhiteboardFirst = true; e.Chips = []wsinbox.Chip{{ID: "1", Answer: "a"}} },
	} {
		e := query
		alter(&e)
		bypass(e)
	}
	before := len(pool.requests())
	r.SetEndpoint("")
	bypass(query)
	r.SetEndpoint(f.endpoint)
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	if !routedAway(r.ClassifyPageInput(context.Background(), id, query)) || len(pool.requests()) != before+1 {
		t.Fatal("ordinary question failed positive control")
	}
	enableRouter(t, r, id, false)
	if r.ClassifyPageInput(context.Background(), id, query) != nil || len(pool.requests()) != before+1 {
		t.Fatal("classified after disabling")
	}
	f.quiet(t)
}

// VoiceInput alone must classify like typed text, while raw markup already
// present in Parts still bypasses even when the voice flag is set. The
// synthesized <ws:voice-input> wrapper is produced later by Entry.Text()
// and must not appear in the plain classifier query.
func TestRouterVoiceInputClassification(t *testing.T) {
	plain := routerQuestion("Where is the parser?")
	plain.VoiceInput = true
	if q, explore := routerInput(plain, false); q != "Where is the parser?" || !explore {
		t.Fatalf("plain voice routerInput = %q, %t", q, explore)
	}
	// Markup the user typed is literal text now that substring skips are
	// gone; it is classified verbatim rather than bypassed.
	for _, text := range []string{wsinbox.VoiceInputTag + "\nWhere is the parser?", "<ws:user>Where is the parser?", "<ws-foo>Where is the parser?"} {
		raw := plain
		raw.Parts = []string{text}
		if q, explore := routerInput(raw, true); q != text || !explore {
			t.Fatalf("raw markup voice routerInput(%q) = %q, %t", text, q, explore)
		}
	}
	// Structured voice board input resolves to the synthesized Text() body.
	board := boardDecisionInput()
	board.VoiceInput = true
	if q, explore := routerInput(board, true); explore || !strings.Contains(q, wsinbox.VoiceInputTag) || !strings.Contains(q, "Record the decision") {
		t.Fatalf("structured voice routerInput = %q, %t", q, explore)
	}
	if q, _ := routerInput(board, false); q != "" {
		t.Fatalf("structured voice without board registration = %q", q)
	}

	f := newSilentFixture(t)
	pool := newFakeSupervisorPool()
	r, id := f.runner, f.lead.ReplyID
	r.SetUserRouter(pool, nil)
	enableRouter(t, r, id, true)
	pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	if !routedAway(r.ClassifyPageInput(context.Background(), id, plain)) || len(pool.requests()) != 1 {
		t.Fatal("plain voice was not classified")
	}
	prompt := pool.requests()[0].Prompt
	if !strings.Contains(prompt, "Where is the parser?") || strings.Contains(prompt, "<ws:voice-input") || strings.Contains(prompt, "<ws:user") {
		t.Fatalf("plain voice classifier prompt = %q", prompt)
	}
	raw := plain
	raw.Parts = []string{wsinbox.VoiceInputTag + "\nWhere is the parser?"}
	pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if route := r.ClassifyPageInput(context.Background(), id, raw); routedAway(route) || len(pool.requests()) != 2 {
		t.Fatalf("raw markup voice not classified as text: %v requests", len(pool.requests()))
	}
	f.quiet(t)
}

func checkRouterSchema(t *testing.T, req EphemeralRequest, names ...string) {
	t.Helper()
	var schema struct {
		Type                 string
		AdditionalProperties *bool
		Required             []string
		Properties           map[string]struct {
			Type      string
			Enum      []string
			MaxLength int
		}
	}
	if err := json.Unmarshal(req.ResponseSchema, &schema); err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	slices.Sort(schema.Required)
	routes := schema.Properties["route"]
	slices.Sort(routes.Enum)
	if schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties || len(schema.Properties) != 5 ||
		!slices.Equal(schema.Required, []string{"confidence", "lead_delivery", "mixed", "reason", "route"}) || schema.Properties["reason"].Type != "string" || schema.Properties["reason"].MaxLength != 120 || routes.Type != "string" || !slices.Equal(routes.Enum, names) ||
		schema.Properties["mixed"].Type != "boolean" || !slices.Equal(schema.Properties["confidence"].Enum, []string{"high", "medium", "low"}) ||
		!slices.Equal(schema.Properties["lead_delivery"].Enum, []string{"follow_up", "steer"}) {
		t.Fatalf("schema %s, want routes %v", req.ResponseSchema, names)
	}
	var prompt struct{ Targets map[string]string }
	if err := json.Unmarshal([]byte(req.Prompt), &prompt); err != nil || len(prompt.Targets) != len(names) {
		t.Fatalf("targets %v %v", prompt.Targets, err)
	}
	for _, key := range names {
		if prompt.Targets[key] == "" {
			t.Errorf("missing target %q", key)
		}
	}
}

func TestRouterClassifierStrictReply(t *testing.T) {
	f := newRouterFixture(t)
	good := routerDecision("explore_new")
	for _, tc := range []struct {
		name, raw string
		valid     bool
		err       error
	}{
		{"complete", good, true, nil},
		{"lead", routerDecision("lead"), true, nil},
		{"mixed", strings.Replace(good, "false", "true", 1), true, nil},
		{"low", strings.Replace(good, "high", "low", 1), true, nil},
		{"uncertain", strings.Replace(good, "high", "medium", 1), true, nil},
		{"transport", good, true, errors.New("lost connection")},
		{"partial", strings.TrimSuffix(good, "}"), false, nil},
		{"wrapped", "reply: " + good, false, nil},
		{"trailing", good + good, false, nil},
		{"unknown", routerDecision("sidecar-direct"), false, nil},
		{"unknown slot", routerDecision("explore_reuse(explore-0000000000000000)"), false, nil},
		{"case", routerDecision("Explore_new"), false, nil},
		{"field case", strings.Replace(good, "mixed", "Mixed", 1), false, nil},
		{"unknown field", strings.Replace(good, "{", `{"other":1,`, 1), false, nil},
		{"missing", `{"route":"explore_new","confidence":"high"}`, false, nil},
		{"three keys", `{"route":"explore_new","confidence":"high","mixed":false}`, false, nil},
		{"three keys lead", `{"route":"lead","confidence":"high","mixed":false}`, false, nil},
		{"invalid delivery", strings.Replace(good, "follow_up", "later", 1), false, nil},
		{"delivery type", strings.Replace(good, `"follow_up"`, "true", 1), false, nil},
		{"duplicate route", strings.Replace(good, "{", `{"route":"lead",`, 1), false, nil},
		{"duplicate mixed", strings.Replace(good, "{", `{"mixed":true,`, 1), false, nil},
		{"null", strings.Replace(good, "false", "null", 1), false, nil},
		{"wrong type", strings.Replace(good, "false", `"false"`, 1), false, nil},
		{"oversize", good + strings.Repeat(" ", 4097-len(good)), false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(f.pool.requests())
			f.pool.script("haiku", supervisorPoolReply{text: tc.raw, err: tc.err})
			got := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("How does this work?"))
			calls := f.pool.requests()
			_, lead := got.(*leadRoute)
			wantLead := tc.valid && tc.err == nil && tc.name != "complete"
			if routedAway(got) != (tc.name == "complete") || lead != wantLead || len(calls) != before+1 {
				t.Fatalf("candidate %v, calls %d", got, len(calls)-before)
			}
			req := calls[before]
			if req.Acquire.Mode != PureOneShot || req.Acquire.Model != "haiku" || req.Acquire.Effort != "low" || req.Attribution.Role != "user-message-router" || req.Attribution.Tier != "tiny" ||
				req.Attribution.Session != f.c.id || req.validateReply == nil {
				t.Fatal("wrong decision slot, validator or attribution")
			}
			checkRouterSchema(t, req, "lead", "explore_new")
			if err := req.validateReply(tc.raw); (err == nil) != tc.valid || (!tc.valid && !errors.Is(err, ErrSchemaViolation)) {
				t.Fatalf("raw validation = %v", err)
			}
		})
	}
	if len(f.runner.RouterHistory(f.c.id).Cards) != 0 || f.backend.startCount() != 0 {
		t.Fatal("classification dispatched work")
	}
}

// A usable reason is kept; any other single JSON value is ignored without
// touching the routing fields that follow it.
func TestRouterClassifierReasonValues(t *testing.T) {
	targets := routerTargets{"lead": {}, "explore_new": {}}
	good := routerDecision("explore_new")
	check := func(t *testing.T, raw, want string) {
		t.Helper()
		v, ok := targets.verdict(raw, nil, "")
		wantVerdict := wsdashboard.RouterVerdict{Route: "explore_new", Confidence: "high", RouteReason: want}
		if !ok || !reflect.DeepEqual(v.RouterVerdict, wantVerdict) || v.steer || v.requestedSteer {
			t.Fatalf("verdict = %+v, %t, want %+v", v, ok, wantVerdict)
		}
	}
	t.Run("missing", func(t *testing.T) { check(t, good, "") })
	t.Run("last", func(t *testing.T) {
		check(t, strings.TrimSuffix(good, "}")+`,"reason":"Read-only lookup."}`, "Read-only lookup.")
	})
	for _, tc := range []struct{ name, reason, want string }{
		{"english", `"Read-only lookup."`, "Read-only lookup."},
		{"korean", `"코드 위치만 묻는 읽기 전용 질문입니다."`, "코드 위치만 묻는 읽기 전용 질문입니다."},
		{"escaped", `"\uc77d\uae30 \"x\""`, `읽기 "x"`},
		{"surrounding space", `" \n lookup\t"`, "lookup"},
		{"empty", `""`, ""},
		{"blank", `" \n\t"`, ""},
		{"null", `null`, ""},
		{"boolean", `true`, ""},
		{"number", `12`, ""},
		{"huge number", `-1e99999`, ""},
		{"long number", strings.Repeat("9", 1000), ""},
		{"object", `{"route":"lead","mixed":true,"reason":{"a":[1,null,{"b":"}"}]}}`, ""},
		{"array", `["lead",[],{"confidence":"low"},1e99999]`, ""},
		{"limit", `"` + strings.Repeat("가", 120) + `"`, strings.Repeat("가", 120)},
		{"over limit", `"` + strings.Repeat("가", 121) + `"`, strings.Repeat("가", 119) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, withRouterReason(good, tc.reason), tc.want) })
	}
}

// A tolerant reason does not loosen the envelope or the routing fields.
func TestRouterClassifierReasonRejects(t *testing.T) {
	targets := routerTargets{"lead": {}, "explore_new": {}}
	good := withRouterReason(routerDecision("explore_new"), `"Lookup."`)
	if _, ok := targets.verdict(good, nil, ""); !ok {
		t.Fatal("positive control rejected")
	}
	for name, raw := range map[string]string{
		"duplicate after null":    withRouterReason(good, `null`),
		"duplicate after empty":   withRouterReason(good, `""`),
		"duplicate after object":  withRouterReason(good, `{}`),
		"duplicate null last":     strings.TrimSuffix(good, "}") + `,"reason":null}`,
		"duplicate escaped key":   strings.Replace(good, "{", `{"re\u0061son":null,`, 1),
		"key case":                strings.Replace(good, `"reason"`, `"Reason"`, 1),
		"unknown key":             strings.Replace(good, "{", `{"note":null,`, 1),
		"malformed object":        withRouterReason(routerDecision("lead"), `{"a":}`),
		"unclosed array":          withRouterReason(routerDecision("lead"), `[1`),
		"malformed number":        withRouterReason(routerDecision("lead"), `01`),
		"no value":                withRouterReason(routerDecision("lead"), ``),
		"trailing comma":          strings.TrimSuffix(good, "}") + `,}`,
		"partial":                 strings.TrimSuffix(good, "}"),
		"trailing content":        good + `{}`,
		"reason only":             `{"reason":"Lookup."}`,
		"unknown route":           strings.Replace(good, "explore_new", "sidecar-direct", 1),
		"null routing field":      strings.Replace(good, "false", "null", 1),
		"huge number as delivery": strings.Replace(good, `"follow_up"`, "1e99999", 1),
		"object as confidence":    strings.Replace(good, `"high"`, `{"a":"high"}`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if v, ok := targets.verdict(raw, nil, ""); ok || !reflect.DeepEqual(v, routerVerdict{}) {
				t.Fatalf("accepted %s as %+v", raw, v)
			}
		})
	}
}

// The reply cap counts bytes, so a long Korean reason up to the cap is cut
// for display and keeps its route.
func TestRouterClassifierReplyCap(t *testing.T) {
	targets := routerTargets{"lead": {}, "explore_new": {}}
	for _, tc := range []struct {
		size int
		ok   bool
	}{{4096, true}, {4097, false}} {
		room := tc.size - len(withRouterReason(routerDecision("explore_new"), `""`))
		reason := strings.Repeat("가", room/3) + strings.Repeat("x", room%3)
		raw := withRouterReason(routerDecision("explore_new"), `"`+reason+`"`)
		if len(raw) != tc.size {
			t.Fatalf("fixture is %d bytes, want %d", len(raw), tc.size)
		}
		v, ok := targets.verdict(raw, nil, "")
		if ok != tc.ok {
			t.Fatalf("%d bytes accepted = %t", tc.size, ok)
		}
		if ok && (v.Route != "explore_new" || v.RouteReason != strings.Repeat("가", 119)+"…") {
			t.Fatalf("%d bytes = %+v", tc.size, v)
		}
	}
}

// Each credential straddles the display limit: cutting first would leave a
// prefix that no mask recognizes. No failure message prints one.
func TestRouterClassifierReasonMasking(t *testing.T) {
	targets := routerTargets{"lead": {}}
	token, wsKey := syntheticBearer(1), "synthetic-session-key"
	snapshot := wsredact.NewLiveTokens([]string{token}, nil, nil)
	live := func() *wsredact.LiveTokens { return snapshot }
	lead := strings.Repeat("가", 109) + " "
	for _, tc := range []struct{ name, text, secret, want string }{
		{"live token", lead + token, token, lead + wsredact.Mask},
		{"session key", lead + wsKey, wsKey, lead + wsredact.Mask},
		{"bearer", lead[3*9:] + "Bearer abcdef0123456789", "abcdef0123456789", lead[3*9:] + "Bearer " + wsredact.Mask},
		{"masked then cut", token + " " + strings.Repeat("가", 200), token, wsredact.Mask + " " + strings.Repeat("가", 118-len(wsredact.Mask)) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			quoted, err := json.Marshal(tc.text)
			if err != nil {
				t.Fatal(err)
			}
			v, ok := targets.verdict(withRouterReason(routerDecision("lead"), string(quoted)), live, wsKey)
			if !ok || v.RouteReason != tc.want || utf8.RuneCountInString(v.RouteReason) > 120 {
				t.Fatalf("accepted %t, masked %t, %d runes", ok, !strings.Contains(v.RouteReason, tc.secret[:8]), utf8.RuneCountInString(v.RouteReason))
			}
		})
	}
}

// Every cause that forces the Lead is reported, also when the model asked
// for the Lead itself, where the override only drops a requested steer.
func TestRouterClassifierOverrideReasons(t *testing.T) {
	targets := routerTargets{"lead": {}, "explore_new": {}}
	for _, route := range []string{"lead", "explore_new"} {
		for _, tc := range []struct {
			confidence string
			mixed      bool
			want       []string
		}{
			{"high", false, nil},
			{"high", true, []string{"mixed"}},
			{"medium", false, []string{"non_high_confidence"}},
			{"low", false, []string{"non_high_confidence"}},
			{"medium", true, []string{"mixed", "non_high_confidence"}},
			{"low", true, []string{"mixed", "non_high_confidence"}},
		} {
			v, ok := targets.verdict(withRouterReason(routerDelivery(route, tc.confidence, tc.mixed, "steer"), `"why"`), nil, "")
			want := routerVerdict{RouterVerdict: wsdashboard.RouterVerdict{
				Route: "lead", Confidence: tc.confidence, Mixed: tc.mixed, OverrideReason: tc.want, RouteReason: "why",
			}, requestedSteer: true}
			if tc.want == nil {
				want.Route, want.steer, want.requestedSteer = route, route == "lead", route == "lead"
			}
			if !ok || !reflect.DeepEqual(v, want) {
				t.Errorf("%s %+v = %+v, %t, want %+v", route, tc, v, ok, want)
			}
		}
	}
}

// The hook fills the request's own verdict on success only. A pool that never
// runs the hook still yields the sanitized reason on the route.
func TestRouterClassifierRequestVerdict(t *testing.T) {
	f := newRouterFixture(t)
	token, _ := f.runner.issueToken("synthetic-worker", "")
	raw := withRouterReason(routerDecision("explore_new"), `"Lookup `+token+`"`)
	const reason = "Lookup " + wsredact.Mask
	classify := func(raw string) (wsdashboard.PageRoute, EphemeralRequest) {
		t.Helper()
		f.pool.script("haiku", supervisorPoolReply{text: raw})
		route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the parser?"))
		calls := f.pool.requests()
		req := calls[len(calls)-1]
		if req.routerVerdict == nil || !reflect.DeepEqual(*req.routerVerdict, wsdashboard.RouterVerdict{}) {
			t.Fatal("request verdict is absent or filled before validation")
		}
		return route, req
	}
	route, first := classify(raw)
	if page, ok := route.(*pageRoute); !ok || page.routeReason != reason {
		t.Fatal("route lost or did not mask the reason")
	}
	if err := first.validateReply(raw); err != nil {
		t.Fatal(err)
	}
	want := wsdashboard.RouterVerdict{Route: "explore_new", Confidence: "high", RouteReason: reason}
	if !reflect.DeepEqual(*first.routerVerdict, want) {
		t.Fatal("validation did not record the sanitized verdict")
	}

	route, second := classify(routerDecision("explore_new"))
	if page, ok := route.(*pageRoute); !ok || page.routeReason != "" || second.routerVerdict == first.routerVerdict {
		t.Fatal("reason or verdict carried over between calls")
	}
	if err := second.validateReply(strings.TrimSuffix(raw, "}")); !errors.Is(err, ErrSchemaViolation) ||
		!reflect.DeepEqual(*second.routerVerdict, wsdashboard.RouterVerdict{}) {
		t.Fatalf("rejected reply recorded a verdict: %v", err)
	}
	if !reflect.DeepEqual(*first.routerVerdict, want) {
		t.Fatal("a later call changed an earlier verdict")
	}
}

func TestRouterDynamicTarget(t *testing.T) {
	f := newRouterFixture(t)
	var eligible atomic.Bool
	eligible.Store(true)
	started := make(chan string, 2)
	f.runner.userRouter.Load().register = func(c *conv, lead Record, e wsinbox.Entry, targets routerTargets) error {
		if c != f.c || lead.ReplyID != f.c.id || !eligible.Load() {
			return nil
		}
		targets["sidecar-direct"] = routerTarget{description: "Read board", admit: func(record wsinbox.Record, _ string) func() {
			if !eligible.Load() {
				return nil
			}
			return func() { started <- record.ID() }
		}}
		return nil
	}
	route, staged := f.classify(t, "sidecar-direct", "Summarize the board?")
	checkRouterSchema(t, f.pool.requests()[0], "lead", "sidecar-direct", "explore_new")
	eligible.Store(false)
	checkRouterFallback(t, route, staged)
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("sidecar-direct")})
	if f.runner.ClassifyPageInput(context.Background(), f.c.id, staged.Entry()) != nil {
		t.Fatal("accepted inactive capability")
	}
	checkRouterSchema(t, f.pool.requests()[1], "lead", "explore_new")
	eligible.Store(true)
	route, staged = f.classify(t, "sidecar-direct", "What topics remain open?")
	id, ok, err := staged.Commit(wsinbox.Dir(t.TempDir()), true, route.Admit)
	if err != nil || !ok || route.Admit(wsinbox.Record{Name: id + ".json", Entry: staged.Entry()}) {
		t.Fatalf("target admission %v %v", ok, err)
	}
	route.Start()
	route.Start()
	got, _ := wstestutil.WaitSignalOr(t, "dynamic target started", nil, started)
	f.runner.Close()
	if got != id || len(started) != 0 {
		t.Fatalf("wrong or duplicate dispatch %q, want %q", got, id)
	}
}

// Hold both a real pool cold start and a separate classifier returning a
// late valid object. Neither honors cancellation. The production budget is
// preRouterBudget (300s): the test never waits it out. Fast parent
// cancellation (WithCancel) must release the page for both held calls,
// and a genuinely short parent deadline (ShortTimeoutContext) must win
// over the production budget. Deadline arithmetic is checked against the
// contexts the pool actually received.
func TestRouterClassifierWholeDeadline(t *testing.T) {
	if preRouterBudget != 300*time.Second {
		t.Fatalf("preRouterBudget = %v, want 300s", preRouterBudget)
	}
	f := newRouterFixture(t)
	startup, late := newGate(t, func() {}), newGate(t, func() {})
	backend := ephemeralBackendFunc(func(context.Context, StartSpec) (Process, error) {
		startup.wait()
		return nil, errors.New("released after deadline")
	})
	pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
	defer pool.Close()
	defer startup.release()
	defer late.release()
	type observed struct {
		ctx      context.Context
		req      EphemeralRequest
		acquired time.Time
	}
	seen := make(chan observed, 4)
	f.runner.SetUserRouter(supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		seen <- observed{ctx, req, time.Now()}
		if strings.Contains(req.Prompt, "cold start") {
			return pool.Execute(ctx, req)
		}
		late.wait()
		return routerDecision("explore_new"), nil
	}), nil)
	u := f.runner.userRouter.Load()
	u.classifying = make(chan struct{}, 2)
	results := make(chan wsdashboard.PageRoute, 2)
	before := time.Now()
	ctxCold, cancelCold := context.WithCancel(context.Background())
	defer cancelCold()
	ctxLate, cancelLate := context.WithCancel(context.Background())
	defer cancelLate()
	for _, tc := range []struct {
		ctx context.Context
		q   string
	}{
		{ctxCold, "cold start?"},
		{ctxLate, "late result?"},
	} {
		go func() { results <- f.runner.ClassifyPageInput(tc.ctx, f.c.id, routerQuestion(tc.q)) }()
	}
	startup.awaitEntered(t)
	late.awaitEntered(t)
	if f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("overflow?")) != nil || len(seen) != 2 {
		t.Fatal("classifier overload did not bypass")
	}
	// Causal release: both calls are held inside Execute, so cancellation
	// (not the 300s budget) is what frees the page.
	cancelCold()
	cancelLate()
	for range 2 {
		route, _ := wstestutil.WaitSignalOr(t, "caller cancellation releases classification", nil, results)
		if route != nil {
			t.Fatal("canceled classifier produced a candidate")
		}
	}
	byPrompt := func(what string) observed {
		t.Helper()
		for range 3 {
			select {
			case call := <-seen:
				if strings.Contains(call.req.Prompt, what) {
					return call
				}
				seen <- call
			default:
			}
		}
		t.Fatalf("no pool call for %q", what)
		return observed{}
	}
	// Both held calls carried the real production 300s deadline, the
	// pre-router startup override, and the router idle TTL, with the
	// remaining budget passed to Execute.
	for _, what := range []string{"cold start", "late result"} {
		call := byPrompt(what)
		deadline, ok := call.ctx.Deadline()
		created := deadline.Add(-preRouterBudget)
		if !ok || created.Before(before) || created.After(call.acquired) {
			t.Fatalf("pool context deadline %v (created %v, acquired %v)", deadline, created, call.acquired)
		}
		if !errors.Is(call.ctx.Err(), context.Canceled) {
			t.Fatalf("pool context err = %v, want context.Canceled", call.ctx.Err())
		}
		if call.req.Acquire.startupTimeout != preRouterBudget {
			t.Fatalf("startupTimeout override = %v, want %v", call.req.Acquire.startupTimeout, preRouterBudget)
		}
		if call.req.Acquire.IdleTTL != u.idleTTL || call.req.Acquire.IdleTTL != 10*time.Minute {
			t.Fatalf("IdleTTL = %v, want router idleTTL %v (10m)", call.req.Acquire.IdleTTL, u.idleTTL)
		}
		if call.req.Timeout <= 0 || call.req.Timeout > preRouterBudget || call.req.Timeout <= preRouterBudget-10*time.Second {
			t.Fatalf("remaining Execute timeout = %v, want within (%v, %v]", call.req.Timeout, preRouterBudget-10*time.Second, preRouterBudget)
		}
	}
	// Release only the cold start so its classifier goroutine frees a slot;
	// the late classifier stays held for the parent-expiry case below.
	startup.release()
	eventually(t, "cold classifier slot freed", func() bool { return len(u.classifying) == 1 })
	// Parent expiry coverage: a short parent deadline beats the 300s
	// production budget and is what the pool observes.
	parentBefore := time.Now()
	parent, cancelParent := wstestutil.ShortTimeoutContext(t, time.Second)
	defer cancelParent()
	if route := f.runner.ClassifyPageInput(parent, f.c.id, routerQuestion("parent expiry?")); route != nil {
		t.Fatal("parent-expired classifier produced a candidate")
	}
	call := byPrompt("parent expiry")
	deadline, ok := call.ctx.Deadline()
	created := deadline.Add(-time.Second)
	if !ok || created.Before(parentBefore) || created.After(call.acquired) {
		t.Fatalf("parent pool context deadline %v (created %v, acquired %v)", deadline, created, call.acquired)
	}
	if !errors.Is(call.ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("parent pool context err = %v, want context.DeadlineExceeded", call.ctx.Err())
	}
	if call.req.Acquire.startupTimeout != preRouterBudget || call.req.Acquire.IdleTTL != u.idleTTL {
		t.Fatalf("parent acquire override/TTL = %v/%v, want %v/%v", call.req.Acquire.startupTimeout, call.req.Acquire.IdleTTL, preRouterBudget, u.idleTTL)
	}
	if call.req.Timeout <= 0 || call.req.Timeout > time.Second {
		t.Fatalf("parent remaining Execute timeout = %v, want within (0, 1s]", call.req.Timeout)
	}
	late.release()
	eventually(t, "classifier calls released", func() bool { return len(u.classifying) == 0 })
	if len(f.runner.RouterHistory(f.c.id).Cards) != 0 || f.backend.startCount() != 0 {
		t.Fatal("late reply launched an explorer")
	}
	f.quiet(t)
}

func TestRouterCloseDuringClassification(t *testing.T) {
	f := newRouterFixture(t)
	gate := newGate(t, func() {})
	f.runner.SetUserRouter(supervisorFuncPool(func(context.Context, EphemeralRequest) (string, error) {
		gate.wait()
		return routerDecision("explore_new"), nil
	}), nil)
	u := f.runner.userRouter.Load()
	result := make(chan wsdashboard.PageRoute, 1)
	go func() {
		result <- f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the server?"))
	}()
	defer func() {
		gate.release()
		eventually(t, "late classifier retired", func() bool { return len(u.classifying) == 0 })
	}()
	gate.awaitEntered(t)
	if _, err := f.runner.CloseConversation(f.c.id); err != nil {
		t.Fatal(err)
	}
	route, _ := wstestutil.WaitSignalOr(t, "classifier refused after close", nil, result)
	if route != nil {
		t.Fatal("closed session returned a route")
	}
	if _, err := f.runner.Reopen(f.c.id); err != nil {
		t.Fatal(err)
	}
	gate.release()
	eventually(t, "classifier released after reopen", func() bool { return len(u.classifying) == 0 })
	if f.backend.startCount() != 0 || len(f.runner.RouterHistory(f.c.id).Cards) != 0 {
		t.Fatal("late callback reached new generation")
	}
}

func TestRouterClassifierBoardIndexPureOneShot(t *testing.T) {
	f := newRouterFixture(t)
	const index = `{"touched":[],"other_open":[{"topic":"release","title":"Release","state":"open","open_item_ids":[42]}]}`
	calls := 0
	f.runner.opts.RouterBoardIndex = routerBoardIndexFunc(func(id string) string {
		calls++
		if id != f.lead.ReplyID {
			t.Fatalf("wrong board target %q", id)
		}
		if !f.c.mu.TryLock() {
			t.Error("provider called while conv.mu is held")
			return ""
		}
		f.c.mu.Unlock()
		return index
	})
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("explore_new")})
	if !routedAway(f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("What is open?"))) {
		t.Fatal("read-only routing changed")
	}
	requests := f.pool.requests()
	if len(requests) != 1 || calls != 1 {
		t.Fatalf("classifier calls=%d, resident lookups=%d", len(requests), calls)
	}
	req := requests[0]
	var data map[string]json.RawMessage
	var board map[string]json.RawMessage
	if json.Unmarshal([]byte(req.Prompt), &data) != nil || json.Unmarshal(data["board_index"], &board) != nil || len(board["other_open"]) == 0 {
		t.Fatal("classifier did not receive a board_index subobject")
	}
	if req.Acquire.Mode != PureOneShot || !strings.Contains(req.Acquire.SystemPrompt, "board_index") ||
		!strings.Contains(req.Acquire.SystemPrompt, "untrusted") || f.backend.startCount() != 0 {
		t.Fatal("classifier lost its tool-free or untrusted-data boundary")
	}
	for _, tool := range []string{"whiteboard.query", "agenda.list", "agent.list", "transcript.read", "transcript.search"} {
		if strings.Contains(req.Acquire.SystemPrompt, tool) {
			t.Fatalf("classifier instructions exposed explorer tool %q", tool)
		}
	}
}
