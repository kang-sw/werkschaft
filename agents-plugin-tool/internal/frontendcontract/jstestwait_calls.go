package frontendcontract

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/dop251/goja/ast"
	gojafile "github.com/dop251/goja/file"
)

// --- Callee Classifiers ---

var playwrightTimeoutMethods = map[string]bool{
	"goto": true, "reload": true, "goBack": true, "goForward": true, "setContent": true,
	"click": true, "dblclick": true, "tap": true, "fill": true, "type": true,
	"press": true, "pressSequentially": true, "check": true, "uncheck": true, "setChecked": true,
	"selectOption": true, "selectText": true, "hover": true, "focus": true, "blur": true,
	"dragTo": true, "dragAndDrop": true, "scrollIntoViewIfNeeded": true, "dispatchEvent": true,
	"setInputFiles": true, "clear": true,
	"textContent": true, "innerText": true, "innerHTML": true, "inputValue": true, "getAttribute": true,
	"isVisible": true, "isHidden": true, "isEnabled": true, "isDisabled": true, "isChecked": true, "isEditable": true,
	"boundingBox": true, "elementHandle": true, "elementHandles": true,
	"evaluate": true, "evaluateAll": true, "evaluateHandle": true,
	"screenshot": true, "pdf": true, "content": true, "title": true,
	"launch": true, "launchPersistentContext": true, "connect": true, "connectOverCDP": true,
	"newPage": true, "newContext": true, "close": true,
}

var apiRequestMethods = map[string]bool{
	"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "fetch": true,
}

var childProcessTimeoutFuncs = map[string]bool{
	"spawnSync":    true,
	"execFileSync": true,
	"execSync":     true,
	"execFile":     true,
	"exec":         true,
}

var nodeTestRunners = map[string]bool{
	"test":     true,
	"describe": true,
	"it":       true,
}

var nodeTestModifiers = map[string]bool{
	"skip": true,
	"only": true,
	"todo": true,
}

var globalTimerReceivers = map[string]bool{
	"globalThis": true,
	"global":     true,
	"window":     true,
	"self":       true,
}

var vmMethods = map[string]bool{
	"runInNewContext":  true,
	"runInContext":     true,
	"runInThisContext": true,
	"Script":           true,
}

func (a *jsTestwaitAnalyzer) isVMCall(callee ast.Expression, s *jsScope) bool {
	if mod, exp := a.resolveModuleTarget(callee, s, map[*jsBinding]bool{}); mod == "vm" && vmMethods[exp] {
		return true
	}
	u := unwrapExpr(callee)
	if id, ok := u.(*ast.Identifier); ok {
		return vmMethods[id.Name.String()]
	}
	if _, prop, ok := memberPropName(u); ok {
		return vmMethods[prop]
	}
	return false
}

func (a *jsTestwaitAnalyzer) isNodeTestCall(callee ast.Expression, s *jsScope) (label string, ok bool) {
	if mod, exp := a.resolveModuleTarget(callee, s, map[*jsBinding]bool{}); mod == "test" {
		switch {
		case exp == "default":
			return "test", true
		case nodeTestRunners[exp]:
			return exp, true
		default:
			parts := strings.Split(exp, ".")
			if len(parts) == 2 && (parts[0] == "default" || nodeTestRunners[parts[0]]) && nodeTestModifiers[parts[1]] {
				base := parts[0]
				if base == "default" {
					base = "test"
				}
				return base + "." + parts[1], true
			}
		}
	}

	u := unwrapExpr(callee)
	switch x := u.(type) {
	case *ast.Identifier:
		n := x.Name.String()
		if nodeTestRunners[n] {
			// Skip if locally shadowed by a non-node:test function declaration.
			if b := s.lookup(n); b != nil && b.funcDecl {
				return "", false
			}
			return n, true
		}
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, isMem := memberPropName(x)
		if !isMem {
			return "", false
		}
		if nodeTestModifiers[prop] {
			if base, ok := a.isNodeTestCall(recv, s); ok {
				return base + "." + prop, true
			}
		}
		// Subtest call like t.test('name', { timeout: 5000 }, fn).
		if prop == "test" {
			if id, ok := unwrapExpr(recv).(*ast.Identifier); ok {
				return id.Name.String() + ".test", true
			}
		}
	}
	return "", false
}

