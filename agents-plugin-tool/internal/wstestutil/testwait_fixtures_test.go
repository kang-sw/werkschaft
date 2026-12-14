package wstestutil

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"strings"
	"testing"
)

func testwaitFixture(body string) string { return "package sample\nimport tm \"time\"\n" + body }

// testwaitFixtureAll aliases every guarded import so alias resolution is
// exercised by default.
func testwaitFixtureAll(body string) string {
	return "package sample\nimport (tm \"time\"; cx \"context\"; ws \"github.com/kang-sw/devenv/internal/wstestutil\")\n" + body
}

// testwaitFixtureSites scans one source and renders each site as
// "rule/kind call" for exact comparison.
func testwaitFixtureSites(t *testing.T, path, src string) []string {
	t.Helper()
	scan := scanTestwaitSources(map[string][]byte{path: []byte(src)})
	if len(scan.errors) > 0 {
		t.Fatal(scan.errors)
	}
	got := []string{}
	for _, site := range scan.sites {
		got = append(got, site.Rule+"/"+site.Kind+" "+site.Call)
	}
	return got
}

func checkTestwaitFixtureSites(t *testing.T, path, src string, want ...string) {
	t.Helper()
	got := testwaitFixtureSites(t, path, src)
	if want == nil {
		want = []string{}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// testwaitFixtureEval evaluates the argument of probe(...) in sample_test.go.
func testwaitFixtureEval(t *testing.T, inputs map[string][]byte) string {
	t.Helper()
	_, sources, scan := parseTestwaitSources(inputs)
	if len(scan.errors) > 0 {
		t.Fatal(scan.errors)
	}
	constants := newTestwaitConstants(sources)
	got := "no probe"
	for _, s := range sources {
		if s.path != "sample_test.go" {
			continue
		}
		ast.Inspect(s.file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "probe" {
					got = constants.eval(s, call.Args[0], 0, map[string]bool{}).ExactString()
				}
			}
			return true
		})
	}
	return got
}

func TestTestwaitSleepAfterAndImportFixtures(t *testing.T) {
	// Every time.After is guarded, whatever its duration; keys keep the
	// pre-261214 normalized text.
	for _, tc := range []struct{ name, body, want string }{
		{"alias sleep", `func TestX(){ tm.Sleep(2*tm.Second) }`, "sleep/violation tm.Sleep(2 * tm.Second)"},
		{"short after", `func TestX(){ <-tm.After(999*tm.Millisecond) }`, "after/violation tm.After(999 * tm.Millisecond)"},
		{"boundary after", `func TestX(){ <-tm.After(tm.Second) }`, "after/violation tm.After(tm.Second)"},
		{"long after", `func TestX(){ <-tm.After(2*tm.Second) }`, "after/violation tm.After(2 * tm.Second)"},
		{"zero after", `func TestX(){ <-tm.After(0) }`, "after/violation tm.After(0)"},
		{"parameter after", `func wait(delay tm.Duration){ <-tm.After(delay) }`, "after/violation tm.After(delay)"},
		{"production constant after", `func TestX(){ <-tm.After(productionDelay) }`, "after/violation tm.After(productionDelay)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkTestwaitFixtureSites(t, "sample_test.go", testwaitFixture(tc.body), tc.want)
		})
	}
	t.Run("shadowed time", func(t *testing.T) {
		checkTestwaitFixtureSites(t, "sample_test.go", testwaitFixture(`func TestX(tm interface{ Sleep(tm.Duration) }){tm.Sleep(0)}`))
	})
	t.Run("host and tag filtering", func(t *testing.T) {
		for _, source := range []string{
			"package sample\nimport \"time\"\nfunc TestX(){time.Sleep(0)}",
			"//go:build windows && heavy\n\npackage sample\nimport \"time\"\nfunc TestX(){time.Sleep(0)}",
		} {
			checkTestwaitFixtureSites(t, "sample_windows_test.go", source, "sleep/violation time.Sleep(0)")
		}
	})
	t.Run("dot imports", func(t *testing.T) {
		for _, tc := range []struct{ imp, label string }{
			{`. "time"`, "time"}, {`. "context"`, "context"}, {`. "github.com/kang-sw/devenv/internal/wstestutil"`, "wstestutil"},
		} {
			for _, tags := range []string{"", "//go:build timing\n\n"} {
				scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(tags + "package sample\nimport " + tc.imp + "\nfunc TestX(){}")})
				if len(scan.errors) != 1 || !strings.Contains(scan.errors[0], "dot import of "+tc.label) {
					t.Fatalf("%s: %+v", tc.imp, scan)
				}
			}
		}
	})
}

