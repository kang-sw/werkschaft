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
	"unicode/utf8"

	"github.com/dop251/goja/ast"
	gojafile "github.com/dop251/goja/file"
	"github.com/dop251/goja/token"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/go-sourcemap/sourcemap"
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

// --- Lexical Scope & AST Analysis ---

type jsBinding struct {
	name       string
	declKind   string // "const", "let", "var", "function", "param", "class"
	init       ast.Expression
	assigns    []ast.Expression
	reassigned bool
	funcDecl   bool // true for `function foo() {}` declarations
	moduleSpec string
	importExp  string // non-empty when destructured from a require(moduleSpec)
}

type jsScope struct {
	parent   *jsScope
	bindings map[string]*jsBinding
}

func newJSScope(parent *jsScope) *jsScope {
	return &jsScope{parent: parent, bindings: map[string]*jsBinding{}}
}

func (s *jsScope) declare(name string, b *jsBinding) {
	if name == "" {
		return
	}
	if prev, ok := s.bindings[name]; ok {
		if prev.init == b.init && prev.funcDecl == b.funcDecl {
			return
		}
		// Preserve function declaration flag or prior init if var re-declared
		// without initializer.
		if b.funcDecl {
			prev.funcDecl = true
		}
		if b.init != nil {
			if prev.init != nil && prev.init != b.init {
				prev.assigns = append(prev.assigns, b.init)
				prev.reassigned = true
			} else if prev.init == nil {
				prev.init = b.init
				prev.moduleSpec = b.moduleSpec
				prev.importExp = b.importExp
			}
		}
		return
	}
	s.bindings[name] = b
}

func (s *jsScope) lookup(name string) *jsBinding {
	for cur := s; cur != nil; cur = cur.parent {
		if b, ok := cur.bindings[name]; ok {
			return b
		}
	}
	return nil
}

type jsSiteCtx struct {
	scope  *jsScope
	symbol string
}

type jsTestwaitAnalyzer struct {
	input         JSTestwaitInput
	parsed        *Parsed
	lineShift     int
	rootScope     *jsScope
	sites         map[ast.Node]jsSiteCtx
	calls         []*ast.CallExpression
	setTimeoutMut bool // file assigns a fake function to bare `setTimeout = ...`
	markers       map[int]*jsTestwaitMarker
	markerOrder   []int
	result        *JSTestwaitScan
}

func scanParsedJSTestwait(in JSTestwaitInput, parsed *Parsed, lineShift int, result *JSTestwaitScan) {
	rawBody := in.Body
	if len(parsed.Unit.Parts) > 0 && lineShift == 0 {
		rawBody = parsed.Unit.Parts[0].Body
	}
	var (
		markers     map[int]*jsTestwaitMarker
		markerOrder []int
	)
	if strings.Contains(rawBody, "testwait:") {
		markers, markerOrder = extractJSTestwaitMarkers(rawBody)
	}
	for _, line := range markerOrder {
		m := markers[line]
		if m.reason == "" {
			result.Errors = append(result.Errors, fmt.Sprintf("%s:%d: empty %s reason", in.Path, in.mapLine(line), m.directive))
		}
	}

	rootSym := in.RootSymbol
	if rootSym == "" {
		rootSym = "(top)"
	}

	a := &jsTestwaitAnalyzer{
		input:       in,
		parsed:      parsed,
		lineShift:   lineShift,
		rootScope:   newJSScope(nil),
		sites:       map[ast.Node]jsSiteCtx{},
		markers:     markers,
		markerOrder: markerOrder,
		result:      result,
	}

	a.index(parsed.Program, a.rootScope, rootSym, "")
	for _, call := range a.calls {
		a.inspectCall(call)
	}

	for _, line := range markerOrder {
		m := markers[line]
		if !m.used && m.reason != "" {
			result.Errors = append(result.Errors, fmt.Sprintf("%s:%d: unused %s marker; each marker exempts one adjacent guarded call", in.Path, in.mapLine(line), m.directive))
		}
	}
}

