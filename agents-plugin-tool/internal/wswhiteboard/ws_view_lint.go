package wswhiteboard

import (
	"encoding/json"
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
	if !strings.Contains(strings.ToLower(source), "<ws:view") {
		return nil
	}
	src := []byte(source)
	p := &pageData{}
	doc := p.panelMarkdown().Parser().Parse(text.NewReader(src))
	var warnings []string
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if v, ok := n.(*wsViewBlock); ok && entering {
			warnings = append(warnings, lintViewMarkup(v.source(src))...)
			if len(warnings) >= 16 {
				warnings = warnings[:16]
				return ast.WalkStop, nil
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return warnings
}

type viewLintFrame struct {
	tag       string
	content   bool
	blocks    int
	bodyStart int
}

func lintViewMarkup(source string) []string {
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
			if i+1 < len(source) && source[i+1] == '/' {
				z := xhtml.NewTokenizer(strings.NewReader(source[i:]))
				if z.Next() == xhtml.EndTagToken {
					name, _ := z.TagName()
					if string(name) == "v:chart" {
						size := len(z.Raw())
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
				}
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
	dataURL   bool
	imageMark bool
	remoteBG  bool
}

func lintChartBody(body string, warn func(string)) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		warn("<v:chart> is empty; add a Vega-Lite JSON specification")
		return
	}
	var raw any
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		warn("<v:chart> has invalid JSON: " + err.Error())
		return
	}
	spec, ok := raw.(map[string]any)
	if !ok || spec == nil {
		warn("<v:chart> JSON must be a top-level object")
		return
	}
	if schemaVal, hasSchema := spec["$schema"]; hasSchema {
		schemaStr, ok := schemaVal.(string)
		if !ok || !vegaLiteSchemaRE.MatchString(schemaStr) {
			warn("<v:chart> $schema must be a Vega-Lite v4/v5/v6 schema URL")
		}
	}
	var seen chartLintSeen
	lintChartSpecNode(spec, 0, &seen, warn)
}

func hasRemoteURLValue(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "//") ||
		strings.Contains(lower, "url(")
}

func lintChartSpecNode(node any, depth int, seen *chartLintSeen, warn func(string)) {
	if depth > 64 {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		if dataVal, ok := v["data"]; ok {
			checkDataURL := func(d map[string]any) {
				if _, hasURL := d["url"]; hasURL && !seen.dataURL {
					seen.dataURL = true
					warn("<v:chart> forbids external data.url; use inline data.values")
				}
			}
			switch dv := dataVal.(type) {
			case map[string]any:
				checkDataURL(dv)
			case []any:
				for _, item := range dv {
					if dm, ok := item.(map[string]any); ok {
						checkDataURL(dm)
					}
				}
			}
		}
		if dsVal, ok := v["datasets"]; ok {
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
			// Skip inline datum arrays so user data fields named "url" or "image" do not trigger spec warnings.
			if k == "values" {
				continue
			}
			lintChartSpecNode(child, depth+1, seen, warn)
		}
	case []any:
		for _, item := range v {
			lintChartSpecNode(item, depth+1, seen, warn)
		}
	}
}
