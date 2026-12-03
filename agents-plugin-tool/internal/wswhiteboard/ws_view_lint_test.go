package wswhiteboard

import (
	"strings"
	"testing"
	"time"
)

func TestViewSchemaValid(t *testing.T) {
	for _, body := range []string{
		"<v:row><code>&lt;v:bogus/&gt;</code></v:row>",
		"<v:row><pre>Code</pre></v:row>",
		"<v:trigger variant='button' ws-set='x=y'>Go</v:trigger>",
		"<v:article><v:row>`code`</v:row><v:row>\n```html\n<v:bogus/>\n```\n</v:row></v:article>",
		"<v:kv label='Key' value='Value' mono/><v:kv k='Body'>Text</v:kv>",
		"<v:article title='Title'><v:beat num='01' id='intro' title='Hi'><v:lead>Intro</v:lead></v:beat></v:article>",
		"<v:tabs state='tab'><v:tab value='a' label='A'><v:card title='C'>Body</v:card></v:tab></v:tabs>",
		"<v:mermaid title='Diagram' height='400' active='A'>flowchart LR\nA-->B\n<v:node for='A' title='A' summary='s' w='100' h='50'>Detail</v:node><v:scene label='All' focus='A,B'/><v:beat focus='A' title='Step' tone='blue' badge='1'>More</v:beat></v:mermaid>",
		"<v:compare><v:card title='Only title'/><v:callout title='Header'/></v:compare>",
		"<v:compare><v:card>Left</v:card><v:figure>Right</v:figure></v:compare>",
		"<v:row><v:kv k='Speed' v='42'/><v:metric value='42'/></v:row>",
		"<v:compare><v:card><v:metric value='42'/></v:card></v:compare>",
		"<v:row><v:badge tone='blue' ws-set='a=b' ws-toggle='a' active-when='a=b'>Hi</v:badge></v:row>",
	} {
		if got := viewSchemaWarnings("<ws:view>" + body + "</ws:view>"); len(got) != 0 {
			t.Errorf("%s: %v", body, got)
		}
	}
}

func TestViewSchemaDiagnostics(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"<v:row ws-toggle='expanded'><v:badge>Open</v:badge></v:row>", "ignores attribute ws-toggle"},
		{"<v:kv k='Key' v='Value' active-when='x'/>", "ignores attribute active-when"},
		{"<v:unknown/>", "unknown <v:unknown>"},
		{"<v:row label='x' left='a' right='b'/>", "ignores attribute label"},
		{"<v:row/>", "is empty"},
		{"<v:compare/>", "no non-empty block"},
		{"<v:compare><v:row>Text</v:row></v:compare>", "expects v:card"},
		{"<v:compare left-title='L' right-title='R'/>", "ignores attribute left-title"},
		{"<v:callout kind='info'>Text</v:callout>", "use tone"},
		{"<v:node/>", "requires parent"},
		{"<v:scene/>", "requires parent"},
		{"<v:tab/>", "requires parent"},
		{"<v:beat focus='A'>Body</v:beat>", "ignores attribute focus"},
		{"<v:mermaid>flowchart LR\nA-->B<v:beat num='1'>Body</v:beat></v:mermaid>", "ignores attribute num"},
	} {
		got := strings.Join(viewSchemaWarnings("<ws:view>"+tc.body+"</ws:view>"), "\n")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s", tc.body, got)
		}
	}
}

func TestViewSchemaLiteralImmunity(t *testing.T) {
	bad := "<v:bogus ignored='x'/>"
	for _, source := range []string{
		"    <ws:view>" + bad + "</ws:view>",
		" <ws:view>" + bad + "</ws:view>",
		"```html\n<ws:view>" + bad + "</ws:view>\n```",
		"<ws:view><v:mermaid>flowchart LR\nA[\"" + bad + "\"]-->B</v:mermaid></ws:view>",
		"<ws:view><v:article>\n```html\n" + bad + "\n```\n\nInline `" + bad + "`\n</v:article></ws:view>",
		"<ws:view><!-- " + bad + " --></ws:view>",
	} {
		if got := viewSchemaWarnings(source); len(got) != 0 {
			t.Errorf("%s: %v", source, got)
		}
	}
	for _, tag := range []string{"code", "pre", "script", "style", "textarea"} {
		source := "<ws:view><" + tag + ">" + bad + "</" + tag + "></ws:view>"
		if got := viewSchemaWarnings(source); len(got) != 0 {
			t.Errorf("%s: %v", tag, got)
		}
	}
}

func TestViewSchemaApplyPersistenceScopeAndBudget(t *testing.T) {
	st := &State{}
	source := "<ws:view><v:row left='lost'/></ws:view>"
	out, problems := Apply(st, panelXML("schema", "test", "<wb:raw>"+source+"</wb:raw>"), Env{Now: time.Unix(0, 0)})
	if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) == 0 {
		t.Fatalf("%+v %v", out, problems)
	}
	if !strings.Contains(st.Topics[0].Entries[0].Text, source) {
		t.Fatal("authored source changed")
	}
	out, problems = Apply(st, "<wb:topic name=\"schema\" label=\"same\"/>", Env{})
	if len(problems) > 0 || len(out.Warnings) > 0 {
		t.Fatalf("unchanged source relinted: %+v %v", out, problems)
	}
	before := st.clone()
	st.Topics[0].Body = "<ws:view><v:bogus/></ws:view>"
	if got := changedViewWarnings(before, st); len(got) != 1 || !strings.Contains(got[0], "topic schema") {
		t.Fatal(got)
	}
	st.Topics[0].Body = "<ws:view><v:mermaid>not-a-diagram</v:mermaid>" + strings.Repeat("<v:bogus/>", 25) + "</ws:view>"
	got := changedViewWarnings(before, st)
	if len(got) != 16 || !strings.Contains(got[0], "Mermaid") || !strings.Contains(got[1], "ws:view") {
		t.Fatalf("shared budget: %v", got)
	}
}

func TestViewSchemaGeneratedContent(t *testing.T) {
	for _, child := range []string{
		`<v:beat num="01"/>`,
		`<v:step num="01"/>`,
		`<v:steps><v:step/></v:steps>`,
		`<v:steps><v:stack><v:step/></v:stack></v:steps>`,
		`<v:deep/>`,
		`<v:term/>`,
		`<v:badge dot/>`,
		`<v:badge dot="false"/>`,
		`<v:tabs><v:tab/></v:tabs>`,
		`<v:article eyebrow="Context"/>`,
		`<v:mermaid>flowchart LR
A-->B</v:mermaid>`,
	} {
		for _, body := range []string{
			"<v:row>" + child + "</v:row>",
			"<v:compare><v:card>" + child + "</v:card></v:compare>",
		} {
			if got := viewSchemaWarnings("<ws:view>" + body + "</ws:view>"); len(got) != 0 {
				t.Errorf("%s: %v", body, got)
			}
		}
	}
	// A step without a steps ancestor has no automatic number.
	for _, child := range []string{`<v:step/>`, `<v:beat/>`, `<v:badge/>`, `<v:lead/>`, `<v:stack/>`} {
		if got := viewSchemaWarnings("<ws:view><v:row>" + child + "</v:row></ws:view>"); len(got) == 0 {
			t.Errorf("empty child did not warn: %s", child)
		}
	}
}
