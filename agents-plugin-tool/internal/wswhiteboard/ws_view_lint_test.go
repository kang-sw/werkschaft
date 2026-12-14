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
		`<v:chart title='Latency' height='auto'>{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"a":"x < y $100 ` + "`code`" + ` <!--","b":1}]},"mark":"bar"}</v:chart>`,
		`<v:chart height='360'>{"$schema":"https://vega.github.io/schema/vega-lite/v6.0.1.json","data":{"values":[{"a":1}]},"mark":"line"}</v:chart>`,
		`<v:article><v:row><v:chart>{"data":{"values":[{"url":"https://example.com","b":"$x$ ` + "`k`" + `"}]},"mark":"bar"}</v:chart></v:row></v:article>`,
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
		{"<v:chart title='Chart' bad='1'>{\"mark\":\"bar\"}</v:chart>", "ignores attribute bad"},
		{"<v:chart height='0'>{\"mark\":\"bar\"}</v:chart>", "height must be"},
		{"<v:chart height='-10'>{\"mark\":\"bar\"}</v:chart>", "height must be"},
		{"<v:chart height='360px'>{\"mark\":\"bar\"}</v:chart>", "height must be"},
		{"<v:chart></v:chart>", "is empty"},
		{"<v:chart>{bad json</v:chart>", "invalid JSON"},
		{"<v:chart>[1,2,3]</v:chart>", "top-level object"},
		{"<v:chart>{\"$schema\":\"https://vega.github.io/schema/vega/v5.json\",\"mark\":\"bar\"}</v:chart>", "$schema must be a Vega-Lite"},
		{"<v:chart>{\"data\":{\"url\":\"https://example.com/data.json\"},\"mark\":\"bar\"}</v:chart>", "forbids external data.url"},
		{"<v:chart>{\"layer\":[{\"data\":{\"url\":\"/local.json\"},\"mark\":\"bar\"}]}</v:chart>", "forbids external data.url"},
		{"<v:chart>{\"datasets\":{\"d\":{\"url\":\"https://example.com/d.json\"}},\"mark\":\"bar\"}</v:chart>", "forbids external data.url"},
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
		"<ws:view><v:chart>{\"title\":\"" + bad + "\",\"data\":{\"values\":[{\"a\":\"<v:bogus/> `unclosed $x\"}]}}</v:chart></ws:view>",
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

func TestViewSchemaChartAdvisoriesAndStackSafety(t *testing.T) {
	// Self-closing <v:chart/> yields only the empty-body advisory with no stack corruption.
	got := viewSchemaWarnings(`<ws:view><v:row><v:chart title="Empty"/></v:row></ws:view>`)
	if len(got) != 1 || !strings.Contains(got[0], "<v:chart> is empty") {
		t.Fatalf("self-closing chart warnings = %v", got)
	}

	// Backticks, $, and "<" inside chart JSON inside <v:article> must not corrupt stack or scan as code/math.
	articleChart := `<ws:view><v:article title="Perf"><v:row><v:chart title="Rates" height="280">{"data":{"values":[{"k":"a < b $10 ` + "`x`" + ` <!--","v":1}]},"mark":"bar"}</v:chart></v:row></v:article></ws:view>`
	if got := viewSchemaWarnings(articleChart); len(got) != 0 {
		t.Fatalf("unexpected warnings for valid article chart: %v", got)
	}

	// Chart advisories never block Apply storage and preserve authored bytes untouched.
	st := &State{}
	badChart := `<ws:view><v:chart height="tall">{"data":{"url":"https://evil.example/a.json"}}</v:chart></ws:view>`
	out, problems := Apply(st, panelXML("chart-lint", "test", "<wb:raw>"+badChart+"</wb:raw>"), Env{Now: time.Unix(0, 0)})
	if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) < 2 {
		t.Fatalf("expected non-blocking warnings, got out=%+v problems=%v", out, problems)
	}
	if !strings.Contains(st.Topics[0].Entries[0].Text, badChart) {
		t.Fatal("authored chart source changed on advisory warning")
	}
}

func TestViewSchemaChartDatasetsRowsAndURL(t *testing.T) {
	// Inline datasets row arrays containing background/image/url datum fields must not warn.
	inlineDatasets := `<ws:view><v:chart>{
		"datasets": {
			"rows": [
				{"label":"a","background":"https://example.com/bg.png","image":"https://example.com/img.png","url":"https://example.com/item","mark":"image"}
			]
		},
		"data": {"name": "rows"},
		"mark": "bar"
	}</v:chart></ws:view>`
	if got := viewSchemaWarnings(inlineDatasets); len(got) != 0 {
		t.Fatalf("unexpected warnings for datasets row fields: %v", got)
	}

	// datasets.<name>.url must still trigger the external data.url advisory without spurious row warnings.
	mixedDatasets := `<ws:view><v:chart>{
		"datasets": {
			"rows": [{"background":"https://example.com/bg.png","image":"https://example.com/img.png"}],
			"remote": {"url":"https://example.com/remote.json"}
		},
		"data": {"name": "rows"},
		"mark": "bar"
	}</v:chart></ws:view>`
	got := viewSchemaWarnings(mixedDatasets)
	if len(got) != 1 || !strings.Contains(got[0], "forbids external data.url") {
		t.Fatalf("mixed datasets warnings = %v, want single external data.url warning", got)
	}
}

