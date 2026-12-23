package frontendcontract

import (
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dop251/goja/ast"
	gojafile "github.com/dop251/goja/file"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/go-sourcemap/sourcemap"
)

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
