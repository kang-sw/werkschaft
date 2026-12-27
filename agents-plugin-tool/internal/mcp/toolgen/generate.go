package toolgen

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type expr string
type metadata struct {
	description string
	tags        map[string]string
}
type lexToken struct {
	text       string
	start, end int
}
type parser struct {
	src      string
	toks     []lexToken
	pos      int
	tools    []tool
	filename string
}
type param struct {
	name, ts, description string
	optional              bool
	wireOmit              bool
	wireDesc              string
}
type tool struct {
	name, path, description, brief, ret string
	wireDesc                            string
	tier                                int
	devOnly                             bool
	schema                              map[string]any
	params                              []param
	origin                              string
	returnsGo, returnShape              string
	catalogReturn                       string
	catalogReturnAuto                   bool
}

// GenerateDir reads sorted .d.ts files and returns formatted Go source for package
// mcp. Each generated function constructs isolated maps/slices on every call.
func GenerateDir(dir string) ([]byte, error) {
	return generateDir(dir, false)
}

// CheckReturnJSONTags checks the JSON fields selected by @returnsGo bindings
// in dir. Ordinary generation still supports Go's implicit field names.
func CheckReturnJSONTags(dir string) error {
	_, err := generateDir(dir, true)
	return err
}

func generateDir(dir string, checkTagsOnly bool) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("toolgen: %v", r)
			out = nil
		}
	}()
	entries, e := os.ReadDir(dir)
	if e != nil {
		return nil, e
	}
	var tools []tool
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".d.ts") {
			continue
		}
		b, e := os.ReadFile(filepath.Join(dir, entry.Name()))
		if e != nil {
			return nil, e
		}
		// Normalize line endings before parsing: typeText copies raw source
		// spans, so a CRLF working tree would otherwise leak \r\n into
		// generated TSType/ReturnType literals and break byte-exact freshness
		// checks on every platform.
		src := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\r", "\n")
		p := parser{src: src}
		parseDeclarations(&p, entry.Name())
		tools = append(tools, p.tools...)
	}
	var shapes *shapeLoader
	for i := range tools {
		t := &tools[i]
		if t.returnsGo == "" {
			continue
		}
		if shapes == nil {
			shapes, e = newShapeLoader(dir)
			if e != nil {
				return nil, fmt.Errorf("%s: %w", t.origin, e)
			}
			shapes.requireJSONTags = checkTagsOnly
		}
		var shallow string
		t.returnShape, shallow, e = shapes.extractShapes(t.returnsGo, t.catalogReturnAuto)
		if e != nil {
			return nil, fmt.Errorf("%s: @returnsGo %s: %w", t.origin, t.returnsGo, e)
		}
		if t.catalogReturnAuto {
			t.catalogReturn = shallow
		}
	}

	if checkTagsOnly {
		return nil, nil
	}

	seen := map[string]bool{}
	var body strings.Builder
	body.WriteString("func generatedToolDefs() []map[string]any { return []map[string]any{\n")
	for i, t := range tools {
		if seen[t.name] {
			return nil, fmt.Errorf("%s: duplicate tool %q", t.origin, t.name)
		}
		seen[t.name] = true
		fmt.Fprintf(&body, "generatedTool%d(),\n", i)
	}
	body.WriteString("}\n}\n")
	// Individual constructors keep validation of one tool independent of the
	// size of the inventory while preserving fresh nested maps and slices.
	for i, t := range tools {
		wireDesc := t.description
		if t.wireDesc != "" {
			wireDesc = t.wireDesc
		}
		fmt.Fprintf(&body, "func generatedTool%d() map[string]any { return %s }\n", i,
			emit(map[string]any{"name": t.name, "description": dynamic(wireDesc), "inputSchema": t.schema}))
	}
	body.WriteString("func generatedToolDefByName(name string) (map[string]any,bool) { switch name {\n")
	for i, t := range tools {
		fmt.Fprintf(&body, "case %q: return generatedTool%d(),true\n", t.name, i)
	}
	body.WriteString("};return nil,false }\n")
	body.WriteString(`func generatedToolDefsByNames(names ...string) []map[string]any { result := make([]map[string]any,0,len(names)); for _,name := range names { if d,ok:=generatedToolDefByName(name);ok {result=append(result,d)} };return result }
func generatedToolCatalogEntries() []ToolCatalogEntry {return []ToolCatalogEntry{
`)
	for _, t := range tools {
		has := false
		for _, p := range t.params {
			has = has || p.name == "format"
		}
		devField := ""
		if t.devOnly {
			devField = "DevOnly:true,"
		}
		fmt.Fprintf(&body, "{%sName:%q,TSPath:%q,Tier:%d,Brief:%q,ReturnType:%q,HasFormatParam:%t,Params:[]ToolCatalogParam{", devField, t.name, t.path, t.tier, t.brief, t.ret, has)
		for _, p := range t.params {
			wireField := ""
			if p.wireOmit {
				wireField = ",WireOmit:true"
			}
			if p.wireDesc != "" {
				wireField = ",WireDesc:" + emit(dynamic(p.wireDesc))
			}
			fmt.Fprintf(&body, "{Name:%q,TSType:%q,Optional:%t,Description:%s%s},", p.name, p.ts, p.optional, emit(dynamic(p.description)), wireField)
		}
		body.WriteString("}")
		if t.returnShape != "" {
			fmt.Fprintf(&body, ",ReturnShape:%q", t.returnShape)
		}
		if t.catalogReturn != "" {
			fmt.Fprintf(&body, ",CatalogReturn:%q", t.catalogReturn)
		}
		if t.wireDesc != "" {
			fmt.Fprintf(&body, ",WireDesc:%s,DocDescription:%s", emit(dynamic(t.wireDesc)), emit(dynamic(t.description)))
		}
		body.WriteString("},\n")
	}
	body.WriteString("}\n}\n")
	source := "// Code generated by toolgen; DO NOT EDIT.\npackage mcp\n"
	imports := []string{}
	s := body.String()
	parsed, parseErr := goparser.ParseFile(token.NewFileSet(), "generated.go", "package mcp\n"+s, 0)
	if parseErr != nil {
		return nil, parseErr
	}
	used := map[string]bool{}
	ast.Inspect(parsed, func(n ast.Node) bool {
		if x, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := x.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	if used["fmt"] {
		imports = append(imports, "fmt")
	}
	for _, pkg := range []string{"wsconfig", "wscompact", "wsusercmd", "wslive", "wsgit"} {
		if used[pkg] {
			imports = append(imports, "github.com/kang-sw/devenv/internal/"+pkg)
		}
	}
	if len(imports) > 0 {
		source += "import (\n"
		for _, im := range imports {
			source += strconv.Quote(im) + "\n"
		}
		source += ")\n"
	}
	return format.Source([]byte(source + s))
}
func (p *parser) lex() {
	s := p.src
	for i := 0; i < len(s); {
		start := i
		c := s[i]
		if unicode.IsSpace(rune(c)) {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], "//") {
			j := strings.IndexByte(s[i:], '\n')
			if j < 0 {
				break
			}
			i += j
			continue
		}
		if strings.HasPrefix(s[i:], "/*") {
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				panic("unterminated comment")
			}
			i += j + 4
			if strings.HasPrefix(s[start:], "/**") {
				p.toks = append(p.toks, lexToken{s[start:i], start, i})
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			i++
			for i < len(s) && s[i] != c {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			if i == len(s) {
				panic("unterminated string")
			}
			i++
		} else if unicode.IsDigit(rune(c)) || c == '-' && i+1 < len(s) && unicode.IsDigit(rune(s[i+1])) {
			i++
			for i < len(s) && (unicode.IsDigit(rune(s[i])) || strings.ContainsRune(".eE+-", rune(s[i]))) {
				i++
			}
		} else if unicode.IsLetter(rune(c)) || c == '_' || c == '$' || c > 127 || unicode.IsDigit(rune(c)) {
			i++
			for i < len(s) && (unicode.IsLetter(rune(s[i])) || unicode.IsDigit(rune(s[i])) || s[i] == '_' || s[i] == '$') {
				i++
			}
		} else {
			i++
		}
		p.toks = append(p.toks, lexToken{s[start:i], start, i})
	}
}
func (p *parser) peek() string {
	if p.pos == len(p.toks) {
		return ""
	}
	return p.toks[p.pos].text
}
func (p *parser) pop() string {
	s := p.peek()
	if s == "" {
		panic("unexpected end of declaration")
	}
	p.pos++
	return s
}
func (p *parser) eat(s string) bool {
	if p.peek() == s {
		p.pos++
		return true
	}
	return false
}
func (p *parser) need(s string) {
	if !p.eat(s) {
		panic(fmt.Sprintf("expected %q, got %q", s, p.peek()))
	}
}
func doc(s string) metadata {
	m := metadata{tags: map[string]string{}}
	s = strings.TrimSuffix(strings.TrimPrefix(s, "/**"), "*/")
	key := ""
	var prose []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, " \t\r")
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "*") {
			line = strings.TrimPrefix(strings.TrimPrefix(trimmed, "*"), " ")
		} else {
			line = trimmed
		}
		if strings.HasPrefix(strings.TrimSpace(line), "@") {
			line = strings.TrimSpace(line)
			a := []string{line}
			if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
				a = []string{line[:i], line[i+1:]}
			}
			key = strings.TrimPrefix(a[0], "@")
			if _, ok := m.tags[key]; ok {
				panic("duplicate tag @" + key)
			}
			m.tags[key] = ""
			if len(a) > 1 {
				m.tags[key] = strings.TrimSpace(a[1])
			}
		} else if key != "" {
			m.tags[key] = strings.TrimSpace(m.tags[key] + "\n" + line)
		} else {
			prose = append(prose, line)
		}
	}
	m.description = strings.TrimSpace(strings.Join(prose, "\n"))
	return m
}
func (p *parser) metadata() metadata {
	if strings.HasPrefix(p.peek(), "/**") {
		return doc(p.pop())
	}
	return metadata{tags: map[string]string{}}
}
func (p *parser) declarations(ns []string, nested bool) {
	for p.peek() != "" {
		if p.eat("}") {
			if !nested {
				panic("unexpected }")
			}
			p.eat(";")
			return
		}
		m := p.metadata()
		exported := false
		for p.peek() == "declare" || p.peek() == "export" {
			if p.pop() == "export" {
				exported = true
			}
		}
		switch p.pop() {
		case "namespace":
			name := p.pop()
			p.need("{")
			p.declarations(append(append([]string{}, ns...), name), true)
		case "{":
			if !exported {
				panic("alias requires export")
			}
			local := p.pop()
			p.need("as")
			alias := p.pop()
			p.need("}")
			p.need(";")
			from := strings.Join(append(append([]string{}, ns...), local), ".")
			to := strings.Join(append(append([]string{}, ns...), alias), ".")
			found := false
			for i := range p.tools {
				if p.tools[i].path != from {
					continue
				}
				if p.tools[i].name != strings.TrimPrefix(from, "ws.") && p.tools[i].name != strings.TrimPrefix(to, "ws.") {
					panic("export alias conflicts with @tool")
				}
				p.tools[i].path = to
				p.tools[i].name = strings.TrimPrefix(to, "ws.")
				found = true
			}
			if !found {
				panic("export alias has no local tool declaration")
			}
		case "function":
			p.function(ns, m)
		case "type", "interface":
			depth := 0
			for p.peek() != "" {
				s := p.pop()
				if s == "{" {
					depth++
				}
				if s == "}" {
					depth--
					if depth == 0 {
						p.eat(";")
						break
					}
				}
				if s == ";" && depth == 0 {
					break
				}
			}
		case ";":
		default:
			panic("unsupported declaration")
		}
	}
	if nested {
		panic("unclosed namespace")
	}
}
func (p *parser) function(ns []string, m metadata) {
	name := p.pop()
	if len(ns) == 0 || ns[0] != "ws" {
		panic("tool outside namespace ws")
	}
	tier, e := strconv.Atoi(m.tags["tier"])
	if e != nil || tier < 0 || tier > 2 {
		panic(name + ": required @tier 0, 1 or 2")
	}
	if m.tags["brief"] == "" {
		panic(name + ": required @brief")
	}
	p.need("(")
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	var params []param
	if !p.eat(")") {
		p.pop()
		p.eat("?")
		p.need(":")
		schema, params = p.objectType(true)
		p.need(")")
	}
	p.need(":")
	start := p.pos
	depth := 0
	for p.peek() != "" {
		s := p.peek()
		if s == ";" && depth == 0 {
			break
		}
		if s == "{" || s == "(" || s == "<" || s == "[" {
			depth++
		}
		if s == "}" || s == ")" || s == ">" || s == "]" {
			depth--
		}
		p.pop()
	}
	if p.pos == start {
		panic("missing return type")
	}
	ret := p.typeText(start, p.pos)
	p.need(";")
	inputMetadata := m
	inputMetadata.description = "" // Function prose describes the tool, not inputSchema.
	inputMetadata.tags = make(map[string]string, len(m.tags))
	for k, v := range m.tags {
		if k != "returnsGo" && k != "returnShape" && k != "catalogReturn" && k != "wireDesc" {
			inputMetadata.tags[k] = v
		}
	}
	goBinding, hasGo := m.tags["returnsGo"]
	shape, hasShape := m.tags["returnShape"]
	if hasGo && hasShape {
		panic("@returnsGo and @returnShape are mutually exclusive")
	}
	if hasGo && !goBindingPattern.MatchString(goBinding) {
		panic("@returnsGo requires <pkg>.<Type>, <pkg>.<Type>[] or <pkg>.<Type>[] | null")
	}
	if hasShape && shape == "" {
		panic("@returnShape requires TypeScript type text")
	}
	catalogReturnRaw, hasCatalogReturn := m.tags["catalogReturn"]
	catalogReturn := ""
	catalogReturnAuto := false
	if hasCatalogReturn {
		catalogReturn = singleLineTag(catalogReturnRaw)
		if catalogReturn == "" {
			panic("@catalogReturn requires auto or a TypeScript type expression")
		}
		if catalogReturn == "auto" {
			if !hasGo {
				panic("@catalogReturn auto requires @returnsGo")
			}
			catalogReturnAuto = true
			catalogReturn = ""
		} else {
			validateCatalogReturnType(catalogReturn)
		}
	}
	wireDesc, hasWireDesc := m.tags["wireDesc"]
	if hasWireDesc {
		wireDesc = strings.TrimSpace(wireDesc)
		if wireDesc == "" {
			panic("@wireDesc requires a non-empty description")
		}
	}
	schema = apply(schema, inputMetadata)
	path := strings.Join(append(append([]string{}, ns...), name), ".")
	canonical := strings.TrimPrefix(path, "ws.")
	if v := m.tags["tool"]; v != "" {
		canonical = v
	}
	p.tools = append(p.tools, tool{
		name: canonical, path: path, description: m.description, brief: m.tags["brief"],
		wireDesc: wireDesc,
		ret:      ret, tier: tier, devOnly: hasTag(m, "dev_only"), schema: schema, params: params,
		origin:            fmt.Sprintf("%s:%d", p.filename, 1+strings.Count(p.src[:p.toks[start].start], "\n")),
		returnsGo:         goBinding,
		returnShape:       shape,
		catalogReturn:     catalogReturn,
		catalogReturnAuto: catalogReturnAuto,
	})
}
func (p *parser) typeText(a, b int) string {
	return strings.TrimSpace(p.src[p.toks[a].start:p.toks[b-1].end])
}
func (p *parser) objectType(topLevel bool) (map[string]any, []param) {
	p.need("{")
	props := map[string]any{}
	required := []string{}
	var params []param
	for !p.eat("}") {
		m := p.metadata()
		name := unquote(p.pop())
		optional := p.eat("?")
		p.need(":")
		start := p.pos
		s := p.typ()
		ts := p.typeText(start, p.pos)
		if _, ok := props[name]; ok {
			panic("duplicate property " + name)
		}
		propMeta := m
		wireOmit := false
		wireDesc := ""
		if topLevel {
			// Nested properties keep both wire tags, so validateTags rejects them.
			if val, ok := m.tags["wireDesc"]; ok {
				wireDesc = strings.TrimSpace(val)
				if wireDesc == "" {
					panic("@wireDesc requires a non-empty description")
				}
				if hasTag(m, "wireOmit") {
					panic("@wireDesc and @wireOmit are mutually exclusive")
				}
				if hasTag(m, "emptyDescription") {
					panic("@wireDesc and @emptyDescription are mutually exclusive")
				}
				// A @schemaRef schema is an opaque Go expression with no
				// description slot; @rawSchema takes precedence over it.
				if hasTag(m, "schemaRef") && !hasTag(m, "rawSchema") {
					panic("@wireDesc and @schemaRef are mutually exclusive")
				}
				propMeta.tags = make(map[string]string, len(m.tags)-1)
				for k, v := range m.tags {
					if k != "wireDesc" {
						propMeta.tags[k] = v
					}
				}
			}
			if val, ok := m.tags["wireOmit"]; ok {
				if strings.TrimSpace(val) != "" {
					panic("@wireOmit takes no value")
				}
				if hasTag(m, "emptyDescription") {
					panic("@wireOmit and @emptyDescription are mutually exclusive")
				}
				wireOmit = true
				propMeta.description = ""
				propMeta.tags = make(map[string]string, len(m.tags)-1)
				for k, v := range m.tags {
					if k != "wireOmit" {
						propMeta.tags[k] = v
					}
				}
			}
		}
		schema := apply(s, propMeta)
		if wireDesc != "" {
			// Set after apply: @rawSchema returns before the prose is applied.
			schema["description"] = dynamic(wireDesc)
		}
		props[name] = schema
		params = append(params, param{name: name, ts: ts, description: m.description, optional: optional, wireOmit: wireOmit, wireDesc: wireDesc})
		if !optional {
			required = append(required, name)
		}
		if !p.eat(";") && !p.eat(",") && p.peek() != "}" {
			panic("expected property separator")
		}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s, params
}
func (p *parser) typ() map[string]any {
	var alternatives []map[string]any
	for {
		var s map[string]any
		switch p.peek() {
		case "{":
			s, _ = p.objectType(false)
		case "(":
			p.pop()
			s = p.typ()
			p.need(")")
		case "Record":
			p.pop()
			p.need("<")
			p.need("string")
			p.need(",")
			v := p.typ()
			p.need(">")
			s = map[string]any{"type": "object", "additionalProperties": v}
		case "Array", "ReadonlyArray":
			p.pop()
			p.need("<")
			s = map[string]any{"type": "array", "items": p.typ()}
			p.need(">")
		default:
			v := p.pop()
			switch v {
			case "int":
				s = map[string]any{"type": "integer"}
			case "string", "number", "boolean", "null", "object":
				s = map[string]any{"type": v}
			case "any", "unknown":
				s = map[string]any{}
			default:
				var value any
				if v == "true" || v == "false" {
					value = v == "true"
				} else if strings.HasPrefix(v, "'") || strings.HasPrefix(v, "\"") {
					value = unquote(v)
				} else if n, e := strconv.ParseFloat(v, 64); e == nil {
					value = n
				} else {
					s = map[string]any{"$alias": v}
					break
				}
				kind := "string"
				switch value.(type) {
				case float64:
					kind = "number"
					if !strings.ContainsAny(v, ".eE") {
						kind = "integer"
					}
				case bool:
					kind = "boolean"
				}
				s = map[string]any{"type": kind, "enum": []any{value}}
			}
		}
		for p.eat("[") {
			p.need("]")
			s = map[string]any{"type": "array", "items": s}
		}
		alternatives = append(alternatives, s)
		if !p.eat("|") {
			break
		}
	}
	if len(alternatives) == 1 {
		return alternatives[0]
	}
	same := true
	nullable := false
	kind := ""
	enums := []any{}
	for _, s := range alternatives {
		t, _ := s["type"].(string)
		if t == "null" {
			nullable = true
			continue
		}
		if kind == "" {
			kind = t
		}
		if t != kind {
			same = false
		}
		v, ok := s["enum"].([]any)
		if !ok {
			same = false
		}
		enums = append(enums, v...)
	}
	if same && kind != "" {
		s := map[string]any{"type": kind, "enum": enums}
		if nullable {
			s["type"] = []string{kind, "null"}
			s["enum"] = append(enums, nil)
		}
		return s
	}
	if len(alternatives) == 2 && nullable {
		for _, s := range alternatives {
			if s["type"] != "null" {
				if t, ok := s["type"].(string); ok {
					s["type"] = []string{t, "null"}
					return s
				}
			}
		}
	}
	a := make([]any, len(alternatives))
	for i, s := range alternatives {
		a[i] = s
	}
	return map[string]any{"anyOf": a}
}
func unquote(s string) string {
	if strings.HasPrefix(s, "'") {
		return strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(s, "'"), "'"), "\\'", "'")
	}
	if strings.HasPrefix(s, "\"") {
		v, e := strconv.Unquote(s)
		if e != nil {
			panic(e)
		}
		return v
	}
	return s
}
func jsonValue(s string) any {
	var v any
	if e := json.Unmarshal([]byte(s), &v); e != nil {
		panic(e)
	}
	return v
}
func apply(s map[string]any, m metadata) map[string]any {
	validateTags(m)
	if v, ok := m.tags["rawSchema"]; ok {
		var yes bool
		s, yes = jsonValue(v).(map[string]any)
		if !yes {
			panic("rawSchema must be object")
		}
		return s
	}
	if v, ok := m.tags["schemaRef"]; ok {
		return map[string]any{"$go": expr(v)}
	}
	if m.description != "" {
		s["description"] = dynamic(m.description)
	}
	if _, ok := m.tags["emptyDescription"]; ok {
		s["description"] = ""
	}
	for _, k := range []string{"additionalProperties", "default", "minimum", "maximum", "minItems", "maxItems", "uniqueItems"} {
		if v, ok := m.tags[k]; ok {
			s[k] = jsonValue(v)
		}
	}
	if v, ok := m.tags["schemaOneOf"]; ok {
		s["oneOf"] = jsonValue(v)
	}
	if _, ok := m.tags["requiredNil"]; ok {
		s["required"] = expr("[]string(nil)")
	}
	if _, ok := m.tags["requiredEmpty"]; ok {
		s["required"] = []string{}
	}
	if _, ok := m.tags["omitProperties"]; ok {
		delete(s, "properties")
	}
	if v, ok := m.tags["union"]; ok {
		if v != "anyOf" && v != "oneOf" {
			panic("@union must be anyOf or oneOf")
		}
		if a, ok := s["anyOf"]; ok && v == "oneOf" {
			delete(s, "anyOf")
			s["oneOf"] = a
		}
	}
	if _, ok := m.tags["integer"]; ok {
		s["type"] = "integer"
	}
	if v, ok := m.tags["enumRef"]; ok {
		setEnum(s, v)
	}
	for _, k := range []string{"itemEnumRef", "itemDescription", "itemAdditionalProperties"} {
		if v, ok := m.tags[k]; ok {
			items, ok := s["items"].(map[string]any)
			if !ok {
				panic(k + " requires array")
			}
			if k == "itemEnumRef" {
				items["enum"] = expr("append([]string{}, " + v + "...)")
			} else if k == "itemAdditionalProperties" {
				items["additionalProperties"] = jsonValue(v)
			} else {
				items["description"] = dynamic(v)
			}
		}
	}
	return s
}

