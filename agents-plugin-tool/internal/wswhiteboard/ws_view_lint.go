package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	xhtml "golang.org/x/net/html"
)

// This is the authoring schema of compileElement and preprocessDsl in
// agents-plugin-tool/frontend/src/ws-view/compiler.ts and dsl.ts.
// Diagram annotations have a separate parent-specific schema.
var viewSchema = map[string]string{
	"v:article": "eyebrow title subtitle depth-lock",
	"v:beat":    "num title id",
	"v:lead":    "", "v:steps": "", "v:step": "num title id tone",
	"v:em": "tone", "v:term": "tone label title tag formula",
	"v:deep": "tone open summary badge", "v:compare": "cols",
	"v:figure": "tone title caption", "v:metric": "tone label value unit delta",
	"v:split": "cols", "v:grid": "cols", "v:stack": "align", "v:row": "align",
	"v:tabs": "state", "v:tab": "value label",
	"v:card":    "tone title subtitle badge badge-tone",
	"v:callout": "tone title", "v:badge": "tone dot",
	"v:kv":      "k label v value mono tone",
	"v:trigger": "variant", "v:when": "expr", "v:popover": "when title align",
	"v:drawer": "when title", "v:mermaid": "height title active",
	"v:chart": "title height",
	"v:node":  "for node title summary subtitle badge tone w h",
	"v:scene": "label focus",
}

// viewTagRE matches what wsViewParser would claim as a view opener at column 0.
var viewTagRE = regexp.MustCompile(`(?i)<ws:view(?:\s|>)`)

var vegaLiteSchemaRE = regexp.MustCompile(`^https://vega\.github\.io/schema/vega-lite/v[456](?:\.\d+)*\.json$`)

// Visible attributes and generated content mirror compileElement/preprocess.
// Layout/state wrappers add no content of their own. Diagram annotations are
// rendered by their enclosing mermaid canvas; tabs generate labels even empty.
func viewVisibleContent(tag string, ancestors []string) (string, bool) {
	switch tag {
	case "v:article":
		return " eyebrow title subtitle ", false
	case "v:beat":
		return " num title ", false
	case "v:step":
		for _, parent := range ancestors {
			if parent == "v:steps" {
				return " num title ", true
			}
		}
		return " num title ", false
	case "v:deep", "v:term", "v:mermaid", "v:chart":
		// Disclosure caret/default label, term dot, and diagram/chart chrome.
		return "", true
	case "v:tab":
		return "", len(ancestors) > 0 && ancestors[len(ancestors)-1] == "v:tabs"
	case "v:figure":
		return " title caption ", false
	case "v:metric":
		return " label value unit delta ", false
	case "v:card":
		return " title subtitle badge ", false
	case "v:callout", "v:popover", "v:drawer":
		return " title ", false
	case "v:kv":
		return " k label v value ", false
	}
	return "", false
}

func viewSchemaWarnings(source string) []string {
	lower := strings.ToLower(source)
	if !strings.Contains(lower, "<ws:view") {
		return nil
	}
	src := []byte(source)
	p := &pageData{}
	doc := p.panelMarkdown().Parser().Parse(text.NewReader(src))
	// Number actual charts across the entry when more than one is possible.
	charts := chartLintContext{numbered: strings.Count(lower, "<v:chart") > 1}
	var warnings []string
	// outside is the source with code and parsed views blanked: a view tag
	// left in it is one the renderer shows as literal text.
	outside := []byte(source)
	blank := func(s text.Segment) {
		for i := s.Start; i < s.Stop; i++ {
			outside[i] = ' '
		}
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.FencedCodeBlock:
			for i := 0; i < v.Lines().Len(); i++ {
				blank(v.Lines().At(i))
			}
		case *ast.CodeSpan:
			for c := v.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					blank(t.Segment)
				}
			}
			return ast.WalkSkipChildren, nil
		case *wsViewBlock:
			for i := 0; i < v.Lines().Len(); i++ {
				blank(v.Lines().At(i))
			}
			if !v.closed {
				warnings = append(warnings, "warning: ws:view is unclosed; add </ws:view>")
			}
			warnings = append(warnings, charts.lintViewMarkup(v.source(src))...)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	if viewTagRE.Match(outside) {
		warnings = append([]string{"warning: ws:view must start at column 0 on its own line"}, warnings...)
	}
	if len(warnings) > 16 {
		warnings = warnings[:16]
	}
	return warnings
}

