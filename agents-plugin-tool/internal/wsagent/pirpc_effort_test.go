package wsagent

import (
	"reflect"
	"testing"
)

// assertPiEffortClassification pins classifyPiEffort's (supported, rejected)
// verdict. A nil wantSupported means "no parseable list"; a non-nil empty
// slice means the explicit off-only set.
func assertPiEffortClassification(t *testing.T, status int, message string, wantSupported []string, wantRejected bool) {
	t.Helper()
	got, rejected := classifyPiEffort(status, message)
	if rejected != wantRejected {
		t.Fatalf("classifyPiEffort(%d, %q) rejected=%v, want %v (supported=%#v)", status, message, rejected, wantRejected, got)
	}
	if wantSupported == nil {
		if got != nil {
			t.Fatalf("classifyPiEffort(%d, %q) supported=%#v, want nil (no list)", status, message, got)
		}
		return
	}
	if got == nil {
		t.Fatalf("classifyPiEffort(%d, %q) supported=nil, want %#v", status, message, wantSupported)
	}
	if !reflect.DeepEqual(got, wantSupported) {
		t.Fatalf("classifyPiEffort(%d, %q) supported=%#v, want %#v", status, message, got, wantSupported)
	}
}

func TestPiEffortClassifierPositives(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		message   string
		supported []string // nil = no list; non-nil = explicit list (empty = off-only)
	}{
		{name: "openai reasoning_effort not supported echoes rejected value", status: 400,
			message: `reasoning_effort is not supported: xhigh`},
		{name: "openai does not support reasoning_effort assignment", status: 400,
			message: `does not support reasoning_effort=xhigh`},
		{name: "openrouter reasoning.effort must be one of", status: 400,
			message:   `Unsupported parameter: reasoning.effort must be one of [low, medium, high]`,
			supported: []string{"low", "medium", "high"}},
		{name: "anthropic thinking_config must be one of", status: 400,
			message:   `thinking_config: "type" must be one of minimal, low, medium`,
			supported: []string{"minimal", "low", "medium"}},
		{name: "google thinkingConfig effortLevel invalid expected", status: 400,
			message:   `thinkingConfig.effortLevel is invalid: expected one of high, xhigh`,
			supported: []string{"high", "xhigh"}},
		{name: "google thinking_config unsupported", status: 400,
			message: `thinking_config is unsupported for this model`},
		{name: "openai reasoning.effort invalid value", status: 400,
			message: `Invalid value for reasoning.effort: xhigh`},
		{name: "expected values list", status: 400,
			message:   `reasoning_effort: expected values are off, minimal, low`,
			supported: []string{"off", "minimal", "low"}},
		{name: "none in supported list permits off", status: 400,
			message:   `reasoning_effort must be one of none, low, high`,
			supported: []string{"off", "low", "high"}},
		{name: "explicit empty list is off-only", status: 400,
			message:   `reasoning_effort must be one of []`,
			supported: []string{}},
		{name: "does not support reasoning is off-only", status: 400,
			message:   `This model does not support reasoning`,
			supported: []string{}},
		{name: "reasoning is not supported is off-only", status: 400,
			message:   `reasoning is not supported by this endpoint`,
			supported: []string{}},
		{name: "unsupported reasoning is off-only", status: 400,
			message:   `unsupported reasoning parameter`,
			supported: []string{}},
		{name: "does not support thinking is off-only", status: 400,
			message:   `the model does not support thinking`,
			supported: []string{}},
		{name: "unsupported parameter plus standalone reasoning is off-only", status: 400,
			message:   `unsupported parameter: reasoning`,
			supported: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertPiEffortClassification(t, tc.status, tc.message, tc.supported, true)
		})
	}
}

func TestPiEffortClassifierExclusions(t *testing.T) {
	positive := `reasoning_effort is not supported: xhigh`
	cases := []struct {
		name    string
		status  int
		message string
	}{
		{name: "status 429 rate limit", status: 429, message: positive},
		{name: "status 529 overloaded", status: 529, message: positive},
		{name: "status 500 server error", status: 500, message: positive},
		{name: "status 503 server error", status: 503, message: positive},
		{name: "status 401 auth", status: 401, message: `401 Unauthorized: reasoning_effort is not supported`},
		{name: "status 403 auth", status: 403, message: `403 Forbidden: reasoning_effort is not supported`},
		{name: "status 0 unattributed", status: 0, message: positive},
		{name: "status 200 not an error", status: 200, message: positive},
		{name: "empty message", status: 400, message: ``},
		{name: "generic bad request", status: 400, message: `bad request: something went wrong`},
		{name: "unexpected without rejection", status: 400, message: `unexpected error while processing reasoning_effort`},
		{name: "field named but no rejection indicator", status: 400, message: `reasoning_effort=xhigh was passed upstream`},
		{name: "invalid tool_call_id near reasoning", status: 400, message: `invalid tool_call_id in tool call for reasoning_effort`},
		{name: "tool call failure", status: 400, message: `tool_call failed: invalid reasoning_effort`},
		{name: "function call failure", status: 400, message: `function_call arguments invalid: reasoning.effort=xhigh`},
		{name: "context window overflow naming reasoning.effort", status: 400, message: `context window exceeded: reasoning.effort is too large`},
		{name: "maximum context length naming reasoning_effort", status: 400, message: `maximum context length exceeded (reasoning_effort=high)`},
		{name: "prompt too long", status: 400, message: `prompt is too long: reasoning_effort unsupported`},
		{name: "reasoningfoo is not a field", status: 400, message: `reasoningfoo is not supported`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertPiEffortClassification(t, tc.status, tc.message, nil, false)
		})
	}
}