func TestTestwaitConstantEvaluatorFixtures(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"arithmetic", `const delay = (3*tm.Second)/4; func TestX(){ probe(delay) }`, "750000000"},
		{"integer truncation", `const delay = tm.Second/3*3; func TestX(){ probe(delay) }`, "999999999"},
		{"local", `func TestX(){const delay = tm.Second/2; probe(delay)}`, "500000000"},
		{"nested local", `func TestX(){const a=tm.Second; {const b=a/2; probe(b)}}`, "500000000"},
		{"implicit const", `const(a=tm.Second/2;b); func TestX(){ probe(b) }`, "500000000"},
		{"iota", `const(a=(iota+1)*tm.Second/4;b); func TestX(){ probe(b) }`, "500000000"},
		{"shift", `func TestX(){ const a = tm.Duration(1<<8)*tm.Millisecond; probe(a) }`, "256000000"},
		{"float", `func TestX(){ probe(.5*tm.Second) }`, "500000000"},
		{"negative", `func TestX(){ probe(-tm.Second) }`, "-1000000000"},
		{"parameter", `func wait(delay tm.Duration){ probe(delay) }`, "unknown"},
		{"production constant", `func TestX(){ probe(productionDelay) }`, "unknown"},
		{"shadowed constant", `const delay=tm.Second/2; func TestX(delay tm.Duration){ probe(delay) }`, "unknown"},
		{"invalid arithmetic", `const delay=tm.Second/0; func TestX(){ probe(delay) }`, "unknown"},
		{"cyclic", `const a=b; const b=a; func TestX(){ probe(a) }`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := testwaitFixtureEval(t, map[string][]byte{"sample_test.go": []byte(testwaitFixture(tc.body))}); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestTestwaitCrossFileAndPlatformConstants(t *testing.T) {
	for _, tc := range []struct{ name, second, want string }{
		{"shared", "", "500000000"},
		{"same value", "const delay=500_000_000", "500000000"},
		{"conflicting platform", "const delay=2*tm.Second", "unknown"},
		{"unknown platform", "const delay=productionDelay", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := map[string][]byte{
				"sample_windows_test.go": []byte(testwaitFixture("const delay=tm.Second/2")),
				"sample_test.go":         []byte(testwaitFixture("func TestX(){ probe(delay) }")),
			}
			if tc.second != "" {
				sources["sample_linux_test.go"] = []byte(testwaitFixture(tc.second))
			}
			if got := testwaitFixtureEval(t, sources); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
	t.Run("external test package", func(t *testing.T) {
		got := testwaitFixtureEval(t, map[string][]byte{
			"sample_windows_test.go": []byte(testwaitFixture("const delay=tm.Second/2")),
			"sample_test.go":         []byte("package sample_test\nimport \"time\"\nfunc TestX(){ probe(delay) }"),
		})
		if got != "unknown" {
			t.Fatalf("external test package leaked constants: %s", got)
		}
	})
}

func TestTestwaitTimingBuildImplication(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"timing", true}, {"heavy && timing", true}, {"windows && (heavy || long) && timing", true},
		{"timing || (timing && heavy)", true}, {"!(!timing)", true},
		{"heavy || timing", false}, {"!timing", false}, {"!heavy || timing", false},
		{"windows && heavy", false}, {"(timing && windows) || linux", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			expr, err := constraint.Parse("//go:build " + tc.expr)
			if err != nil {
				t.Fatal(err)
			}
			if got := requiresTag(expr, "timing"); got != tc.want {
				t.Fatalf("got %v", got)
			}
			scan := scanTestwaitSources(map[string][]byte{"sample_timing_test.go": []byte("//go:build " + tc.expr + "\n\n" + testwaitFixture("func TestX(){tm.Sleep(0)}"))})
			want := "violation"
			if tc.want {
				want = "timing"
			}
			if len(scan.sites) != 1 || scan.sites[0].Kind != want {
				t.Fatalf("scan=%+v", scan)
			}
		})
	}
	// A timing-looking filename alone has no exemption.
	scan := scanTestwaitSources(map[string][]byte{"sample_timing_test.go": []byte(testwaitFixture("func TestX(){tm.Sleep(0)}"))})
	if scan.sites[0].Kind != "violation" {
		t.Fatal(scan)
	}
	for _, tc := range []struct{ tags, want string }{
		{"// +build timing\n\n", "timing"},
		{"// +build heavy\n// +build timing\n\n", "timing"},
		{"// +build heavy timing\n\n", "violation"},
	} {
		scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(tc.tags + testwaitFixture("func TestX(){tm.Sleep(0)}"))})
		if len(scan.sites) != 1 || scan.sites[0].Kind != tc.want {
			t.Fatalf("legacy build expression: %+v", scan)
		}
	}
	// Timing exempts every rule, not only Sleep/After.
	checkTestwaitFixtureSites(t, "sample_test.go", "//go:build timing\n\n"+testwaitFixtureAll(`func TestX(t *testing.T){ tm.NewTimer(tm.Second); cx.WithTimeout(ctx, tm.Second); ws.Deadline(t, tm.Second) }`),
		"timer/timing tm.NewTimer(tm.Second)",
		"context-timeout/timing cx.WithTimeout(ctx, tm.Second)",
		"positive-budget/timing ws.Deadline(t, tm.Second)")
}

