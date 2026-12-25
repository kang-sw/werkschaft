// Command grammarpack builds the external Core98 grammar pack from the pinned
// gotreesitter module. Its outputs are deterministic for one module version:
// the per-blob SHA-256 lines come from the module bytes, and the archive uses
// sorted ustar entries with zeroed metadata and a pinned gzip encoder, so the
// pack digest does not depend on the local Go toolchain.
//
// Usage (from agents-plugin-tool):
//
//	go run ./scripts/grammarpack -embed internal/wscodeindex -runtime third_party/gotreesitter-runtime
//	go run ./scripts/grammarpack -out DIR [-extract DIR]
//
// -embed refreshes the committed SHA256SUMS, THIRD_PARTY_NOTICES,
// grammar_names_gen.go, and grammar_scanners_gen.go. -runtime refreshes the
// local runtime module the code index links instead of the upstream
// grammars/runtime package (see runtime.go and its PROVENANCE). -out writes
// the release asset with its SHA256SUMS and THIRD_PARTY_NOTICES. The asset
// holds the selected .bin blobs and the attributionFiles, all flat regular
// entries. -extract writes only the verified blobs, for use as
// code_index.grammar_local_dir. The tool never downloads or uploads anything;
// it reads the module from the local module cache.
//
// The selection is data driven: the module's upstream core100 language list
// minus excludedGrammars, with no backfill. Every selected grammar must carry a
// positive permissive license in the module's licenses/grammars.json audit, and
// every generated scanner registration must reach only permissive runtime
// sources; any other outcome fails the build. The runtime module holds only
// the selected grammars' runtime files, each of them MIT code.
package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"
)

const modulePath = "github.com/odvcencio/gotreesitter"

var grammarNamePattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// excludedGrammars lists upstream core100 grammars left out of every output:
// the archive, SHA256SUMS, THIRD_PARTY_NOTICES, -extract, the detection maps,
// and the scanner registrations. Both are GPL-3.0 upstream (Owner decisions
// (7522)=a and (7523)=a). Excluding a grammar is an Owner decision: it changes
// the pack name, the committed SHA256SUMS, and the pack digest, so the release
// asset must be rebuilt and republished under the new digest.
var excludedGrammars = []string{"caddy", "disassembly"}

// upstreamSetCount is the length of the module's core100LanguageNames.
const upstreamSetCount = 100

// attributionFiles are the archive's entries beside the blobs, in archive
// order: the module license verbatim, the pack's THIRD_PARTY_NOTICES, and a
// short README. The code index loader accepts exactly these names.
var attributionFiles = []string{"LICENSE", "README", "THIRD_PARTY_NOTICES"}

type pack struct {
	version     string
	name        string   // release archive file name
	names       []string // sorted selected grammar names
	blobs       map[string][]byte
	licenses    []licenseEntry    // one per selected name, sorted by name
	copyleft    []licenseEntry    // copyleft audit entries, never selected
	scanners    []scannerReg      // selected grammars with runtime scanner support
	attribution map[string][]byte // attributionFiles contents
	archive     []byte
	sums        []byte
	notices     []byte
	gen         []byte // grammar_names_gen.go
	scanGen     []byte // grammar_scanners_gen.go
	runtime     *runtimeModule
}

func main() {
	moduleDir := flag.String("module-dir", "", "pinned gotreesitter module directory (default: go list -m)")
	outDir := flag.String("out", "", "write the release archive, SHA256SUMS, and THIRD_PARTY_NOTICES here")
	embedDir := flag.String("embed", "", "write SHA256SUMS, THIRD_PARTY_NOTICES, and the generated Go files here")
	extractDir := flag.String("extract", "", "write the selected .bin blobs here")
	runtimeDir := flag.String("runtime", "", "write the local grammar runtime module here ("+runtimeModuleDir+")")
	flag.Parse()
	if *outDir == "" && *embedDir == "" && *extractDir == "" && *runtimeDir == "" {
		fmt.Fprintln(os.Stderr, "grammarpack: pass at least one of -out, -embed, -extract, -runtime")
		os.Exit(2)
	}
	if err := run(*moduleDir, outputs{out: *outDir, embed: *embedDir, extract: *extractDir, runtime: *runtimeDir}, excludedGrammars); err != nil {
		fmt.Fprintln(os.Stderr, "grammarpack:", err)
		os.Exit(1)
	}
}

