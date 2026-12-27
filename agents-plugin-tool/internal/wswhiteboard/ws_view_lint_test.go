package wswhiteboard

import (
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdoc"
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

func TestViewSchemaPlacement(t *testing.T) {
	const column = "column 0"
	for _, source := range []string{
		" <ws:view><v:bogus/></ws:view>",
		"    <ws:view><v:bogus/></ws:view>",
		"see <ws:view><v:bogus/></ws:view>",
		"> <ws:view></ws:view>",
		"<ws:view></ws:view>\n\n  <ws:view></ws:view>",
	} {
		got := viewSchemaWarnings(source)
		if len(got) != 1 || !strings.Contains(got[0], column) {
			t.Errorf("%q: %v", source, got)
		}
	}
	for _, source := range []string{
		"`<ws:view>` and ``x <ws:view> y``",
		"~~~\n<ws:view>\n~~~",
		"- item\n\n  ```xml\n  <ws:view></ws:view>\n  ```",
		"<ws:view><code><ws:view></code></ws:view>",
	} {
		if got := viewSchemaWarnings(source); len(got) != 0 {
			t.Errorf("%q: %v", source, got)
		}
	}
	got := viewSchemaWarnings("<ws:view>\n<v:bogus/>")
	if len(got) != 2 || !strings.Contains(got[0], "unclosed") || !strings.Contains(got[1], "v:bogus") {
		t.Fatalf("unclosed view: %v", got)
	}
}

func TestChangedViewWarningsItemRationale(t *testing.T) {
	add := func(why string) string {
		return `<wb:add class="policy"><wb:title>q</wb:title><wb:option>x</wb:option><wb:option>y</wb:option><wb:recommend>a</wb:recommend><wb:why>` + why + `</wb:why></wb:add>`
	}
	for name, tc := range map[string]struct{ why, want string }{
		"tag":       {"<ws:view><v:bogus/></ws:view>", "unknown <v:bogus>"},
		"attribute": {"<ws:view><v:kv k='a' bad='1'/></ws:view>", "ignores attribute bad"},
		"indented":  {"prose\n\n  <ws:view></ws:view>", "column 0"},
		"unclosed":  {"<ws:view>\n<v:kv k='a' v='b'/>", "unclosed"},
		"fenced":    {"```\n<ws:view><v:bogus/>\n```", ""},
		"span":      {"use `<ws:view><v:bogus/></ws:view>` here", ""},
	} {
		t.Run(name, func(t *testing.T) {
			check := func(st *State, out Outcome, problems []string) {
				t.Helper()
				if len(problems) > 0 || out.Accepted == 0 || len(st.Items) != 1 {
					t.Fatalf("not persisted: %+v %v", out, problems)
				}
				// Block form may re-indent; the authored tags must survive.
				if !strings.Contains(st.Items[0].Rationale, "<ws:view") {
					t.Fatalf("rationale changed: %q", st.Items[0].Rationale)
				}
				got := strings.Join(out.Warnings, "\n")
				if tc.want == "" {
					if strings.Contains(got, "ws:view") {
						t.Fatalf("code example warned: %v", out.Warnings)
					}
				} else if !strings.Contains(got, "(01) wb:why: ") || !strings.Contains(got, tc.want) {
					t.Fatalf("want %q: %v", tc.want, out.Warnings)
				}
			}
			added := &State{}
			out, problems := Apply(added, `<wb:topic name="h">`+add(tc.why)+`</wb:topic>`, Env{})
			check(added, out, problems)

			modified := &State{}
			mustApply(t, modified, `<wb:topic name="h">`+add("plain")+`</wb:topic>`)
			out, problems = Apply(modified, `<wb:patch id="1"><wb:why>`+tc.why+`</wb:why></wb:patch>`, Env{})
			check(modified, out, problems)

			if got := changedViewWarnings(modified, modified); len(got) != 0 {
				t.Fatalf("unchanged rationale relinted: %v", got)
			}
		})
	}
}

func TestChangedViewWarningsItemRationaleSharesBudget(t *testing.T) {
	view := "<ws:view>" + strings.Repeat("<v:bogus/>", 10) + "</ws:view>"
	after := &State{
		Topics: []TopicDoc{{Name: "one", Body: view}},
		Items:  []Item{{ID: 1, Rationale: view}},
	}
	got := changedViewWarnings(&State{}, after)
	if len(got) != 16 || !strings.HasPrefix(got[9], "topic one: ") || !strings.HasPrefix(got[10], "(01) wb:why: ") {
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

func TestViewSchemaChartCurrencyWarningsAndApply(t *testing.T) {
	const articlePrefix = `<ws:view><v:article title="Pricing"><v:beat num="01" title="Cost"><v:em>$1.26</v:em> per request <v:metric label="Unit" value="$0.268"/>`
	valid := articlePrefix + `<v:chart title="Spend">{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"a":"A","b":1}]},"mark":"bar"}</v:chart></v:beat></v:article></ws:view>`
	if got := viewSchemaWarnings(valid); len(got) != 0 {
		t.Fatalf("valid currency article chart warnings = %v", got)
	}

	for _, tc := range []struct {
		name, body, want string
	}{
		{"invalid JSON after currency", `<v:chart title="Spend">{bad json</v:chart>`, `<v:chart> has invalid JSON`},
		{"invalid JSON remediation", `<v:chart title="Spend">{bad json</v:chart>`, `Fix the chart body and resubmit one Vega-Lite JSON object.`},
		{"invalid schema after currency", `<v:chart title="Spend">{"$schema":"https://vega.github.io/schema/vega/v5.json","mark":"bar"}</v:chart>`, `$schema must be a Vega-Lite v4/v5/v6 schema URL`},
		{"invalid schema remediation", `<v:chart title="Spend">{"$schema":"https://vega.github.io/schema/vega/v5.json","mark":"bar"}</v:chart>`, `https://vega.github.io/schema/vega-lite/v5.json or omit $schema`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := articlePrefix + tc.body + `</v:beat></v:article></ws:view>`
			got := strings.Join(viewSchemaWarnings(source), "\n")
			if !strings.Contains(got, tc.want) || !strings.Contains(got, `(chart 1 "Spend")`) {
				t.Fatalf("warnings = %q, want %q with chart label", got, tc.want)
			}
		})
	}

	t.Run("two charts carry distinct ordinals", func(t *testing.T) {
		source := `<ws:view><v:article><v:em>$1.26</v:em><v:chart title="First">{bad</v:chart><v:metric value="$0.268"/><v:chart title="Second">{"$schema":"bad","mark":"bar"}</v:chart></v:article></ws:view>`
		got := strings.Join(viewSchemaWarnings(source), "\n")
		for _, want := range []string{`(chart 1 "First")`, `(chart 2 "Second")`, `invalid JSON`, `$schema must be a Vega-Lite`} {
			if !strings.Contains(got, want) {
				t.Fatalf("warnings = %q, want %q", got, want)
			}
		}
	})

	t.Run("Apply commits bad JSON chart with preservation and remediation", func(t *testing.T) {
		st := &State{}
		source := articlePrefix + `<v:chart title="Spend">{bad json</v:chart></v:beat></v:article></ws:view>`
		out, problems := Apply(st, panelXML("pricing", "Cost", "<wb:raw>"+source+"</wb:raw>"), Env{Now: time.Unix(0, 0)})
		if len(problems) > 0 || out.Accepted == 0 || len(out.Warnings) == 0 {
			t.Fatalf("expected committed advisory, out=%+v problems=%v", out, problems)
		}
		got := strings.Join(out.Warnings, "\n")
		for _, want := range []string{`p1 (e1):`, `warning: ws:view`, `<v:chart> has invalid JSON`, `Fix the chart body and resubmit one Vega-Lite JSON object.`, `(chart 1 "Spend")`} {
			if !strings.Contains(got, want) {
				t.Fatalf("warnings = %q, want %q", got, want)
			}
		}
		stored := st.Topics[0].Entries[0].Text
		if !strings.Contains(stored, `<v:em>$1.26</v:em>`) || !strings.Contains(stored, `<v:metric label="Unit" value="$0.268"/>`) || !strings.Contains(stored, `<v:chart title="Spend">{bad json</v:chart>`) {
			t.Fatalf("authored source changed on advisory warning: %s", stored)
		}
	})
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

func TestViewSchemaChartExpressionGuardAndTickCount(t *testing.T) {
	const barBase = `"data":{"values":[{"a":"x","b":1}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative"}}`

	// S12-I1: escaped identifiers, case variants, new forbidden functions, and event-stream/bind.legend keys.
	exprCases := []struct{ name, spec, want string }{
		{
			name: "uXXXX escaped sequence() in calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"sequen\\u0063e(0, 1e9)","as":"s"}]}`,
			want: "forbids sequence() in Vega expressions",
		},
		{
			name: "u{X...} escaped sequence() in calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"sequen\\u{63}e(0, 1e9)","as":"s"}]}`,
			want: "forbids sequence() in Vega expressions",
		},
		{
			name: "timeSequence() in calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"timeSequence('milliseconds', 0, 1e9)","as":"s"}]}`,
			want: "forbids timesequence() in Vega expressions",
		},
		{
			name: "utcSequence() in calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"utcSequence('milliseconds', 0, 1e9)","as":"s"}]}`,
			want: "forbids utcsequence() in Vega expressions",
		},
		{
			name: "TimeSequence() mixed-case variant",
			spec: `{` + barBase + `,"transform":[{"calculate":"TimeSequence('milliseconds', 0, 1e9)","as":"s"}]}`,
			want: "forbids timesequence() in Vega expressions",
		},
		{
			name: "SEQUENCE() upper-case variant",
			spec: `{` + barBase + `,"transform":[{"calculate":"SEQUENCE(0, 1e9)","as":"s"}]}`,
			want: "forbids sequence() in Vega expressions",
		},
		{
			name: "pad() in calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"pad('', 4e8)","as":"s"}]}`,
			want: "forbids pad() in Vega expressions",
		},
		{
			name: "regexp() in calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"regexp('(a+)+$')","as":"s"}]}`,
			want: "forbids regexp() in Vega expressions",
		},
		{
			name: "sequence() in params[].select.on",
			spec: `{` + barBase + `,"params":[{"name":"p","select":{"type":"point","on":"click[length(sequence(0, 1e8)) > 0]"}}]}`,
			want: "forbids sequence() in Vega expressions",
		},
		{
			name: "timeSequence() in params[].select.clear",
			spec: `{` + barBase + `,"params":[{"name":"p","select":{"type":"point","clear":"dblclick[length(timeSequence('seconds', 0, 1e8)) > 0]"}}]}`,
			want: "forbids timesequence() in Vega expressions",
		},
		{
			name: "pad() in string translate",
			spec: `{` + barBase + `,"params":[{"name":"p","select":{"type":"interval","translate":"[pointerdown[pad('', 4e8)], window:pointerup] > pointermove"}}]}`,
			want: "forbids pad() in Vega expressions",
		},
		{
			name: "regexp() in string zoom",
			spec: `{` + barBase + `,"params":[{"name":"p","select":{"type":"interval","zoom":"wheel![regexp('(a+)+$')]"}}]}`,
			want: "forbids regexp() in Vega expressions",
		},
		{
			name: "sequence() in params[].bind.legend",
			spec: `{` + barBase + `,"params":[{"name":"p","select":{"type":"point","fields":["a"]},"bind":{"legend":"click[length(sequence(0, 1e8)) > 0]"}}]}`,
			want: "forbids sequence() in Vega expressions",
		},
		{
			name: "utcSequence() in v4 selection.<name>.bind.legend",
			spec: `{` + barBase + `,"selection":{"s":{"type":"single","bind":{"legend":"dblclick[length(utcSequence('milliseconds', 0, 1e8)) > 0]"}}}}`,
			want: "forbids utcsequence() in Vega expressions",
		},
	}
	for _, tc := range exprCases {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(viewSchemaWarnings("<ws:view><v:chart>"+tc.spec+"</v:chart></ws:view>"), "\n")
			if !strings.Contains(got, tc.want) {
				t.Fatalf("%s: warnings=%q, want %q", tc.name, got, tc.want)
			}
		})
	}

	// S12-I2: valid tickCount values (0, 5, 100) produce no warnings.
	for _, validTC := range []string{"0", "5", "100"} {
		t.Run("valid tickCount "+validTC, func(t *testing.T) {
			spec := `{"data":{"values":[{"a":"x","b":1}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal","axis":{"tickCount":` + validTC + `}},"y":{"field":"b","type":"quantitative"}}}`
			if got := viewSchemaWarnings("<ws:view><v:chart>" + spec + "</v:chart></ws:view>"); len(got) != 0 {
				t.Fatalf("unexpected warnings for tickCount=%s: %v", validTC, got)
			}
		})
	}

	// S12-I2: out-of-range and non-numeric tickCount forms warn across every spec location.
	badTickValues := []struct{ label, raw string }{
		{"101", `101`},
		{"-1", `-1`},
		{"interval object", `{"interval":"millisecond","step":1}`},
		{"string interval", `"millisecond"`},
		{"ExprRef", `{"expr":"1e7"}`},
		{"boolean", `true`},
	}
	tickLocations := []struct {
		name  string
		build func(tc string) string
	}{
		{
			name: "axis",
			build: func(tc string) string {
				return `{"data":{"values":[{"a":"x","b":1}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative","axis":{"tickCount":` + tc + `}}}}`
			},
		},
		{
			name: "legend",
			build: func(tc string) string {
				return `{` + barBase + `,"encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative"},"color":{"field":"b","type":"quantitative","legend":{"tickCount":` + tc + `}}}}`
			},
		},
		{
			name: "scale",
			build: func(tc string) string {
				return `{"data":{"values":[{"a":"x","b":1}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative","scale":{"tickCount":` + tc + `}}}}`
			},
		},
		{
			name: "config.axis",
			build: func(tc string) string {
				return `{` + barBase + `,"config":{"axis":{"tickCount":` + tc + `}}}`
			},
		},
		{
			name: "config.axisX",
			build: func(tc string) string {
				return `{` + barBase + `,"config":{"axisX":{"tickCount":` + tc + `}}}`
			},
		},
		{
			name: "config.legend",
			build: func(tc string) string {
				return `{` + barBase + `,"config":{"legend":{"tickCount":` + tc + `}}}`
			},
		},
		{
			name: "config.style.<name> via axis style",
			build: func(tc string) string {
				return `{"data":{"values":[{"a":"x","b":1}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative","axis":{"style":"dense"}}},"config":{"style":{"dense":{"tickCount":` + tc + `}}}}`
			},
		},
	}
	for _, loc := range tickLocations {
		for _, bad := range badTickValues {
			t.Run(loc.name+" tickCount="+bad.label, func(t *testing.T) {
				got := strings.Join(viewSchemaWarnings("<ws:view><v:chart>"+loc.build(bad.raw)+"</v:chart></ws:view>"), "\n")
				if !strings.Contains(got, "<v:chart> tickCount must be a number from 0 to 100") {
					t.Fatalf("warnings=%q, want tickCount advisory", got)
				}
			})
		}
	}

	// Valid unaffected specs, data.values/datasets tickCount, boolean translate/zoom, and division expressions pass cleanly.
	validSpecs := []struct{ name, spec string }{
		{
			name: "tickCount inside data.values rows",
			spec: `{"data":{"values":[{"a":"x","b":1,"tickCount":10000000}]},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative"}}}`,
		},
		{
			name: "tickCount inside datasets rows",
			spec: `{"datasets":{"d":[{"a":"x","b":1,"tickCount":{"interval":"millisecond","step":1}}]},"data":{"name":"d"},"mark":"bar","encoding":{"x":{"field":"a","type":"nominal"},"y":{"field":"b","type":"quantitative"}}}`,
		},
		{
			name: "boolean translate and zoom",
			spec: `{` + barBase + `,"params":[{"name":"brush","select":{"type":"interval","translate":true,"zoom":false}}]}`,
		},
		{
			name: "datum division calculate",
			spec: `{` + barBase + `,"transform":[{"calculate":"datum.a / 2 / datum.b","as":"q"}]}`,
		},
		{
			name: "safe on, clear, and bind.legend",
			spec: `{` + barBase + `,"params":[{"name":"p","select":{"type":"point","on":"click","clear":"dblclick"},"bind":{"legend":"click"}}]}`,
		},
		{
			name: "out-of-range unicode escape left as-is",
			spec: `{` + barBase + `,"transform":[{"calculate":"datum.a + '\\u{110000}'","as":"s"}]}`,
		},
	}
	for _, tc := range validSpecs {
		t.Run("valid "+tc.name, func(t *testing.T) {
			if got := viewSchemaWarnings("<ws:view><v:chart>" + tc.spec + "</v:chart></ws:view>"); len(got) != 0 {
				t.Fatalf("unexpected warnings for %s: %v", tc.name, got)
			}
		})
	}
}

func TestViewSchemaChartFormatterAndScaleBase(t *testing.T) {
	const bar = `"data":{"values":[{"a":"x","b":1}]},"mark":"bar"`
	check := func(t *testing.T, spec, want string) {
		t.Helper()
		warnings := viewSchemaWarnings("<ws:view><v:chart>" + spec + "</v:chart></ws:view>")
		if want == "" {
			if len(warnings) != 0 {
				t.Fatalf("unexpected warnings: %v", warnings)
			}
		} else if got := strings.Join(warnings, "\n"); !strings.Contains(got, want) {
			t.Fatalf("warnings=%q, want %q", got, want)
		}
	}
	for _, key := range []string{"formatType", "numberFormatType", "timeFormatType", "normalizedNumberFormatType"} {
		t.Run(key, func(t *testing.T) {
			build := func(value string) string {
				if key == "formatType" {
					return "{" + bar + `,"encoding":{"y":{"field":"b","type":"quantitative","axis":{"formatType":` + value + `}}}}`
				}
				return "{" + bar + `,"config":{"` + key + `":` + value + `}}`
			}
			// Vega-Lite appends "(" to custom formatter names.
			for _, value := range []string{`"timeSequence('quarter',0,1e11,1e9)+abs"`, `"sequence"`, `"sequen\\u0063e"`, `"sequen\\u{63}e"`} {
				t.Run(value, func(t *testing.T) { check(t, build(value), "sequence() in Vega expressions") })
			}
			for _, value := range []string{`"number"`, `"time"`, `"customFormatter"`} {
				t.Run(value, func(t *testing.T) { check(t, build(value), "") })
			}
		})
	}
	for _, value := range []string{`"sequence"`, `"sequen\\u0063e"`} {
		t.Run("calculate "+value, func(t *testing.T) {
			check(t, "{"+bar+`,"transform":[{"calculate":`+value+`,"as":"s"}]}`, "")
		})
	}
	for _, location := range []string{"scale", "config.scale"} {
		t.Run(location, func(t *testing.T) {
			build := func(base string) string {
				if location == "scale" {
					return "{" + bar + `,"encoding":{"y":{"field":"b","type":"quantitative","scale":{"type":"log","base":` + base + `}}}}`
				}
				return "{" + bar + `,"config":{"scale":{"base":` + base + `}}}`
			}
			for _, base := range []string{`1e9`, `-1`, `0`, `1`, `100.01`, `"10"`, `null`, `true`, `{"expr":"10"}`} {
				t.Run(base, func(t *testing.T) {
					check(t, build(base), "scale.base must be a finite number greater than 1 and at most 100")
				})
			}
			for _, base := range []string{"1.01", "2", "10", "100"} {
				t.Run(base, func(t *testing.T) { check(t, build(base), "") })
			}
			// encoding/json rejects overflow before the scale guard sees a value.
			t.Run("overflow", func(t *testing.T) { check(t, build("1e999"), "has invalid JSON:") })
		})
	}
	const row = `{"formatType":"sequence","numberFormatType":"sequence","timeFormatType":"sequence","normalizedNumberFormatType":"sequence","scale":{"base":1e9},"base":{"expr":"10"}}`
	t.Run("inline values", func(t *testing.T) { check(t, `{"mark":"bar","data":{"values":[`+row+`]}}`, "") })
	t.Run("inline datasets", func(t *testing.T) { check(t, `{"mark":"bar","data":{"name":"d"},"datasets":{"d":[`+row+`]}}`, "") })
}

func TestViewSchemaChartNamedStylesAndInlineRows(t *testing.T) {
	for _, name := range []string{"datasets", "values"} {
		t.Run("style "+name, func(t *testing.T) {
			spec := `{"mark":"point","data":{"values":[{"x":0},{"x":125}]},"encoding":{"x":{"field":"x","type":"quantitative","axis":{"style":"` + name + `"}}},"config":{"style":{"` + name + `":{"tickCount":125}}}}`
			got := viewSchemaWarnings("<ws:view><v:chart>" + spec + "</v:chart></ws:view>")
			if len(got) != 1 || got[0] != "warning: ws:view <v:chart> tickCount must be a number from 0 to 100" {
				t.Fatalf("style warnings = %v", got)
			}
		})
	}
	const row = `{"tickCount":{"interval":"millisecond","step":1},"scale":{"base":101},"formatType":"sequence","background":"https://example.com/bg","image":"https://example.com/image","mark":"image","nested":{"url":"https://example.com/item","tickCount":125}}`
	for _, tc := range []struct{ name, spec string }{
		{"named object", `{"mark":"point","data":{"name":"rows"},"datasets":{"rows":` + row + `}}`},
		{"named array", `{"mark":"point","data":{"name":"rows"},"datasets":{"rows":[` + row + `]}}`},
		{"values object", `{"mark":"point","data":{"values":` + row + `}}`},
		{"values array", `{"mark":"point","data":{"values":[` + row + `]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewSchemaWarnings("<ws:view><v:chart>" + tc.spec + "</v:chart></ws:view>"); len(got) != 0 {
				t.Fatalf("ordinary row warnings = %v", got)
			}
		})
	}
}

func TestViewSchemaChartDatasetURLScope(t *testing.T) {
	for _, tc := range []struct {
		name, spec string
		wantURL    bool
	}{
		{"root object entry", `{"mark":"point","datasets":{"remote":{"url":"https://example.com/data"}}}`, true},
		{"root entries deduplicated", `{"mark":"point","datasets":{"a":{"url":"/a"},"b":{"url":"/b"}},"data":{"url":"/c"}}`, true},
		{"array row URL", `{"mark":"point","datasets":{"rows":[{"url":"/datum"}]}}`, false},
		{"nested object row URL", `{"mark":"point","datasets":{"rows":{"nested":{"url":"/datum"}}}}`, false},
		{"values row URL", `{"mark":"point","data":{"values":[{"url":"/datum"}]}}`, false},
		{"style datasets entry URL", `{"mark":"point","config":{"style":{"datasets":{"remote":{"url":"/datum"}}}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := viewSchemaWarnings("<ws:view><v:chart>" + tc.spec + "</v:chart></ws:view>")
			if !tc.wantURL {
				if len(got) != 0 {
					t.Fatalf("unexpected warnings = %v", got)
				}
			} else if len(got) != 1 || got[0] != "warning: ws:view <v:chart> forbids external data.url; use inline data.values" {
				t.Fatalf("URL warnings = %v", got)
			}
		})
	}
}

func TestViewSchemaChartRecursiveForbiddenKeys(t *testing.T) {
	for _, key := range []string{"__proto__", "constructor", "prototype"} {
		for _, location := range []string{"named object", "named array", "values object", "values array", "spec"} {
			t.Run(location+"/"+key, func(t *testing.T) {
				// Raw JSON preserves own __proto__ keys. Repeat the key at several depths
				// to verify the per-chart advisory budget independently of map order.
				row := `{"nested":[{"` + key + `":1},{"deep":{"` + key + `":2}}]}`
				var spec string
				switch location {
				case "named object":
					spec = `{"mark":"point","datasets":{"rows":` + row + `}}`
				case "named array":
					spec = `{"mark":"point","datasets":{"rows":[` + row + `,` + row + `]}}`
				case "values object":
					spec = `{"mark":"point","data":{"values":` + row + `}}`
				case "values array":
					spec = `{"mark":"point","data":{"values":[` + row + `,` + row + `]}}`
				case "spec":
					spec = `{"mark":"point","config":` + row + `}`
				}
				got := viewSchemaWarnings("<ws:view><v:chart>" + spec + "</v:chart></ws:view>")
				if len(got) != 1 || got[0] != "warning: ws:view <v:chart> forbidden key "+key {
					t.Fatalf("forbidden-key warnings = %v", got)
				}
			})
		}
	}
}

func TestViewRecipesLintClean(t *testing.T) {
	doc, err := wsdoc.ReadConvention("ws-view-recipes")
	if err != nil {
		t.Fatal(err)
	}
	var recipes []string
	var cur []string
	in := false
	for _, line := range strings.Split(doc, "\n") {
		switch {
		case !in && line == "```xml recipe":
			in, cur = true, nil
		case in && line == "```":
			recipes = append(recipes, strings.Join(cur, "\n"))
			in = false
		case in:
			cur = append(cur, line)
		}
	}
	if len(recipes) < 3 {
		t.Fatalf("found %d recipes, want >= 3", len(recipes))
	}
	charts := 0
	for i, r := range recipes {
		if !strings.HasPrefix(r, "<ws:view>") || !strings.HasSuffix(r, "</ws:view>") {
			t.Errorf("recipe %d is not a column-0 ws:view block", i)
		}
		if strings.Contains(r, "<v:chart") {
			charts++
		}
		if got := viewSchemaWarnings(r); len(got) != 0 {
			t.Errorf("recipe %d warnings: %v", i, got)
		}
	}
	if charts < 2 {
		t.Errorf("chart recipes = %d, want >= 2", charts)
	}
	// Non-vacuity: a broken snippet in the same form must warn.
	if got := viewSchemaWarnings("<ws:view>\n<v:bogus/>\n</ws:view>"); len(got) == 0 {
		t.Fatal("lint produced no warning for unknown tag; recipe lint is vacuous")
	}
}
