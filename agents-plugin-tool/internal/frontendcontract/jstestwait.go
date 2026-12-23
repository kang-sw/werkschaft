package frontendcontract

import (
	"bytes"
	"encoding/json"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// Rules enforced by ScanJSTestwait and TestJSTestwaitRatchet.
const (
	JSTestwaitRuleSetDefaultTimeout   = "set-default-timeout"
	JSTestwaitRuleNodeTestTimeout     = "node-test-timeout"
	JSTestwaitRuleChildProcessTimeout = "child-process-timeout"
	JSTestwaitRulePlaywrightTimeout   = "playwright-timeout"
	JSTestwaitRuleWaitForTimeout      = "wait-for-timeout"
	JSTestwaitRuleSetTimeout          = "set-timeout"
)

var validJSTestwaitRules = map[string]bool{
	JSTestwaitRuleSetDefaultTimeout:   true,
	JSTestwaitRuleNodeTestTimeout:     true,
	JSTestwaitRuleChildProcessTimeout: true,
	JSTestwaitRulePlaywrightTimeout:   true,
	JSTestwaitRuleWaitForTimeout:      true,
	JSTestwaitRuleSetTimeout:          true,
}

var jsTestwaitRuleAdvice = map[string]string{
	JSTestwaitRuleSetDefaultTimeout:   "use applyDefaultTimeouts(page) or waitBudgetMs()/suiteBudgetMs()/shortTimeoutMs() instead of hardcoded or ad-hoc timeout expressions",
	JSTestwaitRuleNodeTestTimeout:     "omit per-test timeout to inherit runner defaults, or pass waitBudgetMs()/suiteBudgetMs()/shortTimeoutMs()",
	JSTestwaitRuleChildProcessTimeout: "omit timeout or pass waitBudgetMs()/suiteBudgetMs()/shortTimeoutMs() instead of hardcoded or ad-hoc timeout expressions",
	JSTestwaitRulePlaywrightTimeout:   "omit per-call timeout to inherit page defaults, or pass waitBudgetMs()/suiteBudgetMs()/shortTimeoutMs()",
	JSTestwaitRuleWaitForTimeout:      "wait on a causal condition (waitFor*/expect.poll/waitUntil) instead of fixed waitForTimeout; irreducible settle/quiescence checks require a shared named constant + // testwait:allow-negative <reason>",
	JSTestwaitRuleSetTimeout:          "use causal waits (waitUntil/signals/fake clocks), setTimeout(fn, 0) yields, or shortTimeoutMs() for timeout-error paths; irreducible negative waits require a shared named constant + // testwait:allow-negative <reason> (or // testwait:allow <reason> for timer-mechanism fixtures)",
}

// JSTestwaitInput is one JS/TS source unit to scan, either a standalone test
// file or an inline JS string literal extracted from a Go browser test file.
type JSTestwaitInput struct {
	Path       string // Module-relative slash-normalized path (e.g. "frontend/src/foo.test.ts" or "internal/wsdashboard/bar_browser_test.go")
	Body       string // Raw JS/TS source before esbuild/goja lowering
	RootSymbol string // Optional root symbol prefix (enclosing Go FuncDecl or ValueSpec name; empty defaults to "(top)")
	LineOffset int    // Added to 1-based snippet lines to obtain file lines (0 for standalone files)
	FixedLine  int    // When > 0 (e.g. single-line quoted Go string literal), every snippet line maps to FixedLine
	InlineGo   bool   // True when extracted from a Go string literal
	UnitName   string // Unique parser unit name (defaults to Path when empty)
}

func (in JSTestwaitInput) mapLine(snippetLine int) int {
	if snippetLine <= 0 {
		if in.FixedLine > 0 {
			return in.FixedLine
		}
		if in.LineOffset > 0 {
			return in.LineOffset + 1
		}
		return 0
	}
	if in.FixedLine > 0 {
		return in.FixedLine
	}
	return in.LineOffset + snippetLine
}

func (in JSTestwaitInput) unitFile() string {
	if in.InlineGo {
		return in.Path + ".js"
	}
	return in.Path
}

func (in JSTestwaitInput) unitName() string {
	if in.UnitName != "" {
		return in.UnitName
	}
	return in.Path
}

// JSTestwaitSite records one guarded call found during scanning.
// The baseline key (Path, Symbol, Rule, Call, Index) is intentionally
// line-number-insensitive so unrelated edits do not churn baseline rows.
type JSTestwaitSite struct {
	Path   string `json:"path"`
	Symbol string `json:"symbol"`
	Rule   string `json:"rule"`
	Call   string `json:"call"`
	Index  int    `json:"index"`
	Line   int    `json:"line,omitempty"`
	Col    int    `json:"col,omitempty"`
	Kind   string `json:"kind,omitempty"` // "violation", "allowed-negative", "allowed"
}

// Key returns the line-insensitive 5-part baseline key.
func (s JSTestwaitSite) Key() string {
	return fmt.Sprintf("%s\t%s\t%s\t%s\t%d", s.Path, s.Symbol, s.Rule, s.Call, s.Index)
}

// Diagnostic returns the actionable failure line for an unmatched violation.
func (s JSTestwaitSite) Diagnostic() string {
	advice := jsTestwaitRuleAdvice[s.Rule]
	if advice == "" {
		advice = "remove arbitrary timeout/sleep"
	}
	return fmt.Sprintf("%s:%d: %s: %s: %s (#%d): %s", s.Path, s.Line, s.Symbol, s.Rule, s.Call, s.Index, advice)
}

// JSTestwaitScan holds the results of scanning a set of JSTestwaitInputs.
type JSTestwaitScan struct {
	Sites    []JSTestwaitSite
	Errors   []string
	Files    int // Distinct module-relative files scanned
	Snippets int // Total JS/TS units scanned (files + extracted inline Go snippets)
}

var jsTestwaitSkippedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
}