func TestTestwaitBrowserBuildExemptsContextRulesOnly(t *testing.T) {
	body := `func TestX(t *testing.T){
	cx.WithTimeout(ctx, 30*tm.Second)
	cx.WithDeadline(ctx, deadline)
	tm.Sleep(0)
	<-tm.After(tm.Second)
	tm.NewTimer(tm.Second)
	for d := tm.Now().Add(tm.Second); tm.Now().Before(d); {}
	ws.Deadline(t, tm.Second)
}`
	for _, tc := range []struct {
		tags    string
		browser bool
	}{
		{"//go:build browser\n\n", true}, {"//go:build browser && windows\n\n", true}, {"// +build browser\n\n", true},
		{"//go:build browser || heavy\n\n", false}, {"//go:build !browser\n\n", false}, {"", false},
	} {
		t.Run(strings.TrimSpace(tc.tags), func(t *testing.T) {
			ctxKind := "violation"
			if tc.browser {
				ctxKind = "browser"
			}
			checkTestwaitFixtureSites(t, "sample_browser_test.go", tc.tags+testwaitFixtureAll(body),
				"context-timeout/"+ctxKind+" cx.WithTimeout(ctx, 30*tm.Second)",
				"context-deadline/"+ctxKind+" cx.WithDeadline(ctx, deadline)",
				"sleep/violation tm.Sleep(0)",
				"after/violation tm.After(tm.Second)",
				"timer/violation tm.NewTimer(tm.Second)",
				"now-add/violation tm.Now().Add(tm.Second)",
				"positive-budget/violation ws.Deadline(t, tm.Second)")
		})
	}
}

func TestTestwaitTimerRuleFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"new timer", `func TestX(){ tm.NewTimer(5*tm.Second) }`, []string{"timer/violation tm.NewTimer(5 * tm.Second)"}},
		{"ticker", `func TestX(){ tm.NewTicker(tm.Millisecond) }`, []string{"timer/violation tm.NewTicker(tm.Millisecond)"}},
		{"tick", `func TestX(){ <-tm.Tick(tm.Millisecond) }`, []string{"timer/violation tm.Tick(tm.Millisecond)"}},
		{"after func abbreviates callback", `func TestX(){ tm.AfterFunc(tm.Second, func(){ panic("x") }) }`, []string{"timer/violation tm.AfterFunc(tm.Second, func(...) {...})"}},
		{"nested callback", `func TestX(){ tm.AfterFunc(tm.Second, wrap(func(){})) }`, []string{"timer/violation tm.AfterFunc(tm.Second, ...)"}},
		{"sanctioned wait deadline", `func TestX(t *testing.T){ tm.NewTimer(tm.Until(ws.WaitDeadline(t))) }`, []string{"timer/sanctioned tm.NewTimer(tm.Until(ws.WaitDeadline(t)))"}},
		{"sanctioned zero deadline", `func TestX(t *testing.T){ tm.NewTimer(tm.Until(ws.Deadline(t, 0))) }`, []string{"timer/sanctioned tm.NewTimer(tm.Until(ws.Deadline(t, 0)))"}},
		{"positive deadline", `func TestX(t *testing.T){ tm.NewTimer(tm.Until(ws.Deadline(t, 5*tm.Second))) }`, []string{
			"timer/violation tm.NewTimer(tm.Until(ws.Deadline(t, 5*tm.Second)))", "positive-budget/violation ws.Deadline(t, 5*tm.Second)"}},
		{"arbitrary until", `func TestX(){ tm.NewTimer(tm.Until(deadline)) }`, []string{"timer/violation tm.NewTimer(tm.Until(deadline))"}},
		{"other package", `func TestX(t *testing.T){ tm.NewTimer(tm.Until(other.WaitDeadline(t))) }`, []string{"timer/violation tm.NewTimer(tm.Until(other.WaitDeadline(t)))"}},
		{"shadowed wstestutil", `func TestX(t *testing.T, ws fake){ tm.NewTimer(tm.Until(ws.WaitDeadline(t))) }`, []string{"timer/violation tm.NewTimer(tm.Until(ws.WaitDeadline(t)))"}},
		{"ticker never sanctioned", `func TestX(t *testing.T){ tm.NewTicker(tm.Until(ws.WaitDeadline(t))) }`, []string{"timer/violation tm.NewTicker(tm.Until(ws.WaitDeadline(t)))"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkTestwaitFixtureSites(t, "sample_test.go", testwaitFixtureAll(tc.body), tc.want...)
		})
	}
	t.Run("default import names", func(t *testing.T) {
		src := "package sample\nimport (\"time\"; \"github.com/kang-sw/devenv/internal/wstestutil\")\nfunc TestX(t *testing.T){ time.NewTimer(time.Until(wstestutil.WaitDeadline(t))); time.NewTimer(time.Second) }"
		checkTestwaitFixtureSites(t, "sample_test.go", src, "timer/sanctioned time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))", "timer/violation time.NewTimer(time.Second)")
	})
}

func TestTestwaitContextRuleFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"timeout", `func TestX(){ cx.WithTimeout(cx.Background(), 5*tm.Second) }`, []string{"context-timeout/violation cx.WithTimeout(cx.Background(), 5*tm.Second)"}},
		{"timeout cause", `func TestX(){ cx.WithTimeoutCause(ctx, tm.Second, errX) }`, []string{"context-timeout/violation cx.WithTimeoutCause(ctx, tm.Second, errX)"}},
		{"arbitrary deadline", `func TestX(){ cx.WithDeadline(ctx, deadline) }`, []string{"context-deadline/violation cx.WithDeadline(ctx, deadline)"}},
		{"sanctioned wait deadline", `func TestX(t *testing.T){ cx.WithDeadline(ctx, ws.WaitDeadline(t)) }`, []string{"context-deadline/sanctioned cx.WithDeadline(ctx, ws.WaitDeadline(t))"}},
		{"sanctioned zero deadline", `func TestX(t *testing.T){ cx.WithDeadline(ctx, ws.Deadline(t, 0)) }`, []string{"context-deadline/sanctioned cx.WithDeadline(ctx, ws.Deadline(t, 0))"}},
		{"sanctioned cause", `func TestX(t *testing.T){ cx.WithDeadlineCause(ctx, ws.WaitDeadline(t), errX) }`, []string{"context-deadline/sanctioned cx.WithDeadlineCause(ctx, ws.WaitDeadline(t), errX)"}},
		{"positive deadline", `func TestX(t *testing.T){ cx.WithDeadline(ctx, ws.Deadline(t, 5*tm.Second)) }`, []string{
			"context-deadline/violation cx.WithDeadline(ctx, ws.Deadline(t, 5*tm.Second))", "positive-budget/violation ws.Deadline(t, 5*tm.Second)"}},
		{"shadowed context", `func TestX(cx fake){ cx.WithTimeout(ctx, tm.Second) }`, nil},
		{"cancel only", `func TestX(){ cx.WithCancel(cx.Background()) }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkTestwaitFixtureSites(t, "sample_test.go", testwaitFixtureAll(tc.body), tc.want...)
		})
	}
	t.Run("default import name", func(t *testing.T) {
		src := "package sample\nimport (\"context\"; \"time\")\nfunc TestX(){ context.WithTimeout(context.Background(), time.Second) }"
		checkTestwaitFixtureSites(t, "sample_test.go", src, "context-timeout/violation context.WithTimeout(context.Background(), time.Second)")
	})
}

func TestTestwaitNowAddFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		flagged    bool
	}{
		// Deadline/poll loops: directly or through a local variable.
		{"loop via define", `func TestX(){ deadline := tm.Now().Add(5*tm.Second); for tm.Now().Before(deadline) {} }`, true},
		{"loop clause", `func TestX(){ for d := tm.Now().Add(5*tm.Second); ; { if tm.Now().After(d) { break } } }`, true},
		{"var spec", `func TestX(){ var deadline = tm.Now().Add(tm.Second); if tm.Now().After(deadline) {} }`, true},
		{"assign", `func TestX(){ var deadline tm.Time; deadline = tm.Now().Add(tm.Second); _ = tm.Until(deadline) }`, true},
		{"receiver compare", `func TestX(){ deadline := tm.Now().Add(tm.Second); for !deadline.Before(tm.Now()) {} }`, true},
		{"remaining sub", `func TestX(){ deadline := tm.Now().Add(tm.Second); _ = deadline.Sub(tm.Now()) }`, true},
		{"direct compare", `func TestX(){ for tm.Now().Before(tm.Now().Add(tm.Second)) {} }`, true},
		{"direct until", `func TestX(){ _ = tm.Until(tm.Now().Add(d)) }`, true},
		{"conn deadline", `func TestX(){ conn.SetReadDeadline(tm.Now().Add(5*tm.Second)) }`, true},
		{"non-constant offset", `func wait(d tm.Duration){ deadline := tm.Now().Add(d); for tm.Now().Before(deadline) {} }`, true},
		{"parenthesized", `func TestX(){ deadline := (tm.Now().Add(tm.Second)); for tm.Now().Before((deadline)) {} }`, true},
		// Fixture timestamps and data are never flagged.
		{"negative offset", `func TestX(){ old := tm.Now().Add(-tm.Hour); for tm.Now().Before(old) {} }`, false},
		{"negative product", `func TestX(){ old := tm.Now().Add(-2 * window); _ = info.ModTime().After(old); _ = tm.Until(old) }`, false},
		{"zero constant", `const zero = 0; func TestX(){ _ = tm.Until(tm.Now().Add(zero)) }`, false},
		{"negative constant", `const back = -tm.Minute; func TestX(){ _ = tm.Until(tm.Now().Add(back)) }`, false},
		{"struct field data", `func TestX(){ x := item{expires: tm.Now().Add(tm.Hour)}; _ = tm.Now().After(x.expires) }`, false},
		{"field assignment", `func TestX(){ s.deadline = tm.Now().Add(tm.Hour); _ = tm.Now().After(s.deadline) }`, false},
		{"map value", `func TestX(){ m := map[string]tm.Time{"a": tm.Now().Add(tm.Hour)}; m["b"] = tm.Now().Add(tm.Hour) }`, false},
		{"passed as data", `func TestX(){ store.Put(tm.Now().Add(tm.Hour)); expires := tm.Now().Add(tm.Hour); store.Put(expires) }`, false},
		{"data assertion", `func TestX(){ if got.After(tm.Now().Add(budget)) {}; limit := tm.Now().Add(tm.Hour); if got.Before(limit) {} }`, false},
		{"unused variable", `func TestX(){ deadline := tm.Now().Add(tm.Hour); _ = deadline }`, false},
		{"other clock", `func TestX(){ deadline := clock.Now().Add(tm.Second); for clock.Now().Before(deadline) {} }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := testwaitFixtureSites(t, "sample_test.go", testwaitFixtureAll(tc.body))
			if tc.flagged != (len(got) == 1 && strings.HasPrefix(got[0], "now-add/violation tm.Now().Add(")) || (!tc.flagged && len(got) != 0) {
				t.Fatalf("flagged=%v sites=%v", tc.flagged, got)
			}
		})
	}
	t.Run("context deadline flags both rules", func(t *testing.T) {
		checkTestwaitFixtureSites(t, "sample_test.go", testwaitFixtureAll(`func TestX(){ cx.WithDeadline(ctx, tm.Now().Add(tm.Second)) }`),
			"context-deadline/violation cx.WithDeadline(ctx, tm.Now().Add(tm.Second))", "now-add/violation tm.Now().Add(tm.Second)")
	})
}

func TestTestwaitPositiveBudgetFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"wait for positive", `func TestX(t *testing.T){ ws.WaitFor(t, 5*tm.Second, "ready", func() (bool, string) { return true, "" }) }`, []string{"positive-budget/violation ws.WaitFor(t, 5*tm.Second, ...)"}},
		{"wait for zero", `func TestX(t *testing.T){ ws.WaitFor(t, 0, "ready", ready) }`, nil},
		{"wait for non-constant", `func wait(t *testing.T, budget tm.Duration){ ws.WaitFor(t, budget, "ready", ready) }`, []string{"positive-budget/violation ws.WaitFor(t, budget, ...)"}},
		{"deadline positive", `func TestX(t *testing.T){ _ = ws.Deadline(t, tm.Second) }`, []string{"positive-budget/violation ws.Deadline(t, tm.Second)"}},
		{"deadline zero", `func TestX(t *testing.T){ _ = ws.Deadline(t, 0) }`, nil},
		{"deadline zero constant", `const none = 0; func TestX(t *testing.T){ _ = ws.Deadline(t, none) }`, nil},
		{"deadline negative", `func TestX(t *testing.T){ _ = ws.Deadline(t, -1) }`, nil},
		{"deadline non-constant", `func TestX(t *testing.T){ _ = ws.Deadline(t, budget) }`, []string{"positive-budget/violation ws.Deadline(t, budget)"}},
		{"global waits", `func TestX(t *testing.T){ ws.Wait(t, "x", ready); ws.WaitSignal(t, "x", ch); _ = ws.WaitDeadline(t); ws.WaitContext(t) }`, nil},
		{"short timeout helpers", `func TestX(t *testing.T){ ws.ShortTimeoutContext(t, 50*tm.Millisecond); ws.ShortTimeoutTimer(t, tm.Second) }`, []string{
			"short-timeout/short-timeout ws.ShortTimeoutContext(t, 50*tm.Millisecond)", "short-timeout/short-timeout ws.ShortTimeoutTimer(t, tm.Second)"}},
		{"other package", `func TestX(t *testing.T){ other.WaitFor(t, 5*tm.Second, "x", ready); other.Deadline(t, tm.Second) }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkTestwaitFixtureSites(t, "sample_test.go", testwaitFixtureAll(tc.body), tc.want...)
		})
	}
	t.Run("default import name", func(t *testing.T) {
		src := "package sample\nimport (\"time\"; \"github.com/kang-sw/devenv/internal/wstestutil\")\nfunc TestX(t *testing.T){ wstestutil.WaitFor(t, 2*time.Second, \"x\", ready) }"
		checkTestwaitFixtureSites(t, "sample_test.go", src, "positive-budget/violation wstestutil.WaitFor(t, 2*time.Second, ...)")
	})
}

func TestTestwaitMarkersExemptExactlyOneAdjacentCall(t *testing.T) {
	for _, tc := range []struct {
		name, body                            string
		allowed, negative, violations, errors int
	}{
		{"same line", "func TestX(){tm.Sleep(0) // testwait:allow child stays blocked until cancelled\n}", 1, 0, 0, 0},
		{"preceding", "func TestX(){\n// testwait:allow child stays blocked until cancelled\ntm.Sleep(0)\n}", 1, 0, 0, 0},
		{"one only", "func TestX(){\n// testwait:allow one fixture delay\ntm.Sleep(0);tm.Sleep(0)\n}", 1, 0, 1, 0},
		{"empty", "func TestX(){\n// testwait:allow\ntm.Sleep(0)\n}", 0, 0, 1, 1},
		{"blank gap", "func TestX(){\n// testwait:allow disconnected\n\ntm.Sleep(0)\n}", 0, 0, 1, 1},
		{"negative same line", "func TestX(){<-tm.After(tm.Millisecond) // testwait:allow-negative no event may arrive\n}", 0, 1, 0, 0},
		{"negative preceding", "func TestX(){\n// testwait:allow-negative no event may arrive\n<-tm.After(tm.Millisecond)\n}", 0, 1, 0, 0},
		{"negative one only", "func TestX(){\n// testwait:allow-negative no event may arrive\n<-tm.After(tm.Millisecond);<-tm.After(tm.Millisecond)\n}", 0, 1, 1, 0},
		{"negative new rule", "func TestX(){\n// testwait:allow-negative quiescence window\ncx.WithTimeout(ctx, tm.Second)\n}", 0, 1, 0, 0},
		{"negative empty", "func TestX(){\n// testwait:allow-negative\ntm.Sleep(0)\n}", 0, 0, 1, 1},
		{"negative unused", "func TestX(){\n// testwait:allow-negative nothing adjacent\n\ntm.Sleep(0)\n}", 0, 0, 1, 1},
		{"non-violation does not consume", "func TestX(t *testing.T){\n// testwait:allow-negative sanctioned needs none\ntm.NewTimer(tm.Until(ws.WaitDeadline(t)))\n}", 0, 0, 0, 1},
		{"short timeout does not consume", "func TestX(t *testing.T){\n// testwait:allow timeout path\nws.ShortTimeoutTimer(t, tm.Millisecond)\n}", 0, 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixtureAll(tc.body))})
			allowed, negative, violations := 0, 0, 0
			for _, site := range scan.sites {
				switch site.Kind {
				case "allowed":
					allowed++
				case "allowed-negative":
					negative++
				case "violation":
					violations++
				}
			}
			if allowed != tc.allowed || negative != tc.negative || violations != tc.violations || len(scan.errors) != tc.errors {
				t.Fatalf("scan=%+v", scan)
			}
		})
	}
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixture("func TestX(){\n// testwait:allow-negative nothing adjacent\n\n}"))})
	if len(scan.errors) != 1 || !strings.Contains(scan.errors[0], "unused testwait:allow-negative marker") {
		t.Fatalf("unused allow-negative diagnostic: %v", scan.errors)
	}
	scan = scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixture("func TestX(){\n// testwait:allow-negative\n}"))})
	if len(scan.errors) != 1 || !strings.Contains(scan.errors[0], "empty testwait:allow-negative reason") {
		t.Fatalf("empty allow-negative diagnostic: %v", scan.errors)
	}
}

func TestTestwaitRatchetFixtures(t *testing.T) {
	input := testwaitFixture("func TestX(){tm.Sleep(0); tm.Sleep(0)}")
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(input)})
	var baseline []testwaitLegacy
	for _, site := range scan.sites {
		line := fmt.Sprintf("%s\tB\tPhase 2\tcompletion synchronization\n", site.key())
		entries, err := readTestwaitBaseline(line)
		if err != nil {
			t.Fatal(err)
		}
		baseline = append(baseline, entries...)
	}
	if len(scan.sites) != 2 || scan.sites[1].Index != 2 {
		t.Fatal(scan)
	}
	if errors := checkTestwaitRatchet(scan, baseline); len(errors) != 0 {
		t.Fatal(errors)
	}
	if errors := checkTestwaitRatchet(scan, baseline[:1]); len(errors) != 1 || !strings.Contains(errors[0], "#2") {
		t.Fatalf("new duplicate not caught: %v", errors)
	}
	if errors := checkTestwaitRatchet(scan, append(baseline, baseline[0])); len(errors) != 1 || !strings.Contains(errors[0], "duplicate legacy") {
		t.Fatal(errors)
	}
	if errors := checkTestwaitRatchet(testwaitScan{}, baseline); len(errors) != 2 {
		t.Fatalf("stale exceptions accepted: %v", errors)
	}
	// Same-line insertion is caught without line-number keys or count budgets.
	inserted := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(strings.Replace(input, "tm.Sleep(0);", "tm.Sleep(1);tm.Sleep(0);", 1))})
	if errors := checkTestwaitRatchet(inserted, baseline); len(errors) != 1 || !strings.Contains(errors[0], "sample_test.go:3: TestX: tm.Sleep(1)") {
		t.Fatal(errors)
	}
	for _, bad := range []string{
		"sample_test.go\tTestX\ttm.Sleep(0)\t0\tB\tPhase 2\treason\n",
		"*_test.go\tTestX\ttm.Sleep(0)\t1\tB\tPhase 2\treason\n",
		"sample_test.go\tTestX\ttm.Sleep(0)\t1\tB\tPhase 2\t\n",
		"sample_test.go\tTestX\ttm.Sleep(0)\t1\tB\tPhase 4\treason\n",
		"sample_test.go\tTestX\ttm.Sleep(0)\t1\tB\t261214-refactor-unknown-child\treason\n",
	} {
		if _, err := readTestwaitBaseline(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	// Importable helper implementation is outside the _test.go scan and never
	// needs an unused baseline entry. Its isolation is separately AST-enforced.
	for _, entry := range baseline {
		if !strings.HasSuffix(entry.site.Path, "_test.go") {
			t.Fatal(entry)
		}
	}
}

func TestTestwaitRatchetNewRuleOwnersAndDiagnostics(t *testing.T) {
	input := testwaitFixtureAll(`func TestX(t *testing.T){
	cx.WithTimeout(ctx, tm.Second)
	ws.WaitFor(t, tm.Second, "a", ready)
	ws.WaitFor(t, tm.Second, "b", ready)
}`)
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(input)})
	if len(scan.errors) != 0 || len(scan.sites) != 3 || scan.sites[2].Index != 2 {
		t.Fatalf("scan=%+v", scan)
	}
	owners := []string{"261214-refactor-legacy-go-testwait-baseline-burndown", "261214-refactor-hot-package-test-wait-migration", "261214-refactor-hot-package-test-wait-migration"}
	var baseline []testwaitLegacy
	for i, site := range scan.sites {
		entries, err := readTestwaitBaseline(fmt.Sprintf("%s\tB\t%s\tFrozen by the 261214 unified wait ratchet.\n", site.key(), owners[i]))
		if err != nil {
			t.Fatal(err)
		}
		baseline = append(baseline, entries...)
	}
	if errors := checkTestwaitRatchet(scan, baseline); len(errors) != 0 {
		t.Fatal(errors)
	}
	if errors := checkTestwaitRatchet(scan, append(baseline, baseline[1])); len(errors) != 1 || !strings.Contains(errors[0], "duplicate legacy") {
		t.Fatal(errors)
	}
	if errors := checkTestwaitRatchet(testwaitScan{}, baseline); len(errors) != 3 || !strings.Contains(errors[0], "unused legacy entry") {
		t.Fatalf("stale exceptions accepted: %v", errors)
	}
	errors := checkTestwaitRatchet(scan, baseline[1:2])
	if len(errors) != 2 ||
		!strings.Contains(errors[0], "sample_test.go:4: TestX: cx.WithTimeout(ctx, tm.Second) (#1): context-timeout: context.WithTimeout: use wstestutil.WaitContext(t)") ||
		!strings.Contains(errors[1], "sample_test.go:6: TestX: ws.WaitFor(t, tm.Second, ...) (#2): positive-budget: positive-budget legacy wstestutil.WaitFor/Deadline: use wstestutil.Wait/WaitSignal/WaitContext/WaitDeadline") {
		t.Fatalf("new-site diagnostics: %v", errors)
	}
	// Every rule names its compliant replacement.
	for _, rule := range []string{testwaitRuleSleep, testwaitRuleAfter, testwaitRuleTimer, testwaitRuleNowAdd, testwaitRuleContextTimeout, testwaitRuleContextDeadline, testwaitRulePositiveBudget} {
		if !strings.Contains(testwaitSite{Rule: rule}.diagnostic(), "wstestutil.") {
			t.Fatalf("rule %s lacks replacement advice", rule)
		}
	}
}

func TestTestwaitBaselineQuotedCallRoundTrip(t *testing.T) {
	input := testwaitFixture("func TestX(){ tm.Sleep(parse(\"5s\")); tm.Sleep(parse(\"say \\\"hi\\\"\")); tm.Sleep(parse(`a\tb`)) }")
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(input)})
	if len(scan.errors) != 0 || len(scan.sites) != 3 {
		t.Fatalf("scan=%+v", scan)
	}
	var data strings.Builder
	data.WriteString("# path\tfunction\tcall\toccurrence\tcategory\towner\trationale\n")
	for _, site := range scan.sites {
		if strings.ContainsAny(site.Call, "\t\n") {
			t.Fatalf("key is not TSV-safe: %q", site.Call)
		}
		fmt.Fprintf(&data, "%s\tB\t261214-refactor-legacy-go-testwait-baseline-burndown\tquoted call text\n", site.key())
	}
	baseline, err := readTestwaitBaseline(data.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(baseline) != 3 || baseline[0].site.Call != `tm.Sleep(parse("5s"))` || baseline[1].site.Call != `tm.Sleep(parse("say \"hi\""))` {
		t.Fatalf("baseline=%+v", baseline)
	}
	if errors := checkTestwaitRatchet(scan, baseline); len(errors) != 0 {
		t.Fatal(errors)
	}
}

func TestTestwaitRepeatedInitAndModuleScanContract(t *testing.T) {
	scan := scanTestwaitSources(map[string][]byte{"sample_test.go": []byte(testwaitFixture("func init(){tm.Sleep(0)};func init(){tm.Sleep(0)}"))})
	if len(scan.sites) != 2 || scan.sites[0].Index != 1 || scan.sites[1].Index != 2 {
		t.Fatalf("init occurrences: %+v", scan)
	}
	first, err := moduleTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	second, err := moduleTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	if first.files == 0 || len(first.sites) == 0 || &first.sites[0] != &second.sites[0] {
		t.Fatal("module sources were not cached once per test process")
	}
	for _, site := range first.sites {
		if !strings.HasSuffix(site.Path, "_test.go") {
			t.Fatalf("non-test support source needs no exception: %+v", site)
		}
	}
}