func (a *jsTestwaitAnalyzer) index(n ast.Node, s *jsScope, symbol, hint string) {
	if n == nil {
		return
	}
	if _, seen := a.sites[n]; seen {
		return
	}
	a.sites[n] = jsSiteCtx{scope: s, symbol: symbol}

	switch x := n.(type) {
	case *ast.CallExpression:
		a.calls = append(a.calls, x)
	case *ast.FunctionDeclaration:
		if x.Function != nil && x.Function.Name != nil {
			fnName := x.Function.Name.Name.String()
			s.declare(fnName, &jsBinding{
				name:     fnName,
				declKind: "function",
				init:     x.Function,
				funcDecl: true,
			})
		}
		if x.Function != nil {
			a.index(x.Function, s, symbol, "")
		}
		return
	case *ast.ClassDeclaration:
		if x.Class != nil && x.Class.Name != nil {
			clsName := x.Class.Name.Name.String()
			s.declare(clsName, &jsBinding{
				name:     clsName,
				declKind: "class",
				init:     x.Class,
			})
		}
		if x.Class != nil {
			a.index(x.Class, s, symbol, "")
		}
		return
	case *ast.VariableStatement:
		for _, b := range x.List {
			a.bindDecl(b, s, "var", symbol)
		}
		return
	case *ast.LexicalDeclaration:
		kind := "let"
		if x.Token == token.CONST {
			kind = "const"
		}
		for _, b := range x.List {
			a.bindDecl(b, s, kind, symbol)
		}
		return
	case *ast.AssignExpression:
		if id, ok := x.Left.(*ast.Identifier); ok {
			idName := id.Name.String()
			if b := s.lookup(idName); b != nil {
				b.reassigned = true
				if x.Operator == token.ASSIGN {
					b.assigns = append(b.assigns, x.Right)
				} else {
					b.assigns = append(b.assigns, x)
				}
			} else if idName == "setTimeout" && x.Operator == token.ASSIGN && isFuncOrArrow(x.Right) {
				a.setTimeoutMut = true
			}
		}
		a.index(x.Left, s, symbol, "")
		a.index(x.Right, s, symbol, safeHintName(x.Left))
		return
	case *ast.UnaryExpression:
		if x.Operator == token.INCREMENT || x.Operator == token.DECREMENT {
			if id, ok := x.Operand.(*ast.Identifier); ok {
				if b := s.lookup(id.Name.String()); b != nil {
					b.reassigned = true
					b.assigns = append(b.assigns, x)
				}
			}
		}
	case *ast.BlockStatement:
		child := newJSScope(s)
		// Hoist function declarations inside blocks.
		for _, stmt := range x.List {
			if fd, ok := stmt.(*ast.FunctionDeclaration); ok && fd.Function != nil && fd.Function.Name != nil {
				fnName := fd.Function.Name.Name.String()
				child.declare(fnName, &jsBinding{
					name:     fnName,
					declKind: "function",
					init:     fd.Function,
					funcDecl: true,
				})
			}
		}
		for _, stmt := range x.List {
			a.index(stmt, child, symbol, "")
		}
		return
	case *ast.ForStatement:
		child := newJSScope(s)
		switch init := x.Initializer.(type) {
		case *ast.ForLoopInitializerVarDeclList:
			for _, b := range init.List {
				a.bindDecl(b, s, "var", symbol)
			}
		case *ast.ForLoopInitializerLexicalDecl:
			kind := "let"
			if init.LexicalDeclaration.Token == token.CONST {
				kind = "const"
			}
			for _, b := range init.LexicalDeclaration.List {
				a.bindDecl(b, child, kind, symbol)
			}
		case *ast.ForLoopInitializerExpression:
			a.index(init.Expression, child, symbol, "")
		}
		a.index(x.Test, child, symbol, "")
		a.index(x.Update, child, symbol, "")
		a.index(x.Body, child, symbol, "")
		return
	case *ast.ForInStatement:
		child := newJSScope(s)
		switch into := x.Into.(type) {
		case *ast.ForDeclaration:
			kind := "let"
			if into.IsConst {
				kind = "const"
			}
			a.bindTarget(into.Target, nil, child, kind)
		case *ast.ForIntoVar:
			a.bindDecl(into.Binding, s, "var", symbol)
		case *ast.ForIntoExpression:
			a.index(into.Expression, child, symbol, "")
		}
		a.index(x.Source, child, symbol, "")
		a.index(x.Body, child, symbol, "")
		return
	case *ast.ForOfStatement:
		child := newJSScope(s)
		switch into := x.Into.(type) {
		case *ast.ForDeclaration:
			kind := "let"
			if into.IsConst {
				kind = "const"
			}
			a.bindTarget(into.Target, nil, child, kind)
		case *ast.ForIntoVar:
			a.bindDecl(into.Binding, s, "var", symbol)
		case *ast.ForIntoExpression:
			a.index(into.Expression, child, symbol, "")
		}
		a.index(x.Source, child, symbol, "")
		a.index(x.Body, child, symbol, "")
		return
	case *ast.CatchStatement:
		child := newJSScope(s)
		if x.Parameter != nil {
			a.bindTarget(x.Parameter, nil, child, "param")
		}
		a.index(x.Body, child, symbol, "")
		return
	case *ast.PropertyKeyed:
		a.index(x.Key, s, symbol, "")
		a.index(x.Value, s, symbol, joinSymbol(hint, safeHintName(x.Key)))
		return
	case *ast.ObjectLiteral:
		for _, p := range x.Value {
			a.index(p, s, symbol, hint)
		}
		return
	case *ast.ClassLiteral:
		label := hint
		if x.Name != nil {
			label = x.Name.Name.String()
		}
		owner := joinSymbol(symbol, label)
		if x.SuperClass != nil {
			a.index(x.SuperClass, s, owner, "")
		}
		for _, entry := range x.Body {
			a.index(entry, s, owner, "")
		}
		return
	case *ast.MethodDefinition:
		a.index(x.Key, s, symbol, "")
		a.index(x.Body, s, symbol, safeHintName(x.Key))
		return
	case *ast.FunctionLiteral:
		label := hint
		if x.Name != nil {
			label = x.Name.Name.String()
		}
		if file, _, _ := a.parsed.Location(x.Idx0()); file == "" {
			label = ""
		}
		if label != "" {
			symbol = joinSymbol(symbol, label)
		}
		child := newJSScope(s)
		if x.ParameterList != nil {
			for _, b := range x.ParameterList.List {
				a.bindParam(b, child, symbol)
			}
			if x.ParameterList.Rest != nil {
				a.bindTarget(x.ParameterList.Rest, nil, child, "param")
			}
		}
		a.sites[x] = jsSiteCtx{scope: child, symbol: symbol}
		if x.Body != nil {
			// Hoist inner function declarations in function body scope.
			for _, stmt := range x.Body.List {
				if fd, ok := stmt.(*ast.FunctionDeclaration); ok && fd.Function != nil && fd.Function.Name != nil {
					fnName := fd.Function.Name.Name.String()
					child.declare(fnName, &jsBinding{
						name:     fnName,
						declKind: "function",
						init:     fd.Function,
						funcDecl: true,
					})
				}
			}
			for _, stmt := range x.Body.List {
				a.index(stmt, child, symbol, "")
			}
		}
		return
	case *ast.ArrowFunctionLiteral:
		if file, _, _ := a.parsed.Location(x.Idx0()); file == "" {
			hint = ""
		}
		if hint != "" {
			symbol = joinSymbol(symbol, hint)
		}
		child := newJSScope(s)
		if x.ParameterList != nil {
			for _, b := range x.ParameterList.List {
				a.bindParam(b, child, symbol)
			}
			if x.ParameterList.Rest != nil {
				a.bindTarget(x.ParameterList.Rest, nil, child, "param")
			}
		}
		a.sites[x] = jsSiteCtx{scope: child, symbol: symbol}
		a.index(x.Body, child, symbol, "")
		return
	case *ast.Program:
		// Hoist top-level function declarations first so forward calls resolve.
		for _, stmt := range x.Body {
			if fd, ok := stmt.(*ast.FunctionDeclaration); ok && fd.Function != nil && fd.Function.Name != nil {
				fnName := fd.Function.Name.Name.String()
				s.declare(fnName, &jsBinding{
					name:     fnName,
					declKind: "function",
					init:     fd.Function,
					funcDecl: true,
				})
			}
		}
		for _, stmt := range x.Body {
			a.index(stmt, s, symbol, "")
		}
		return
	}

	for _, c := range children(n) {
		a.index(c, s, symbol, "")
	}
}

