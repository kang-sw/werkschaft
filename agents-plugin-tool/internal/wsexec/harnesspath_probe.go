package wsexec

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var windowsGenericDirTemplates = []string{
	`%USERPROFILE%\.local\bin`,
	`%APPDATA%\npm`,
	`%LOCALAPPDATA%\Microsoft\WinGet\Links`,
	`%LOCALAPPDATA%\Microsoft\WindowsApps`,
	`%USERPROFILE%\scoop\shims`,
	`%USERPROFILE%\.bun\bin`,
	`%USERPROFILE%\.cargo\bin`,
	`%LOCALAPPDATA%\Volta\bin`,
}

var unixGenericDirTemplates = []string{
	`~/.local/bin`,
	`/opt/homebrew/bin`,
	`/usr/local/bin`,
	`~/.npm-global/bin`,
	`~/.volta/bin`,
	`~/.bun/bin`,
	`~/.cargo/bin`,
}

// GenericDirectories returns the expanded, absolute, deduplicated platform
// generic installation directories for the resolver's GOOS under env (or the
// process environment when env is nil).
func (r *HarnessResolver) GenericDirectories(env []string) []string {
	templates := unixGenericDirTemplates
	if r.goos == "windows" {
		templates = windowsGenericDirTemplates
	}
	return r.expandDirectories(templates, env)
}