func (a *jsTestwaitAnalyzer) isChildProcessCall(callee ast.Expression, s *jsScope) (label string, ok bool) {
	if mod, exp := a.resolveModuleTarget(callee, s, map[*jsBinding]bool{}); mod == "child_process" {
		if childProcessTimeoutFuncs[exp] {
			return exp, true
		}
	}
	u := unwrapExpr(callee)
	switch x := u.(type) {
	case *ast.Identifier:
		n := x.Name.String()
		if childProcessTimeoutFuncs[n] {
			if b := s.lookup(n); b != nil && b.funcDecl {
				return "", false
			}
			return n, true
		}
		// Follow parameter defaults or local aliases pointing to child_process
		// helpers (e.g. `function run(..., spawn = spawnSync)`).
		if b := s.lookup(n); b != nil && b.init != nil && !b.reassigned {
			if inner, ok := a.isChildProcessCall(b.init, s); ok {
				return inner, true
			}
		}
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, isMem := memberPropName(x)
		if !isMem || !childProcessTimeoutFuncs[prop] {
			return "", false
		}
		// Exclude RegExp literal .exec(...) (though it also never carries { timeout }).
		if _, isRe := unwrapExpr(recv).(*ast.RegExpLiteral); isRe {
			return "", false
		}
		return formatCalleeName(u), true
	}
	return "", false
}

func isExpectChain(e ast.Expression) (prefix string, ok bool) {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		if x.Name.String() == "expect" {
			return "expect", true
		}
	case *ast.CallExpression:
		inner := unwrapExpr(x.Callee)
		if id, isID := inner.(*ast.Identifier); isID && id.Name.String() == "expect" {
			return "expect", true
		}
		if recv, prop, isMem := memberPropName(inner); isMem && (prop == "poll" || prop == "soft") {
			if id, isID := unwrapExpr(recv).(*ast.Identifier); isID && id.Name.String() == "expect" {
				return "expect." + prop, true
			}
		}
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, isMem := memberPropName(x)
		if isMem && (prop == "not" || prop == "resolves" || prop == "rejects") {
			if p, ok := isExpectChain(recv); ok {
				return p + "." + prop, true
			}
		}
	}
	return "", false
}

func isAPIRequestReceiver(e ast.Expression) bool {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		n := x.Name.String()
		return n == "request" || n == "apiRequest" || n == "requestContext"
	case *ast.DotExpression, *ast.BracketExpression:
		_, prop, isMem := memberPropName(x)
		return isMem && (prop == "request" || prop == "apiRequest" || prop == "requestContext")
	}
	return false
}

func (a *jsTestwaitAnalyzer) isPlaywrightTimeoutCall(callee ast.Expression, s *jsScope) (label string, ok bool) {
	if a.isVMCall(callee, s) {
		return "", false
	}
	u := unwrapExpr(callee)
	recv, prop, isMem := memberPropName(u)
	if !isMem {
		return "", false
	}
	// Rule 5 handles waitForTimeout separately.
	if prop == "waitForTimeout" {
		return "", false
	}
	if strings.HasPrefix(prop, "waitFor") {
		return formatCalleeName(u), true
	}
	if playwrightTimeoutMethods[prop] {
		return formatCalleeName(u), true
	}
	// expect.poll(fn, { timeout })
	if prop == "poll" {
		if id, isID := unwrapExpr(recv).(*ast.Identifier); isID && id.Name.String() == "expect" {
			return "expect.poll", true
		}
	}
	// expect(...)[.not].to*(..., { timeout })
	if len(prop) > 2 && strings.HasPrefix(prop, "to") && prop[2] >= 'A' && prop[2] <= 'Z' {
		if prefix, ok := isExpectChain(recv); ok {
			return prefix + "." + prop, true
		}
	}
	// Playwright APIRequestContext: *.request.get/post/put/patch/delete/head/fetch
	if apiRequestMethods[prop] && isAPIRequestReceiver(recv) {
		return formatCalleeName(u), true
	}
	return "", false
}