func (a *jsTestwaitAnalyzer) bindDecl(b *ast.Binding, s *jsScope, declKind, symbol string) {
	if b == nil {
		return
	}
	a.sites[b] = jsSiteCtx{scope: s, symbol: symbol}
	a.bindTarget(b.Target, b.Initializer, s, declKind)
	a.index(b.Target, s, symbol, "")
	a.index(b.Initializer, s, symbol, safeHintName(b.Target))
}

func (a *jsTestwaitAnalyzer) bindParam(b *ast.Binding, s *jsScope, symbol string) {
	if b == nil {
		return
	}
	a.sites[b] = jsSiteCtx{scope: s, symbol: symbol}
	a.bindTarget(b.Target, b.Initializer, s, "param")
	a.index(b.Target, s, symbol, "")
	a.index(b.Initializer, s, symbol, safeHintName(b.Target))
}

func (a *jsTestwaitAnalyzer) bindTarget(target ast.Expression, init ast.Expression, s *jsScope, declKind string) {
	switch t := target.(type) {
	case *ast.Identifier:
		idName := t.Name.String()
		binding := &jsBinding{
			name:     idName,
			declKind: declKind,
			init:     init,
		}
		if spec := extractRequireSpec(init); spec != "" {
			binding.moduleSpec = spec
		} else if spec, exp := extractRequireMember(init); spec != "" {
			binding.moduleSpec = spec
			binding.importExp = exp
		}
		s.declare(idName, binding)
	case *ast.ObjectPattern:
		reqSpec := extractRequireSpec(init)
		for _, prop := range t.Properties {
			switch p := prop.(type) {
			case *ast.PropertyShort:
				propName := p.Name.Name.String()
				b := &jsBinding{
					name:     propName,
					declKind: declKind,
				}
				if init != nil {
					b.init = &ast.DotExpression{Left: init, Identifier: p.Name}
				}
				if reqSpec != "" {
					b.moduleSpec = reqSpec
					b.importExp = propName
				} else if p.Initializer != nil {
					b.init = p.Initializer
				}
				s.declare(propName, b)
			case *ast.PropertyKeyed:
				keyName := staticKeyName(p.Key, p.Computed)
				if id, ok := p.Value.(*ast.Identifier); ok {
					localName := id.Name.String()
					b := &jsBinding{
						name:     localName,
						declKind: declKind,
					}
					if init != nil && keyName != "" {
						if keyID, ok := p.Key.(*ast.Identifier); ok && !p.Computed {
							b.init = &ast.DotExpression{Left: init, Identifier: *keyID}
						} else {
							b.init = &ast.BracketExpression{Left: init, Member: p.Key}
						}
					}
					if reqSpec != "" && keyName != "" {
						b.moduleSpec = reqSpec
						b.importExp = keyName
					}
					s.declare(localName, b)
				} else if subBinding, ok := p.Value.(*ast.Binding); ok {
					// { prop: local = defaultVal }
					if id, ok := subBinding.Target.(*ast.Identifier); ok {
						localName := id.Name.String()
						b := &jsBinding{
							name:     localName,
							declKind: declKind,
							init:     subBinding.Initializer,
						}
						if reqSpec != "" && keyName != "" {
							b.moduleSpec = reqSpec
							b.importExp = keyName
						}
						s.declare(localName, b)
					}
				}
			}
		}
	case *ast.ArrayPattern:
		for _, elem := range t.Elements {
			if elem != nil {
				a.bindTarget(elem, nil, s, declKind)
			}
		}
		if t.Rest != nil {
			a.bindTarget(t.Rest, nil, s, declKind)
		}
	}
}