var interpolation = regexp.MustCompile(`\$\{(wsusercmd\.Max[A-Za-z0-9_]+)\}`)

func dynamic(s string) any {
	matches := interpolation.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	parts := []string{}
	last := 0
	for _, m := range matches {
		parts = append(parts, strconv.Quote(s[last:m[0]]), "fmt.Sprint("+s[m[2]:m[3]]+")")
		last = m[1]
	}
	parts = append(parts, strconv.Quote(s[last:]))
	return expr(strings.Join(parts, " + "))
}
func emit(v any) string {
	switch v := v.(type) {
	case expr:
		return string(v)
	case nil:
		return "nil"
	case string:
		return strconv.Quote(v)
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []string:
		items := []string{}
		for _, x := range v {
			items = append(items, strconv.Quote(x))
		}
		return "[]string{" + strings.Join(items, ",") + "}"
	case []any:
		items := []string{}
		allStrings := len(v) > 0
		for _, x := range v {
			_, ok := x.(string)
			allStrings = allStrings && ok
			items = append(items, emit(x))
		}
		prefix := "[]any{"
		if allStrings {
			prefix = "[]string{"
		}
		return prefix + strings.Join(items, ",") + "}"
	case map[string]any:
		if v["type"] == "string" && len(v) == 2 {
			if description, ok := v["description"]; ok {
				return "stringProperty(" + emit(description) + ")"
			}
		}
		if a, ok := v["$alias"]; ok {
			panic(fmt.Sprintf("unsupported type %v; use @schemaRef or @rawSchema", a))
		}
		if x, ok := v["$go"]; ok {
			return emit(x)
		}
		keys := []string{}
		concrete := false
		if t, ok := v["type"].(string); ok && (t == "string" || t == "number" || t == "integer" || t == "boolean") {
			concrete = true
			for k, x := range v {
				if _, ok := x.(string); ok {
					continue
				}
				if _, ok := x.(expr); ok && k == "description" {
					continue
				}
				concrete = false
			}
		}
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := []string{}
		for _, k := range keys {
			value := v[k]
			if k == "required" {
				if a, ok := value.([]any); ok {
					r := []string{}
					for _, x := range a {
						str, ok := x.(string)
						if !ok {
							panic("required must contain strings")
						}
						r = append(r, str)
					}
					value = r
				}
			}
			parts = append(parts, strconv.Quote(k)+":"+emit(value))
		}
		prefix := "map[string]any{"
		if concrete {
			prefix = "map[string]string{"
		}
		return prefix + strings.Join(parts, ",") + "}"
	}
	panic(fmt.Sprintf("cannot emit %T", v))
}

