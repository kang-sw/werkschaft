package frontendcontract_test

import (
	"strings"
	"testing"

	fc "github.com/kang-sw/devenv/internal/frontendcontract"
)

// Caller-scoped scroll-listener-read allowances: an allowlisted scroll-path
// function covers geometry reads moved into same-file helpers it calls, while
// new listeners, shared helpers reached from unlisted callers, (top) rows and
// other files still fail closed.
func TestFrontendSourceContractScrollReadCallerScope(t *testing.T) {
	const registration = "scroll-listener\tfixture.js\t(top)\tadapter\tfixture registration\tpermanent adapter\n"
	const placeRow = "scroll-listener-read\tfixture.js\tplace\tdebt\tlegacy place\tmigrate place\n"
	for _, c := range []struct {
		name    string
		parts   []string
		allow   string
		ceiling int
		want    []string // substrings, one per expected failure
	}{
		{
			name:    "inline-baseline",
			parts:   []string{"function place(){ return el.getBoundingClientRect(); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow,
			ceiling: 1,
		},
		{
			name:    "extracted-sibling-helper",
			parts:   []string{"function measure(){ return el.getBoundingClientRect(); } function place(){ return measure(); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow,
			ceiling: 1,
		},
		{
			name:    "extracted-nested-helper",
			parts:   []string{"function place(){ function measure(){ return el.scrollTop; } return measure(); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow,
			ceiling: 1,
		},
		{
			name:    "extracted-iterator-helper",
			parts:   []string{"function measure(n){ return n.offsetTop; } function place(){ return items.map(measure); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow,
			ceiling: 1,
		},
		{
			name:    "outer-ancestor-row",
			parts:   []string{"function measure(){ return el.getBoundingClientRect(); } function mid(){ return measure(); } function place(){ return mid(); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow,
			ceiling: 1,
		},
		{
			// The nearest caller row is the one used; a redundant outer row goes stale.
			name:    "nearest-caller-row",
			parts:   []string{"function measure(){ return el.getBoundingClientRect(); } function mid(){ return measure(); } function place(){ return mid(); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow + "scroll-listener-read\tfixture.js\tmid\tdebt\tlegacy mid\tmigrate mid\n",
			ceiling: 2,
			want:    []string{"stale allowlist row: scroll-listener-read\tfixture.js\tplace"},
		},
		{
			name:    "recursive-helper",
			parts:   []string{"function measure(){ if (a) place(); return el.scrollTop; } function place(){ if (b) place(); return measure(); } el.addEventListener('scroll', place);"},
			allow:   registration + placeRow,
			ceiling: 1,
		},
		{
			name:    "new-unlisted-listener",
			parts:   []string{"function measure(){ return el.getBoundingClientRect(); } function place(){ return measure(); } function other(){ return el.scrollTop; } el.addEventListener('scroll', place); el.addEventListener('scroll', other);"},
			allow:   registration + placeRow,
			ceiling: 1,
			want:    []string{"scroll-listener-read [other]"},
		},
		{
			name:    "shared-helper-unlisted-caller",
			parts:   []string{"function measure(){ return el.getBoundingClientRect(); } function place(){ return measure(); } function fresh(){ return measure(); } el.addEventListener('scroll', place); el.addEventListener('scroll', fresh);"},
			allow:   registration + placeRow,
			ceiling: 1,
			want:    []string{"scroll-listener-read [measure]\n  scroll-listener-read\tfixture.js\tmeasure\tdebt\t<reason>\t<retire>\n  via fixture.js:fresh > fixture.js:measure"},
		},
		{
			name:    "top-row-never-covers-helpers",
			parts:   []string{"function measure(){ return el.getBoundingClientRect(); } el.addEventListener('scroll', () => measure());"},
			allow:   registration + "scroll-listener-read\tfixture.js\t(top)\tdebt\tlegacy top\tmigrate top\n",
			ceiling: 1,
			want:    []string{"scroll-listener-read [measure]", "stale allowlist row: scroll-listener-read\tfixture.js\t(top)"},
		},
		{
			name:    "top-row-exact-site",
			parts:   []string{"el.addEventListener('scroll', () => el.scrollTop);"},
			allow:   registration + "scroll-listener-read\tfixture.js\t(top)\tdebt\tlegacy top\tmigrate top\n",
			ceiling: 1,
		},
		{
			name:    "cross-file-helper",
			parts:   []string{"function place(){ return measure(); } el.addEventListener('scroll', place);", "function measure(){ return el.getBoundingClientRect(); }"},
			allow:   registration + placeRow,
			ceiling: 1,
			want:    []string{"helper.js:1:", "stale allowlist row: scroll-listener-read\tfixture.js\tplace"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := fc.Unit{Name: c.name}
			for i, body := range c.parts {
				file := "fixture.js"
				if i > 0 {
					file = "helper.js"
				}
				u.Parts = append(u.Parts, fc.Part{File: file, Body: body})
			}
			p, err := fc.Parse(u)
			if err != nil {
				t.Fatal(err)
			}
			as, err := fc.ReadAllowlist(strings.NewReader(c.allow))
			if err != nil {
				t.Fatal(err)
			}
			failures := fc.Validate(fc.Analyze(p), as, c.ceiling)
			if len(failures) != len(c.want) {
				t.Fatalf("failures = %q, want %d matching %q", failures, len(c.want), c.want)
			}
			for _, want := range c.want {
				found := false
				for _, f := range failures {
					if strings.Contains(f, want) {
						found = true
					}
				}
				if !found {
					t.Fatalf("missing failure %q in %q", want, failures)
				}
			}
		})
	}
}