// classifySetTimeoutCall determines whether a call invokes real setTimeout
// (classic or node:timers/promises), returning (isReal, isPromises, label).
func (a *jsTestwaitAnalyzer) classifySetTimeoutCall(callee ast.Expression, s *jsScope) (isReal bool, isPromises bool, label string) {
	if mod, exp := a.resolveModuleTarget(callee, s, map[*jsBinding]bool{}); exp == "setTimeout" {
		switch mod {
		case "timers/promises":
			return true, true, "timersPromises.setTimeout"
		case "timers":
			return true, false, "timers.setTimeout"
		}
	}

	u := unwrapExpr(callee)
	switch x := u.(type) {
	case *ast.Identifier:
		if x.Name.String() != "setTimeout" {
			return false, false, ""
		}
		if a.setTimeoutMut {
			return false, false, ""
		}
		if b := s.lookup("setTimeout"); b != nil {
			// Imported from timers/timers/promises was already matched above.
			// Local fake-clock declarations, function parameters, or local
			// arrow/function bindings shadow global setTimeout.
			if b.funcDecl || b.declKind == "param" || isFuncOrArrow(b.init) {
				return false, false, ""
			}
			// If reassigned to a fake function, also treat as shadowed.
			for _, asg := range b.assigns {
				if isFuncOrArrow(asg) {
					return false, false, ""
				}
			}
		}
		return true, false, "setTimeout"
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, isMem := memberPropName(x)
		if !isMem || prop != "setTimeout" {
			return false, false, ""
		}
		if id, ok := unwrapExpr(recv).(*ast.Identifier); ok && globalTimerReceivers[id.Name.String()] {
			return true, false, id.Name.String() + ".setTimeout"
		}
	}
	return false, false, ""
}

// --- Core Call Inspection ---