type viewLintFrame struct {
	tag       string
	content   bool
	blocks    int
	bodyStart int
}

type chartLintContext struct {
	numbered bool
	ordinal  int
}

func (charts *chartLintContext) lintViewMarkup(source string) []string {
	var warnings []string
	warn := func(s string) {
		if len(warnings) < 16 {
			warnings = append(warnings, "warning: ws:view "+s)
		}
	}
	var stack []viewLintFrame
	var nameScratch []string
	names := func() []string {
		if cap(nameScratch) < len(stack) {
			nameScratch = make([]string, len(stack))
		}
		a := nameScratch[:len(stack)]
		for i := range stack {
			a[i] = stack[i].tag
		}
		return a
	}
	// Chart bodies are opaque, so all warnings since the opening tag
	// (including attributes before title) belong to this chart.
	var chartWarningStart int
	var chartTitle string
	finish := func(f viewLintFrame, endPos int) {
		if f.tag == "v:row" && !f.content {
			warn("<v:row> is empty; add body children")
		}
		if f.tag == "v:compare" && f.blocks == 0 {
			warn("<v:compare> has no non-empty block children; use v:card, v:callout, or v:figure")
		}
		if f.tag == "v:chart" {
			body := ""
			if f.bodyStart > 0 && endPos >= f.bodyStart && endPos <= len(source) {
				body = source[f.bodyStart:endPos]
			}
			lintChartBody(body, warn)
			if len(warnings) > chartWarningStart && (charts.numbered || chartTitle != "") {
				label := "chart " + strconv.Itoa(charts.ordinal)
				if chartTitle != "" {
					label += fmt.Sprintf(" %.64q", chartTitle)
				}
				for i := chartWarningStart; i < len(warnings); i++ {
					warnings[i] += " (" + label + ")"
				}
			}
		}
	}
	for i := 0; i < len(source); {
		ns := names()
		if !stackHasLiteral(ns) && !stackDiagramSource(ns) && !stackChartSource(ns) {
			article := false
			for _, tag := range ns {
				if tag == "v:article" {
					article = true
				}
			}
			if article {
				// Share the article preprocessor's lexical code/math boundaries,
				// without rendering Markdown or resolving any external resource.
				if i == 0 || source[i-1] == '\n' {
					if next := scanFencedCode(source, i, len(source)); next > 0 {
						if len(stack) > 0 {
							stack[len(stack)-1].content = true
						}
						i = next
						continue
					}
					if next := scanBlockMath(source, i, len(source)); next > 0 {
						if len(stack) > 0 {
							stack[len(stack)-1].content = true
						}
						i = next
						continue
					}
				}
				if source[i] == '`' {
					if len(stack) > 0 {
						stack[len(stack)-1].content = true
					}
					i = scanInlineCode(source, i, len(source))
					continue
				}
				if source[i] == '$' {
					if next := scanInlineMath(source, i, len(source)); next > 0 {
						if len(stack) > 0 {
							stack[len(stack)-1].content = true
						}
						i = next
						continue
					}
				}
			}
		}
		if source[i] != '<' {
			if len(stack) > 0 && strings.TrimSpace(source[i:i+1]) != "" {
				stack[len(stack)-1].content = true
			}
			i++
			continue
		}
		if stackChartSource(ns) {
			if _, size, ok := matchChartEndTag(source[i:]); ok {
				for j := len(stack) - 1; j >= 0; j-- {
					if stack[j].tag == "v:chart" {
						for k := len(stack) - 1; k >= j; k-- {
							f := stack[k]
							finish(f, i)
							if k > 0 && f.content {
								stack[k-1].content = true
							}
						}
						stack = stack[:j]
						break
					}
				}
				i += size
				continue
			}
			if len(stack) > 0 {
				stack[len(stack)-1].content = true
			}
			i++
			continue
		}
		if _, n := ParseAction(source[i:]); n > 0 {
			if len(stack) > 0 {
				stack[len(stack)-1].content = true
			}
			i += n
			continue
		}
		if _, n := ParseReference(source[i:]); n > 0 {
			if len(stack) > 0 {
				stack[len(stack)-1].content = true
			}
			i += n
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(source[i:]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		if tt != xhtml.StartTagToken && tt != xhtml.SelfClosingTagToken && tt != xhtml.EndTagToken && tt != xhtml.CommentToken {
			i++
			continue
		}
		size := len(z.Raw())
		if tt == xhtml.CommentToken {
			i += size
			continue
		}
		name, has := z.TagName()
		tag := string(name)
		literal := stackHasLiteral(ns)
		diagram := stackDiagramSource(ns)
		annotation := tag == "v:node" || tag == "v:scene" || tag == "v:beat"
		if literal {
			if tt == xhtml.EndTagToken && len(stack) > 0 && stack[len(stack)-1].tag == tag {
				content := stack[len(stack)-1].content
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && content && (tag == "code" || tag == "pre" || tag == "textarea") {
					stack[len(stack)-1].content = true
				}
			}
			i += size
			continue
		}
		if diagram && !(annotation || tt == xhtml.EndTagToken && tag == "v:mermaid") {
			i += size
			continue
		}
		if tt == xhtml.EndTagToken {
			for j := len(stack) - 1; j >= 0; j-- {
				if stack[j].tag == tag {
					for k := len(stack) - 1; k >= j; k-- {
						f := stack[k]
						finish(f, i)
						if k > 0 && f.content {
							stack[k-1].content = true
							if f.tag == "v:card" || f.tag == "v:callout" || f.tag == "v:figure" {
								stack[k-1].blocks++
							}
						}
					}
					stack = stack[:j]
					break
				}
			}
			i += size
			continue
		}
		if tag == "v:chart" {
			charts.ordinal++
			chartWarningStart, chartTitle = len(warnings), ""
		}
		visible, headerContent := viewVisibleContent(tag, ns)
		if strings.HasPrefix(tag, "v:") {
			attrs, known := viewSchema[tag]
			if !known {
				warn("unknown <" + tag + ">; check the tag name")
			} else {
				parent := ""
				if len(stack) > 0 {
					parent = stack[len(stack)-1].tag
				}
				if (tag == "v:node" || tag == "v:scene") && parent != "v:mermaid" {
					warn("<" + tag + "> requires parent <v:mermaid>")
				}
				if tag == "v:tab" && parent != "v:tabs" {
					warn("<v:tab> requires parent <v:tabs>")
				}
				if tag == "v:beat" && parent == "v:mermaid" {
					attrs = "title focus tone badge"
				}
				allowed := " " + attrs + " "
				if tag == "v:card" || tag == "v:badge" || tag == "v:trigger" {
					allowed += "ws-set ws-toggle active-when "
				}
				for has {
					key, value, more := z.TagAttr()
					has = more
					k := string(key)
					if tag == "v:badge" && k == "dot" || strings.TrimSpace(string(value)) != "" && strings.Contains(visible, " "+k+" ") {
						headerContent = true
					}
					if !strings.Contains(allowed, " "+k+" ") {
						hint := ""
						if tag == "v:callout" && k == "kind" {
							hint = "; use tone"
						}
						warn("<" + tag + "> ignores attribute " + k + hint)
					} else if tag == "v:chart" && k == "title" {
						chartTitle = strings.TrimSpace(string(value))
					} else if tag == "v:chart" && k == "height" && !isValidChartHeight(strings.TrimSpace(string(value))) {
						warn(`<v:chart> height must be "auto" or a positive integer`)
					}
				}
				if parent == "v:compare" && tag == "v:row" {
					warn("<v:compare> expects v:card, v:callout, or v:figure children; v:row is a flex container")
				}
			}
		}
		f := viewLintFrame{tag: tag, content: headerContent}
		if tt == xhtml.SelfClosingTagToken || voidTags[tag] {
			finish(f, i)
			if len(stack) > 0 && (headerContent || voidTags[tag]) {
				stack[len(stack)-1].content = true
				if tag == "v:card" || tag == "v:callout" || tag == "v:figure" {
					stack[len(stack)-1].blocks++
				}
			}
		} else {
			if tag == "v:chart" {
				f.bodyStart = i + size
			}
			stack = append(stack, f)
		}
		i += size
	}
	for j := len(stack) - 1; j >= 0; j-- {
		finish(stack[j], len(source))
	}
	return warnings
}

func isValidChartHeight(v string) bool {
	if v == "auto" {
		return true
	}
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(v)
	return err == nil && n > 0
}

type chartLintSeen struct {
	forbiddenKey     bool
	dataURL          bool
	imageMark        bool
	remoteBG         bool
	sequence         bool
	graticule        bool
	imputeKeyvals    bool
	sampledTransform bool
	bin              bool
	exprSequence     bool
	tickCount        bool
	scaleBase        bool
}

const (
	chartMaxRows            = 10000
	chartMaxGraticulePoints = 10 * chartMaxRows
	chartMaxRegressionOrder = 20
	chartMaxTickCount       = 100
	chartGraticulePrecision = 2.5
)

var (
	chartExprForbiddenRE = regexp.MustCompile(`(?i)\b((?:time|utc)?sequence|pad|regexp)\s*\(`)
	chartUnicodeEscapeRE = regexp.MustCompile(`\\u(?:\{([0-9a-fA-F]+)\}|([0-9a-fA-F]{4}))`)
	chartExprKeys        = map[string]bool{
		"formatType": true, "numberFormatType": true, "timeFormatType": true, "normalizedNumberFormatType": true,
		"calculate": true, "expr": true, "filter": true, "test": true,
		"labelExpr": true, "toggle": true, "signal": true, "update": true,
		"on": true, "clear": true, "translate": true, "zoom": true,
	}
	chartSampledTransforms = []string{"density", "loess", "regression"}
	chartSampleStepKeys    = []string{"steps", "minsteps", "maxsteps"}
)

func lintChartBody(body string, warn func(string)) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		warn("<v:chart> is empty; add a Vega-Lite JSON specification")
		return
	}
	var raw any
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		warn("<v:chart> has invalid JSON: " + err.Error() + ". Fix the chart body and resubmit one Vega-Lite JSON object.")
		return
	}
	spec, ok := raw.(map[string]any)
	if !ok || spec == nil {
		warn("<v:chart> JSON must be a top-level object. Put rows in data.values inside a Vega-Lite specification.")
		return
	}
	if schemaVal, hasSchema := spec["$schema"]; hasSchema {
		schemaStr, ok := schemaVal.(string)
		if !ok || !vegaLiteSchemaRE.MatchString(schemaStr) {
			warn("<v:chart> $schema must be a Vega-Lite v4/v5/v6 schema URL. Use https://vega.github.io/schema/vega-lite/v5.json or omit $schema.")
		}
	}
	var seen chartLintSeen
	lintChartSpecNode(spec, 0, "", false, false, &seen, warn)
}

