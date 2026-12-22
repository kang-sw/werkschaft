package wsdo

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/file"
	"github.com/dop251/goja/ftoa"
	"github.com/dop251/goja/parser"
	"github.com/dop251/goja/token"
)

const scriptHeader = "(async function __ws_do__() { \"use strict\";\n"
const scriptFooter = "\n})()"
const typescriptHint = "ws/do runs plain ES6+ JS, not TypeScript — remove TS type annotations and retry."
const illegalTokenHint = "For raw or multiline text, pass it via blobs and ws.blob(\"KEY\"), or use a JavaScript template literal with String.raw."
const templateBacktickHint = "If embedding raw text, markdown, or backticks (`) in a template literal, pass it via blobs and ws.blob(\"KEY\") instead of escaping."
const maxSyntaxDiagnostics = 5

// ValidatedScript retains the exact wrapped source and AST used for execution.
type ValidatedScript struct {
	Source   string
	Program  *ast.Program
	TrySpans []TrySpan
	Calls    []ToolCallSite
}

// TrySpan uses inclusive, one-based user line ranges. Missing catch/finally
// blocks have zero ranges. Blocks on the same line can have overlapping ranges.
type TrySpan struct {
	BodyStart, BodyEnd, CatchStart, CatchEnd, FinallyStart, FinallyEnd                                     int
	BodyStartColumn, BodyEndColumn, CatchStartColumn, CatchEndColumn, FinallyStartColumn, FinallyEndColumn int
	HasCatch                                                                                               bool
}

// Validate performs the entire side-effect-free preflight before execution.
// check supplies catalog/schema and caller authority checks for MCP calls;
// reserved state calls use positional validation here and authority in Run.
// All calls are examined in source order, even after another refusal.
func Validate(code string, check StaticCheckFunc, limits Limits) (ValidatedScript, []Diagnostic, error) {
	limits = normalizeLimits(limits)
	if len(code) > limits.MaxScriptBytes {
		d := []Diagnostic{{Line: 1, Message: fmt.Sprintf("script exceeds %d byte limit; pass large text via blobs and ws.blob(\"KEY\"), or split into smaller ws/do calls", limits.MaxScriptBytes)}}
		return ValidatedScript{}, d, validationError(d)
	}
	source := scriptHeader + code + scriptFooter
	fs := &file.FileSet{}
	// Source maps can load arbitrary files and can rewrite diagnostic positions.
	p, err := parser.ParseFile(fs, "ws-do.js", source, 0, parser.WithDisableSourceMaps)
	if err != nil {
		var ds []Diagnostic
		if es, ok := err.(parser.ErrorList); ok {
			limit := len(es)
			if limit > maxSyntaxDiagnostics {
				limit = maxSyntaxDiagnostics
			}
			rawTextHinted := false
			for _, e := range es[:limit] {
				line := userLine(e.Position.Line)
				message := syntaxDiagnosticHint(e.Message)
				if message != e.Message {
					rawTextHinted = true
				}
				if hasTypeScriptSyntax(code, line, e.Position.Column) {
					message += " " + typescriptHint
				}
				ds = append(ds, Diagnostic{Line: line, Message: message})
			}
			if !rawTextHinted && len(ds) > 0 {
				if hint := fallbackRawTextHint(code); hint != "" {
					ds[0].Message += " " + hint
				}
			}
			if len(es) > maxSyntaxDiagnostics {
				ds = append(ds, Diagnostic{
					Line:    userLine(es[maxSyntaxDiagnostics].Position.Line),
					Message: fmt.Sprintf("... and %d more syntax error(s) omitted", len(es)-maxSyntaxDiagnostics),
				})
			}
		} else {
			message := "invalid JavaScript: " + err.Error()
			if hint := fallbackRawTextHint(code); hint != "" {
				message += " " + hint
			}
			ds = []Diagnostic{{Line: 1, Message: message}}
		}
		return ValidatedScript{}, ds, validationError(ds)
	}
	fn := wrapperFunction(p, len(source))
	if fn == nil {
		ds := []Diagnostic{{Line: 1, Message: "script must remain inside the ws/do async wrapper"}}
		return ValidatedScript{}, ds, validationError(ds)
	}
	v := &preflight{fs: fs, allowedWS: make(map[*ast.Identifier]bool)}
	v.walk(reflect.ValueOf(fn.Body))
	sort.SliceStable(v.calls, func(i, j int) bool { return v.calls[i].pos < v.calls[j].pos })
	result := ValidatedScript{Source: source, Program: p, TrySpans: v.spans}
	for _, c := range v.calls {
		result.Calls = append(result.Calls, c.site)
		// Validate owns the recursive refusal: one diagnostic per recursive
		// site even when its arguments are also invalid, and the checker (and
		// its policy/unknown duplicates) never runs for it.
		if c.site.Path == "do" || c.site.Path == "call" {
			v.ds = append(v.ds, Diagnostic{Line: c.site.Line, Message: "recursive ws." + c.site.Path + " calls are forbidden"})
			continue
		}
		var checkDiags []Diagnostic
		if check != nil && c.site.Path != "blob" && !isStatePath(c.site.Path) {
			for _, d := range check(c.site) {
				d.Line = c.site.Line
				checkDiags = append(checkDiags, d)
			}
		}
		// A checker diagnostic owns this site's refusal: it may carry the
		// ArgError verbatim (plus schema) or a policy/unknown refusal, so the
		// bare ArgError must not be emitted again. With no checker diagnostic
		// (including standalone Validate without a checker), the site's own
		// ArgError is the single diagnostic.
		if len(checkDiags) > 0 {
			v.ds = append(v.ds, checkDiags...)
			continue
		}
		if c.site.ArgError != "" {
			v.ds = append(v.ds, Diagnostic{Line: c.site.Line, Message: c.site.ArgError})
		}
	}
	sort.SliceStable(v.ds, func(i, j int) bool { return v.ds[i].Line < v.ds[j].Line })
	if len(v.ds) != 0 {
		return result, v.ds, validationError(v.ds)
	}
	// Some strict-mode early errors (for example duplicate lexical bindings)
	// are diagnosed by Goja's compiler rather than its parser. Keep them in
	// preflight too, so callers of Validate receive the complete syntax verdict.
	if _, err := goja.CompileAST(p, true); err != nil {
		line, message := 1, mapRuntimeError(err).Error()
		var syntax *goja.CompilerSyntaxError
		if errors.As(err, &syntax) && syntax.File != nil {
			line = userLine(syntax.File.Position(syntax.Offset).Line)
			message = syntax.Message
		}
		message = syntaxDiagnosticHint(message)
		ds := []Diagnostic{{Line: line, Message: message}}
		return result, ds, validationError(ds)
	}
	return result, nil, nil
}

