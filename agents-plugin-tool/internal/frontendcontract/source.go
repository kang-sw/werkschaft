package frontendcontract

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dop251/goja/ast"
	gojafile "github.com/dop251/goja/file"
	"github.com/dop251/goja/parser"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/go-sourcemap/sourcemap"
)

// Part is one source fragment in the order in which it is served.
type Part struct {
	File string
	Body string
}

// Unit is either a served classic-script bundle or one standalone source file.
type Unit struct {
	Name  string
	Parts []Part
}

// ImportBinding describes a statically resolvable relative module import.
// File is normalized relative to the importing part and Export is the exported
// name ("default" for a default import).
type ImportBinding struct {
	File   string
	Export string
}

// Parsed is the AST and source information for one Unit. Source is the exact
// parser input after per-part TypeScript stripping or fallback lowering.
type Parsed struct {
	Program *ast.Program
	Source  string
	Unit    Unit
	Imports map[string]ImportBinding

	fileSet *gojafile.FileSet
	base    int
	parts   []mappedPart
}

type mappedPart struct {
	file      string
	start     int
	end       int
	sourceMap *sourcemap.Consumer
}

// Parse strips TypeScript, parses the assembled Unit with goja, and falls back
// to per-part ES2020 CommonJS lowering when goja rejects ESM or newer syntax.
func Parse(unit Unit) (*Parsed, error) {
	prepared, mapped, err := prepare(unit, false)
	if err != nil {
		return nil, err
	}
	program, set, base, parseErr := parseSource(unit.Name, prepared)
	if parseErr != nil {
		fallback, fallbackMapped, fallbackErr := prepare(unit, true)
		if fallbackErr != nil {
			return nil, fmt.Errorf("parse %q: %v; CommonJS fallback: %w", unit.Name, parseErr, fallbackErr)
		}
		program, set, base, parseErr = parseSource(unit.Name, fallback)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %q: %v; CommonJS fallback: %w", unit.Name, parseErr, parseErr)
		}
		prepared, mapped = fallback, fallbackMapped
	}

	return &Parsed{
		Program: program,
		Source:  prepared,
		Unit:    unit,
		Imports: scanImports(unit),
		fileSet: set,
		base:    base,
		parts:   mapped,
	}, nil
}

func parseSource(name, source string) (*ast.Program, *gojafile.FileSet, int, error) {
	set := &gojafile.FileSet{}
	base := set.AddFile(name, source)
	program, err := parser.ParseFile(set, name, source, 0, parser.WithDisableSourceMaps)
	return program, set, base, err
}

// Location maps an AST index to the original fragment's path and 1-based
// source position. Unknown indexes return an empty path and zero coordinates.
func (p *Parsed) Location(idx gojafile.Idx) (path string, line, col int) {
	if p == nil || p.fileSet == nil {
		return "", 0, 0
	}
	offset := int(idx) - p.base
	if offset < 0 || offset > len(p.Source) {
		return "", 0, 0
	}
	part := p.partAt(offset)
	if part == nil {
		return "", 0, 0
	}
	generatedLine, generatedCol := lineColumn(p.Source[part.start:part.end], offset-part.start)
	if part.sourceMap != nil {
		_, _, line, col, ok := part.sourceMap.Source(generatedLine, generatedCol)
		if ok && line > 0 {
			return part.file, line, col
		}
	}
	localLine, localCol := lineColumn(p.Source[part.start:part.end], offset-part.start)
	return part.file, localLine, localCol
}

func (p *Parsed) partAt(offset int) *mappedPart {
	for i := range p.parts {
		part := &p.parts[i]
		if offset >= part.start && offset < part.end {
			return part
		}
	}
	if offset == len(p.Source) && len(p.parts) > 0 {
		return &p.parts[len(p.parts)-1]
	}
	return nil
}

func lineColumn(source string, offset int) (line, col int) {
	line, col = 1, 1
	if offset > len(source) {
		offset = len(source)
	}
	for i := 0; i < offset; i++ {
		if source[i] == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
	}
	return line, col
}

