package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The code index links the selected part of the upstream grammars/runtime
// package through a local module instead of the upstream package itself: the
// upstream package compiles every grammar's scanner into a zero-tag build,
// including the GPL-3.0 and MPL-2.0 ports, whose init functions register
// them unconditionally. The local module holds only the files a
// grammar_subset build of the selected grammars compiles, so ws-mcp builds
// it with no -tags at all. Its module path sits below the gotreesitter
// module path, so its package may import gotreesitter's internal packages
// exactly as the upstream package does.
const (
	runtimeModulePath = modulePath + "/grammars/wsruntime"
	// runtimeModuleDir is the committed module, relative to agents-plugin-tool.
	runtimeModuleDir = "third_party/gotreesitter-runtime"
	// runtimeUpstreamDir is the copied package, relative to the module root.
	runtimeUpstreamDir = "grammars/runtime"
	runtimeLexDir      = "lex_exact"
)

// Generated files of the runtime module beside the upstream copies.
const (
	runtimeGoMod      = "go.mod"
	runtimeLicense    = "LICENSE"
	runtimeProvenance = "PROVENANCE"
	runtimeAttributes = ".gitattributes"
)

// Build tags the selection context sets. A runtime constraint may name no
// other tag, which keeps the selection independent of the host platform and
// toolchain.
const (
	subsetTag     = "grammar_subset"
	noCopyleftTag = "gotreesitter_no_copyleft"
)

var (
	subsetGrammarTagPattern = regexp.MustCompile(`^grammar_subset_([a-z0-9_]+)$`)
	lexEmbedPattern         = regexp.MustCompile(`^lex_exact/([a-z0-9_]+)\.lexx$`)
	goDirectivePattern      = regexp.MustCompile(`(?m)^go ([0-9]+\.[0-9]+(?:\.[0-9]+)?)$`)
	runtimeOwnedGoPattern   = regexp.MustCompile(`^[A-Za-z0-9_]+\.go$`)
	runtimeOwnedLexPattern  = regexp.MustCompile(`^lex_exact/[a-z0-9_]+\.lexx$`)
	copyrightLinePattern    = regexp.MustCompile(`(?m)^Copyright .+$`)
)

// runtimeCopy is one module file copied from the upstream runtime package.
type runtimeCopy struct {
	path     string // slash path, the same in both trees
	upstream []byte
	data     []byte
	header   string // the //go:build line wrapped in data; "" for a byte-identical copy
}

// runtimeModule is the generated local module: every file by slash path, and
// the upstream copies among them sorted by path.
type runtimeModule struct {
	files  map[string][]byte
	copies []runtimeCopy
}

// selectionContext is the fixed, host-neutral go/build context for a tag set.
func selectionContext(goos, goarch string, tags []string) build.Context {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.Compiler, ctx.CgoEnabled = goos, goarch, "gc", false
	ctx.BuildTags = tags
	ctx.ToolTags, ctx.ReleaseTags = nil, nil
	ctx.UseAllFiles = false
	ctx.OpenFile, ctx.ReadDir, ctx.IsDir, ctx.HasSubdir, ctx.JoinPath = nil, nil, nil, nil, nil
	return ctx
}

// subsetTags returns the tag set of a grammar_subset build of selected.
func subsetTags(selected []string) []string {
	tags := []string{subsetTag, noCopyleftTag}
	for _, name := range selected {
		tags = append(tags, subsetTag+"_"+name)
	}
	return tags
}

// matchBytes reports whether ctx compiles a file named name holding src.
func matchBytes(ctx build.Context, name string, src []byte) (bool, error) {
	ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
	return ctx.MatchFile(".", name)
}

// buildConstraintLine returns the file's //go:build line, if any, after
// checking that it is the header's only constraint and names only the
// selection's tag families.
func buildConstraintLine(src []byte) (string, error) {
	found := ""
	for _, raw := range strings.SplitAfter(string(src), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "//") {
			break
		}
		switch {
		case constraint.IsPlusBuild(line):
			return "", errors.New("legacy // +build constraint")
		case constraint.IsGoBuild(line):
			if found != "" {
				return "", errors.New("more than one //go:build line")
			}
			if strings.TrimRight(raw, "\n") != line || strings.Contains(line, "*/") {
				return "", errors.New("//go:build line is not plain")
			}
			expr, err := constraint.Parse(line)
			if err != nil {
				return "", err
			}
			if err := checkConstraintTags(expr); err != nil {
				return "", err
			}
			found = line
		}
	}
	return found, nil
}