var jsTestwaitSkippedRelDirs = map[string]bool{
	"internal/wsdashboard/assets/generated":   true,
	"internal/wsdashboard/assets/lucide":      true,
	"internal/wsdashboard/assets/nerdfont":    true,
	"internal/wsdashboard/assets/vrm-runtime": true,
	"internal/wsdashboard/assets/xterm":       true,
	"internal/wswhiteboard/assets/katex":      true,
	"internal/wswhiteboard/assets/mermaid":    true,
	"internal/wspackage/generated":            true,
}

var jsTestwaitWalkSubtrees = []string{
	"frontend/src",
	"internal",
	"cmd",
	"desktop/test",
}

var jsTestwaitDepth1Dirs = []string{
	"desktop/scripts",
	"scripts",
}

// DiscoverJSTestwaitSources walks only the targeted subtrees and depth-1 script
// directories under root, returning all JS/TS test files and inline Go
// browser-test JS snippets on the Day-1 scan surface, deterministically sorted
// by slash-normalized module-relative path.
func DiscoverJSTestwaitSources(root string) ([]JSTestwaitInput, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	var jsPaths []string
	var goPaths []string

	for _, subtree := range jsTestwaitWalkSubtrees {
		dir := filepath.Join(absRoot, filepath.FromSlash(subtree))
		info, statErr := os.Stat(dir)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return nil, statErr
		}
		if !info.IsDir() {
			continue
		}
		err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, relErr := filepath.Rel(absRoot, full)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if jsTestwaitSkippedDirs[d.Name()] || jsTestwaitSkippedRelDirs[rel] {
					return fs.SkipDir
				}
				return nil
			}
			if isJSTestwaitFile(rel) {
				jsPaths = append(jsPaths, rel)
			} else if isGoInlineJSTestFile(rel) {
				goPaths = append(goPaths, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for _, flatDir := range jsTestwaitDepth1Dirs {
		dir := filepath.Join(absRoot, filepath.FromSlash(flatDir))
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue
			}
			return nil, readErr
		}
		for _, d := range entries {
			if d.IsDir() {
				continue
			}
			rel := flatDir + "/" + d.Name()
			if isJSTestwaitFile(rel) {
				jsPaths = append(jsPaths, rel)
			} else if isGoInlineJSTestFile(rel) {
				goPaths = append(goPaths, rel)
			}
		}
	}

	sort.Strings(jsPaths)
	sort.Strings(goPaths)

	inputs := make([]JSTestwaitInput, 0, len(jsPaths)+16)
	for _, rel := range jsPaths {
		data, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, JSTestwaitInput{
			Path:     rel,
			Body:     string(data),
			UnitName: rel,
		})
	}

	for _, rel := range goPaths {
		data, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		extracted, err := ExtractGoInlineJSSources(rel, data)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, extracted...)
	}

	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].Path != inputs[j].Path {
			return inputs[i].Path < inputs[j].Path
		}
		if inputs[i].LineOffset != inputs[j].LineOffset {
			return inputs[i].LineOffset < inputs[j].LineOffset
		}
		if inputs[i].FixedLine != inputs[j].FixedLine {
			return inputs[i].FixedLine < inputs[j].FixedLine
		}
		return inputs[i].UnitName < inputs[j].UnitName
	})

	return inputs, nil
}