func chartFiniteFloat(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
}

func chartSequenceWarning(seq any, what string) string {
	m, ok := seq.(map[string]any)
	if !ok || m == nil {
		return what + " must be {start, stop, step}"
	}
	start, okStart := chartFiniteFloat(m["start"])
	stop, okStop := chartFiniteFloat(m["stop"])
	step := 1.0
	okStep := true
	if stepVal, hasStep := m["step"]; hasStep {
		step, okStep = chartFiniteFloat(stepVal)
	}
	if !okStart || !okStop || !okStep {
		return what + " start, stop and step must be finite numbers"
	}
	if step == 0 {
		return what + " step must not be 0"
	}
	if stop != start && (stop > start) != (step > 0) {
		return what + " step never reaches stop"
	}
	if n := math.Ceil(math.Abs(stop-start) / math.Abs(step)); !(n <= chartMaxRows) {
		return what + " generates more than " + strconv.Itoa(chartMaxRows) + " rows"
	}
	return ""
}

func chartDegreePair(v any, present bool, dflt [2]float64) ([2]float64, bool) {
	if !present {
		return dflt, true
	}
	if n, ok := chartFiniteFloat(v); ok {
		return [2]float64{n, n}, true
	}
	if arr, ok := v.([]any); ok && len(arr) == 2 {
		if a, okA := chartFiniteFloat(arr[0]); okA {
			if b, okB := chartFiniteFloat(arr[1]); okB {
				return [2]float64{a, b}, true
			}
		}
	}
	return [2]float64{}, false
}