func TestViewSchemaChartGeneratorAndExpressionAdvisories(t *testing.T) {
	for _, tc := range []struct{ name, spec, want string }{
		{"sequence > 10000", `{"data":{"sequence":{"start":0,"stop":200000,"as":"x"}},"mark":"tick"}`, "data.sequence generates more than 10000 rows"},
		{"sequence step 0", `{"data":{"sequence":{"start":0,"stop":10,"step":0}},"mark":"tick"}`, "data.sequence step must not be 0"},
		{"sequence wrong direction", `{"data":{"sequence":{"start":0,"stop":10,"step":-1}},"mark":"tick"}`, "data.sequence step never reaches stop"},
		{"graticule tiny step", `{"data":{"graticule":{"step":[0.01,0.01]}},"mark":"geoshape"}`, "data.graticule is too dense"},
		{"graticule non-positive step", `{"data":{"graticule":{"stepMinor":[0,10]}},"mark":"geoshape"}`, "data.graticule steps and precision must be positive"},
		{"impute keyvals > 10000", `{"data":{"values":[{"a":1}]},"transform":[{"impute":"b","key":"a","keyvals":{"start":0,"stop":20000}}],"mark":"bar"}`, "impute keyvals generates more than 10000 rows"},
		{"density steps > 10000", `{"data":{"values":[{"b":1}]},"transform":[{"density":"b","steps":100000}],"mark":"area"}`, "transform steps must be a finite number of at most 10000"},
		{"loess steps > 10000", `{"data":{"values":[{"a":1,"b":2}]},"transform":[{"loess":"b","on":"a","steps":100000}],"mark":"line"}`, "transform steps must be a finite number of at most 10000"},
		{"regression steps > 10000", `{"data":{"values":[{"a":1,"b":2}]},"transform":[{"regression":"b","on":"a","steps":100000}],"mark":"line"}`, "transform steps must be a finite number of at most 10000"},
		{"regression order > 20", `{"data":{"values":[{"a":1,"b":2}]},"transform":[{"regression":"b","on":"a","method":"poly","order":50}],"mark":"line"}`, "regression order must be at most 20"},
		{"bin maxbins > 10000", `{"data":{"values":[{"b":1}]},"mark":"bar","encoding":{"x":{"field":"b","type":"quantitative","bin":{"maxbins":20000}}}}`, "bin maxbins"},
		{"bin step tiny with extent", `{"data":{"values":[{"b":1}]},"transform":[{"bin":{"step":0.001,"extent":[0,100]},"field":"b","as":"bb"}],"mark":"bar"}`, "bin step yields more than 10000 bins"},
		{"calculate sequence()", `{"data":{"values":[{"a":1}]},"transform":[{"calculate":"sequence(0,1e9)","as":"s"},{"flatten":["s"]}],"mark":"bar"}`, "forbids sequence() in Vega expressions"},
		{"filter sequence()", `{"data":{"values":[{"a":1}]},"transform":[{"filter":"length(sequence(0,1e8)) > 0"}],"mark":"bar"}`, "forbids sequence() in Vega expressions"},
		{"test sequence()", `{"data":{"values":[{"a":1}]},"mark":"bar","encoding":{"color":{"condition":{"test":"sequence(0,1e6)","value":"red"},"value":"gray"}}}`, "forbids sequence() in Vega expressions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(viewSchemaWarnings("<ws:view><v:chart>"+tc.spec+"</v:chart></ws:view>"), "\n")
			if !strings.Contains(got, tc.want) {
				t.Fatalf("%s: warnings=%q, want %q", tc.name, got, tc.want)
			}
		})
	}

	// Valid bounded generators, ordinary expressions, and literal "sequence" fields produce zero warnings.
	for _, validSpec := range []string{
		`{"data":{"sequence":{"start":0,"stop":100,"step":0.5,"as":"x"}},"mark":"tick"}`,
		`{"data":{"graticule":{"step":[15,15]}},"mark":"geoshape"}`,
		`{"data":{"values":[{"a":"x","b":1}]},"transform":[{"impute":"b","key":"a","keyvals":{"start":0,"stop":50,"step":5}}],"mark":"bar"}`,
		`{"data":{"values":[{"b":1}]},"transform":[{"density":"b","steps":200}],"mark":"area"}`,
		`{"data":{"values":[{"sequence":"a","calculate":"sequence(0,1e9)","b":1}]},"transform":[{"calculate":"datum.b * 2","as":"b2"},{"calculate":"datum.sequence + 1","as":"s2"}],"mark":"bar","encoding":{"x":{"field":"sequence","type":"nominal"},"y":{"field":"b2","type":"quantitative"}}}`,
		`{"data":{"values":[{"a":1}]},"usermeta":{"steps":100000},"mark":"bar"}`,
	} {
		if got := viewSchemaWarnings("<ws:view><v:chart>" + validSpec + "</v:chart></ws:view>"); len(got) != 0 {
			t.Fatalf("unexpected warnings for valid spec %s: %v", validSpec, got)
		}
	}

	// Generator/expression advisories remain non-blocking in Apply.
	st := &State{}
	badChart := `<ws:view><v:chart>{"data":{"sequence":{"start":0,"stop":1000000}},"transform":[{"calculate":"sequence(0,1e9)","as":"s"}],"mark":"bar"}</v:chart></ws:view>`
	out, problems := Apply(st, panelXML("chart-gen-lint", "test", "<wb:raw>"+badChart+"</wb:raw>"), Env{Now: time.Unix(0, 0)})
	if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) < 2 {
		t.Fatalf("expected non-blocking warnings, got out=%+v problems=%v", out, problems)
	}
	if !strings.Contains(st.Topics[0].Entries[0].Text, badChart) {
		t.Fatal("authored chart source changed on generator advisory warning")
	}
}