func prepare(unit Unit, commonJS bool) (string, []mappedPart, error) {
	var source bytes.Buffer
	parts := make([]mappedPart, 0, len(unit.Parts))
	for _, part := range unit.Parts {
		body := part.Body
		var consumer *sourcemap.Consumer
		if commonJS || isTypeScript(part.File) {
			loader := api.LoaderJS
			if isTypeScript(part.File) {
				loader = api.LoaderTS
			}
			result := api.Transform(body, api.TransformOptions{
				Loader:         loader,
				Sourcemap:      api.SourceMapExternal,
				SourcesContent: api.SourcesContentInclude,
				Sourcefile:     filepath.ToSlash(part.File),
				Target:         api.ESNext,
				Format:         api.FormatDefault,
				LogLevel:       api.LogLevelSilent,
			})
			if commonJS {
				result = api.Transform(body, api.TransformOptions{
					Loader:         loader,
					Sourcemap:      api.SourceMapExternal,
					SourcesContent: api.SourcesContentInclude,
					Sourcefile:     filepath.ToSlash(part.File),
					Target:         api.ES2020,
					Format:         api.FormatCommonJS,
					LogLevel:       api.LogLevelSilent,
				})
			}
			if len(result.Errors) != 0 {
				return "", nil, transformError(part.File, result.Errors)
			}
			body = stripSourceMapComment(string(result.Code))
			if len(result.Map) != 0 {
				var err error
				consumer, err = sourcemap.Parse(filepath.ToSlash(part.File), result.Map)
				if err != nil {
					return "", nil, fmt.Errorf("source map %q: %w", part.File, err)
				}
			}
		}
		start := source.Len()
		source.WriteString(body)
		parts = append(parts, mappedPart{file: part.File, start: start, end: source.Len(), sourceMap: consumer})
	}
	return source.String(), parts, nil
}

func transformError(file string, messages []api.Message) error {
	formatted := api.FormatMessages(messages, api.FormatMessagesOptions{Kind: api.ErrorMessage, Color: false})
	if len(formatted) == 0 {
		return fmt.Errorf("esbuild transform %q failed", file)
	}
	return fmt.Errorf("esbuild transform %q failed: %s", file, strings.Join(formatted, "; "))
}

func stripSourceMapComment(source string) string {
	var out strings.Builder
	for _, line := range strings.SplitAfter(source, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//# sourceMappingURL=") || strings.HasPrefix(trimmed, "/*# sourceMappingURL=") {
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}

func isTypeScript(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".ts" || ext == ".tsx"
}

// Sources returns supplied served bundles followed by every authored source
// file not already represented by a bundle. The integer is the number of
// authored source files discovered (bundled and standalone alike).
func Sources(root string, bundles []Unit) ([]Unit, int, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, 0, err
	}
	files := make([]string, 0)
	for _, tree := range []string{"frontend/src", "internal/wsdashboard/assets", "internal/wswhiteboard/assets"} {
		dir := filepath.Join(root, filepath.FromSlash(tree))
		if _, err := os.Stat(dir); err != nil {
			return nil, 0, fmt.Errorf("source tree %s: %w", tree, err)
		}
		err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, relErr := filepath.Rel(root, name)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if entry.IsDir() {
				if rel != tree && excludedSourceDir(rel) {
					return fs.SkipDir
				}
				return nil
			}
			if isAuthoredSource(rel) {
				files = append(files, rel)
			}
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
	}
	sort.Strings(files)

	covered := bundleFiles(bundles, files)
	units := append([]Unit(nil), bundles...)
	for _, rel := range files {
		if covered[rel] {
			continue
		}
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, 0, err
		}
		units = append(units, Unit{Name: rel, Parts: []Part{{File: rel, Body: string(body)}}})
	}
	return units, len(files), nil
}

// These directories carry their own third-party licenses/readmes and are not
// authored application sources. generated is repository output, not a source
// exemption: its TS/JS sources are still discovered from the authored trees.
var excludedSourceDirs = map[string]string{
	"internal/wsdashboard/assets/lucide":      "vendored Lucide icons (LICENSE/README)",
	"internal/wsdashboard/assets/nerdfont":    "vendored Nerd Font assets (LICENSE/README)",
	"internal/wsdashboard/assets/vrm-runtime": "vendored three/three-vrm runtime (LICENSE files/README)",
	"internal/wsdashboard/assets/xterm":       "vendored xterm.js and addon-fit (LICENSE/README)",
	"internal/wsdashboard/assets/generated":   "generated embedded modules, not authored source",
	"internal/wswhiteboard/assets/katex":      "vendored KaTeX runtime (LICENSE/README)",
	"internal/wswhiteboard/assets/mermaid":    "vendored Mermaid runtime (LICENSE/README)",
}

func excludedSourceDir(rel string) bool {
	for dir := range excludedSourceDirs {
		if rel == dir || strings.HasPrefix(rel, dir+"/") {
			return true
		}
	}
	return false
}

func isAuthoredSource(rel string) bool {
	base := path.Base(rel)
	lower := strings.ToLower(base)
	if excludedSourceDir(rel) || strings.HasSuffix(lower, ".d.ts") {
		return false
	}
	if strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.") || strings.Contains(lower, "_test.") {
		return false
	}
	ext := strings.ToLower(path.Ext(lower))
	return ext == ".js" || ext == ".mjs" || ext == ".ts"
}