func chartExtentSpan(v any, present bool, dflt [2]float64) ([2]float64, bool) {
	if !present {
		return dflt, true
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != 2 {
		return [2]float64{}, false
	}
	lo, okLo := chartDegreePair(arr[0], true, [2]float64{})
	hi, okHi := chartDegreePair(arr[1], true, [2]float64{})
	if _, loArr := arr[0].([]any); !loArr || !okLo {
		return [2]float64{}, false
	}
	if _, hiArr := arr[1].([]any); !hiArr || !okHi {
		return [2]float64{}, false
	}
	return [2]float64{math.Abs(hi[0] - lo[0]), math.Abs(hi[1] - lo[1])}, true
}

func chartGraticulePoints(span, step [2]float64, prec float64) float64 {
	return (span[0]/step[0]+1)*(span[1]/prec+1) + (span[1]/step[1]+1)*(span[0]/prec+1)
}

func chartGraticuleWarning(g any) string {
	if _, ok := g.(bool); ok {
		return ""
	}
	gm, ok := g.(map[string]any)
	if !ok || gm == nil {
		return "data.graticule must be true or an object"
	}
	extVal, hasExt := gm["extent"]
	extMajVal, hasExtMaj := gm["extentMajor"]
	if !hasExtMaj {
		extMajVal, hasExtMaj = extVal, hasExt
	}
	extMinVal, hasExtMin := gm["extentMinor"]
	if !hasExtMin {
		extMinVal, hasExtMin = extVal, hasExt
	}
	majorSpan, okMajSpan := chartExtentSpan(extMajVal, hasExtMaj, [2]float64{360, 180})
	minorSpan, okMinSpan := chartExtentSpan(extMinVal, hasExtMin, [2]float64{360, 160})
	if !okMajSpan || !okMinSpan {
		return "data.graticule extents must be [[x0, y0], [x1, y1]] finite numbers"
	}
	stepMajVal, hasStepMaj := gm["stepMajor"]
	majorStep, okMajStep := chartDegreePair(stepMajVal, hasStepMaj, [2]float64{90, 360})
	stepMinVal, hasStepMin := gm["stepMinor"]
	if !hasStepMin {
		stepMinVal, hasStepMin = gm["step"]
	}
	minorStep, okMinStep := chartDegreePair(stepMinVal, hasStepMin, [2]float64{10, 10})
	prec := chartGraticulePrecision
	okPrec := true
	if precVal, hasPrec := gm["precision"]; hasPrec {
		prec, okPrec = chartFiniteFloat(precVal)
	}
	if !okMajStep || !okMinStep || !okPrec {
		return "data.graticule steps and precision must be finite numbers"
	}
	if min(majorStep[0], majorStep[1], minorStep[0], minorStep[1], prec) <= 0 {
		return "data.graticule steps and precision must be positive"
	}
	points := chartGraticulePoints(majorSpan, majorStep, prec) + chartGraticulePoints(minorSpan, minorStep, prec)
	if !(points <= chartMaxGraticulePoints) {
		return "data.graticule is too dense (step or precision too small)"
	}
	return ""
}

func chartSampledTransformWarning(t map[string]any) string {
	sampled := false
	for _, k := range chartSampledTransforms {
		if _, ok := t[k]; ok {
			sampled = true
			break
		}
	}
	if !sampled {
		return ""
	}
	for _, k := range chartSampleStepKeys {
		val, ok := t[k]
		if !ok {
			continue
		}
		if n, finite := chartFiniteFloat(val); !finite || n < 0 || n > chartMaxRows {
			return "transform " + k + " must be a finite number of at most " + strconv.Itoa(chartMaxRows)
		}
	}
	if _, hasReg := t["regression"]; hasReg {
		if ordVal, hasOrd := t["order"]; hasOrd {
			if ord, finite := chartFiniteFloat(ordVal); !finite || ord < 0 || ord > chartMaxRegressionOrder {
				return "regression order must be at most " + strconv.Itoa(chartMaxRegressionOrder)
			}
		}
	}
	return ""
}

func chartBinWarning(bin map[string]any) string {
	if maxVal, hasMax := bin["maxbins"]; hasMax {
		if n, finite := chartFiniteFloat(maxVal); !finite || n > chartMaxRows {
			return "bin maxbins must be a finite number of at most " + strconv.Itoa(chartMaxRows)
		}
	}
	stepVal, hasStep := bin["step"]
	if !hasStep {
		return ""
	}
	step, finite := chartFiniteFloat(stepVal)
	if !finite || step <= 0 {
		return "bin step must be a positive finite number"
	}
	if ext, ok := bin["extent"].([]any); ok && len(ext) == 2 {
		if e0, ok0 := chartFiniteFloat(ext[0]); ok0 {
			if e1, ok1 := chartFiniteFloat(ext[1]); ok1 {
				if !(math.Abs(e1-e0)/step <= chartMaxRows) {
					return "bin step yields more than " + strconv.Itoa(chartMaxRows) + " bins"
				}
			}
		}
	}
	return ""
}

func hasRemoteURLValue(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "//") ||
		strings.Contains(lower, "url(")
}