// setEnum preserves live enum sources in scalar, array and nullable branches.
func setEnum(s map[string]any, ref string) {
	if a, ok := s["anyOf"].([]any); ok {
		for _, x := range a {
			branch := x.(map[string]any)
			setEnum(branch, ref)
			if branch["type"] != "array" {
				branch["description"] = ""
			}
		}
		return
	}
	if s["type"] == "array" {
		items := s["items"].(map[string]any)
		setEnum(items, ref)
		items["description"] = ""
		return
	}
	if types, ok := s["type"].([]string); ok {
		for _, t := range types {
			if t == "null" {
				s["enum"] = expr("func() []any { values := []any{}; for _,v := range " + ref + " {values=append(values,v)};return append(values,nil) }()")
				return
			}
		}
	}
	s["enum"] = expr("append([]string{}, " + ref + "...)")
}

func validateTags(m metadata) {
	allowed := map[string]bool{}
	for _, k := range strings.Fields("dev_only tier brief tool additionalProperties schemaOneOf requiredNil requiredEmpty omitProperties enumRef itemEnumRef schemaRef default minimum maximum minItems maxItems uniqueItems itemDescription itemAdditionalProperties emptyDescription rawSchema integer union") {
		allowed[k] = true
	}
	for k := range m.tags {
		if !allowed[k] {
			panic("unknown JSDoc tag @" + k)
		}
	}
}