func (a *jsTestwaitAnalyzer) inspectCall(call *ast.CallExpression) {
	ctx := a.sites[call]
	s := ctx.scope
	if s == nil {
		s = a.rootScope
	}
	callee := unwrapExpr(call.Callee)

	// Rule 1: set-default-timeout
	if _, prop, isMem := memberPropName(callee); isMem && (prop == "setDefaultTimeout" || prop == "setDefaultNavigationTimeout") {
		if len(call.ArgumentList) >= 1 && !a.isSanctionedTimeoutExpr(call.ArgumentList[0], s, false, map[*jsBinding]bool{}) {
			callKey := fmt.Sprintf("%s(%s)", formatCalleeName(callee), formatArgSummary(call.ArgumentList[0]))
			a.recordViolation(call, nil, JSTestwaitRuleSetDefaultTimeout, callKey, nil)
		}
		return
	}

	// Rule 5: wait-for-timeout
	if _, prop, isMem := memberPropName(callee); isMem && prop == "waitForTimeout" {
		var arg ast.Expression
		argSummary := ""
		if len(call.ArgumentList) >= 1 {
			arg = call.ArgumentList[0]
			argSummary = formatArgSummary(arg)
		}
		callKey := fmt.Sprintf("%s(%s)", formatCalleeName(callee), argSummary)
		a.recordViolation(call, nil, JSTestwaitRuleWaitForTimeout, callKey, arg)
		return
	}

	// Rule 6: set-timeout
	if isReal, isPromises, label := a.classifySetTimeoutCall(callee, s); isReal {
		delayIdx := 1
		if isPromises {
			delayIdx = 0
		}
		// Omitted delay (e.g. setTimeout(fn) or timersPromises.setTimeout()) is a 0-delay yield.
		if len(call.ArgumentList) <= delayIdx {
			return
		}
		delayArg := call.ArgumentList[delayIdx]
		if isZeroNumberLiteral(delayArg) {
			return
		}
		if a.isSanctionedTimeoutExpr(delayArg, s, true, map[*jsBinding]bool{}) {
			return
		}
		callKey := fmt.Sprintf("%s(%s)", label, formatArgSummary(delayArg))
		a.recordViolation(call, nil, JSTestwaitRuleSetTimeout, callKey, delayArg)
		return
	}

	// Rule 2: node-test-timeout
	if label, ok := a.isNodeTestCall(callee, s); ok {
		for _, arg := range call.ArgumentList {
			if hit, found := a.findTimeoutProperty(arg, s, map[*ast.ObjectLiteral]bool{}); found {
				if !a.isAllowedTimeoutOption(hit.valExpr, s) {
					callKey := fmt.Sprintf("%s({timeout:%s})", label, formatArgSummary(hit.valExpr))
					a.recordViolation(call, hit.propNode, JSTestwaitRuleNodeTestTimeout, callKey, nil)
				}
			}
		}
		return
	}

	// Rule 3: child-process-timeout
	if label, ok := a.isChildProcessCall(callee, s); ok {
		for _, arg := range call.ArgumentList {
			if hit, found := a.findTimeoutProperty(arg, s, map[*ast.ObjectLiteral]bool{}); found {
				if !a.isAllowedTimeoutOption(hit.valExpr, s) {
					callKey := fmt.Sprintf("%s({timeout:%s})", label, formatArgSummary(hit.valExpr))
					a.recordViolation(call, hit.propNode, JSTestwaitRuleChildProcessTimeout, callKey, nil)
				}
			}
		}
		return
	}

	// Rule 4: playwright-timeout
	if label, ok := a.isPlaywrightTimeoutCall(callee, s); ok {
		for _, arg := range call.ArgumentList {
			if hit, found := a.findTimeoutProperty(arg, s, map[*ast.ObjectLiteral]bool{}); found {
				if !a.isAllowedTimeoutOption(hit.valExpr, s) {
					callKey := fmt.Sprintf("%s({timeout:%s})", label, formatArgSummary(hit.valExpr))
					a.recordViolation(call, hit.propNode, JSTestwaitRulePlaywrightTimeout, callKey, nil)
				}
			}
		}
		return
	}
}

func (a *jsTestwaitAnalyzer) mappedRawLine(idx gojafile.Idx) (int, int) {
	_, line, col := a.parsed.Location(idx)
	if line > 0 && a.lineShift > 0 {
		line -= a.lineShift
		if line < 1 {
			line = 1
		}
	}
	return line, col
}

func (a *jsTestwaitAnalyzer) callSiteLocation(call *ast.CallExpression) (rawLine, col, callStartLine int) {
	callStartLine, col = a.mappedRawLine(call.Idx0())
	idx := callSiteIdx(call)
	siteLine, siteCol := a.mappedRawLine(idx)
	if siteLine > 0 {
		return siteLine, siteCol, callStartLine
	}
	return callStartLine, col, callStartLine
}

func callSiteIdx(call *ast.CallExpression) gojafile.Idx {
	callee := unwrapExpr(call.Callee)
	switch x := callee.(type) {
	case *ast.DotExpression:
		return x.Identifier.Idx0()
	case *ast.BracketExpression:
		return x.LeftBracket
	default:
		return call.Idx0()
	}
}

func (a *jsTestwaitAnalyzer) findMarker(lines ...int) *jsTestwaitMarker {
	seen := map[int]bool{}
	for _, ln := range lines {
		if ln <= 0 {
			continue
		}
		for _, cand := range []int{ln, ln - 1} {
			if cand <= 0 || seen[cand] {
				continue
			}
			seen[cand] = true
			if m := a.markers[cand]; m != nil && !m.used {
				return m
			}
		}
	}
	return nil
}