// outputs names the directories one run writes; an empty name skips it.
type outputs struct {
	out, embed, extract, runtime string
}

func run(moduleDir string, o outputs, exclude []string) error {
	dir, version, err := locateModule(moduleDir)
	if err != nil {
		return err
	}
	p, err := buildPack(dir, version, exclude)
	if err != nil {
		return err
	}
	outDir, embedDir, extractDir := o.out, o.embed, o.extract
	if o.runtime != "" {
		if err := writeRuntimeModule(o.runtime, p.runtime); err != nil {
			return err
		}
	}
	if outDir != "" {
		if err := writeFiles(outDir, map[string][]byte{p.name: p.archive, "SHA256SUMS": p.sums, "THIRD_PARTY_NOTICES": p.notices}); err != nil {
			return err
		}
	}
	if embedDir != "" {
		if err := writeFiles(embedDir, map[string][]byte{
			"SHA256SUMS":              p.sums,
			"THIRD_PARTY_NOTICES":     p.notices,
			"grammar_names_gen.go":    p.gen,
			"grammar_scanners_gen.go": p.scanGen,
		}); err != nil {
			return err
		}
	}
	if extractDir != "" {
		files := make(map[string][]byte, len(p.names))
		for _, name := range p.names {
			files[name+".bin"] = p.blobs[name]
		}
		if err := writeFiles(extractDir, files); err != nil {
			return err
		}
	}
	return nil
}

// packSetName names the selection by its size, so a changed selection can
// never reuse a published asset name.
func packSetName(count int) string { return fmt.Sprintf("core%d", count) }

func archiveName(version string, count int) string {
	return "gotreesitter-" + packSetName(count) + "-" + version + ".tar.gz"
}

// locateModule resolves the module directory and version. An explicit
// directory must still carry the version suffix the module cache assigns.
func locateModule(explicit string) (string, string, error) {
	if explicit == "" {
		out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}\t{{.Version}}", modulePath).Output()
		if err != nil {
			return "", "", fmt.Errorf("go list -m %s: %w", modulePath, err)
		}
		dir, version, ok := strings.Cut(strings.TrimSpace(string(out)), "\t")
		if !ok || dir == "" || version == "" {
			return "", "", fmt.Errorf("go list -m %s: module is not in the local module cache", modulePath)
		}
		return dir, version, nil
	}
	_, version, ok := strings.Cut(filepath.Base(explicit), "@")
	if !ok || !strings.HasPrefix(version, "v") {
		return "", "", fmt.Errorf("module dir %s lacks an @version suffix", explicit)
	}
	return explicit, version, nil
}

// buildPack validates the module's upstream list, removes exclude, audits the
// licenses and scanner sources of what remains, and builds every output from
// the remaining names only.
func buildPack(moduleDir, version string, exclude []string) (*pack, error) {
	grammarsDir := filepath.Join(moduleDir, "grammars")
	names, err := upstreamNames(grammarsDir)
	if err != nil {
		return nil, err
	}
	selected, err := selectGrammars(names, exclude)
	if err != nil {
		return nil, err
	}
	core := make(map[string]bool, len(selected))
	for _, name := range selected {
		core[name] = true
	}
	p := &pack{version: version, name: archiveName(version, len(selected)), names: selected, blobs: make(map[string][]byte, len(selected))}
	if p.licenses, p.copyleft, err = auditLicenses(moduleDir, selected); err != nil {
		return nil, err
	}
	if p.scanners, err = scannerRegistrations(filepath.Join(grammarsDir, "runtime"), selected); err != nil {
		return nil, err
	}
	for _, name := range selected {
		data, err := os.ReadFile(filepath.Join(grammarsDir, "grammar_blobs", name+".bin"))
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("grammar blob %s.bin is empty", name)
		}
		p.blobs[name] = data
	}
	if p.notices, err = writeNotices(moduleDir, p, exclude); err != nil {
		return nil, err
	}
	if p.runtime, err = buildRuntimeModule(moduleDir, p); err != nil {
		return nil, err
	}
	moduleLicense, err := os.ReadFile(filepath.Join(moduleDir, "LICENSE"))
	if err != nil {
		return nil, err
	}
	p.attribution = map[string][]byte{
		"LICENSE":             moduleLicense,
		"README":              writeReadme(p, p.copyleft),
		"THIRD_PARTY_NOTICES": p.notices,
	}
	if p.archive, err = writeArchive(p); err != nil {
		return nil, err
	}
	p.sums = writeSums(p)
	if p.gen, err = writeNames(grammarsDir, p, core); err != nil {
		return nil, err
	}
	if p.scanGen, err = writeScanners(p); err != nil {
		return nil, err
	}
	return p, nil
}