func syntaxDiagnosticHint(message string) string {
	if strings.Contains(message, "Unexpected token ILLEGAL") {
		return message + " " + illegalTokenHint
	}
	return message
}

func fallbackRawTextHint(code string) string {
	if strings.Contains(code, "`") {
		return templateBacktickHint
	}
	if strings.Contains(code, "\n") || len(code) >= 512 {
		return illegalTokenHint
	}
	return ""
}

func validationError(ds []Diagnostic) error {
	parts := make([]string, len(ds))
	for i, d := range ds {
		parts[i] = fmt.Sprintf("L%d: %s", d.Line, d.Message)
	}
	return errors.New(strings.Join(parts, "\n"))
}

func userLine(wrapped int) int {
	if wrapped <= 1 {
		return 1
	}
	return wrapped - 1
}

// Check both AST shape and exact delimiter positions: a payload can close the
// wrapper early and manufacture a replacement expression of the same shape.
func wrapperFunction(p *ast.Program, sourceLen int) *ast.FunctionLiteral {
	if len(p.Body) != 1 {
		return nil
	}
	s, ok := p.Body[0].(*ast.ExpressionStatement)
	if !ok {
		return nil
	}
	c, ok := s.Expression.(*ast.CallExpression)
	if !ok || len(c.ArgumentList) != 0 || int(c.RightParenthesis) != sourceLen {
		return nil
	}
	f, ok := c.Callee.(*ast.FunctionLiteral)
	if !ok || !f.Async || f.Generator || f.Name == nil || f.Name.Name.String() != "__ws_do__" || f.Function != 2 || f.ParameterList == nil || len(f.ParameterList.List) != 0 || f.ParameterList.Rest != nil || f.Body == nil || int(f.Body.RightBrace) != sourceLen-3 {
		return nil
	}
	if len(f.Body.List) == 0 {
		return nil
	}
	d, ok := f.Body.List[0].(*ast.ExpressionStatement)
	if !ok {
		return nil
	}
	str, ok := d.Expression.(*ast.StringLiteral)
	if !ok || str.Value.String() != "use strict" || int(str.Idx) >= len(scriptHeader) {
		return nil
	}
	return f
}

