// Package wsharnessupdate owns the per-CLI external identifiers behind
// harness updates: the npm package that installs each harness, how a
// resolved binary path maps to an install channel, which update argv a
// channel may run, and which executable images a lock scan may match.
package wsharnessupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Install channels.
const (
	ChannelNPM          = "npm"
	ChannelClaudeNative = "claude_native"
	ChannelHomebrew     = "homebrew"
	ChannelWinget       = "winget"
	ChannelScoop        = "scoop"
	ChannelAppBundle    = "app_bundle"
	ChannelUnknown      = "unknown"
)

// Target is one updatable CLI harness. An empty NPMPackage means no public
// registry feed exists, so its remote check is unsupported.
type Target struct {
	Name       string
	Label      string
	NPMPackage string
}

// target adds the rules only this package interprets.
type target struct {
	Target
	// nativeUpdate is the harness's self-update subcommand for its native
	// installer layout; empty when it has none.
	nativeUpdate string
}

var targets = []target{
	{Target: Target{Name: "claude", Label: "Claude Code", NPMPackage: "@anthropic-ai/claude-code"}, nativeUpdate: "update"},
	{Target: Target{Name: "codex", Label: "Codex", NPMPackage: "@openai/codex"}},
	{Target: Target{Name: "agy", Label: "AGY"}},
}

// Catalog lists the updatable harnesses in display order.
func Catalog() []Target {
	out := make([]Target, len(targets))
	for i, t := range targets {
		out[i] = t.Target
	}
	return out
}

func lookup(name string) (target, bool) {
	for _, t := range targets {
		if t.Name == name {
			return t, true
		}
	}
	return target{}, false
}

// Install is a classified installation. Cmd is copyable display text; Argv
// is set only when the server may run the update itself.
type Install struct {
	Channel string
	Cmd     string
	Argv    []string
}

var homebrewToken = regexp.MustCompile(`^[a-z0-9][a-z0-9._+@-]*$`)

// Classify classifies binaryPath (after resolving symlinks) for harness name
// on platform ("windows", "darwin", "linux"). Cmd is set for npm, native
// self-update, and homebrew installs whose package is derivable. Argv is set
// only on Windows, only for a confidently identified channel (npm verified
// against the harness's package on disk, or the native claude.exe), and only
// when the binary exists. Any other channel, and any unknown name, never
// carries Argv.
func Classify(platform, name, binaryPath string) Install {
	return classify(platform, name, binaryPath, filepath.EvalSymlinks)
}