// upstreamNames reads and validates the module's upstream core100 list.
func upstreamNames(grammarsDir string) ([]string, error) {
	names, err := stringSliceVar(filepath.Join(grammarsDir, "core100_languages.go"), "core100LanguageNames")
	if err != nil {
		return nil, err
	}
	if len(names) != upstreamSetCount {
		return nil, fmt.Errorf("core100LanguageNames has %d entries, want %d", len(names), upstreamSetCount)
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if !grammarNamePattern.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("invalid or duplicate upstream grammar name %q", name)
		}
		seen[name] = true
	}
	return names, nil
}

// selectGrammars returns the sorted names minus exclude. Every excluded name
// must be an upstream name, listed once, and at least one grammar must remain.
func selectGrammars(names, exclude []string) ([]string, error) {
	drop := make(map[string]bool, len(exclude))
	for _, name := range exclude {
		if drop[name] {
			return nil, fmt.Errorf("grammar %q is excluded twice", name)
		}
		drop[name] = true
	}
	selected := make([]string, 0, len(names))
	for _, name := range names {
		if drop[name] {
			delete(drop, name)
			continue
		}
		selected = append(selected, name)
	}
	if len(drop) != 0 {
		unknown := make([]string, 0, len(drop))
		for name := range drop {
			unknown = append(unknown, name)
		}
		sort.Strings(unknown)
		return nil, fmt.Errorf("excluded grammars are not in the upstream core100 list: %s", strings.Join(unknown, ", "))
	}
	if len(selected) == 0 {
		return nil, errors.New("every upstream grammar is excluded")
	}
	sort.Strings(selected)
	return selected, nil
}

// archiveEntries lists the archive's flat entry names in archive order: the
// attribution files, then the blobs by grammar name. Both runs are sorted and
// upper case sorts first, so the whole list is sorted.
func (p *pack) archiveEntries() []string {
	out := append([]string(nil), attributionFiles...)
	for _, name := range p.names {
		out = append(out, name+".bin")
	}
	return out
}

// entryData returns the bytes of one archive entry.
func (p *pack) entryData(entry string) []byte {
	if name, ok := strings.CutSuffix(entry, ".bin"); ok {
		return p.blobs[name]
	}
	return p.attribution[entry]
}