func isFuncOrArrow(e ast.Expression) bool {
	switch unwrapExpr(e).(type) {
	case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral:
		return true
	}
	return false
}

func safeHintName(e ast.Expression) string {
	id, ok := e.(*ast.Identifier)
	if !ok {
		return ""
	}
	s := id.Name.String()
	if s == "" || strings.ContainsAny(s, "\t\r\n *?") {
		return ""
	}
	return s
}

func joinSymbol(base, leaf string) string {
	if leaf == "" {
		return base
	}
	if base == "" || base == "(top)" {
		return leaf
	}
	return base + "." + leaf
}

func unwrapExpr(e ast.Expression) ast.Expression {
	for e != nil {
		switch x := e.(type) {
		case *ast.SequenceExpression:
			if len(x.Sequence) > 0 {
				e = x.Sequence[len(x.Sequence)-1]
				continue
			}
		case *ast.OptionalChain:
			e = x.Expression
			continue
		case *ast.Optional:
			e = x.Expression
			continue
		}
		return e
	}
	return nil
}

func staticKeyName(key ast.Expression, computed bool) string {
	if key == nil {
		return ""
	}
	if !computed {
		if id, ok := key.(*ast.Identifier); ok {
			return id.Name.String()
		}
	}
	if lit, ok := key.(*ast.StringLiteral); ok {
		return lit.Value.String()
	}
	if tmpl, ok := key.(*ast.TemplateLiteral); ok && len(tmpl.Expressions) == 0 && len(tmpl.Elements) == 1 {
		return tmpl.Elements[0].Parsed.String()
	}
	return ""
}

func memberPropName(e ast.Expression) (recv ast.Expression, prop string, isMember bool) {
	switch x := unwrapExpr(e).(type) {
	case *ast.DotExpression:
		return x.Left, x.Identifier.Name.String(), true
	case *ast.BracketExpression:
		if p := staticKeyName(x.Member, true); p != "" {
			return x.Left, p, true
		}
	}
	return nil, "", false
}

func extractRequireSpec(e ast.Expression) string {
	call, ok := unwrapExpr(e).(*ast.CallExpression)
	if !ok {
		return ""
	}
	callee := unwrapExpr(call.Callee)
	if id, ok := callee.(*ast.Identifier); ok {
		switch id.Name.String() {
		case "__toESM":
			if len(call.ArgumentList) >= 1 {
				return extractRequireSpec(call.ArgumentList[0])
			}
		case "require":
			if len(call.ArgumentList) == 1 {
				if lit, ok := unwrapExpr(call.ArgumentList[0]).(*ast.StringLiteral); ok {
					return lit.Value.String()
				}
			}
		}
	}
	return ""
}

func extractRequireMember(e ast.Expression) (spec, exp string) {
	recv, prop, ok := memberPropName(e)
	if !ok {
		return "", ""
	}
	if req := extractRequireSpec(recv); req != "" {
		return req, prop
	}
	return "", ""
}

func normalizeNodeModule(spec string) string {
	return strings.TrimPrefix(spec, "node:")
}

