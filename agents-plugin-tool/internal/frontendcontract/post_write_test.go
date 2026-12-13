package frontendcontract_test

import (
	fc "github.com/kang-sw/devenv/internal/frontendcontract"
	"strings"
	"testing"
)

func TestPostWriteReadContract(t *testing.T) {
	for _, c := range []struct {
		name, source string
		listed, bad  bool
	}{
		{"unlisted", "function run(){s.postWriteRead(()=>{height=el.clientHeight;});}", false, true},
		{"alias", "const sample=s.postWriteRead; function run(){sample(()=>{});}", false, true},
		{"helper", "function enqueue(fn){s.postWriteRead(fn);} function run(){enqueue(()=>{});}", false, true},
		{"mutation", "function run(){s.postWriteRead(()=>{el.style.height='1px';});}", true, true},
		{"helper-mutation", "function mutate(){el.setAttribute('x','y');} function run(){wsPostWriteRead(()=>mutate());}", true, true},
		{"unresolved", "function run(){wsPostWriteRead(()=>unknown());}", true, true},
		{"pure", "function run(){s.postWriteRead(()=>{height=el.clientHeight;});}", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := fc.Parse(fc.Unit{Name: "post", Parts: []fc.Part{{File: "fixture.js", Body: c.source}}})
			if err != nil {
				t.Fatal(err)
			}
			var as []fc.Allowance
			if c.listed {
				as, err = fc.ReadAllowlist(strings.NewReader("post-write-read\tfixture.js\trun\tadapter\tanchor after writes\tremove when pre-read is exact\n"))
				if err != nil {
					t.Fatal(err)
				}
			}
			failures := fc.Validate(fc.Analyze(p), as, 0)
			if (len(failures) > 0) != c.bad {
				t.Fatalf("failures = %v", failures)
			}
		})
	}
	if _, err := fc.ReadAllowlist(strings.NewReader("post-write-read\tfixture.js\trun\tdebt\treason\tretire\n")); err == nil {
		t.Fatal("debt accepted")
	}
}

func TestPostWriteReadSchedulerAllowlistIsSymbolScoped(t *testing.T) {
	for _, file := range []string{"internal/wswhiteboard/assets/layout-phase.js", "wb/layout-phase.js"} {
		t.Run(file, func(t *testing.T) {
			p, err := fc.Parse(fc.Unit{Name: "scheduler", Parts: []fc.Part{{File: file, Body: `
function lpBundle(fn) { return scheduler.postWriteRead(fn); }
function accidental() { scheduler.postWriteRead(() => { height = el.clientHeight; }); }
`}}})
			if err != nil {
				t.Fatal(err)
			}
			as, err := fc.ReadAllowlist(strings.NewReader("post-write-read\t" + file + "\tlpBundle\tadapter\tlegacy forwarding bridge\tremove with legacy bridge\n" +
				"read-phase-unresolved\t" + file + "\tlpBundle\tadapter\tlegacy forwarding bridge\tremove with legacy bridge\n"))
			if err != nil {
				t.Fatal(err)
			}
			failures := fc.Validate(fc.Analyze(p), as, 0)
			if len(failures) != 1 || !strings.Contains(failures[0], "accidental") || !strings.Contains(failures[0], "post-write-read") {
				t.Fatalf("only the forwarding symbol should be allowed, failures = %v", failures)
			}
		})
	}
}