func writeArchive(p *pack) ([]byte, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	for _, entry := range p.archiveEntries() {
		data := p.entryData(entry)
		if len(data) == 0 {
			return nil, fmt.Errorf("archive entry %s is empty", entry)
		}
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     entry,
			Mode:     0o644,
			Size:     int64(len(data)),
			ModTime:  time.Unix(0, 0),
			Format:   tar.FormatUSTAR,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeSums lists every blob, then every attribution file, then the archive,
// in sha256sum -c format.
func writeSums(p *pack) []byte {
	var b strings.Builder
	line := func(data []byte, name string) {
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	for _, name := range p.names {
		line(p.blobs[name], name+".bin")
	}
	for _, name := range attributionFiles {
		line(p.attribution[name], name)
	}
	line(p.archive, p.name)
	return []byte(b.String())
}

// writeNames derives file detection from the module's registry and linguist
// tables. Registry suffixes keep the module's first-registration-wins order,
// restricted to the selected grammars.
func writeNames(grammarsDir string, p *pack, core map[string]bool) ([]byte, error) {
	exts, err := registryExtensions(filepath.Join(grammarsDir, "registry_builtin_gen.go"), core)
	if err != nil {
		return nil, err
	}
	linguist := filepath.Join(grammarsDir, "linguist_gen.go")
	filenames, err := stringMapVar(linguist, "linguistFilenames", core)
	if err != nil {
		return nil, err
	}
	lingExts, err := stringMapVar(linguist, "linguistExtensions", core)
	if err != nil {
		return nil, err
	}
	set := packSetName(len(p.names))
	var b strings.Builder
	b.WriteString("// Code generated by scripts/grammarpack; DO NOT EDIT.\n\npackage wscodeindex\n\n")
	fmt.Fprintf(&b, "// grammarModuleVersion pins the gotreesitter module whose blobs SHA256SUMS lists.\nconst grammarModuleVersion = %q\n\n", p.version)
	fmt.Fprintf(&b, "// grammarPackName is the release asset holding the %d selected grammar blobs.\nconst grammarPackName = %q\n\n", len(p.names), p.name)
	writeMap(&b, "grammarFilenames maps exact base names to "+set+" grammars.", "grammarFilenames", filenames)
	writeMap(&b, "grammarExtensions maps case-sensitive dot suffixes to "+set+" grammars.", "grammarExtensions", exts)
	writeMap(&b, "grammarLinguistExtensions maps lowercased fallback extensions to "+set+" grammars.", "grammarLinguistExtensions", lingExts)
	return format.Source([]byte(b.String()))
}

func writeMap(b *strings.Builder, doc, name string, m map[string]string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintf(b, "// %s\nvar %s = map[string]string{\n", doc, name)
	for _, k := range keys {
		fmt.Fprintf(b, "\t%q: %q,\n", k, m[k])
	}
	b.WriteString("}\n\n")
}

func parseFile(path string) (*ast.File, error) {
	return parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
}

func findVar(file *ast.File, name string) ast.Expr {
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if id.Name == name && i < len(vs.Values) {
					return vs.Values[i]
				}
			}
		}
	}
	return nil
}

func stringLit(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func stringSliceVar(path, name string) ([]string, error) {
	file, err := parseFile(path)
	if err != nil {
		return nil, err
	}
	lit, ok := findVar(file, name).(*ast.CompositeLit)
	if !ok {
		return nil, fmt.Errorf("%s: %s is not a composite literal", path, name)
	}
	out := make([]string, 0, len(lit.Elts))
	for _, elt := range lit.Elts {
		s, ok := stringLit(elt)
		if !ok {
			return nil, fmt.Errorf("%s: %s has a non-string element", path, name)
		}
		out = append(out, s)
	}
	return out, nil
}

func stringMapVar(path, name string, core map[string]bool) (map[string]string, error) {
	file, err := parseFile(path)
	if err != nil {
		return nil, err
	}
	lit, ok := findVar(file, name).(*ast.CompositeLit)
	if !ok {
		return nil, fmt.Errorf("%s: %s is not a composite literal", path, name)
	}
	out := make(map[string]string)
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return nil, fmt.Errorf("%s: %s has a non key-value element", path, name)
		}
		k, kok := stringLit(kv.Key)
		v, vok := stringLit(kv.Value)
		if !kok || !vok {
			return nil, fmt.Errorf("%s: %s has a non-string entry", path, name)
		}
		if core[v] {
			out[k] = v
		}
	}
	return out, nil
}

// registryExtensions reads Register(LangEntry{Name: ..., Extensions: ...})
// calls in source order.
func registryExtensions(path string, core map[string]bool) (map[string]string, error) {
	file, err := parseFile(path)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	seen := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		if fn, ok := call.Fun.(*ast.Ident); !ok || fn.Name != "Register" {
			return true
		}
		lit, ok := call.Args[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		var name string
		var exts []string
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			switch {
			case key == nil:
			case key.Name == "Name":
				name, _ = stringLit(kv.Value)
			case key.Name == "Extensions":
				if list, ok := kv.Value.(*ast.CompositeLit); ok {
					for _, e := range list.Elts {
						if s, ok := stringLit(e); ok {
							exts = append(exts, s)
						}
					}
				}
			}
		}
		if name == "" {
			return true
		}
		if core[name] {
			seen++
			for _, ext := range exts {
				if _, dup := out[ext]; !dup {
					out[ext] = name
				}
			}
		}
		return false
	})
	if seen == 0 {
		return nil, fmt.Errorf("%s: no selected grammar Register calls found", path)
	}
	return out, nil
}

func writeFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}
