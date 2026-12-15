package wsxmlcmd

import (
	"reflect"
	"testing"
)

func TestEntityBodyOpenings(t *testing.T) {
	for _, tag := range []string{"wb:panel", "wb:new"} {
		for _, tc := range []struct {
			name, source, body string
			entity, literal    []int
		}{
			{"mixed byte offsets", "é&lt;a&gt;<wb:raw><b></wb:raw><![CDATA[<c>]]>&#60;d", "é<a><b><c><d", []int{2, 11}, []int{2, 5, 8, 11}},
			{"authored", "<v:chart/>", "<v:chart/>", nil, nil},
			{"raw entities", "<wb:raw>&lt;a&gt;<b></wb:raw>", "&lt;a&gt;<b>", nil, []int{9}},
			{"boundary newlines", "\n&lt;a&gt;\n", "<a>", []int{0}, []int{0}},
		} {
			t.Run(tag+"/"+tc.name, func(t *testing.T) {
				c := Command{Tag: tag, Source: "<" + tag + ">" + tc.source + "</" + tag + ">", Body: tc.body}
				for _, check := range []struct {
					fn   func(Command) ([]int, bool)
					want []int
				}{{EntityBodyOpenings, tc.entity}, {LiteralBodyOpenings, tc.literal}} {
					got, ok := check.fn(c)
					if !ok || !reflect.DeepEqual(got, check.want) {
						t.Fatalf("offsets=%v ok=%v want=%v", got, ok, check.want)
					}
				}
			})
		}
	}
}
func TestEntityBodyFailedProvenance(t *testing.T) {
	for _, c := range []Command{
		{Tag: "wb:new", Body: "<x>"},
		{Tag: "wb:new", Source: "<wb:old>&lt;x&gt;</wb:old>", Body: "<x>"},
		{Tag: "wb:new", Source: "<wb:new>&lt;x&gt;</wb:new>", Body: "changed"},
		{Tag: "wb:new", Source: "<wb:new>&lt;x&gt;", Body: "<x>"},
	} {
		if _, ok := EntityBodyOpenings(c); ok {
			t.Fatalf("accepted: %+v", c)
		}
		if _, ok := LiteralBodyOpenings(c); ok {
			t.Fatalf("accepted literal: %+v", c)
		}
	}
}