// executionProgram produces an execution-only function taking a private host
// callback. Each activation of a try/finally owns a fresh token object. Catch
// boundaries report pending errors (0), recovery (1), finally errors (2), and
// exit (3), so the host can preserve a primary error without treating an earlier
// recovered error as primary. The validated source and AST remain untouched.
func executionProgram(script ValidatedScript) (*ast.Program, string, error) {
	if script.Program == nil {
		return nil, "", errors.New("missing validated program")
	}
	fn := wrapperFunction(script.Program, len(script.Source))
	if fn == nil {
		return nil, "", errors.New("invalid validated wrapper")
	}
	used := make(map[string]bool)
	walkAST(reflect.ValueOf(script.Program), func(n ast.Node) {
		if id, ok := n.(*ast.Identifier); ok {
			used[id.Name.String()] = true
		}
	}, nil)
	serial := 0
	fresh := func() string {
		for {
			name := "__ws_do_private_" + strconv.Itoa(serial) + "__"
			serial++
			if !used[name] && !strings.Contains(script.Source, name) {
				used[name] = true
				return name
			}
		}
	}
	hook := fresh()
	type insertion struct {
		offset int
		text   string
	}
	var edits []insertion
	add := func(offset int, text string) { edits = append(edits, insertion{offset, text}) }
	add(int(fn.ParameterList.Closing)-1, hook)
	type names struct{ token, caught string }
	activations := make(map[*ast.TryStatement]names)
	// Enter/leave order resolves equal-position edits. An enclosing body's
	// opening precedes a nested try; a nested closing precedes its parent's.
	walkAST(reflect.ValueOf(fn.Body), func(n ast.Node) {
		t, ok := n.(*ast.TryStatement)
		if !ok || t.Finally == nil {
			return
		}
		names := names{token: fresh(), caught: fresh()}
		activations[t] = names
		add(int(t.Idx0())-1, "{const "+names.token+"={};")
		add(int(t.Body.LeftBrace), "try{")
		if t.Catch != nil {
			add(int(t.Catch.Body.LeftBrace), hook+"("+names.token+",1);try{")
		}
		add(int(t.Finally.LeftBrace), "try{")
	}, func(n ast.Node) {
		t, ok := n.(*ast.TryStatement)
		if !ok || t.Finally == nil {
			return
		}
		names := activations[t]
		caught := "}catch(" + names.caught + "){" + hook + "(" + names.token + ",0," + names.caught + ");throw " + names.caught + ";}"
		add(int(t.Body.RightBrace)-1, caught)
		if t.Catch != nil {
			add(int(t.Catch.Body.RightBrace)-1, caught)
		}
		add(int(t.Finally.RightBrace)-1, "}catch("+names.caught+"){"+hook+"("+names.token+",2,"+names.caught+");throw "+names.caught+";}finally{"+hook+"("+names.token+",3);}")
		add(int(t.Idx1())-1, "}")
	})
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].offset < edits[j].offset })
	var out strings.Builder
	last := 0
	for _, e := range edits {
		if e.offset < last || e.offset > len(script.Source) {
			return nil, "", errors.New("invalid instrumentation position")
		}
		out.WriteString(script.Source[last:e.offset])
		out.WriteString(e.text)
		last = e.offset
	}
	out.WriteString(script.Source[last:])
	// Preserve user lines and prohibit source-map loading on this second parse.
	p, err := parser.ParseFile(&file.FileSet{}, "ws-do.js", out.String(), 0, parser.WithDisableSourceMaps)
	if err != nil {
		return nil, "", fmt.Errorf("instrumenting try/finally: %w", err)
	}
	stmt, ok := p.Body[0].(*ast.ExpressionStatement)
	if !ok {
		return nil, "", errors.New("invalid instrumented expression")
	}
	call, ok := stmt.Expression.(*ast.CallExpression)
	if !ok {
		return nil, "", errors.New("invalid instrumented wrapper")
	}
	stmt.Expression = call.Callee
	return p, hook, nil
}

type positionedCall struct {
	pos  file.Idx
	site ToolCallSite
}
type preflight struct {
	fs        *file.FileSet
	allowedWS map[*ast.Identifier]bool
	ds        []Diagnostic
	calls     []positionedCall
	spans     []TrySpan
}

func (v *preflight) line(idx file.Idx) int { return userLine(v.fs.Position(idx).Line) }
func (v *preflight) refuse(n ast.Node, message string) {
	v.ds = append(v.ds, Diagnostic{Line: v.line(n.Idx0()), Message: message})
}