func isJSTestwaitFile(rel string) bool {
	if strings.HasPrefix(rel, "frontend/src/") && strings.HasSuffix(rel, ".test.ts") {
		return true
	}
	if strings.HasPrefix(rel, "internal/") {
		if strings.HasSuffix(rel, ".test.js") || strings.HasSuffix(rel, ".test.mjs") || strings.HasSuffix(rel, ".test.cjs") {
			return true
		}
		if strings.HasSuffix(rel, ".browser.cjs") {
			return true
		}
		if strings.HasSuffix(rel, ".cjs") && path.Base(path.Dir(rel)) == "testdata" {
			return true
		}
	}
	if strings.HasPrefix(rel, "desktop/test/") {
		ext := strings.ToLower(path.Ext(rel))
		if ext == ".cjs" || ext == ".js" || ext == ".mjs" {
			return true
		}
	}
	if path.Dir(rel) == "desktop/scripts" {
		base := path.Base(rel)
		if strings.HasSuffix(base, ".test.js") || strings.HasSuffix(base, ".test.cjs") ||
			(strings.HasPrefix(base, "test-") && strings.HasSuffix(base, ".cjs")) ||
			(strings.HasPrefix(base, "smoke-") && strings.HasSuffix(base, ".cjs")) ||
			base == "runtime-manifest-e2e.cjs" {
			return true
		}
	}
	if path.Dir(rel) == "scripts" {
		base := path.Base(rel)
		if strings.HasPrefix(base, "test-") && strings.HasSuffix(base, ".mjs") && base != "build-companion-vrm-runtime.mjs" {
			return true
		}
	}
	return false
}

func isGoInlineJSTestFile(rel string) bool {
	if rel == "internal/wswhiteboard/wref_appearance_test.go" {
		return true
	}
	return (strings.HasPrefix(rel, "internal/") || strings.HasPrefix(rel, "cmd/")) && strings.HasSuffix(rel, "_browser_test.go")
}

// ExtractGoInlineJSSources parses a Go test file and returns candidate inline
// JS string literals with their 1-based Go line offset and enclosing Go
// declaration name. Non-JS strings (HTML, JSON, prose, format templates) are
// filtered out so they never cause spurious JS parse failures.
func ExtractGoInlineJSSources(rel string, data []byte) ([]JSTestwaitInput, error) {
	// Fast pre-check: if the Go file contains none of the relevant tokens at
	// all, parsing its Go AST cannot yield any guarded JS call or marker.
	if !hasJSTestwaitInterestBytes(data) {
		return nil, nil
	}
	fset := gotoken.NewFileSet()
	file, err := goparser.ParseFile(fset, rel, data, 0)
	if err != nil {
		return nil, fmt.Errorf("parse Go test %s: %w", rel, err)
	}

	var out []JSTestwaitInput
	snippetIdx := 0

	inspectExpr := func(owner string, node goast.Node) {
		goast.Inspect(node, func(n goast.Node) bool {
			lit, ok := n.(*goast.BasicLit)
			if !ok || lit.Kind != gotoken.STRING {
				return true
			}
			body, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if !isCandidateInlineJS(body) {
				return true
			}
			snippetIdx++
			startLine := fset.Position(lit.Pos()).Line
			in := JSTestwaitInput{
				Path:       rel,
				Body:       body,
				RootSymbol: owner,
				InlineGo:   true,
				UnitName:   fmt.Sprintf("%s#%d", rel, snippetIdx),
			}
			if strings.HasPrefix(lit.Value, "`") {
				in.LineOffset = startLine - 1
			} else {
				in.FixedLine = startLine
			}
			out = append(out, in)
			return true
		})
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *goast.FuncDecl:
			owner := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				owner = "(" + goTypeText(d.Recv.List[0].Type) + ")." + owner
			}
			if d.Body != nil {
				inspectExpr(owner, d.Body)
			}
		case *goast.GenDecl:
			for _, spec := range d.Specs {
				vs, ok := spec.(*goast.ValueSpec)
				if !ok {
					continue
				}
				for i, val := range vs.Values {
					owner := "<package>"
					if i < len(vs.Names) && vs.Names[i] != nil {
						owner = vs.Names[i].Name
					} else if len(vs.Names) > 0 && vs.Names[0] != nil {
						owner = vs.Names[0].Name
					}
					inspectExpr(owner, val)
				}
			}
		}
	}

	return out, nil
}