func checkConstraintTags(expr constraint.Expr) error {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		if e.Tag == subsetTag || e.Tag == noCopyleftTag || subsetGrammarTagPattern.MatchString(e.Tag) {
			return nil
		}
		return fmt.Errorf("constraint names tag %q outside the grammar subset tags", e.Tag)
	case *constraint.NotExpr:
		return checkConstraintTags(e.X)
	case *constraint.AndExpr:
		return errors.Join(checkConstraintTags(e.X), checkConstraintTags(e.Y))
	case *constraint.OrExpr:
		return errors.Join(checkConstraintTags(e.X), checkConstraintTags(e.Y))
	}
	return fmt.Errorf("unexpected constraint node %T", expr)
}

// wrapConstraint keeps a subset-only file's //go:build line verbatim inside a
// block comment on the same line, so a build with no tags compiles the file.
// unwrapConstraint is its exact inverse.
func wrapConstraint(src []byte, line string) []byte {
	return bytes.Replace(src, []byte(line+"\n"), []byte("/* "+line+" */\n"), 1)
}

func unwrapConstraint(src []byte, line string) []byte {
	return bytes.Replace(src, []byte("/* "+line+" */\n"), []byte(line+"\n"), 1)
}

// spdxIDs returns every SPDX-License-Identifier value anywhere in src.
func spdxIDs(src []byte) []string {
	var out []string
	for _, m := range spdxPattern.FindAllSubmatch(src, -1) {
		out = append(out, string(m[1]))
	}
	return out
}

// checkRuntimeLicense requires a runtime Go file to be the module's own MIT
// code: no SPDX identifier, or MIT only.
func checkRuntimeLicense(name string, src []byte) error {
	for _, id := range spdxIDs(src) {
		if id != "MIT" {
			return fmt.Errorf("%s carries SPDX-License-Identifier %s, not the module's MIT license", name, id)
		}
	}
	return nil
}