var forbiddenIdentifiers = map[string]bool{
	"eval": true, "Function": true, "AsyncFunction": true, "GeneratorFunction": true, "AsyncGeneratorFunction": true,
	"Proxy": true, "Reflect": true, "__proto__": true, "globalThis": true, "window": true, "self": true, "global": true,
	"process": true, "require": true, "module": true, "exports": true,
}

// Goja has no public AST visitor. Walk AST fields, including embedded nodes and
// binding patterns, but omit DeclarationList (a second index of the same nodes).
// Noncomputed property names are names, not variable references.
func (v *preflight) walk(value reflect.Value) {
	walkAST(value, v.inspect, nil)
}

func walkAST(value reflect.Value, enter, leave func(ast.Node)) {
	if !value.IsValid() {
		return
	}
	if value.Kind() == reflect.Interface {
		if !value.IsNil() {
			walkAST(value.Elem(), enter, leave)
		}
		return
	}
	if value.Kind() == reflect.Slice {
		for i := 0; i < value.Len(); i++ {
			walkAST(value.Index(i), enter, leave)
		}
		return
	}
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct || !value.CanAddr() {
		return
	}
	n, ok := value.Addr().Interface().(ast.Node)
	if !ok {
		return
	}
	if enter != nil {
		enter(n)
	}
	for i := 0; i < value.NumField(); i++ {
		name := value.Type().Field(i).Name
		if name == "DeclarationList" {
			continue
		}
		switch t := n.(type) {
		case *ast.DotExpression:
			if name == "Identifier" {
				continue
			}
		case *ast.PrivateDotExpression:
			if name == "Identifier" {
				continue
			}
		case *ast.PropertyKeyed:
			if name == "Key" && !t.Computed {
				continue
			}
		case *ast.MethodDefinition:
			if name == "Key" && !t.Computed {
				continue
			}
		case *ast.FieldDefinition:
			if name == "Key" && !t.Computed {
				continue
			}
		case *ast.LabelledStatement:
			if name == "Label" {
				continue
			}
		case *ast.BranchStatement:
			if name == "Label" {
				continue
			}
		}
		walkAST(value.Field(i), enter, leave)
	}
	if leave != nil {
		leave(n)
	}
}

func (v *preflight) inspect(n ast.Node) {
	switch t := n.(type) {
	case *ast.Identifier:
		name := t.Name.String()
		if forbiddenIdentifiers[name] {
			v.refuse(t, name+" is forbidden")
		}
		if name == "ws" && !v.allowedWS[t] {
			v.refuse(t, "ws cannot be shadowed or used as a value; call ws.<tool>(...) directly")
		}
	case *ast.WithStatement:
		v.refuse(t, "with statements are forbidden")
	case *ast.DebuggerStatement:
		v.refuse(t, "debugger statements are forbidden")
	case *ast.DotExpression:
		name := t.Identifier.Name.String()
		if name == "constructor" || name == "__proto__" {
			v.refuse(t, "."+name+" access is forbidden")
		}
		if isObjectMethod(t, "setPrototypeOf") {
			v.refuse(t, "Object.setPrototypeOf is forbidden")
		}
	case *ast.BracketExpression:
		if key, ok := stringKey(t.Member); ok && (key == "constructor" || key == "__proto__" || key == "prototype") {
			v.refuse(t, "computed "+strconv.Quote(key)+" access is forbidden")
		}
		if rootedAtWS(t.Left) {
			v.refuse(t, "computed indexing on ws is forbidden; use a dotted tool name")
		}
		if isObjectMethod(t, "setPrototypeOf") {
			v.refuse(t, "Object.setPrototypeOf is forbidden")
		}
	case *ast.PropertyKeyed:
		if key, ok := staticKey(t.Key); ok && key == "__proto__" {
			v.refuse(t, "__proto__ properties are forbidden")
		}
	case *ast.ObjectPattern:
		for _, property := range t.Properties {
			if p, ok := property.(*ast.PropertyKeyed); ok {
				key, known := staticKey(p.Key)
				if p.Computed {
					key, known = stringKey(p.Key)
				}
				if known && (key == "constructor" || key == "__proto__" || key == "prototype") {
					v.refuse(p, "destructuring "+strconv.Quote(key)+" is forbidden")
				}
			}
			if p, ok := property.(*ast.PropertyShort); ok {
				key := p.Name.Name.String()
				if key == "constructor" || key == "__proto__" || key == "prototype" {
					v.refuse(p, "destructuring "+strconv.Quote(key)+" is forbidden")
				}
			}
		}
	case *ast.CallExpression:
		if path, root, ok := wsPath(t.Callee); ok && path != "" {
			v.allowedWS[root] = true
			site := callSite(path, v.line(t.Idx0()), t.ArgumentList)
			if path == "blob" {
				site.ArgError = ""
				site.LiteralProps = nil
				if len(t.ArgumentList) == 1 {
					if key, ok := stringKey(t.ArgumentList[0]); ok {
						site.LiteralProps = map[string]any{"key": key}
					}
				}
			}
			v.calls = append(v.calls, positionedCall{pos: t.Idx0(), site: site})
		}
		if (isObjectMethod(t.Callee, "defineProperty") || isObjectMethod(t.Callee, "defineProperties")) && len(t.ArgumentList) > 0 && builtInPrototype(t.ArgumentList[0]) {
			v.refuse(t, "defining properties on protected objects or prototypes is forbidden")
		}
	case *ast.TryStatement:
		s := TrySpan{BodyStart: v.line(t.Body.Idx0()), BodyEnd: v.line(t.Body.Idx1() - 1), HasCatch: t.Catch != nil}
		s.BodyStartColumn = v.fs.Position(t.Body.Idx0()).Column
		s.BodyEndColumn = v.fs.Position(t.Body.Idx1() - 1).Column
		if t.Catch != nil {
			s.CatchStart = v.line(t.Catch.Idx0())
			s.CatchEnd = v.line(t.Catch.Body.Idx1() - 1)
		}
		if t.Finally != nil {
			s.FinallyStart = v.line(t.Finally.Idx0())
			s.FinallyEnd = v.line(t.Finally.Idx1() - 1)
		}
		if t.Catch != nil {
			s.CatchStartColumn = v.fs.Position(t.Catch.Idx0()).Column
			s.CatchEndColumn = v.fs.Position(t.Catch.Body.Idx1() - 1).Column
		}
		if t.Finally != nil {
			s.FinallyStartColumn = v.fs.Position(t.Finally.Idx0()).Column
			s.FinallyEndColumn = v.fs.Position(t.Finally.Idx1() - 1).Column
		}
		v.spans = append(v.spans, s)
	}
}

