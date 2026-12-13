package frontendcontract_test

import (
	fc "github.com/kang-sw/devenv/internal/frontendcontract"
	"strings"
	"testing"
)

func TestFrontendSourceContractScrollAdapterPurity(t *testing.T) {
	for _, c := range []struct {
		name, body string
		bad        bool
	}{
		{"record-and-schedule", "target=e.target; wsReadPhase(()=>{height=target.scrollTop;});", false},
		{"deferred-timer", "setTimeout(()=>{height=el.scrollTop;},0);", false},
		{"deferred-promise", "Promise.resolve().then(()=>{height=el.clientHeight;});", false},
		{"sync-helper", "sample();", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			source := "function sample(){height=el.scrollTop;} function handle(e){" + c.body + "} el.addEventListener('scroll',handle,{capture:true});"
			p, err := fc.Parse(fc.Unit{Name: "adapter", Parts: []fc.Part{{File: "fixture.js", Body: source}}})
			if err != nil {
				t.Fatal(err)
			}
			as, err := fc.ReadAllowlist(strings.NewReader("scroll-listener\tfixture.js\t(top)\tadapter\tfixture intent recorder\tpermanent adapter\n"))
			if err != nil {
				t.Fatal(err)
			}
			failures := fc.Validate(fc.Analyze(p), as, 0)
			if c.bad {
				for _, failure := range failures {
					if strings.Contains(failure, "scroll-listener-read") {
						return
					}
				}
				t.Fatalf("allowlisted registration hid geometry read: %v", failures)
			}
			if len(failures) > 0 {
				t.Fatal(failures)
			}
		})
	}
}

func TestFrontendSourceContractLeaseScrollAdapter(t *testing.T) {
	adapterRow := "scroll-listener\tfixture.js\t(top)\tadapter\tlease scroll adapter\tpermanent adapter\n"
	for _, c := range []struct {
		name     string
		source   string
		allow    string
		wantRule string
	}{
		{
			name:     "unlisted-document-scroll",
			source:   "lease.addListener(document, 'scroll', () => { wsReadPhase(() => {}); }, true);",
			wantRule: "scroll-listener",
		},
		{
			name:     "unlisted-window-scroll",
			source:   "lease.addListener(window, 'scroll', () => { wsReadPhase(() => {}); }, { passive: true, capture: true });",
			wantRule: "scroll-listener",
		},
		{
			name:     "unlisted-bound-scroll",
			source:   "const listen = lease.addListener.bind(lease); listen(document, 'scroll', () => {}, true);",
			wantRule: "scroll-listener",
		},
		{
			name:     "allowlisted-sync-geometry-read",
			source:   "function sample(){height=el.scrollTop;} function handle(e){sample();} lease.addListener(document, 'scroll', handle, true);",
			allow:    adapterRow,
			wantRule: "scroll-listener-read",
		},
		{
			name:     "allowlisted-helper-sync-read",
			source:   "function bind(t, ev, fn, o){lease.addListener(t, ev, fn, o);} bind(document, 'scroll', () => el.getBoundingClientRect(), true);",
			allow:    "scroll-listener\tfixture.js\tbind\tadapter\tlease scroll helper\tpermanent adapter\n",
			wantRule: "scroll-listener-read",
		},
		{
			name:   "allowlisted-intent-and-read-phase",
			source: "function handle(e){target=e.target; wsReadPhase(()=>{height=target.scrollTop;});} lease.addListener(document, 'scroll', handle, true);",
			allow:  adapterRow,
		},
		{
			name:   "allowlisted-deferred-timer-passive",
			source: "lease.addListener(window, 'scroll', () => { setTimeout(() => { height = el.scrollTop; }, 0); }, { passive: true, capture: true });",
			allow:  adapterRow,
		},
		{
			name:   "non-scroll-lease-listener",
			source: "lease.addListener(document, 'pointermove', () => { height = el.scrollTop; });",
		},
		{
			name:   "mql-one-arg-addListener",
			source: "mql.addListener(() => { height = el.scrollTop; });",
		},
		{
			name:   "read-phase-deferred-lease-listener",
			source: "wsReadPhase(() => { lease.addListener(document, 'click', () => { el.style.top = '1px'; }); });",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := fc.Parse(fc.Unit{Name: "lease-scroll", Parts: []fc.Part{{File: "fixture.js", Body: c.source}}})
			if err != nil {
				t.Fatal(err)
			}
			as, err := fc.ReadAllowlist(strings.NewReader(c.allow))
			if err != nil {
				t.Fatal(err)
			}
			failures := fc.Validate(fc.Analyze(p), as, 0)
			if c.wantRule == "" {
				if len(failures) > 0 {
					t.Fatalf("unexpected failures: %v", failures)
				}
				return
			}
			for _, failure := range failures {
				if strings.Contains(failure, c.wantRule) {
					return
				}
			}
			t.Fatalf("missing %s; got %v", c.wantRule, failures)
		})
	}
}
