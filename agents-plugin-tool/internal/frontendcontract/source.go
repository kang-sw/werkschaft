package frontendcontract

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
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

// Parsed is the AST and source information for one Unit. Source is the exact
// parser input after per-part TypeScript stripping or fallback lowering.
type Parsed struct {
	Program *ast.Program
	Source  string
	Unit    Unit

	fileSet           *gojafile.FileSet
	base              int
	mappingSource     string
	sourceMap         *sourcemap.Consumer
	parts             []mappedPart
	sourceLineStarts  []int
	mappingLineStarts []int
}

type mappedPart struct {
	file       string
	start      int
	end        int
	sourceMap  *sourcemap.Consumer
	lineStarts []int
}

// Parse strips TypeScript, parses the assembled Unit with goja, and falls back
// to whole-unit ES2020 CommonJS lowering when goja rejects ESM or newer syntax.
func Parse(unit Unit) (*Parsed, error) {
	prepared, mapped, err := prepare(unit)
	if err != nil {
		return nil, err
	}
	parsedSource := prepared
	var fallbackMap *sourcemap.Consumer
	program, set, base, parseErr := parseSource(unit.Name, prepared)
	if parseErr != nil {
		fallback, sourceMap, fallbackErr := lowerPrepared(unit.Name, prepared)
		if fallbackErr != nil {
			return nil, fmt.Errorf("parse %q: %v; CommonJS fallback: %w", unit.Name, parseErr, fallbackErr)
		}
		program, set, base, parseErr = parseSource(unit.Name, fallback)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %q: %v; CommonJS fallback: %w", unit.Name, parseErr, parseErr)
		}
		parsedSource, fallbackMap = fallback, sourceMap
	}

	return &Parsed{
		Program: program,
		Source:  parsedSource,
		Unit:    unit,
		fileSet: set, base: base,
		mappingSource:     prepared,
		sourceMap:         fallbackMap,
		parts:             mapped,
		sourceLineStarts:  indexLines(parsedSource),
		mappingLineStarts: indexLines(prepared),
	}, nil
}

func parseSource(name, source string) (*ast.Program, *gojafile.FileSet, int, error) {
	set := &gojafile.FileSet{}
	program, err := parser.ParseFile(set, name, source, 0, parser.WithDisableSourceMaps)
	base := 1
	if program != nil && program.File != nil {
		base = program.File.Base()
	}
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
	if p.sourceMap != nil {
		generatedLine, generatedCol := indexedLineColumn(p.sourceLineStarts, offset)
		lookupCol := generatedCol - 1
		if lookupCol < 0 {
			lookupCol = 0
		}
		_, _, mappedLine, mappedCol, ok := p.sourceMap.Source(generatedLine, lookupCol)
		if !ok {
			return "", 0, 0
		}
		preparedOffset := -1
		if mappedLine > 0 && mappedLine <= len(p.mappingLineStarts) {
			preparedOffset = p.mappingLineStarts[mappedLine-1] + mappedCol
		}
		if preparedOffset < 0 {
			return "", 0, 0
		}
		return p.locationInPrepared(preparedOffset)
	}
	return p.locationInPrepared(offset)
}

func (p *Parsed) locationInPrepared(offset int) (path string, line, col int) {
	if offset < 0 || offset > len(p.mappingSource) {
		return "", 0, 0
	}
	part := p.partAt(offset)
	if part == nil {
		return "", 0, 0
	}
	generatedLine, generatedCol := indexedLineColumn(part.lineStarts, offset-part.start)
	if part.sourceMap != nil {
		lookupCol := generatedCol - 1
		if lookupCol < 0 {
			lookupCol = 0
		}
		_, _, line, col, ok := part.sourceMap.Source(generatedLine, lookupCol)
		if ok && line > 0 {
			return part.file, line, col + 1
		}
	}
	localLine, localCol := indexedLineColumn(part.lineStarts, offset-part.start)
	return part.file, localLine, localCol
}

func (p *Parsed) partAt(offset int) *mappedPart {
	for i := range p.parts {
		part := &p.parts[i]
		if offset >= part.start && offset < part.end {
			return part
		}
	}
	if offset == len(p.mappingSource) && len(p.parts) > 0 {
		return &p.parts[len(p.parts)-1]
	}
	return nil
}

func prepare(unit Unit) (string, []mappedPart, error) {
	var source bytes.Buffer
	parts := make([]mappedPart, 0, len(unit.Parts))
	for _, part := range unit.Parts {
		body := part.Body
		var consumer *sourcemap.Consumer
		if isTypeScript(part.File) {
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
			if len(result.Errors) != 0 {
				return "", nil, transformError(part.File, result.Errors)
			}
			body = stripSourceMapComment(string(result.Code))
			if len(body) != 0 && len(result.Map) != 0 {
				var err error
				consumer, err = sourcemap.Parse(filepath.ToSlash(part.File), result.Map)
				if err != nil {
					return "", nil, fmt.Errorf("source map %q: %w", part.File, err)
				}
			}
		}
		start := source.Len()
		source.WriteString(body)
		parts = append(parts, mappedPart{file: part.File, start: start, end: source.Len(), sourceMap: consumer, lineStarts: indexLines(body)})
	}
	return source.String(), parts, nil
}

func lowerPrepared(name, source string) (string, *sourcemap.Consumer, error) {
	result := api.Transform(source, api.TransformOptions{
		Loader:         api.LoaderJS,
		Sourcemap:      api.SourceMapExternal,
		SourcesContent: api.SourcesContentInclude,
		Sourcefile:     filepath.ToSlash(name),
		Target:         api.ES2020,
		Supported:      map[string]bool{"dynamic-import": false},
		Format:         api.FormatCommonJS,
		LogLevel:       api.LogLevelSilent,
	})
	if len(result.Errors) != 0 {
		return "", nil, transformError(name, result.Errors)
	}
	code := stripSourceMapComment(string(result.Code))
	if len(result.Map) == 0 {
		return code, nil, nil
	}
	consumer, err := sourcemap.Parse(filepath.ToSlash(name), result.Map)
	if err != nil {
		return "", nil, fmt.Errorf("source map %q: %w", name, err)
	}
	return code, consumer, nil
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
	if excludedSourceDir(rel) {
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
	for _, bundle := range bundles {
		for _, part := range bundle.Parts {
			name := filepath.ToSlash(filepath.Clean(part.File))
			if name == "." || name == "" {
				continue
			}
			for _, rel := range files {
				if rel == name {
					covered[rel] = true
				}
			}
		}
	}
	return covered
}

func indexLines(source string) []int {
	starts := []int{0}
	for i := 0; i < len(source); i++ {
		if source[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}
func indexedLineColumn(starts []int, offset int) (int, int) {
	line := sort.Search(len(starts), func(i int) bool { return starts[i] > offset })
	if line == 0 {
		return 1, 1
	}
	return line, offset - starts[line-1] + 1
}