func wsPath(e ast.Expression) (string, *ast.Identifier, bool) {
	switch t := e.(type) {
	case *ast.Identifier:
		return "", t, t.Name.String() == "ws"
	case *ast.DotExpression:
		prefix, root, ok := wsPath(t.Left)
		if !ok {
			return "", nil, false
		}
		if prefix != "" {
			prefix += "."
		}
		return prefix + t.Identifier.Name.String(), root, true
	}
	return "", nil, false
}

func rootedAtWS(e ast.Expression) bool {
	switch t := e.(type) {
	case *ast.Identifier:
		return t.Name.String() == "ws"
	case *ast.DotExpression:
		return rootedAtWS(t.Left)
	case *ast.BracketExpression:
		return rootedAtWS(t.Left)
	case *ast.Optional:
		return rootedAtWS(t.Expression)
	case *ast.OptionalChain:
		return rootedAtWS(t.Expression)
	}
	return false
}

func isObjectMethod(e ast.Expression, name string) bool {
	e = unwrapOptional(e)
	var left ast.Expression
	switch t := e.(type) {
	case *ast.DotExpression:
		if t.Identifier.Name.String() != name {
			return false
		}
		left = t.Left
	case *ast.BracketExpression:
		key, ok := stringKey(t.Member)
		if !ok || key != name {
			return false
		}
		left = t.Left
	default:
		return false
	}
	id, ok := unwrapOptional(left).(*ast.Identifier)
	return ok && id.Name.String() == "Object"
}

func unwrapOptional(e ast.Expression) ast.Expression {
	for {
		switch t := e.(type) {
		case *ast.Optional:
			e = t.Expression
		case *ast.OptionalChain:
			e = t.Expression
		default:
			return e
		}
	}
}

func builtInPrototype(e ast.Expression) bool {
	e = unwrapOptional(e)
	if rootedAtWS(e) {
		return true
	}
	if d, ok := e.(*ast.DotExpression); ok && d.Identifier.Name.String() == "prototype" {
		return true
	}
	if d, ok := e.(*ast.BracketExpression); ok {
		if key, known := stringKey(d.Member); known && key == "prototype" {
			return true
		}
	}
	id, ok := e.(*ast.Identifier)
	if !ok {
		return false
	}
	switch id.Name.String() {
	case "Object", "Array", "String", "Number", "Boolean", "Function", "Promise", "RegExp", "Date", "Map", "Set", "Error", "TypeError", "RangeError", "SyntaxError", "Symbol", "EvalError", "URIError", "AggregateError", "WeakMap", "WeakSet", "ArrayBuffer", "SharedArrayBuffer", "DataView", "Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array", "BigInt", "Math", "JSON":
		return true
	}
	return false
}