// ChildEnv returns the child process environment for launching res.
//
// When res.Source is BinarySourcePath (or empty / not_found / missing_override),
// ChildEnv returns env unchanged. When res.Source is BinarySourceRegistryPath,
// BinarySourceHeuristic, or BinarySourceExplicit, ChildEnv prepends the
// resolved binary's directory (and any live Windows Registry Path entries) to
// PATH without duplicates.
func (r *HarnessResolver) ChildEnv(env []string, res ResolveResult) []string {
	switch res.Source {
	case BinarySourceRegistryPath, BinarySourceHeuristic, BinarySourceExplicit:
		if res.Path == "" {
			return env
		}
	default:
		return env
	}

	var prepend []string
	if binDir := dirForOS(r.goos, res.Path); binDir != "" && isAbsForOS(r.goos, binDir) {
		prepend = append(prepend, cleanForOS(r.goos, binDir))
	}
	regEntries := res.RegistryPathEntries
	if len(regEntries) == 0 && r.readRegistryPath != nil {
		regEntries = r.cachedRegistryPath(env)
	}
	for _, entry := range regEntries {
		if entry != "" && isAbsForOS(r.goos, entry) {
			prepend = append(prepend, cleanForOS(r.goos, entry))
		}
	}
	if len(prepend) == 0 {
		return env
	}

	base := env
	if base == nil {
		base = r.environ()
	}

	pathKey := "PATH"
	existingPath := ""
	lastPathIdx := -1
	for i, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if isEnvKeyMatch(r.goos, k, "PATH") {
			pathKey = k
			existingPath = v
			lastPathIdx = i
		}
	}
	// When a non-nil caller env omits PATH altogether (for example an empty
	// slice from a nil-input env filter), inherit only the daemon's PATH value
	// so prepending the binary directory never replaces OS/shell default PATH
	// with a single directory and never copies unrelated daemon secrets.
	// An explicit PATH= entry (lastPathIdx >= 0) is preserved as given.
	if lastPathIdx < 0 && env != nil {
		for _, kv := range r.environ() {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			if isEnvKeyMatch(r.goos, k, "PATH") {
				pathKey = k
				existingPath = v
			}
		}
	}

	seen := make(map[string]struct{}, len(prepend)+8)
	var merged []string
	addEntry := func(entry string) {
		trimmed := strings.TrimSpace(entry)
		if r.goos == "windows" {
			trimmed = strings.Trim(trimmed, `"`)
		}
		if trimmed == "" {
			return
		}
		key := dirDedupKey(r.goos, trimmed)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		merged = append(merged, trimmed)
	}

	for _, dir := range prepend {
		addEntry(dir)
	}
	for _, dir := range splitPathListForOS(r.goos, existingPath) {
		addEntry(dir)
	}

	joined := strings.Join(merged, pathListSepForOS(r.goos))
	out := make([]string, 0, len(base)+1)
	if lastPathIdx < 0 {
		out = append(out, base...)
		out = append(out, pathKey+"="+joined)
		return out
	}

	for i, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && isEnvKeyMatch(r.goos, k, "PATH") {
			if i == lastPathIdx {
				out = append(out, pathKey+"="+joined)
			}
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (r *HarnessResolver) effectiveEnv(env []string) []string {
	if env != nil {
		return env
	}
	return r.environ()
}

func (r *HarnessResolver) effectivePathVars(env []string) (pathVal, pathextVal string) {
	if env == nil {
		env = r.environ()
	}
	return searchPathForOS(r.goos, env)
}

func (r *HarnessResolver) isPathCacheable(explicitEnv bool, pathVal string) bool {
	if r.goos != "windows" && !explicitEnv && pathVal != "" {
		// On Unix, exec.LookPath treats empty PATH elements (e.g. ":/usr/bin")
		// as the current working directory.
		for _, raw := range strings.Split(pathVal, ":") {
			if raw == "" {
				return false
			}
		}
	}
	for _, dir := range splitPathListForOS(r.goos, pathVal) {
		if dir == "" {
			continue
		}
		if !isAbsForOS(r.goos, dir) {
			return false
		}
	}
	return true
}

func (r *HarnessResolver) expandRegistryEntries(raw []string, env []string) []string {
	if len(raw) == 0 {
		return nil
	}
	effEnv := r.effectiveEnv(env)
	lookupEnv := func(name string) (string, bool) {
		return lookupEnvInSlice(r.goos, effEnv, name)
	}
	seen := make(map[string]struct{}, len(raw))
	var out []string
	for _, item := range raw {
		for _, part := range splitPathListForOS(r.goos, item) {
			if strings.Contains(part, "%") {
				expanded, ok := expandWindowsEnv(part, lookupEnv)
				if !ok {
					continue
				}
				part = expanded
			}
			if !isAbsForOS(r.goos, part) {
				continue
			}
			cleaned := cleanForOS(r.goos, part)
			dk := dirDedupKey(r.goos, cleaned)
			if _, exists := seen[dk]; exists {
				continue
			}
			seen[dk] = struct{}{}
			out = append(out, cleaned)
		}
	}
	return out
}

func (r *HarnessResolver) autoCacheKey(
	command string,
	explicitEnv bool,
	pathVal, pathextVal string,
	genericDirs, backendDirs []string,
) string {
	var b strings.Builder
	b.WriteString(r.goos)
	b.WriteByte(0)
	if explicitEnv {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	b.WriteByte(0)
	b.WriteString(command)
	b.WriteByte(0)
	b.WriteString(pathVal)
	b.WriteByte(0)
	b.WriteString(pathextVal)
	b.WriteByte(0)
	for _, d := range genericDirs {
		b.WriteString(d)
		b.WriteByte(1)
	}
	b.WriteByte(0)
	for _, d := range backendDirs {
		b.WriteString(d)
		b.WriteByte(1)
	}
	return b.String()
}

func (r *HarnessResolver) probeDirFirst(dir, cmd string, exts []string) (string, bool) {
	if len(exts) > 1 {
		// On Windows with multiple PATHEXT extensions, stat the directory once
		// so a missing directory costs one stat instead of len(exts) stats.
		info, err := r.stat(dir)
		if err != nil || !info.IsDir() {
			return "", false
		}
	}
	for _, ext := range exts {
		candidate := joinForOS(r.goos, dir, cmd+ext)
		if r.isExecutableFile(candidate) {
			return cleanForOS(r.goos, candidate), true
		}
	}
	return "", false
}

func (r *HarnessResolver) probeDirAll(dir, cmd string, exts []string) []string {
	if len(exts) > 1 {
		info, err := r.stat(dir)
		if err != nil || !info.IsDir() {
			return nil
		}
	}
	var matches []string
	for _, ext := range exts {
		candidate := joinForOS(r.goos, dir, cmd+ext)
		if r.isExecutableFile(candidate) {
			matches = append(matches, cleanForOS(r.goos, candidate))
		}
	}
	return matches
}

func (r *HarnessResolver) isExecutableFile(candidate string) bool {
	info, err := r.stat(candidate)
	if err != nil || info.IsDir() {
		return false
	}
	return isExecutableForOS(r.goos, info)
}

func (r *HarnessResolver) canonicalFileKey(cleaned string) string {
	target := cleaned
	if r.evalSymlinks != nil {
		if resolved, err := r.evalSymlinks(cleaned); err == nil && resolved != "" {
			target = cleanForOS(r.goos, resolved)
		}
	}
	if r.goos == "windows" {
		return strings.ToLower(target)
	}
	return target
}

func (r *HarnessResolver) expandDirectories(dirs []string, env []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	effEnv := r.effectiveEnv(env)
	lookupEnv := func(name string) (string, bool) {
		return lookupEnvInSlice(r.goos, effEnv, name)
	}
	seen := make(map[string]struct{}, len(dirs))
	var out []string
	for _, raw := range dirs {
		expanded, ok := expandDirEntry(r.goos, raw, lookupEnv)
		if !ok || !isAbsForOS(r.goos, expanded) {
			continue
		}
		cleaned := cleanForOS(r.goos, expanded)
		dk := dirDedupKey(r.goos, cleaned)
		if _, exists := seen[dk]; exists {
			continue
		}
		seen[dk] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func expandDirEntry(goos, raw string, lookupEnv func(string) (string, bool)) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if goos == "windows" {
		s = strings.Trim(s, `"`)
	}
	if strings.Contains(s, "%") {
		expanded, complete := expandWindowsEnv(s, lookupEnv)
		if !complete {
			return "", false
		}
		s = expanded
	}
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		home := resolveHomeDir(goos, lookupEnv)
		if home == "" {
			return "", false
		}
		if s == "~" {
			s = home
		} else {
			s = joinForOS(goos, home, s[2:])
		}
	}
	if s == "" {
		return "", false
	}
	return s, true
}

// expandWindowsEnv replaces %VAR% placeholders using lookupEnv. It returns
// complete=false if any referenced variable is missing or empty, preventing
// unexpanded literal "%VAR%" segments from being probed as relative paths.
func expandWindowsEnv(s string, lookupEnv func(string) (string, bool)) (string, bool) {
	var b strings.Builder
	b.Grow(len(s))
	complete := true
	for i := 0; i < len(s); {
		if s[i] != '%' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end := strings.IndexByte(s[i+1:], '%')
		if end < 0 {
			b.WriteByte(s[i])
			i++
			continue
		}
		name := s[i+1 : i+1+end]
		if name == "" {
			b.WriteByte('%')
			i += 2
			continue
		}
		val, ok := lookupEnv(name)
		if !ok || val == "" {
			complete = false
			b.WriteString(s[i : i+2+end])
		} else {
			b.WriteString(val)
		}
		i += 2 + end
	}
	return b.String(), complete
}

func resolveHomeDir(goos string, lookupEnv func(string) (string, bool)) string {
	if goos == "windows" {
		if v, ok := lookupEnv("USERPROFILE"); ok && v != "" {
			return v
		}
		drive, okD := lookupEnv("HOMEDRIVE")
		p, okP := lookupEnv("HOMEPATH")
		if okD && okP && drive != "" && p != "" {
			return drive + p
		}
		if v, ok := lookupEnv("HOME"); ok && v != "" {
			return v
		}
		return ""
	}
	if v, ok := lookupEnv("HOME"); ok && v != "" {
		return v
	}
	return ""
}

func lookupEnvInSlice(goos string, env []string, target string) (string, bool) {
	var val string
	found := false
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if isEnvKeyMatch(goos, k, target) {
			val = v
			found = true
		}
	}
	return val, found
}

func isEnvKeyMatch(goos, k, target string) bool {
	if goos == "windows" {
		return strings.EqualFold(k, target)
	}
	return k == target
}

func extensionsForCommand(goos, cmd, pathextVal string) []string {
	if goos != "windows" || extForOS(goos, cmd) != "" {
		return []string{""}
	}
	if strings.TrimSpace(pathextVal) == "" {
		pathextVal = ".com;.exe;.bat;.cmd"
	}
	var exts []string
	for _, raw := range strings.Split(pathextVal, ";") {
		ext := strings.ToLower(strings.TrimSpace(raw))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if !slices.Contains(exts, ext) {
			exts = append(exts, ext)
		}
	}
	if len(exts) == 0 {
		return []string{".com", ".exe", ".bat", ".cmd"}
	}
	return exts
}

func normalizeRegistryEntries(goos string, raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	var out []string
	for _, item := range raw {
		for _, part := range splitPathListForOS(goos, item) {
			if !isAbsForOS(goos, part) {
				continue
			}
			cleaned := cleanForOS(goos, part)
			dk := dirDedupKey(goos, cleaned)
			if _, exists := seen[dk]; exists {
				continue
			}
			seen[dk] = struct{}{}
			out = append(out, cleaned)
		}
	}
	return out
}

func isExecutableForOS(goos string, info os.FileInfo) bool {
	if goos == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isAbsForOS(goos, p string) bool {
	if goos == "windows" {
		if len(p) >= 3 && isASCIIAlpha(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
			return true
		}
		if len(p) > 2 && ((p[0] == '\\' && p[1] == '\\') || (p[0] == '/' && p[1] == '/')) {
			return p[2] != '\\' && p[2] != '/'
		}
		return false
	}
	return strings.HasPrefix(p, "/")
}

func pathListSepForOS(goos string) string {
	if goos == "windows" {
		return ";"
	}
	return ":"
}

func splitPathListForOS(goos, s string) []string {
	if s == "" {
		return nil
	}
	sep := pathListSepForOS(goos)
	parts := strings.Split(s, sep)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if goos == "windows" {
			part = strings.Trim(part, `"`)
			part = strings.TrimSpace(part)
		}
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	return out
}

func cleanForOS(goos, p string) string {
	if goos != "windows" {
		return filepath.Clean(p)
	}
	if p == "" {
		return "."
	}
	norm := strings.ReplaceAll(p, `\`, "/")
	// Drive-qualified path: C:/...
	if len(norm) >= 2 && isASCIIAlpha(norm[0]) && norm[1] == ':' {
		drive := norm[:2]
		rest := norm[2:]
		if rest == "" {
			return drive
		}
		if strings.HasPrefix(rest, "/") {
			cleaned := path.Clean(rest)
			return drive + strings.ReplaceAll(cleaned, "/", `\`)
		}
		cleaned := path.Clean(rest)
		return drive + strings.ReplaceAll(cleaned, "/", `\`)
	}
	// UNC path: //server/share/...
	if strings.HasPrefix(norm, "//") {
		trimmed := strings.TrimLeft(norm, "/")
		if trimmed == "" {
			return `\\`
		}
		cleaned := path.Clean("/" + trimmed)
		return `\` + strings.ReplaceAll(cleaned, "/", `\`)
	}
	cleaned := path.Clean(norm)
	return strings.ReplaceAll(cleaned, "/", `\`)
}

func joinForOS(goos, dir, elem string) string {
	if goos != "windows" {
		return filepath.Join(dir, elem)
	}
	d := strings.ReplaceAll(dir, "/", `\`)
	e := strings.ReplaceAll(elem, "/", `\`)
	if d == "" {
		return cleanForOS(goos, e)
	}
	if strings.HasSuffix(d, `\`) {
		return cleanForOS(goos, d+strings.TrimLeft(e, `\`))
	}
	return cleanForOS(goos, d+`\`+strings.TrimLeft(e, `\`))
}

func dirForOS(goos, p string) string {
	if goos != "windows" {
		return filepath.Dir(p)
	}
	cleaned := cleanForOS(goos, p)
	// Preserve drive root C:\.
	if len(cleaned) == 3 && isASCIIAlpha(cleaned[0]) && cleaned[1] == ':' && cleaned[2] == '\\' {
		return cleaned
	}
	idx := strings.LastIndexByte(cleaned, '\\')
	if idx < 0 {
		return "."
	}
	if idx == 2 && isASCIIAlpha(cleaned[0]) && cleaned[1] == ':' {
		return cleaned[:3]
	}
	if idx == 0 {
		return `\`
	}
	return cleaned[:idx]
}

func extForOS(goos, name string) string {
	if goos != "windows" {
		return filepath.Ext(name)
	}
	for i := len(name) - 1; i >= 0 && name[i] != '/' && name[i] != '\\'; i-- {
		if name[i] == '.' {
			return name[i:]
		}
	}
	return ""
}

func dirDedupKey(goos, dir string) string {
	cleaned := cleanForOS(goos, dir)
	if goos == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}
