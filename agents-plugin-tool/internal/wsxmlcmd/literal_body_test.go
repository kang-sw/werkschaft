package wsxmlcmd

import (
	"reflect"
	"strings"
	"testing"
)

func TestLiteralBodyOpeningsRetainsSharedDecodeBoundaries(t *testing.T) {
	g := Grammar{Prefix: "wb:", LiteralCode: true, Commands: map[string]Spec{"reply": {Kind: Leaf}}}
	for _, tc := range []struct {
		source, body string
		openings     []int
	}{
		{`<wb:reply>a &lt;x&gt; <y></wb:reply>`, "a <x> <y>", []int{2}},
		{`<wb:reply>&amp; &bogus; &#x3c;x &#60;y</wb:reply>`, "& &bogus; <x <y", []int{10, 13}},
		{"<wb:reply>\n<![CDATA[<a>]]><wb:raw><b></wb:raw>\n</wb:reply>", "<a><b>", []int{0, 3}},
		{"<wb:reply>\n```\n<wb:raw><ws:view></wb:raw>\n```\n</wb:reply>", "```\n<ws:view>\n```", []int{4}},
		{`<wb:reply>literal <ws:view></wb:reply>`, "literal <ws:view>", nil},
	} {
		p := &Problems{}
		cmds, complete := ParseOrdered(p, g, tc.source)
		if !complete || len(p.List) != 0 || len(cmds) != 1 || cmds[0].Body != tc.body {
			t.Fatalf("parse %q: %v %+v", tc.source, p.List, cmds)
		}
		got, ok := LiteralBodyOpenings(cmds[0])
		if !ok || !reflect.DeepEqual(got, tc.openings) {
			t.Fatalf("%q: openings=%v ok=%v want=%v", tc.body, got, ok, tc.openings)
		}
		// Provenance collection never changes the decoded-body contract.
		if strings.Contains(cmds[0].Body, "<![CDATA[") {
			t.Fatal("CDATA not unwrapped")
		}
	}
	if _, ok := LiteralBodyOpenings(Command{Tag: "wb:reply", Body: "without source"}); ok {
		t.Fatal("missing source accepted")
	}
}