// resolveModuleTarget resolves a callee expression to (normalizedModule, exportName)
// when it originates from require("node:...") or esbuild's ESM lowering.
func (a *jsTestwaitAnalyzer) resolveModuleTarget(e ast.Expression, s *jsScope, seen map[*jsBinding]bool) (mod string, exp string) {
	u := unwrapExpr(e)
	if u == nil {
		return "", ""
	}
	if spec := extractRequireSpec(u); spec != "" {
		return normalizeNodeModule(spec), "default"
	}
	if spec, prop := extractRequireMember(u); spec != "" {
		return normalizeNodeModule(spec), prop
	}
	switch x := u.(type) {
	case *ast.Identifier:
		b := s.lookup(x.Name.String())
		if b == nil || seen[b] {
			return "", ""
		}
		seen[b] = true
		if b.moduleSpec != "" {
			if b.importExp != "" {
				return normalizeNodeModule(b.moduleSpec), b.importExp
			}
			return normalizeNodeModule(b.moduleSpec), "default"
		}
		if b.init != nil && !b.reassigned {
			return a.resolveModuleTarget(b.init, s, seen)
		}
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, ok := memberPropName(x)
		if !ok {
			return "", ""
		}
		if rMod, rExp := a.resolveModuleTarget(recv, s, seen); rMod != "" {
			if rExp == "default" {
				return rMod, prop
			}
			return rMod, rExp + "." + prop
		}
	}
	return "", ""
}

// --- Sanctioned Timeout Expressions ---

var sanctionedTimeoutHelpers = map[string]bool{
	"waitBudgetMs":   true,
	"suiteBudgetMs":  true,
	"shortTimeoutMs": true,
}

func (a *jsTestwaitAnalyzer) isSanctionedHelperCall(e ast.Expression, s *jsScope, shortOnly bool) bool {
	call, ok := unwrapExpr(e).(*ast.CallExpression)
	if !ok {
		return false
	}
	return a.isSanctionedHelperCallee(call.Callee, s, shortOnly, map[*jsBinding]bool{})
}

func (a *jsTestwaitAnalyzer) isSanctionedHelperCallee(callee ast.Expression, s *jsScope, shortOnly bool, seen map[*jsBinding]bool) bool {
	u := unwrapExpr(callee)
	var fnName string
	switch x := u.(type) {
	case *ast.Identifier:
		fnName = x.Name.String()
		if shortOnly {
			if fnName == "shortTimeoutMs" {
				return true
			}
		} else if sanctionedTimeoutHelpers[fnName] {
			return true
		}
		if b := s.lookup(fnName); b != nil && !seen[b] && !b.reassigned {
			seen[b] = true
			if shortOnly {
				if b.importExp == "shortTimeoutMs" {
					return true
				}
			} else if sanctionedTimeoutHelpers[b.importExp] {
				return true
			}
			if b.init != nil {
				return a.isSanctionedHelperCallee(b.init, s, shortOnly, seen)
			}
		}
		return false
	case *ast.DotExpression, *ast.BracketExpression:
		_, fnName, _ = memberPropName(x)
		if shortOnly {
			return fnName == "shortTimeoutMs"
		}
		return sanctionedTimeoutHelpers[fnName]
	}
	return false
}

func (a *jsTestwaitAnalyzer) isSanctionedTimeoutExpr(e ast.Expression, s *jsScope, shortOnly bool, seen map[*jsBinding]bool) bool {
	u := unwrapExpr(e)
	if u == nil {
		return false
	}
	if a.isSanctionedHelperCall(u, s, shortOnly) {
		return true
	}
	if id, ok := u.(*ast.Identifier); ok {
		b := s.lookup(id.Name.String())
		if b == nil || seen[b] || b.init == nil || b.declKind == "param" {
			return false
		}
		seen[b] = true
		if !a.isSanctionedTimeoutExpr(b.init, s, shortOnly, seen) {
			return false
		}
		for _, assign := range b.assigns {
			if !a.isSanctionedTimeoutExpr(assign, s, shortOnly, seen) {
				return false
			}
		}
		return true
	}
	return false
}

func isUndefinedExpr(e ast.Expression, s *jsScope) bool {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		return x.Name.String() == "undefined" && s.lookup("undefined") == nil
	case *ast.UnaryExpression:
		return x.Operator == token.VOID
	}
	return false
}

func (a *jsTestwaitAnalyzer) isAllowedTimeoutOption(e ast.Expression, s *jsScope) bool {
	return isUndefinedExpr(e, s) || a.isSanctionedTimeoutExpr(e, s, false, map[*jsBinding]bool{})
}

func isZeroNumberLiteral(e ast.Expression) bool {
	num, ok := unwrapExpr(e).(*ast.NumberLiteral)
	if !ok {
		return false
	}
	switch v := num.Value.(type) {
	case int64:
		return v == 0
	case float64:
		return v == 0
	}
	return num.Literal == "0"
}

func isNamedConstantExpr(e ast.Expression) bool {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		n := x.Name.String()
		return n != "" && n != "undefined" && n != "NaN" && n != "Infinity"
	case *ast.DotExpression:
		return isNamedConstantExpr(x.Left)
	case *ast.BracketExpression:
		return staticKeyName(x.Member, true) != "" && isNamedConstantExpr(x.Left)
	}
	return false
}