func goTypeText(expr goast.Expr) string {
	switch t := expr.(type) {
	case *goast.Ident:
		return t.Name
	case *goast.StarExpr:
		return "*" + goTypeText(t.X)
	case *goast.SelectorExpr:
		return goTypeText(t.X) + "." + t.Sel.Name
	default:
		return "recv"
	}
}

var jsTestwaitInterestTokens = []string{
	"setDefaultTimeout",
	"setDefaultNavigationTimeout",
	"waitForTimeout",
	"setTimeout",
	"timeout",
	"testwait:",
}

var jsTestwaitInterestTokenBytes = func() [][]byte {
	out := make([][]byte, len(jsTestwaitInterestTokens))
	for i, tok := range jsTestwaitInterestTokens {
		out[i] = []byte(tok)
	}
	return out
}()

func hasJSTestwaitInterestBytes(data []byte) bool {
	for _, tok := range jsTestwaitInterestTokenBytes {
		if bytes.Contains(data, tok) {
			return true
		}
	}
	return false
}

func isCandidateInlineJS(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return false
	}
	// Reject HTML/XML snippets and valid standalone JSON payloads.
	if strings.HasPrefix(trimmed, "<") {
		return false
	}
	if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
		(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
		if json.Valid([]byte(trimmed)) {
			return false
		}
	}

	hasInterest := false
	for _, tok := range jsTestwaitInterestTokens {
		if strings.Contains(body, tok) {
			hasInterest = true
			break
		}
	}
	if !hasInterest {
		return false
	}
	// Every guarded JS call contains "("; comment markers contain "testwait:".
	if !strings.Contains(body, "(") && !strings.Contains(body, "testwait:") {
		return false
	}
	// Require at least one JS syntactic signal to avoid trying to parse prose
	// error strings or Go format messages mentioning "timeout".
	for _, cue := range []string{
		"require(", "import ", "function ", "function(", "=>", "await ",
		"const ", "let ", "var ", "async ", "chromium", "page.", "frame.",
		"setDefaultTimeout(", "setDefaultNavigationTimeout(", "waitForTimeout(",
		"setTimeout(", "spawnSync(", "execFileSync(", "execSync(", "execFile(",
		"testwait:",
	} {
		if strings.Contains(body, cue) {
			return true
		}
	}
	return false
}

