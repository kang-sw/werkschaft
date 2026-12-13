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