// --- Options Object Inspection ---

type timeoutPropHit struct {
	propNode ast.Node
	valExpr  ast.Expression
}

func (a *jsTestwaitAnalyzer) resolveObjectLiteral(e ast.Expression, s *jsScope, seen map[*jsBinding]bool) *ast.ObjectLiteral {
	u := unwrapExpr(e)
	if obj, ok := u.(*ast.ObjectLiteral); ok {
		return obj
	}
	if id, ok := u.(*ast.Identifier); ok {
		b := s.lookup(id.Name.String())
		if b == nil || seen[b] || b.init == nil || b.reassigned || b.declKind == "param" {
			return nil
		}
		seen[b] = true
		return a.resolveObjectLiteral(b.init, s, seen)
	}
	return nil
}

func (a *jsTestwaitAnalyzer) findTimeoutProperty(e ast.Expression, s *jsScope, seen map[*ast.ObjectLiteral]bool) (timeoutPropHit, bool) {
	obj := a.resolveObjectLiteral(e, s, map[*jsBinding]bool{})
	if obj == nil || seen[obj] {
		return timeoutPropHit{}, false
	}
	seen[obj] = true

	var hit timeoutPropHit
	found := false
	for _, prop := range obj.Value {
		switch p := prop.(type) {
		case *ast.PropertyKeyed:
			if staticKeyName(p.Key, p.Computed) == "timeout" {
				hit = timeoutPropHit{propNode: p, valExpr: p.Value}
				found = true
			}
		case *ast.PropertyShort:
			if p.Name.Name.String() == "timeout" {
				hit = timeoutPropHit{propNode: p, valExpr: &p.Name}
				found = true
			}
		case *ast.SpreadElement:
			if subHit, ok := a.findTimeoutProperty(p.Expression, s, seen); ok {
				hit = subHit
				found = true
			}
		}
	}
	return hit, found
}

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

// parseJSTestwaitFallback handles valid modern JS/TS test syntax that goja
// rejects even after source.go's ES2020 CommonJS fallback: async generators,
// for-await-of loops, anonymous class expressions, and ESM top-level await.
// It lowers through esbuild with full external sourcemaps so reported line
// numbers and pre-esbuild comment markers match the original source exactly.
func parseJSTestwaitFallback(in JSTestwaitInput) (*Parsed, int, error) {
	file := in.unitFile()
	loader := api.LoaderJS
	if isTypeScript(file) {
		loader = api.LoaderTS
	}
	tryTransform := func(src string) (*Parsed, error) {
		res := api.Transform(src, api.TransformOptions{
			Loader:         loader,
			Sourcemap:      api.SourceMapExternal,
			SourcesContent: api.SourcesContentInclude,
			Sourcefile:     filepath.ToSlash(file),
			Target:         api.ES2017,
			Supported: map[string]bool{
				"async-generator": false,
				"for-await":       false,
				"dynamic-import":  false,
			},
			Format:   api.FormatCommonJS,
			LogLevel: api.LogLevelSilent,
		})
		if len(res.Errors) != 0 {
			return nil, transformError(file, res.Errors)
		}
		code := stripSourceMapComment(string(res.Code))
		var consumer *sourcemap.Consumer
		if len(res.Map) != 0 {
			var err error
			consumer, err = sourcemap.Parse(filepath.ToSlash(file), res.Map)
			if err != nil {
				return nil, err
			}
		}
		var (
			program *ast.Program
			set     *gojafile.FileSet
			base    int
			err     error
		)
		for attempt := 0; attempt < 64; attempt++ {
			program, set, base, err = parseSource(in.unitName(), code)
			if err == nil {
				break
			}
			nextCode, wrapped := wrapGojaUnexpectedClassExpr(code, err.Error())
			if !wrapped {
				break
			}
			code = nextCode
		}
		if err != nil {
			return nil, err
		}
		return &Parsed{
			Program:           program,
			Source:            code,
			Unit:              Unit{Name: in.unitName(), Parts: []Part{{File: file, Body: src}}},
			fileSet:           set,
			base:              base,
			mappingSource:     src,
			sourceMap:         consumer,
			parts:             []mappedPart{{file: file, start: 0, end: len(src), lineStarts: indexLines(src)}},
			sourceLineStarts:  indexLines(code),
			mappingLineStarts: indexLines(src),
		}, nil
	}

	parsed, err := tryTransform(in.Body)
	if err == nil {
		return parsed, 0, nil
	}
	if !strings.Contains(err.Error(), "Top-level await") {
		return nil, 0, err
	}
	wrapped, shift := wrapTopLevelAwait(in.Body)
	parsed, err = tryTransform(wrapped)
	if err != nil {
		return nil, 0, err
	}
	return parsed, shift, nil
}