// ScanJSTestwait parses and analyzes all supplied JS/TS inputs using a bounded
// streaming worker pool (4 workers) so only O(workers) parsed ASTs and
// sourcemaps stay resident simultaneously, returning all guarded sites and scan
// errors.
func ScanJSTestwait(inputs []JSTestwaitInput) JSTestwaitScan {
	var result JSTestwaitScan
	distinctFiles := make(map[string]bool, len(inputs))
	for _, in := range inputs {
		distinctFiles[in.Path] = true
	}
	result.Files = len(distinctFiles)
	result.Snippets = len(inputs)

	if len(inputs) > 0 {
		workers := min(4, len(inputs))
		perUnit := make([]JSTestwaitScan, len(inputs))
		var nextIdx atomic.Int64
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					i := int(nextIdx.Add(1) - 1)
					if i >= len(inputs) {
						return
					}
					in := inputs[i]
					unit := Unit{
						Name:  in.unitName(),
						Parts: []Part{{File: in.unitFile(), Body: in.Body}},
					}
					parsed, err := Parse(unit)
					lineShift := 0
					if err != nil {
						fbParsed, fbShift, fbErr := parseJSTestwaitFallback(in)
						if fbErr == nil {
							parsed = fbParsed
							lineShift = fbShift
						} else {
							// Report parse errors for standalone JS/TS files (fail-closed).
							// For InlineGo candidates, ignore strings that are not valid JS (e.g.
							// regexes or diagnostic text mentioning JS keywords).
							if !in.InlineGo {
								perUnit[i].Errors = append(perUnit[i].Errors, fmt.Sprintf("%s: %v", in.Path, err))
							}
							continue
						}
					}
					scanParsedJSTestwait(in, parsed, lineShift, &perUnit[i])
				}
			}()
		}
		wg.Wait()

		for i := range perUnit {
			if len(perUnit[i].Sites) > 0 {
				result.Sites = append(result.Sites, perUnit[i].Sites...)
			}
			if len(perUnit[i].Errors) > 0 {
				result.Errors = append(result.Errors, perUnit[i].Errors...)
			}
		}
	}

	// Sort deterministically and assign 1-based Index per (Path, Symbol, Rule, Call)
	// over violation sites so index assignment never depends on map order and
	// exempted allow/allow-negative sites never shift legacy baseline indices.
	sort.Slice(result.Sites, func(i, j int) bool {
		a, b := result.Sites[i], result.Sites[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Call < b.Call
	})

	counts := map[string]int{}
	for i := range result.Sites {
		if result.Sites[i].Kind != "violation" {
			continue
		}
		s := &result.Sites[i]
		k := s.Path + "\t" + s.Symbol + "\t" + s.Rule + "\t" + s.Call
		counts[k]++
		s.Index = counts[k]
	}

	sort.Strings(result.Errors)
	return result
}

// jsTestwaitMarker represents a pre-esbuild // testwait:allow(-negative) comment.
type jsTestwaitMarker struct {
	rawLine   int
	directive string // "testwait:allow-negative" or "testwait:allow"
	kind      string // "allowed-negative" or "allowed"
	reason    string
	used      bool
}