func chartUnescapeUnicode(s string) string {
	if !strings.Contains(s, `\u`) {
		return s
	}
	return chartUnicodeEscapeRE.ReplaceAllStringFunc(s, func(m string) string {
		hexStr := m[2:]
		if len(m) >= 4 && m[2] == '{' && m[len(m)-1] == '}' {
			hexStr = m[3 : len(m)-1]
		}
		cp, err := strconv.ParseUint(hexStr, 16, 64)
		if err != nil || cp > 0x10FFFF {
			return m
		}
		return string(rune(cp))
	})
}

func lintChartSpecNode(node any, depth int, parentKey string, inBind, inPredicate bool, seen *chartLintSeen, warn func(string)) {
	lintChartSpecNodeInline(node, depth, parentKey, inBind, inPredicate, false, seen, warn)
}

func lintChartSpecNodeInline(node any, depth int, parentKey string, inBind, inPredicate, inValues bool, seen *chartLintSeen, warn func(string)) {
	if depth > 64 {
		return
	}
	switch v := node.(type) {
	case string:
		if !inValues && !seen.exprSequence && (chartExprKeys[parentKey] || (inBind && parentKey == "legend") || inPredicate) {
			// Vega-Lite compiles custom format types as function calls.
			switch parentKey {
			case "formatType", "numberFormatType", "timeFormatType", "normalizedNumberFormatType":
				v += "("
			}
			if m := chartExprForbiddenRE.FindStringSubmatch(chartUnescapeUnicode(v)); len(m) > 1 {
				seen.exprSequence = true
				warn("<v:chart> forbids " + strings.ToLower(m[1]) + "() in Vega expressions")
			}
		}
	case map[string]any:
		for k, child := range v {
			if !seen.forbiddenKey && (k == "__proto__" || k == "constructor" || k == "prototype") {
				seen.forbiddenKey = true
				warn("<v:chart> forbidden key " + k)
			}
			if inValues {
				lintChartSpecNodeInline(child, depth+1, k, false, false, true, seen, warn)
			}
		}
		if inValues {
			return
		}
		if dataVal, ok := v["data"]; ok {
			checkData := func(d map[string]any) {
				if _, hasURL := d["url"]; hasURL && !seen.dataURL {
					seen.dataURL = true
					warn("<v:chart> forbids external data.url; use inline data.values")
				}
				if seqVal, hasSeq := d["sequence"]; hasSeq && !seen.sequence {
					if msg := chartSequenceWarning(seqVal, "data.sequence"); msg != "" {
						seen.sequence = true
						warn("<v:chart> " + msg)
					}
				}
				if gratVal, hasGrat := d["graticule"]; hasGrat && !seen.graticule {
					if msg := chartGraticuleWarning(gratVal); msg != "" {
						seen.graticule = true
						warn("<v:chart> " + msg)
					}
				}
			}
			switch dv := dataVal.(type) {
			case map[string]any:
				checkData(dv)
			case []any:
				for _, item := range dv {
					if dm, ok := item.(map[string]any); ok {
						checkData(dm)
					}
				}
			}
		}
		if kvVal, hasKV := v["keyvals"]; hasKV && !seen.imputeKeyvals {
			if kvm, ok := kvVal.(map[string]any); ok && kvm != nil {
				if msg := chartSequenceWarning(kvm, "impute keyvals"); msg != "" {
					seen.imputeKeyvals = true
					warn("<v:chart> " + msg)
				}
			}
		}
		if parentKey == "transform" && !seen.sampledTransform {
			if msg := chartSampledTransformWarning(v); msg != "" {
				seen.sampledTransform = true
				warn("<v:chart> " + msg)
			}
		}
		if parentKey == "bin" && !seen.bin {
			if msg := chartBinWarning(v); msg != "" {
				seen.bin = true
				warn("<v:chart> " + msg)
			}
		}
		if dsVal, ok := v["datasets"]; ok && depth == 0 {
			if dsMap, ok := dsVal.(map[string]any); ok {
				for _, entry := range dsMap {
					if em, ok := entry.(map[string]any); ok {
						if _, hasURL := em["url"]; hasURL && !seen.dataURL {
							seen.dataURL = true
							warn("<v:chart> forbids external data.url; use inline data.values")
						}
					}
				}
			}
		}
		if markVal, ok := v["mark"]; ok && !seen.imageMark {
			if markStr, ok := markVal.(string); ok && markStr == "image" {
				seen.imageMark = true
				warn("<v:chart> forbids external image marks")
			} else if markMap, ok := markVal.(map[string]any); ok {
				if t, _ := markMap["type"].(string); t == "image" {
					seen.imageMark = true
					warn("<v:chart> forbids external image marks")
				}
			}
		}
		if bgVal, ok := v["background"].(string); ok && hasRemoteURLValue(bgVal) && !seen.remoteBG {
			seen.remoteBG = true
			warn("<v:chart> forbids remote URLs in background")
		}
		if imgVal, ok := v["image"]; ok && !seen.imageMark {
			switch iv := imgVal.(type) {
			case string:
				if hasRemoteURLValue(iv) {
					seen.imageMark = true
					warn("<v:chart> forbids remote URLs in image config")
				}
			case map[string]any:
				if _, hasURL := iv["url"]; hasURL {
					seen.imageMark = true
					warn("<v:chart> forbids remote URLs in image config")
				}
			}
		}
		for k, child := range v {
			// Only actual inline data skips spec checks; style names remain spec nodes.
			// Inline children still traverse once for forbidden keys.
			nextValues := (depth == 0 && k == "datasets") || (parentKey == "data" && k == "values")
			if k == "tickCount" && !seen.tickCount {
				if n, finite := chartFiniteFloat(child); !finite || n < 0 || n > chartMaxTickCount {
					seen.tickCount = true
					warn("<v:chart> tickCount must be a number from 0 to " + strconv.Itoa(chartMaxTickCount))
				}
			}
			if parentKey == "scale" && k == "base" && !seen.scaleBase {
				if n, finite := chartFiniteFloat(child); !finite || n <= 1 || n > 100 {
					seen.scaleBase = true
					warn("<v:chart> scale.base must be a finite number greater than 1 and at most 100")
				}
			}
			nextPred := (k == "filter" || k == "test") || (inPredicate && (k == "and" || k == "or" || k == "not"))
			lintChartSpecNodeInline(child, depth+1, k, inBind || k == "bind", nextPred, nextValues, seen, warn)
		}
	case []any:
		for _, item := range v {
			lintChartSpecNodeInline(item, depth+1, parentKey, inBind, inPredicate, inValues, seen, warn)
		}
	}
}