// wrapTopLevelAwait hoists static top-level import declarations onto a single
// header line followed by `(async () => {\n`, preserving every newline in the
// original body so every original line L sits at line L+1 in the wrapped output.
func wrapTopLevelAwait(src string) (string, int) {
	body := []byte(src)
	var hoisted []string
	n := len(src)
	braceDepth, parenDepth, bracketDepth := 0, 0, 0
	stmtStart := true

	skipString := func(i int) int {
		q := src[i]
		i++
		for i < n {
			if src[i] == '\\' {
				i += 2
				continue
			}
			if src[i] == q {
				return i + 1
			}
			i++
		}
		return i
	}

	i := 0
	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '\n' {
			if braceDepth == 0 && parenDepth == 0 && bracketDepth == 0 {
				stmtStart = true
			}
			i++
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i < n {
				if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			i = skipString(i)
			stmtStart = false
			continue
		}
		if braceDepth == 0 && parenDepth == 0 && bracketDepth == 0 && stmtStart && strings.HasPrefix(src[i:], "import") {
			after := i + len("import")
			if after < n && !isJSIdentPart(src[after]) && src[after] != '(' && src[after] != '.' {
				// Scan to end of static import statement (module specifier string + optional semicolon).
				j := after
				sawString := false
				for j < n {
					ch := src[j]
					if ch == '\'' || ch == '"' {
						j = skipString(j)
						sawString = true
						// Skip optional whitespace and trailing semicolon.
						for j < n && (src[j] == ' ' || src[j] == '\t') {
							j++
						}
						if j < n && src[j] == ';' {
							j++
						}
						break
					}
					if ch == '/' && j+1 < n && src[j+1] == '/' {
						for j < n && src[j] != '\n' {
							j++
						}
						continue
					}
					if ch == '/' && j+1 < n && src[j+1] == '*' {
						j += 2
						for j < n {
							if src[j] == '*' && j+1 < n && src[j+1] == '/' {
								j += 2
								break
							}
							j++
						}
						continue
					}
					if ch == ';' {
						j++
						break
					}
					j++
				}
				if sawString {
					flat := strings.ReplaceAll(strings.ReplaceAll(src[i:j], "\r", " "), "\n", " ")
					flat = strings.TrimSpace(flat)
					if !strings.HasSuffix(flat, ";") {
						flat += ";"
					}
					hoisted = append(hoisted, flat)
					for k := i; k < j; k++ {
						if body[k] != '\n' {
							body[k] = ' '
						}
					}
					i = j
					stmtStart = true
					continue
				}
			}
		}

		switch c {
		case '{':
			braceDepth++
			stmtStart = false
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			stmtStart = braceDepth == 0 && parenDepth == 0 && bracketDepth == 0
		case '(':
			parenDepth++
			stmtStart = false
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			stmtStart = false
		case '[':
			bracketDepth++
			stmtStart = false
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			stmtStart = false
		case ';':
			stmtStart = braceDepth == 0 && parenDepth == 0 && bracketDepth == 0
		default:
			if isJSIdentStart(c) {
				for i < n && isJSIdentPart(src[i]) {
					i++
				}
				stmtStart = false
				continue
			}
			stmtStart = false
		}
		i++
	}

	header := strings.Join(hoisted, " ") + " (async () => {\n"
	return header + string(body) + "\n})();\n", 1
}

// wrapGojaUnexpectedClassExpr works around a goja parser bug where
// parseClass() enforces !scope.allowLet even for class expressions (e.g.
// `if (cond) x = class { ... }` or `for (...) a[k] = class extends B { ... }`).
// Wrapping only the rejected class expression in an arrow IIFE opens a fresh
// block scope (allowLet = true) without adding any newlines, preserving every
// line number in esbuild's external sourcemap.
func wrapGojaUnexpectedClassExpr(code, errMsg string) (string, bool) {
	const suffix = " Unexpected token class"
	idx := strings.Index(errMsg, suffix)
	if idx < 0 {
		return "", false
	}
	lineIdx := strings.LastIndex(errMsg[:idx], "Line ")
	if lineIdx < 0 {
		return "", false
	}
	loc := errMsg[lineIdx+len("Line ") : idx]
	colon := strings.IndexByte(loc, ':')
	if colon < 0 {
		return "", false
	}
	lineNum, err1 := strconv.Atoi(loc[:colon])
	colNum, err2 := strconv.Atoi(loc[colon+1:])
	if err1 != nil || err2 != nil || lineNum < 1 || colNum < 1 {
		return "", false
	}

	starts := indexLines(code)
	if lineNum > len(starts) {
		return "", false
	}
	lineStart := starts[lineNum-1]
	lineEnd := len(code)
	if lineNum < len(starts) {
		lineEnd = starts[lineNum]
	}

	// Resolve 1-based column (rune offset first, byte offset fallback).
	pos := lineStart
	for r := 1; r < colNum && pos < lineEnd; r++ {
		_, size := utf8.DecodeRuneInString(code[pos:lineEnd])
		pos += size
	}
	if !isClassKeywordAt(code, pos) {
		bytePos := lineStart + colNum - 1
		if bytePos >= lineStart && bytePos < lineEnd && isClassKeywordAt(code, bytePos) {
			pos = bytePos
		} else {
			return "", false
		}
	}

	endPos, headerHasAwait, ok := findClassLiteralEnd(code, pos)
	if !ok {
		return "", false
	}
	prefix := "(()=>{return "
	if headerHasAwait {
		prefix = "(async()=>{return "
	}
	return code[:pos] + prefix + code[pos:endPos] + "})()" + code[endPos:], true
}