func TestPiEffortSupportedListParsing(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    []string // nil = no list found
		ok      bool
	}{
		{name: "rejected echo after list is not absorbed", message: `reasoning_effort expected low/high, got xhigh`, want: []string{"low", "high"}, ok: true},
		{name: "echo before anchor is not absorbed", message: `xhigh is invalid; reasoning_effort must be one of low, medium`, want: []string{"low", "medium"}, ok: true},
		{name: "filler words before levels", message: `reasoning_effort must be one of the following values: minimal, low`, want: []string{"minimal", "low"}, ok: true},
		{name: "duplicates and order canonicalised", message: `reasoning_effort must be one of high, low, high`, want: []string{"low", "high"}, ok: true},
		{name: "run ends at first non-level word", message: `reasoning_effort must be one of low, bogus, high`, want: []string{"low"}, ok: true},
		{name: "none counts as off", message: `supported efforts are none, high`, want: []string{"off", "high"}, ok: true},
		{name: "empty brackets", message: `reasoning_effort must be one of []`, want: []string{}, ok: true},
		{name: "empty parens", message: `allowed values ()`, want: []string{}, ok: true},
		{name: "negated anchor names rejected value not list", message: `reasoning_effort is not supported: xhigh`, ok: false},
		{name: "no anchor", message: `reasoning_effort=xhigh was rejected`, ok: false},
		{name: "anchor with only filler then prose", message: `reasoning_effort expected a banana`, ok: false},
		{name: "bare level mention without anchor", message: `upstream saw low and high`, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parsePiSupportedList(tc.message)
			if ok != tc.ok {
				t.Fatalf("parsePiSupportedList(%q) ok=%v, want %v (got %#v)", tc.message, ok, tc.ok, got)
			}
			if !tc.ok {
				if got != nil {
					t.Fatalf("parsePiSupportedList(%q) = %#v, want nil", tc.message, got)
				}
				return
			}
			if got == nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parsePiSupportedList(%q) = %#v, want %#v", tc.message, got, tc.want)
			}
		})
	}
}

func TestPiEffortFallbackSelector(t *testing.T) {
	all := append([]string(nil), piThinkingLevels...)
	cases := []struct {
		name      string
		current   string
		supported []string
		available []string
		want      string
		wantOK    bool
	}{
		{name: "step down max", current: "max", want: "xhigh", wantOK: true},
		{name: "step down xhigh", current: "xhigh", want: "high", wantOK: true},
		{name: "step down minimal to off", current: "minimal", want: "off", wantOK: true},
		{name: "off never falls back", current: "off", supported: []string{"low"}, want: "off"},
		{name: "unknown current never falls back", current: "bogus", want: "bogus"},
		{name: "ties favor lower", current: "high", supported: []string{"medium", "xhigh"}, want: "medium", wantOK: true},
		{name: "nearest above when nothing below", current: "low", supported: []string{"high"}, want: "high", wantOK: true},
		{name: "never returns current itself", current: "high", supported: []string{"high", "low"}, want: "low", wantOK: true},
		{name: "empty supported list falls to off", current: "high", supported: []string{}, want: "off", wantOK: true},
		{name: "none supported means off", current: "high", supported: []string{"none"}, want: "off", wantOK: true},
		{name: "step down skips levels outside available", current: "max", available: []string{"off", "low"}, want: "low", wantOK: true},
		{name: "list candidate outside available falls to available off", current: "high", supported: []string{"xhigh"}, available: []string{"low", "off"}, want: "off", wantOK: true},
		{name: "no candidate and off unavailable", current: "high", supported: []string{"xhigh"}, available: []string{"low"}, want: "high"},
		{name: "available nil imposes no constraint", current: "xhigh", supported: []string{"low", "max"}, want: "max", wantOK: true},
		{name: "full available keeps nearest", current: "max", supported: []string{"xhigh", "low"}, available: all, want: "xhigh", wantOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := piFallbackEffort(tc.current, tc.supported, tc.available)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("piFallbackEffort(%q, %#v, %#v) = (%q, %v), want (%q, %v)",
					tc.current, tc.supported, tc.available, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestPiEffortCanonicalForms(t *testing.T) {
	if got := piEffortProviderLevel("none"); got != "off" {
		t.Fatalf("none -> %q, want off", got)
	}
	if got := piEffortProviderLevel(" XHigh "); got != "xhigh" {
		t.Fatalf("XHigh -> %q, want xhigh", got)
	}
	if got := canonicalPiEfforts(nil); got != nil {
		t.Fatalf("canonicalPiEfforts(nil) = %#v, want nil", got)
	}
	if got := canonicalPiEfforts([]string{}); got == nil || len(got) != 0 {
		t.Fatalf("canonicalPiEfforts([]) = %#v, want non-nil empty", got)
	}
	got := canonicalPiEfforts([]string{"high", "bogus", "none", "low", "high"})
	if !reflect.DeepEqual(got, []string{"off", "low", "high"}) {
		t.Fatalf("canonicalPiEfforts = %#v, want [off low high]", got)
	}
	// An explicit list that canonicalises away entirely stays non-nil empty.
	if got := canonicalPiEfforts([]string{"bogus"}); got == nil || len(got) != 0 {
		t.Fatalf("canonicalPiEfforts([bogus]) = %#v, want non-nil empty", got)
	}
	if !validPiStoredEfforts(nil) || !validPiStoredEfforts([]string{"none", "low"}) {
		t.Fatal("valid stored lists rejected")
	}
	if validPiStoredEfforts([]string{"low", "bogus"}) {
		t.Fatal("stored list with unknown token accepted")
	}
}