func parseDeclarations(p *parser, filename string) {
	defer func() {
		if r := recover(); r != nil {
			offset := len(p.src)
			if p.pos < len(p.toks) {
				offset = p.toks[p.pos].start
			}
			panic(fmt.Sprintf("%s:%d: %v", filename, 1+strings.Count(p.src[:offset], "\n"), r))
		}
	}()
	p.filename = filename
	p.lex()
	p.declarations(nil, false)
}

func hasTag(m metadata, name string) bool { _, ok := m.tags[name]; return ok }

func singleLineTag(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, " ")
}

func isTSIdent(s string) bool {
	if s == "" {
		return false
	}
	r, size := utf8.DecodeRuneInString(s)
	if !unicode.IsLetter(r) && r != '_' && r != '$' {
		return false
	}
	for _, c := range s[size:] {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' && c != '$' {
			return false
		}
	}
	return true
}

func validateCatalogReturnType(s string) {
	p := parser{src: s}
	p.lex()
	braceDepth, parenDepth, bracketDepth := 0, 0, 0
	for i, tok := range p.toks {
		switch tok.text {
		case "{":
			braceDepth++
		case "}":
			if braceDepth > 0 {
				braceDepth--
			}
		case "(":
			parenDepth++
		case ")":
			if parenDepth > 0 {
				parenDepth--
			}
		case "[":
			bracketDepth++
		case "]":
			if bracketDepth > 0 {
				bracketDepth--
			}
		default:
			if braceDepth != 0 || parenDepth != 0 || bracketDepth != 0 {
				continue
			}
			if tok.text == "interface" || tok.text == "namespace" {
				panic("@catalogReturn must not contain named declarations (interface/namespace)")
			}
			if tok.text == "type" && i+2 < len(p.toks) && isTSIdent(p.toks[i+1].text) && (p.toks[i+2].text == "=" || p.toks[i+2].text == "<") {
				panic("@catalogReturn must not contain named type declarations")
			}
		}
	}
}