// classify is Classify with symlink resolution injected, so path-shape tests
// do not depend on what the host has installed at well-known paths.
func classify(platform, name, binaryPath string, resolve func(string) (string, error)) Install {
	unknown := Install{Channel: ChannelUnknown}
	t, ok := lookup(name)
	if !ok || strings.TrimSpace(binaryPath) == "" {
		return unknown
	}
	windows := platform == "windows"
	resolved := binaryPath
	if r, err := resolve(binaryPath); err == nil && r != "" {
		resolved = r
	}
	norm := filepath.ToSlash(resolved)
	if windows {
		norm = asciiLower(strings.ReplaceAll(norm, `\`, "/"))
	}

	if t.nativeUpdate != "" && nativePath(t.Name, norm, windows) {
		in := Install{Channel: ChannelClaudeNative, Cmd: t.Name + " " + t.nativeUpdate}
		if windows && regularFile(resolved) {
			in.Argv = []string{resolved, t.nativeUpdate}
		}
		return in
	}
	if foreignNodeManagerPath(norm) {
		return unknown
	}
	if pkg := t.NPMPackage; pkg != "" {
		if windows {
			if windowsNpmInstall(resolved, norm, t.Name, pkg) {
				return Install{Channel: ChannelNPM, Cmd: npmUpdateCmd(pkg), Argv: []string{"npm", "i", "-g", pkg + "@latest"}}
			}
		} else if strings.Contains(norm, "/node_modules/"+pkg+"/") {
			return Install{Channel: ChannelNPM, Cmd: npmUpdateCmd(pkg)}
		}
	}
	if windows {
		switch {
		case strings.Contains(norm, "/microsoft/winget/"):
			return Install{Channel: ChannelWinget}
		case strings.Contains(norm, "/scoop/shims/"), strings.Contains(norm, "/scoop/apps/"):
			return Install{Channel: ChannelScoop}
		}
		return unknown
	}
	if in, ok := homebrewInstall(norm); ok {
		return in
	}
	if strings.Contains(norm, ".app/Contents/") {
		return Install{Channel: ChannelAppBundle}
	}
	return unknown
}

func npmUpdateCmd(pkg string) string { return "npm i -g " + pkg + "@latest" }

// nativePath matches the native installer layout: the versioned binary under
// ~/.local/share/<name>/versions on Unix, and the <name>.exe it places in
// %USERPROFILE%\.local\bin on Windows.
func nativePath(name, norm string, windows bool) bool {
	if windows {
		return strings.HasSuffix(norm, "/.local/bin/"+name+".exe")
	}
	return strings.Contains(norm, "/.local/share/"+name+"/versions/")
}

// foreignNodeManagerPath matches node package managers whose global installs
// a plain `npm i -g` does not update, and Claude Code's legacy local install.
func foreignNodeManagerPath(norm string) bool {
	lower := asciiLower(norm)
	for _, seg := range []string{"/.volta/", "/volta/", "/.bun/", "/pnpm/", "/.pnpm/", "/.yarn/", "/yarn/", "/.claude/local/"} {
		if strings.Contains(lower, seg) {
			return true
		}
	}
	return false
}

// windowsNpmInstall verifies a Windows npm install of pkg: the harness's
// cmd-shim beside node_modules/<pkg>, or a binary inside that package; the
// package directory must be a real directory in the same prefix whose
// package.json names pkg exactly.
func windowsNpmInstall(resolved, norm, name, pkg string) bool {
	if !regularFile(resolved) {
		return false
	}
	base := filepath.Base(norm)
	ext := filepath.Ext(base)
	if (ext == ".cmd" || ext == ".bat") && strings.TrimSuffix(base, ext) == name {
		_, _, _, err := verifiedNpmPackage(filepath.Dir(resolved), pkg)
		return err == nil
	}
	idx := strings.LastIndex(norm, "/node_modules/"+pkg+"/")
	if idx <= 0 {
		return false
	}
	// asciiLower and ToSlash preserve byte offsets, so idx indexes resolved.
	_, realPkg, _, err := verifiedNpmPackage(resolved[:idx], pkg)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(resolved)
	return err == nil && pathWithin(realPkg, real)
}

func homebrewInstall(norm string) (Install, bool) {
	for _, kind := range []struct{ seg, flag string }{{"/Caskroom/", "--cask "}, {"/Cellar/", ""}} {
		_, rest, ok := strings.Cut(norm, kind.seg)
		if !ok {
			continue
		}
		in := Install{Channel: ChannelHomebrew}
		if token, _, _ := strings.Cut(rest, "/"); homebrewToken.MatchString(token) {
			in.Cmd = "brew upgrade " + kind.flag + token
		}
		return in, true
	}
	if strings.HasPrefix(norm, "/opt/homebrew/") || strings.HasPrefix(norm, "/home/linuxbrew/.linuxbrew/") {
		return Install{Channel: ChannelHomebrew}, true
	}
	return Install{}, false
}

// Bounds for the package walk in ImagePaths.
const (
	walkMaxDepth   = 12
	walkMaxEntries = 8192
	maxImages      = 64
	manifestMax    = 64 << 10
)

var (
	// ErrNoSafeImage reports that no exact harness executable image can be
	// identified; a lock scan must not treat it as zero survivors.
	ErrNoSafeImage = errors.New("no exact harness executable image can be identified")
	// errPackageUnsafe marks an npm package that fails verification; the
	// image set then falls back to the exact launched executable.
	errPackageUnsafe = errors.New("harness package is not a verified install in its npm prefix")
)

// genericInterpreters are images shared by unrelated programs. They never
// join an image set by name or location; they only qualify as relatives of a
// matched image during the process scan.
var genericInterpreters = []string{
	"node", "nodejs", "bun", "deno", "python", "python3", "pythonw", "py",
	"pwsh", "powershell", "cmd", "conhost", "wscript", "cscript", "bash", "sh",
}

// ImagePaths returns the executable images a Windows lock scan matches for
// harness name, whose resolved binary is binaryPath and whose unwrapped
// launch target launch (the harness's HarnessBinaryTraits.Launch) answers.
//
// For an npm cmd-shim of a harness with an npm package, the launch target
// must lie inside that package (node_modules/<pkg> in the shim's prefix, a
// real directory whose package.json names the package exactly); the answer
// is every .exe under the package, including nested node_modules, plus any
// hoisted optional platform package (<pkg>-*) the package declares, which
// must be equally verified. Symlinked or reparse entries are never followed.
// Any other install answers only the exact launched .exe, which must be
// binaryPath itself or the shim's target. Generic interpreters (node.exe)
// are never included; when nothing else remains it fails with
// ErrNoSafeImage rather than answer an empty set.
//
// The package walk is bounded and touches the filesystem: call it only for
// a stop plan, stop, or update, never from a status read.
func ImagePaths(name, binaryPath string, launch func() (string, []string, error)) ([]string, error) {
	if launch == nil || strings.TrimSpace(binaryPath) == "" {
		return nil, ErrNoSafeImage
	}
	prog, pre, err := launch()
	if err != nil {
		return nil, fmt.Errorf("resolve %s launch: %w", name, err)
	}
	if prog == "" {
		return nil, ErrNoSafeImage
	}
	shim := isCmdShim(binaryPath)
	if t, ok := lookup(name); ok && t.NPMPackage != "" && shim {
		images, err := npmImages(t.NPMPackage, binaryPath, prog, pre)
		if err == nil {
			return images, nil
		}
		if !errors.Is(err, errPackageUnsafe) {
			return nil, err
		}
	}
	return exactImage(binaryPath, prog, shim)
}

// exactImage answers the single launched .exe when it is not a generic
// interpreter and, for a non-shim binary, is binaryPath itself.
func exactImage(binaryPath, prog string, shim bool) ([]string, error) {
	if genericInterpreter(prog) || !strings.EqualFold(filepath.Ext(prog), ".exe") {
		return nil, ErrNoSafeImage
	}
	real, err := filepath.EvalSymlinks(prog)
	if err != nil || !regularFile(real) {
		return nil, ErrNoSafeImage
	}
	if !shim {
		bin, err := os.Stat(binaryPath)
		img, err2 := os.Stat(real)
		if err != nil || err2 != nil || !os.SameFile(bin, img) {
			return nil, ErrNoSafeImage
		}
	}
	return []string{real}, nil
}

func npmImages(pkg, shim, prog string, pre []string) ([]string, error) {
	realPrefix, realPkg, optional, err := verifiedNpmPackage(filepath.Dir(shim), pkg)
	if err != nil {
		return nil, err
	}
	interp := genericInterpreter(prog)
	target := prog
	if interp {
		if len(pre) == 0 {
			return nil, errPackageUnsafe
		}
		target = pre[0]
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil || !pathWithin(realPkg, realTarget) {
		return nil, errPackageUnsafe
	}
	w := &imageWalk{seen: map[string]bool{}}
	if !interp {
		if !strings.EqualFold(filepath.Ext(realTarget), ".exe") || !regularFile(realTarget) {
			return nil, errPackageUnsafe
		}
		w.add(realTarget)
	}
	if err := w.walk(realPkg); err != nil {
		return nil, err
	}
	modules := filepath.Join(realPrefix, "node_modules")
	for _, dep := range optional {
		dir := filepath.Join(modules, filepath.FromSlash(dep))
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		// A declared platform package that exists but cannot be verified may
		// hold a locking image: fail closed instead of falling back.
		if err != nil || !info.IsDir() || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return nil, fmt.Errorf("optional package %s: %w", dep, ErrNoSafeImage)
		}
		realDep, err := filepath.EvalSymlinks(dir)
		if err != nil || !pathWithin(modules, realDep) {
			return nil, fmt.Errorf("optional package %s: %w", dep, ErrNoSafeImage)
		}
		depName, _, err := readNpmManifest(realDep)
		if err != nil || (depName != dep && depName != pkg) {
			return nil, fmt.Errorf("optional package %s: %w", dep, ErrNoSafeImage)
		}
		if err := w.walk(realDep); err != nil {
			return nil, err
		}
	}
	if len(w.images) == 0 {
		return nil, ErrNoSafeImage
	}
	slices.Sort(w.images)
	return w.images, nil
}

// verifiedNpmPackage checks that prefix/node_modules/<pkg> is a real
// directory inside the same prefix whose package.json names pkg exactly. It
// answers the canonical prefix and package directory and the optional
// platform packages (<pkg>-*) the package declares.
func verifiedNpmPackage(prefix, pkg string) (string, string, []string, error) {
	pkgDir := filepath.Join(prefix, "node_modules", filepath.FromSlash(pkg))
	info, err := os.Lstat(pkgDir)
	if err != nil || !info.IsDir() || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return "", "", nil, errPackageUnsafe
	}
	realPrefix, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		return "", "", nil, errPackageUnsafe
	}
	realPkg, err := filepath.EvalSymlinks(pkgDir)
	if err != nil || !pathWithin(filepath.Join(realPrefix, "node_modules"), realPkg) {
		return "", "", nil, errPackageUnsafe
	}
	got, deps, err := readNpmManifest(realPkg)
	if err != nil || got != pkg {
		return "", "", nil, errPackageUnsafe
	}
	var optional []string
	for _, dep := range deps {
		if suffix, ok := strings.CutPrefix(dep, pkg+"-"); ok && suffix != "" && !strings.ContainsAny(suffix, `/\`) && !strings.Contains(suffix, "..") {
			optional = append(optional, dep)
		}
	}
	slices.Sort(optional)
	return realPrefix, realPkg, optional, nil
}

func readNpmManifest(dir string) (string, []string, error) {
	f, err := os.Open(filepath.Join(dir, "package.json"))
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, manifestMax+1))
	if err != nil {
		return "", nil, err
	}
	if len(data) > manifestMax {
		return "", nil, errPackageUnsafe
	}
	var m struct {
		Name     string            `json:"name"`
		Optional map[string]string `json:"optionalDependencies"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return "", nil, err
	}
	deps := make([]string, 0, len(m.Optional))
	for dep := range m.Optional {
		deps = append(deps, dep)
	}
	return m.Name, deps, nil
}

// imageWalk collects .exe images across bounded, symlink-free walks that
// share one entry budget.
type imageWalk struct {
	entries int
	images  []string
	seen    map[string]bool
}

func (w *imageWalk) add(p string) {
	key := p
	if runtime.GOOS == "windows" {
		key = strings.ToLower(p)
	}
	if !w.seen[key] {
		w.seen[key] = true
		w.images = append(w.images, p)
	}
}

func (w *imageWalk) walk(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		w.entries++
		if w.entries > walkMaxEntries {
			return fmt.Errorf("%s holds more than %d entries: %w", root, walkMaxEntries, ErrNoSafeImage)
		}
		if d.IsDir() {
			if rel, err := filepath.Rel(root, p); err == nil && rel != "." &&
				len(strings.Split(rel, string(filepath.Separator))) > walkMaxDepth {
				return fmt.Errorf("%s nests deeper than %d: %w", root, walkMaxDepth, ErrNoSafeImage)
			}
			return nil
		}
		// WalkDir never descends a symlinked or reparse directory; skipping
		// every non-regular entry keeps links out of the image set.
		if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(p), ".exe") || genericInterpreter(p) {
			return nil
		}
		w.add(p)
		if len(w.images) > maxImages {
			return fmt.Errorf("%s holds more than %d executables: %w", root, maxImages, ErrNoSafeImage)
		}
		return nil
	})
}

func isCmdShim(p string) bool {
	ext := asciiLower(filepath.Ext(strings.ReplaceAll(p, `\`, "/")))
	return ext == ".cmd" || ext == ".bat"
}

func genericInterpreter(p string) bool {
	base := asciiLower(filepath.Base(strings.ReplaceAll(p, `\`, "/")))
	return slices.Contains(genericInterpreters, strings.TrimSuffix(base, ".exe"))
}

func regularFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// pathWithin reports whether p lies strictly beneath root.
func pathWithin(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil || filepath.IsAbs(rel) || rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// asciiLower lowercases ASCII letters only, preserving byte offsets.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