func staticKey(e ast.Expression) (string, bool) {
	switch t := e.(type) {
	case *ast.Identifier:
		return t.Name.String(), true
	case *ast.StringLiteral:
		return t.Value.String(), true
	case *ast.NumberLiteral:
		if n, ok := numericLiteral(t); ok {
			return string(ftoa.FToStr(n, ftoa.ModeStandard, 0, nil)), true
		}
		return fmt.Sprint(t.Value), true
	}
	return "", false
}

func stringKey(e ast.Expression) (string, bool) {
	switch s := e.(type) {
	case *ast.StringLiteral:
		return s.Value.String(), true
	case *ast.TemplateLiteral:
		if s.Tag == nil && len(s.Expressions) == 0 && len(s.Elements) == 1 && s.Elements[0].Valid {
			return s.Elements[0].Parsed.String(), true
		}
	}
	return "", false
}

func callSite(path string, line int, args []ast.Expression) ToolCallSite {
	s := ToolCallSite{Path: path, Line: line, ArgCount: len(args), ArgShape: ArgNone}
	for _, a := range args {
		if _, ok := a.(*ast.SpreadElement); ok {
			s.HasSpread = true
		}
	}
	if isStatePath(path) {
		s.ArgError = validateStateCall(path, args, s.HasSpread)
		return s
	}
	if len(args) == 0 {
		return s
	}
	if len(args) != 1 {
		s.ArgShape = ArgInvalidLiteral
		s.ArgError = "ws tool calls accept at most one argument object"
		return s
	}
	if s.HasSpread {
		s.ArgShape = ArgDynamic
		return s
	}
	if id, ok := args[0].(*ast.Identifier); ok && id.Name.String() == "undefined" {
		return s
	}
	o, ok := args[0].(*ast.ObjectLiteral)
	if !ok {
		s.ArgShape = ArgDynamic
		if _, literal := jsonLiteral(args[0]); literal || isNonObjectLiteral(args[0]) {
			s.ArgShape = ArgInvalidLiteral
			s.ArgError = "ws tool arguments must be an object"
		}
		return s
	}
	s.ArgShape = ArgObjectLiteral
	s.LiteralProps = make(map[string]any)
	seen := make(map[string]bool)
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			clear(s.LiteralProps)
			s.HasSpread = true
			s.ArgShape = ArgDynamic
		case *ast.PropertyShort:
			key := p.Name.Name.String()
			if !seen[key] {
				s.StaticKeys = append(s.StaticKeys, key)
				seen[key] = true
			}
			delete(s.LiteralProps, key)
		case *ast.PropertyKeyed:
			if p.Computed {
				clear(s.LiteralProps)
				s.HasComputed = true
				s.ArgShape = ArgDynamic
				continue
			}
			if _, numeric := p.Key.(*ast.NumberLiteral); numeric {
				s.ArgShape = ArgDynamic
			}
			key, ok := staticKey(p.Key)
			if !ok {
				clear(s.LiteralProps)
				s.ArgShape = ArgDynamic
				continue
			}
			if !seen[key] {
				s.StaticKeys = append(s.StaticKeys, key)
				seen[key] = true
			}
			delete(s.LiteralProps, key)
			if p.Kind == ast.PropertyKindValue {
				if val, ok := jsonLiteral(p.Value); ok {
					s.LiteralProps[key] = val
				}
			}
		}
	}
	// Keep only final known literals: a spread or computed key invalidates
	// earlier values, while later literal properties remain statically final.
	if len(s.LiteralProps) == 0 {
		s.LiteralProps = nil
	}
	// Narrow overlay (literal.go): close a candidate shape only when the
	// entire literal proves own-data pure JSON. Any failed proof keeps the
	// fallback above unchanged, contributing no newly inferred keys/values.
	if hasClosedCandidate(o) && !hasTopLevelHookOrAccessor(o) {
		if props, keys, ok := closedLiteralProps(o); ok {
			s.ArgShape = ArgObjectLiteral
			s.StaticKeys = keys
			if len(props) > 0 {
				s.LiteralProps = props
			} else {
				s.LiteralProps = nil
			}
			return s
		}
	}
	// An actual toJSON hook or accessor syntax stays dynamic with no static
	// keys: serialization may replace or delete sibling keys unsoundly
	// checked as unknown arguments.
	if hasTopLevelHookOrAccessor(o) {
		s.ArgShape = ArgDynamic
		s.StaticKeys = nil
		s.LiteralProps = nil
	}
	return s
}