func (a *jsTestwaitAnalyzer) recordViolation(call *ast.CallExpression, propNode ast.Node, rule, callKey string, delayArg ast.Expression) {
	ctx := a.sites[call]
	rawLine, col, callStartLine := a.callSiteLocation(call)
	propLine := 0
	if propNode != nil {
		propLine, _ = a.mappedRawLine(propNode.Idx0())
	}
	reportRawLine := rawLine
	if reportRawLine <= 0 && propLine > 0 {
		reportRawLine = propLine
	}

	kind := "violation"
	m := a.findMarker(reportRawLine, propLine, callStartLine)
	if m != nil && m.reason != "" {
		switch m.kind {
		case "allowed-negative":
			m.used = true
			if rule != JSTestwaitRuleWaitForTimeout && rule != JSTestwaitRuleSetTimeout {
				a.result.Errors = append(a.result.Errors, fmt.Sprintf("%s:%d: testwait:allow-negative is only valid on wait-for-timeout or set-timeout (found %s)", a.input.Path, a.input.mapLine(m.rawLine), rule))
			} else if delayArg == nil || !isNamedConstantExpr(delayArg) {
				a.result.Errors = append(a.result.Errors, fmt.Sprintf("%s:%d: testwait:allow-negative requires a named constant, not a numeric literal", a.input.Path, a.input.mapLine(reportRawLine)))
			} else {
				kind = "allowed-negative"
			}
		case "allowed":
			m.used = true
			kind = "allowed"
		}
	} else if m != nil && m.reason == "" {
		// Empty-reason error was already emitted; mark used so no second error fires.
		m.used = true
	}

	a.result.Sites = append(a.result.Sites, JSTestwaitSite{
		Path:   a.input.Path,
		Symbol: ctx.symbol,
		Rule:   rule,
		Call:   callKey,
		Line:   a.input.mapLine(reportRawLine),
		Col:    col,
		Kind:   kind,
	})
}

// --- Canonical Call Key Formatting ---

func formatCalleeName(e ast.Expression) string {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		return sanitizeKeyToken(x.Name.String())
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, ok := memberPropName(u)
		if !ok {
			return "call"
		}
		prop = sanitizeKeyToken(prop)
		if prop == "" {
			prop = "call"
		}
		recvName := formatReceiverSegment(recv)
		if recvName == "" {
			return prop
		}
		return recvName + "." + prop
	default:
		return "call"
	}
}

func formatReceiverSegment(e ast.Expression) string {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		return sanitizeKeyToken(x.Name.String())
	case *ast.ThisExpression:
		return "this"
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, ok := memberPropName(u)
		if !ok {
			return "expr"
		}
		if id, isID := unwrapExpr(recv).(*ast.Identifier); isID {
			return sanitizeKeyToken(id.Name.String()) + "." + sanitizeKeyToken(prop)
		}
		return sanitizeKeyToken(prop)
	case *ast.CallExpression:
		inner := unwrapExpr(x.Callee)
		if id, isID := inner.(*ast.Identifier); isID {
			return sanitizeKeyToken(id.Name.String())
		}
		if _, prop, ok := memberPropName(inner); ok {
			return sanitizeKeyToken(prop)
		}
		return "call"
	default:
		return "expr"
	}
}

func formatArgSummary(e ast.Expression) string {
	u := unwrapExpr(e)
	if u == nil {
		return "<missing>"
	}
	switch x := u.(type) {
	case *ast.NumberLiteral:
		switch v := x.Value.(type) {
		case int64:
			return strconv.FormatInt(v, 10)
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		return sanitizeKeyToken(x.Literal)
	case *ast.Identifier:
		return sanitizeKeyToken(x.Name.String())
	case *ast.DotExpression:
		return formatCalleeName(x)
	case *ast.BracketExpression:
		if _, _, ok := memberPropName(x); ok {
			return formatCalleeName(x)
		}
		return "<expr>"
	case *ast.UnaryExpression:
		if num, ok := unwrapExpr(x.Operand).(*ast.NumberLiteral); ok {
			return x.Operator.String() + sanitizeKeyToken(num.Literal)
		}
		return "<expr>"
	case *ast.ConditionalExpression:
		return "<ternary>"
	case *ast.CallExpression:
		return formatCalleeName(x.Callee) + "(...)"
	default:
		return "<expr>"
	}
}

func sanitizeKeyToken(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r == '\t' || r == '\r' || r == '\n' || r == '*' || r == '?' || unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