// extractJSTestwaitMarkers scans raw JS/TS source with a lexer-aware pass that
// ignores // inside single/double strings, template literals (including nested
// ${...} expressions), regex literals, and /* ... */ block comments.
func extractJSTestwaitMarkers(src string) (map[int]*jsTestwaitMarker, []int) {
	markers := map[int]*jsTestwaitMarker{}
	var order []int

	type tmplState struct {
		braceDepth int
	}
	var tmplStack []tmplState

	line := 1
	n := len(src)
	canStartRegex := true

	recordLineComment := func(commentLine int, text string) {
		rest := strings.TrimSpace(strings.TrimSuffix(text, "\r"))
		var directive, kind, tail string
		switch {
		case rest == "testwait:allow-negative" || hasPrefixThenSpace(rest, "testwait:allow-negative"):
			directive = "testwait:allow-negative"
			kind = "allowed-negative"
			tail = strings.TrimSpace(strings.TrimPrefix(rest, "testwait:allow-negative"))
		case rest == "testwait:allow" || hasPrefixThenSpace(rest, "testwait:allow"):
			directive = "testwait:allow"
			kind = "allowed"
			tail = strings.TrimSpace(strings.TrimPrefix(rest, "testwait:allow"))
		default:
			return
		}
		if _, exists := markers[commentLine]; !exists {
			order = append(order, commentLine)
		}
		markers[commentLine] = &jsTestwaitMarker{
			rawLine:   commentLine,
			directive: directive,
			kind:      kind,
			reason:    tail,
		}
	}

	scanTemplateChunk := func(i int) int {
		for i < n {
			c := src[i]
			if c == '\\' {
				if i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
				} else {
					i++
				}
				continue
			}
			if c == '\n' {
				line++
				i++
				continue
			}
			if c == '`' {
				canStartRegex = false
				return i + 1
			}
			if c == '$' && i+1 < n && src[i+1] == '{' {
				tmplStack = append(tmplStack, tmplState{braceDepth: 0})
				canStartRegex = true
				return i + 2
			}
			i++
		}
		return i
	}

	i := 0
	for i < n {
		c := src[i]

		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if c == '\n' {
			line++
			i++
			continue
		}

		// Comments or slash/regex
		if c == '/' {
			if i+1 < n && src[i+1] == '/' {
				start := i + 2
				commentLine := line
				j := start
				for j < n && src[j] != '\n' {
					j++
				}
				recordLineComment(commentLine, src[start:j])
				i = j
				continue
			}
			if i+1 < n && src[i+1] == '*' {
				i += 2
				for i < n {
					if src[i] == '\n' {
						line++
						i++
						continue
					}
					if src[i] == '*' && i+1 < n && src[i+1] == '/' {
						i += 2
						break
					}
					i++
				}
				continue
			}
			if canStartRegex {
				// Scan regex literal /.../flags
				i++
				inClass := false
				for i < n {
					rc := src[i]
					if rc == '\n' {
						// Unterminated regex; stop at newline so comments on
						// subsequent lines are still lexed cleanly.
						break
					}
					if rc == '\\' {
						if i+1 < n && src[i+1] != '\n' {
							i += 2
						} else {
							i++
						}
						continue
					}
					if rc == '[' {
						inClass = true
						i++
						continue
					}
					if rc == ']' {
						inClass = false
						i++
						continue
					}
					if rc == '/' && !inClass {
						i++
						for i < n && isJSIdentPart(src[i]) {
							i++
						}
						break
					}
					i++
				}
				canStartRegex = false
				continue
			}
			canStartRegex = true
			i++
			continue
		}

		// String literals
		if c == '\'' || c == '"' {
			quote := c
			i++
			for i < n {
				sc := src[i]
				if sc == '\\' {
					if i+1 < n {
						if src[i+1] == '\n' {
							line++
						}
						i += 2
					} else {
						i++
					}
					continue
				}
				if sc == '\n' {
					line++
					i++
					break
				}
				if sc == quote {
					i++
					break
				}
				i++
			}
			canStartRegex = false
			continue
		}

		// Template literal
		if c == '`' {
			i = scanTemplateChunk(i + 1)
			continue
		}

		// Braces inside template literal ${...}
		if c == '{' {
			if len(tmplStack) > 0 {
				tmplStack[len(tmplStack)-1].braceDepth++
			}
			canStartRegex = true
			i++
			continue
		}
		if c == '}' {
			if len(tmplStack) > 0 {
				top := &tmplStack[len(tmplStack)-1]
				if top.braceDepth == 0 {
					tmplStack = tmplStack[:len(tmplStack)-1]
					i = scanTemplateChunk(i + 1)
					continue
				}
				top.braceDepth--
			}
			canStartRegex = true
			i++
			continue
		}

		// Identifiers / keywords
		if isJSIdentStart(c) {
			start := i
			i++
			for i < n && isJSIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			canStartRegex = regexAllowedAfterKeyword[word]
			continue
		}

		// Numbers
		if c >= '0' && c <= '9' {
			i++
			for i < n && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			canStartRegex = false
			continue
		}

		// Punctuation
		switch c {
		case ')', ']':
			canStartRegex = false
		case '+', '-':
			if i+1 < n && src[i+1] == c {
				// ++ or --: preserve or disallow regex; conservative false
				canStartRegex = false
				i += 2
				continue
			}
			canStartRegex = true
		default:
			canStartRegex = true
		}
		i++
	}

	return markers, order
}

func hasPrefixThenSpace(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) || len(s) <= len(prefix) {
		return false
	}
	return unicode.IsSpace(rune(s[len(prefix)]))
}

func isJSIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '$' || b >= 0x80
}

func isJSIdentPart(b byte) bool {
	return isJSIdentStart(b) || (b >= '0' && b <= '9')
}

var regexAllowedAfterKeyword = map[string]bool{
	"return":     true,
	"throw":      true,
	"case":       true,
	"in":         true,
	"of":         true,
	"typeof":     true,
	"void":       true,
	"delete":     true,
	"new":        true,
	"yield":      true,
	"await":      true,
	"else":       true,
	"do":         true,
	"instanceof": true,
}