func isNonObjectLiteral(e ast.Expression) bool {
	switch t := e.(type) {
	case *ast.ArrayLiteral, *ast.RegExpLiteral, *ast.NumberLiteral, *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.ClassLiteral:
		return true
	case *ast.TemplateLiteral:
		return t.Tag == nil
	case *ast.UnaryExpression:
		_, numeric := t.Operand.(*ast.NumberLiteral)
		return numeric && (t.Operator == token.PLUS || t.Operator == token.MINUS)
	}
	return false
}

// jsonLiteral returns only values known without executing user code. Partial
// nested objects/arrays are omitted as a whole so a checker never sees a value
// whose shape differs from the expression's actual value.
func jsonLiteral(e ast.Expression) (any, bool) {
	switch t := e.(type) {
	case *ast.StringLiteral:
		return t.Value.String(), true
	case *ast.BooleanLiteral:
		return t.Value, true
	case *ast.NullLiteral:
		return nil, true
	case *ast.NumberLiteral:
		if n, ok := numericLiteral(t); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	case *ast.UnaryExpression:
		if t.Operator == token.MINUS || t.Operator == token.PLUS {
			n, ok := t.Operand.(*ast.NumberLiteral)
			if !ok {
				return nil, false
			}
			f, ok := numericLiteral(n)
			if ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
				if t.Operator == token.MINUS {
					f = -f
				}
				return f, true
			}
		}
	case *ast.ArrayLiteral:
		a := make([]any, 0, len(t.Value))
		for _, e := range t.Value {
			x, ok := jsonLiteral(e)
			if !ok {
				return nil, false
			}
			a = append(a, x)
		}
		return a, true
	case *ast.ObjectLiteral:
		o := make(map[string]any)
		for _, p := range t.Value {
			k, ok := p.(*ast.PropertyKeyed)
			if !ok || k.Computed || k.Kind != ast.PropertyKindValue {
				return nil, false
			}
			key, ok := staticKey(k.Key)
			if !ok {
				return nil, false
			}
			val, ok := jsonLiteral(k.Value)
			if !ok {
				return nil, false
			}
			o[key] = val
		}
		return o, true
	}
	return nil, false
}

// JS rounds integer tokens outside the IEEE-754 safe range at execution time.
// Match that value instead of retaining the parser's wider int64 token value.
func numericLiteral(n *ast.NumberLiteral) (float64, bool) {
	switch value := n.Value.(type) {
	case int64:
		return float64(value), true
	case float64:
		return value, true
	}
	return 0, false
}

var tsPatterns = []*regexp.Regexp{
	regexp.MustCompile(`:\s*(?:(?:string|number|boolean|any|unknown|never|void)\b|(?:Record|Array)\s*<)`),
	regexp.MustCompile(`\bas\s+[A-Za-z_$][\w$]*`),
	regexp.MustCompile(`\binterface\s+[A-Za-z_$][\w$]*`),
	regexp.MustCompile(`\btype\s+[A-Za-z_$][\w$]*\s*=`),
}

// Only hint when the parser failed at the suspected TS construct. Ordinary JS
// object keys, strings, comments, and identifiers named "as" must not cause a
// misleading hint for an unrelated syntax error elsewhere in the script.
func hasTypeScriptSyntax(code string, line, column int) bool {
	masked := maskJSStringsAndComments(code)
	lines := strings.Split(masked, "\n")
	if line < 1 || line > len(lines) {
		return false
	}
	text := lines[line-1]
	pos := column - 1
	for _, pattern := range tsPatterns {
		for _, m := range pattern.FindAllStringIndex(text, -1) {
			if pos >= m[0] && pos < m[1] {
				return true
			}
		}
	}
	return false
}