func isClassKeywordAt(s string, pos int) bool {
	if pos < 0 || pos+5 > len(s) || s[pos:pos+5] != "class" {
		return false
	}
	if pos > 0 && isJSIdentPart(s[pos-1]) {
		return false
	}
	if pos+5 < len(s) && isJSIdentPart(s[pos+5]) {
		return false
	}
	return true
}

func findClassLiteralEnd(src string, classStart int) (int, bool, bool) {
	n := len(src)
	i := classStart + len("class")
	inBody := false
	headerHasAwait := false
	parenDepth := 0
	bracketDepth := 0
	braceDepth := 0
	canStartRegex := true
	prevWasDot := false
	var tmplStack []int

	scanTemplateChunk := func(pos int) int {
		for pos < n {
			c := src[pos]
			if c == '\\' {
				if pos+1 < n {
					pos += 2
				} else {
					pos++
				}
				continue
			}
			if c == '`' {
				canStartRegex = false
				prevWasDot = false
				return pos + 1
			}
			if c == '$' && pos+1 < n && src[pos+1] == '{' {
				tmplStack = append(tmplStack, 0)
				canStartRegex = true
				prevWasDot = false
				return pos + 2
			}
			pos++
		}
		return pos
	}

	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if c == '/' {
			if i+1 < n && src[i+1] == '/' {
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < n && src[i+1] == '*' {
				i += 2
				for i < n {
					if src[i] == '*' && i+1 < n && src[i+1] == '/' {
						i += 2
						break
					}
					i++
				}
				continue
			}
			if canStartRegex {
				i++
				inClass := false
				for i < n {
					rc := src[i]
					if rc == '\n' {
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
					} else if rc == ']' {
						inClass = false
					} else if rc == '/' && !inClass {
						i++
						for i < n && isJSIdentPart(src[i]) {
							i++
						}
						break
					}
					i++
				}
				canStartRegex = false
				prevWasDot = false
				continue
			}
			canStartRegex = true
			prevWasDot = false
			i++
			continue
		}
		if c == '\'' || c == '"' {
			q := c
			i++
			for i < n {
				sc := src[i]
				if sc == '\\' {
					if i+1 < n {
						i += 2
					} else {
						i++
					}
					continue
				}
				if sc == q || sc == '\n' {
					i++
					break
				}
				i++
			}
			canStartRegex = false
			prevWasDot = false
			continue
		}
		if c == '`' {
			i = scanTemplateChunk(i + 1)
			continue
		}
		if c == '{' {
			if len(tmplStack) > 0 {
				tmplStack[len(tmplStack)-1]++
			} else if !inBody && parenDepth == 0 && bracketDepth == 0 {
				inBody = true
				braceDepth = 1
			} else if inBody {
				braceDepth++
			}
			canStartRegex = true
			prevWasDot = false
			i++
			continue
		}
		if c == '}' {
			if len(tmplStack) > 0 {
				top := &tmplStack[len(tmplStack)-1]
				if *top == 0 {
					tmplStack = tmplStack[:len(tmplStack)-1]
					i = scanTemplateChunk(i + 1)
					continue
				}
				*top--
			} else if inBody {
				braceDepth--
				if braceDepth == 0 {
					return i + 1, headerHasAwait, true
				}
			}
			canStartRegex = true
			prevWasDot = false
			i++
			continue
		}
		if len(tmplStack) == 0 && !inBody {
			switch c {
			case '(':
				parenDepth++
			case ')':
				if parenDepth > 0 {
					parenDepth--
				}
			case '[':
				bracketDepth++
			case ']':
				if bracketDepth > 0 {
					bracketDepth--
				}
			}
		}
		if isJSIdentStart(c) {
			start := i
			i++
			for i < n && isJSIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			if !inBody && !prevWasDot && word == "await" {
				headerHasAwait = true
			}
			canStartRegex = regexAllowedAfterKeyword[word]
			prevWasDot = false
			continue
		}
		if c >= '0' && c <= '9' {
			i++
			for i < n && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			canStartRegex = false
			prevWasDot = false
			continue
		}
		prevWasDot = c == '.'
		switch c {
		case ')', ']':
			canStartRegex = false
		default:
			canStartRegex = true
		}
		i++
	}
	return 0, false, false
}