func bundleFiles(bundles []Unit, files []string) map[string]bool {
	covered := make(map[string]bool)
	byBase := make(map[string][]string)
	for _, rel := range files {
		byBase[path.Base(rel)] = append(byBase[path.Base(rel)], rel)
	}
	for _, bundle := range bundles {
		for _, part := range bundle.Parts {
			name := filepath.ToSlash(filepath.Clean(part.File))
			if name == "." || name == "" {
				continue
			}
			for _, rel := range files {
				if rel == name || strings.HasSuffix(rel, "/"+name) || strings.HasSuffix(name, "/"+rel) {
					covered[rel] = true
				}
			}
			if matches := byBase[path.Base(name)]; len(matches) == 1 {
				covered[matches[0]] = true
			}
		}
	}
	return covered
}

type sourceToken struct {
	kind byte
	text string
}

func scanImports(unit Unit) map[string]ImportBinding {
	imports := make(map[string]ImportBinding)
	for _, part := range unit.Parts {
		tokens := tokenizeSource(part.Body)
		for i := 0; i < len(tokens); i++ {
			if tokens[i].kind != 'w' || tokens[i].text != "import" || i+1 >= len(tokens) {
				continue
			}
			if tokens[i+1].text == "(" || tokens[i+1].text == "." {
				continue
			}
			if tokens[i+1].kind == 's' {
				i++
				continue
			}
			from := -1
			for j := i + 1; j < len(tokens); j++ {
				if tokens[j].text == ";" || (tokens[j].kind == 'w' && tokens[j].text == "import") {
					break
				}
				if tokens[j].kind == 'w' && tokens[j].text == "from" && j+1 < len(tokens) && tokens[j+1].kind == 's' {
					from = j
					break
				}
			}
			if from < 0 {
				continue
			}
			module, err := strconv.Unquote(tokens[from+1].text)
			if err != nil || !strings.HasPrefix(module, ".") {
				i = from + 1
				continue
			}
			resolved := path.Clean(path.Join(path.Dir(filepath.ToSlash(part.File)), module))
			bindImportClause(imports, tokens[i+1:from], resolved)
			i = from + 1
		}
	}
	return imports
}

func bindImportClause(imports map[string]ImportBinding, clause []sourceToken, file string) {
	if len(clause) == 0 || (clause[0].kind == 'w' && clause[0].text == "type") {
		return
	}
	if clause[0].kind == 'w' && clause[0].text != "type" {
		imports[clause[0].text] = ImportBinding{File: file, Export: "default"}
	}
	for i := 0; i < len(clause); i++ {
		switch clause[i].text {
		case "*":
			if i+2 < len(clause) && clause[i+1].text == "as" && clause[i+2].kind == 'w' {
				imports[clause[i+2].text] = ImportBinding{File: file, Export: "*"}
				i += 2
			}
		case "{":
			for i++; i < len(clause) && clause[i].text != "}"; i++ {
				if clause[i].text == "," || clause[i].text == "type" || clause[i].kind != 'w' {
					continue
				}
				original := clause[i].text
				local := original
				if i+2 < len(clause) && clause[i+1].text == "as" && clause[i+2].kind == 'w' {
					local = clause[i+2].text
					i += 2
				}
				imports[local] = ImportBinding{File: file, Export: original}
			}
		}
	}
}

func tokenizeSource(source string) []sourceToken {
	tokens := make([]sourceToken, 0)
	for i := 0; i < len(source); {
		c := source[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' {
			i++
			continue
		}
		if c == '/' && i+1 < len(source) && source[i+1] == '/' {
			i += 2
			for i < len(source) && source[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(source) && source[i+1] == '*' {
			i += 2
			for i+1 < len(source) && !(source[i] == '*' && source[i+1] == '/') {
				i++
			}
			if i+1 < len(source) {
				i += 2
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote := c
			start := i
			i++
			for i < len(source) {
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == quote {
					i++
					break
				}
				i++
			}
			tokens = append(tokens, sourceToken{kind: 's', text: source[start:i]})
			continue
		}
		if c == '`' {
			i++
			for i < len(source) {
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == '`' {
					i++
					break
				}
				i++
			}
			continue
		}
		if isIdentifierByte(c) {
			start := i
			for i < len(source) && isIdentifierByte(source[i]) {
				i++
			}
			tokens = append(tokens, sourceToken{kind: 'w', text: source[start:i]})
			continue
		}
		tokens = append(tokens, sourceToken{kind: 'p', text: source[i : i+1]})
		i++
	}
	return tokens
}

func isIdentifierByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