func maskJSStringsAndComments(code string) string {
	b := []byte(code)
	blank := func(i int) {
		if b[i] != '\n' && b[i] != '\r' {
			b[i] = ' '
		}
	}
	for i := 0; i < len(b); {
		if b[i] == '\'' || b[i] == '"' || b[i] == '`' {
			quote := b[i]
			blank(i)
			i++
			for i < len(b) {
				c := b[i]
				blank(i)
				i++
				if c == '\\' && i < len(b) {
					blank(i)
					i++
					continue
				}
				if c == quote {
					break
				}
			}
		} else if i+1 < len(b) && b[i] == '/' && b[i+1] == '/' {
			for i < len(b) && b[i] != '\n' {
				blank(i)
				i++
			}
		} else if i+1 < len(b) && b[i] == '/' && b[i+1] == '*' {
			blank(i)
			blank(i + 1)
			i += 2
			for i < len(b) {
				if i+1 < len(b) && b[i] == '*' && b[i+1] == '/' {
					blank(i)
					blank(i + 1)
					i += 2
					break
				}
				blank(i)
				i++
			}
		} else {
			i++
		}
	}
	return string(b)
}

func isStatePath(path string) bool {
	return path == "local" || path == "global" || strings.HasPrefix(path, "local.") || strings.HasPrefix(path, "global.")
}

func stateArity(path string) (int, int, bool) {
	switch path {
	case "local.get", "local.del", "global.get", "global.getWithRev":
		return 1, 1, true
	case "local.set":
		return 2, 2, true
	case "global.set", "global.update":
		return 2, 3, true
	case "global.del":
		return 1, 2, true
	case "local.keys", "global.keys":
		return 0, 1, true
	case "local.clear":
		return 0, 0, true
	}
	return 0, 0, false
}

func literalUndefined(e ast.Expression) bool {
	id, ok := e.(*ast.Identifier)
	return ok && id.Name.String() == "undefined"
}

func knownStateLiteral(e ast.Expression) bool {
	if template, ok := e.(*ast.TemplateLiteral); ok && len(template.Expressions) > 0 {
		return false
	}
	if _, ok := e.(*ast.ObjectLiteral); ok {
		return true
	}
	if literalUndefined(e) {
		return true
	}
	if _, ok := jsonLiteral(e); ok {
		return true
	}
	return isNonObjectLiteral(e)
}

func validateStateCall(path string, args []ast.Expression, spread bool) string {
	lo, hi, ok := stateArity(path)
	if !ok {
		return "unknown state method: ws." + path
	}
	if spread {
		return ""
	}
	if len(args) < lo || len(args) > hi {
		return "invalid argument count for ws." + path
	}
	if strings.HasSuffix(path, ".keys") {
		if len(args) > 0 && !literalUndefined(args[0]) {
			if _, ok := stringKey(args[0]); !ok && knownStateLiteral(args[0]) {
				return "state prefix must be a string or undefined"
			}
		}
		return ""
	}
	if path == "local.clear" {
		return ""
	}
	if key, ok := stringKey(args[0]); ok {
		if err := validateStateKey(key); err != nil {
			return err.Error()
		}
	} else if knownStateLiteral(args[0]) {
		return "state key must be a string"
	}
	if strings.HasSuffix(path, ".set") {
		switch args[1].(type) {
		case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.ClassLiteral, *ast.RegExpLiteral:
			return "state value must be a JSON value"
		}
		if literalUndefined(args[1]) {
			return "state value must not be undefined"
		}
	}
	if path == "global.update" {
		switch args[1].(type) {
		case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral:
		default:
			if knownStateLiteral(args[1]) {
				return "state update callback must be callable"
			}
		}
	}
	optIndex, optKey := 2, "expectedRev"
	if path == "global.del" {
		optIndex = 1
	}
	if path == "global.update" {
		optKey = "maxRetries"
	}
	if !strings.HasPrefix(path, "global.") || len(args) <= optIndex || literalUndefined(args[optIndex]) {
		return ""
	}
	obj, ok := args[optIndex].(*ast.ObjectLiteral)
	if !ok {
		if knownStateLiteral(args[optIndex]) {
			return "state options must be a plain object"
		}
		return ""
	}
	for _, prop := range obj.Value {
		switch p := prop.(type) {
		case *ast.PropertyShort:
			if p.Name.Name.String() != optKey {
				return "unknown state option"
			}
		case *ast.PropertyKeyed:
			var key string
			var known bool
			if p.Computed {
				key, known = stringKey(p.Key)
			} else {
				key, known = staticKey(p.Key)
			}
			if !known {
				continue
			}
			if key != optKey {
				return "unknown state option: " + key
			}
			if p.Kind != ast.PropertyKindValue || literalUndefined(p.Value) {
				continue
			}
			if val, known := jsonLiteral(p.Value); known {
				n, numeric := val.(float64)
				if !numeric || !validStateOptionNumber(key, n) {
					return "invalid state option: " + key
				}
			} else if knownStateLiteral(p.Value) {
				return "invalid state option: " + key
			}
		}
	}
	return ""
}