// buildRuntimeModule derives the local runtime module from the upstream
// runtime package for the pack's selection. It fails closed on anything it
// does not recognize: an unexpected upstream entry, a host-dependent or
// unknown build constraint, cgo, a non-MIT copied file, an unsafe or
// unselected embed, or a scanner registration the subset lacks.
func buildRuntimeModule(moduleDir string, p *pack) (*runtimeModule, error) {
	upstream := filepath.Join(moduleDir, filepath.FromSlash(runtimeUpstreamDir))
	entries, err := os.ReadDir(upstream)
	if err != nil {
		return nil, fmt.Errorf("grammar runtime: %w", err)
	}
	selected := make(map[string]bool, len(p.names))
	for _, name := range p.names {
		selected[name] = true
	}
	tags := subsetTags(p.names)
	contexts := []struct {
		subset, zero build.Context
	}{
		{selectionContext("linux", "amd64", tags), selectionContext("linux", "amd64", nil)},
		{selectionContext("windows", "arm64", tags), selectionContext("windows", "arm64", nil)},
	}
	m := &runtimeModule{files: map[string][]byte{}}
	declared := map[string]bool{}
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir() && (name == runtimeLexDir || name == "testdata"):
			continue
		case !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go"):
			errs = append(errs, fmt.Errorf("unexpected upstream runtime entry %s", name))
			continue
		case strings.HasSuffix(name, "_test.go"):
			continue
		}
		src, err := os.ReadFile(filepath.Join(upstream, name))
		if err != nil {
			return nil, err
		}
		line, err := buildConstraintLine(src)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		var inSubset, inZero [2]bool
		for i, c := range contexts {
			if inSubset[i], err = matchBytes(c.subset, name, src); err == nil {
				inZero[i], err = matchBytes(c.zero, name, src)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		if inSubset[0] != inSubset[1] || inZero[0] != inZero[1] {
			errs = append(errs, fmt.Errorf("%s: selection depends on the target platform", name))
			continue
		}
		if !inSubset[0] {
			continue
		}
		c := runtimeCopy{path: name, upstream: src, data: src}
		if !inZero[0] {
			c.header = line
			c.data = wrapConstraint(src, line)
			if line == "" || bytes.Equal(c.data, src) || !bytes.Equal(unwrapConstraint(c.data, line), src) {
				errs = append(errs, fmt.Errorf("%s: cannot keep the subset-only constraint %q", name, line))
				continue
			}
		}
		for _, ctx := range []build.Context{contexts[0].zero, contexts[1].zero, contexts[0].subset} {
			if ok, err := matchBytes(ctx, name, c.data); err != nil || !ok {
				errs = append(errs, fmt.Errorf("%s: the copy does not build without tags (%v)", name, err))
			}
		}
		if err := checkRuntimeLicense(name, src); err != nil {
			errs = append(errs, err)
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, imp := range file.Imports {
			if ipath, _ := strconv.Unquote(imp.Path.Value); ipath == "C" {
				errs = append(errs, fmt.Errorf("%s uses cgo", name))
			}
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				declared[fn.Name.Name] = true
			}
		}
		lexFiles, err := embeddedLexFiles(file, selected)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		for _, rel := range lexFiles {
			if _, dup := m.files[rel]; dup {
				continue
			}
			full := filepath.Join(upstream, filepath.FromSlash(rel))
			info, err := os.Lstat(full)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			if !info.Mode().IsRegular() {
				errs = append(errs, fmt.Errorf("%s: %s is not a regular file", name, rel))
				continue
			}
			data, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			if len(data) == 0 {
				errs = append(errs, fmt.Errorf("%s is empty", rel))
				continue
			}
			m.files[rel] = data
			m.copies = append(m.copies, runtimeCopy{path: rel, upstream: data, data: data})
		}
		m.files[name] = c.data
		m.copies = append(m.copies, c)
	}
	for _, s := range p.scanners {
		if !declared[s.fn] {
			errs = append(errs, fmt.Errorf("scanner registration %s is not in the runtime subset", s.fn))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("grammar runtime subset failed:\n%w", err)
	}
	if len(m.copies) == 0 {
		return nil, errors.New("grammar runtime subset is empty")
	}
	sort.Slice(m.copies, func(i, j int) bool { return m.copies[i].path < m.copies[j].path })

	license, err := os.ReadFile(filepath.Join(moduleDir, "LICENSE"))
	if err != nil {
		return nil, err
	}
	upstreamMod, err := os.ReadFile(filepath.Join(moduleDir, "go.mod"))
	if err != nil {
		return nil, err
	}
	goVersion := goDirectivePattern.FindSubmatch(upstreamMod)
	if goVersion == nil {
		return nil, errors.New("upstream go.mod has no go directive")
	}
	m.files[runtimeLicense] = license
	m.files[runtimeGoMod] = []byte(fmt.Sprintf("// Code generated by scripts/grammarpack; DO NOT EDIT.\n\nmodule %s\n\ngo %s\n\nrequire %s %s\n",
		runtimeModulePath, goVersion[1], modulePath, p.version))
	m.files[runtimeAttributes] = []byte("# Generated by scripts/grammarpack; DO NOT EDIT.\n" +
		"# The lex_exact tables are upstream binary data; store them unconverted.\n*.lexx binary\n")
	m.files[runtimeProvenance] = writeProvenance(p, m, license, string(goVersion[1]))
	return m, nil
}

// embeddedLexFiles returns the files the //go:embed directives of file name,
// each of which must be one selected grammar's lex_exact table.
func embeddedLexFiles(file *ast.File, selected map[string]bool) ([]string, error) {
	var out []string
	for _, group := range file.Comments {
		for _, c := range group.List {
			rest, ok := strings.CutPrefix(c.Text, "//go:embed")
			if !ok {
				continue
			}
			patterns := strings.Fields(rest)
			if len(patterns) == 0 {
				return nil, errors.New("empty //go:embed directive")
			}
			for _, pattern := range patterns {
				m := lexEmbedPattern.FindStringSubmatch(pattern)
				if m == nil {
					return nil, fmt.Errorf("embed %q is not a lex_exact table", pattern)
				}
				if !selected[m[1]] {
					return nil, fmt.Errorf("embed %q is not a selected grammar's table", pattern)
				}
				out = append(out, pattern)
			}
		}
	}
	return out, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// writeProvenance renders PROVENANCE: origin and credit, the selection rule,
// the one transformation, every copied file's hash, and the upgrade
// procedure. Every statement derives from the module and the pack.
func writeProvenance(p *pack, m *runtimeModule, license []byte, goVersion string) []byte {
	var b strings.Builder
	section := func(title string) {
		fmt.Fprintf(&b, "\n%s\n%s\n\n", title, strings.Repeat("-", len(title)))
	}
	var goFiles, lexFiles, rewritten []runtimeCopy
	var lexBytes int
	for _, c := range m.copies {
		switch {
		case strings.HasSuffix(c.path, ".lexx"):
			lexFiles = append(lexFiles, c)
			lexBytes += len(c.data)
		case c.header != "":
			rewritten = append(rewritten, c)
			goFiles = append(goFiles, c)
		default:
			goFiles = append(goFiles, c)
		}
	}
	upstreamURL := "https://" + modulePath
	holder := "the gotreesitter authors"
	if line := copyrightLinePattern.Find(license); line != nil {
		holder = string(line)
	}

	b.WriteString("PROVENANCE\n==========\n\nGenerated by scripts/grammarpack; DO NOT EDIT.\n\n")
	b.WriteString(wrapText("This directory is the local Go module "+runtimeModulePath+" (go "+goVersion+
		"). It is never published: the enclosing module's go.mod requires it at v0.0.0 and replaces it with this "+
		"directory. Its module path lies below the gotreesitter module path, so its package may import "+
		"gotreesitter's internal packages exactly as the upstream package does.", 76))

	section("Origin and credit")
	b.WriteString(wrapText("Every file here except go.mod, .gitattributes, and PROVENANCE is the work of the "+
		"gotreesitter authors, copied without authorship claims from:", 76))
	fmt.Fprintf(&b, "\n  Module:   %s %s\n", modulePath, p.version)
	fmt.Fprintf(&b, "  Source:   %s/tree/%s/%s\n", upstreamURL, p.version, runtimeUpstreamDir)
	fmt.Fprintf(&b, "  License:  MIT (%s), verbatim in LICENSE\n\n", holder)
	b.WriteString(wrapText(fmt.Sprintf("The %d Go files come from the upstream package %s and the %d tables "+
		"from %s/%s, read from the pinned module in the local module cache (go list -m). Their headers, "+
		"including generator notes, pinned upstream hashes, and any SPDX identifier, are preserved verbatim. "+
		"The external scanners and lex tables derive from the tree-sitter grammars of the selected languages; "+
		"their repositories, pinned commits, copyright lines, and license texts are in "+
		"internal/wscodeindex/THIRD_PARTY_NOTICES (sha256 %s), generated in the same run for the same selection.",
		len(goFiles), runtimeUpstreamDir, len(lexFiles), runtimeUpstreamDir, runtimeLexDir, sha256Hex(p.notices)), 76))

	section("Selection")
	b.WriteString(wrapText("The generator evaluates each non-test upstream Go file with go/build MatchFile in "+
		"a fixed context: GOOS=linux, GOARCH=amd64, CGO_ENABLED=0, no release or tool tags, and the build tags "+
		subsetTag+", "+noCopyleftTag+", and "+subsetTag+"_<name> for each of the "+strconv.Itoa(len(p.names))+
		" grammars of "+p.name+":", 76))
	b.WriteString("\n" + wrapWords(p.names, 76) + "\n\n")
	b.WriteString(wrapText("A constraint may name only these tag families, and each file must select the "+
		"same way for windows/arm64, so the result does not depend on the host. Every accepted file is copied, "+
		"with each lex_exact/<name>.lexx it embeds for a selected grammar. Nothing else is copied: no tests, "+
		"no testdata, no grammar .bin blobs, and no file of an unselected grammar. The "+noCopyleftTag+
		" tag drops the upstream copyleft scanner ports; any copied file with an SPDX-License-Identifier "+
		"other than MIT fails the generator.", 76))

	section("Transformation")
	b.WriteString(wrapText(fmt.Sprintf("%d Go files and all %d tables (%d bytes) are byte-identical copies; "+
		"the Go files keep their //go:build lines, which already hold in a build with no tags. The %d files "+
		"below compile upstream only under -tags %s. So that ws-mcp builds with no -tags at all, the "+
		"generator wraps their //go:build line, unchanged, in a block comment on the same line:",
		len(goFiles)-len(rewritten), len(lexFiles), lexBytes, len(rewritten), subsetTag), 76))
	b.WriteString("\n  //go:build <expr>   becomes   /* //go:build <expr> */\n\n")
	b.WriteString(wrapText("No other byte changes. Removing \"/* \" and \" */\" from that line restores the "+
		"upstream file; Files lists both hashes.", 76))
	b.WriteString("\n")
	for _, c := range rewritten {
		fmt.Fprintf(&b, "  %s\n    %s\n", c.path, c.header)
	}

	section("Files")
	b.WriteString(wrapText("SHA-256 of each copy, by path. A rewritten file also lists the SHA-256 of its "+
		"upstream original.", 76))
	b.WriteString("\n")
	for _, c := range m.copies {
		fmt.Fprintf(&b, "%s  %s\n", sha256Hex(c.data), c.path)
		if c.header != "" {
			fmt.Fprintf(&b, "%s  %s (upstream)\n", sha256Hex(c.upstream), c.path)
		}
	}

	section("Upgrading")
	steps := []string{
		"Bump " + modulePath + " in the enclosing module's go.mod and fetch it into the module cache.",
		"From the enclosing module root, run go run ./scripts/grammarpack -embed internal/wscodeindex -runtime " +
			runtimeModuleDir + ". It rewrites this directory, deleting only stale generated .go and .lexx " +
			"files, with SHA256SUMS, THIRD_PARTY_NOTICES, and the generated Go files.",
		"A license audit failure, an unknown build tag, cgo, an unsafe embed, or an unexpected upstream entry " +
			"stops the generator. Resolve it by an explicit decision, never by editing the copies.",
		"Review the diff of this file, above all new and rewritten files, then run go test " +
			"./scripts/grammarpack ./internal/wscodeindex.",
		"Rebuild and republish the grammar pack under its new digest.",
	}
	for i, step := range steps {
		lines := strings.Split(strings.TrimSuffix(wrapText(step, 72), "\n"), "\n")
		for j, line := range lines {
			prefix := "   "
			if j == 0 {
				prefix = fmt.Sprintf("%d. ", i+1)
			}
			b.WriteString(prefix + line + "\n")
		}
	}
	return []byte(b.String())
}

// writeRuntimeModule writes the module into dir and removes the generated
// .go and .lexx files a previous run left behind. It never touches any other
// file, and it refuses a non-empty directory that is not the runtime module.
func writeRuntimeModule(dir string, m *runtimeModule) error {
	existing, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case len(existing) > 0:
		mod, err := os.ReadFile(filepath.Join(dir, runtimeGoMod))
		if err != nil || !bytes.Contains(mod, []byte("\nmodule "+runtimeModulePath+"\n")) {
			return fmt.Errorf("%s is not the %s module; refusing to write into it", dir, runtimeModulePath)
		}
	}
	stale, err := runtimeFiles(dir)
	if err != nil {
		return err
	}
	for _, rel := range stale {
		if _, keep := m.files[rel]; keep || !(runtimeOwnedGoPattern.MatchString(rel) || runtimeOwnedLexPattern.MatchString(rel)) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	for _, rel := range sortedFileNames(m.files) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, m.files[rel], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// runtimeFiles lists every entry under dir as a sorted slash path; a missing
// dir has none. Directories are walked, not listed.
func runtimeFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full == dir && errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipDir
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out, err
}

func sortedFileNames(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for name := range files {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// verifyRuntimeModule fails closed unless dir holds exactly the generated
// module: every file present with its generated bytes, nothing else, no
// symlink. Independently of the generated set it requires LICENSE and
// PROVENANCE and rejects any Go file that is not MIT code, so a copyleft file
// is named as such even when the set comparison would also catch it.
func verifyRuntimeModule(dir string, m *runtimeModule) error {
	var errs []error
	present := map[string]bool{}
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() {
			errs = append(errs, fmt.Errorf("%s is not a regular file", rel))
			return nil
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		present[rel] = true
		if path.Ext(rel) == ".go" {
			if err := checkRuntimeLicense(rel, data); err != nil {
				errs = append(errs, err)
			}
		}
		want, ok := m.files[rel]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("unexpected file %s", rel))
		case !bytes.Equal(data, want):
			errs = append(errs, fmt.Errorf("%s differs from the generated module", rel))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, required := range []string{runtimeLicense, runtimeProvenance, runtimeGoMod} {
		if !present[required] {
			errs = append(errs, fmt.Errorf("runtime module lacks %s", required))
		}
	}
	for _, rel := range sortedFileNames(m.files) {
		if !present[rel] {
			errs = append(errs, fmt.Errorf("missing file %s", rel))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("%s is stale; run go run ./scripts/grammarpack -runtime %s:\n%w", dir, runtimeModuleDir, err)
	}
	return nil
}
