package wscatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsstate"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	manifestSchemaV1   = "ws-package/v1"
	manifestMaxBytes   = 1 << 20
	manifestVersionMax = 64
	manifestNameMax    = 128
	manifestDescMax    = 1024
	manifestURLMax     = 2048
)

var manifestIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Manifest is a parsed ws-package.json bundle manifest. Unknown fields are
// ignored, and trust tier and provenance are never author-controlled.
type Manifest struct {
	Schema        string            `json:"schema"`
	ID            string            `json:"id"`
	Version       string            `json:"version"`
	Name          string            `json:"name,omitempty"`
	Description   string            `json:"description,omitempty"`
	Homepage      string            `json:"homepage,omitempty"`
	Contributions map[Kind][]string `json:"contributions,omitempty"`
}

// EffectiveTier returns the highest trust tier across m's declared
// contributions (asset < declarative < executable), defaulting to Asset when
// no contributions are present.
func (m Manifest) EffectiveTier() Tier {
	best := Asset
	bestRank := tierRank(best)
	for kind, paths := range m.Contributions {
		if len(paths) == 0 {
			continue
		}
		t := kind.Tier()
		if r := tierRank(t); r > bestRank {
			best = t
			bestRank = r
		}
	}
	return best
}

func tierRank(t Tier) int {
	switch t {
	case Executable:
		return 3
	case Declarative:
		return 2
	case Asset:
		return 1
	default:
		return 0
	}
}

// ParseManifest validates raw ws-package.json bytes against bundleRoot.
// Unknown fields are ignored while duplicate keys, trailing tokens, unknown
// schemas or contribution kinds, path escapes (lexical or symlink), missing
// targets, and mismatched per-kind shapes are rejected.
func ParseManifest(raw []byte, bundleRoot string) (Manifest, error) {
	if len(raw) == 0 {
		return Manifest{}, errors.New("ws-package.json is empty")
	}
	if len(raw) > manifestMaxBytes {
		return Manifest{}, errors.New("ws-package.json exceeds 1 MiB")
	}
	if !utf8.Valid(raw) {
		return Manifest{}, errors.New("ws-package.json must be valid UTF-8")
	}
	if _, err := CanonicalHash(raw); err != nil {
		return Manifest{}, fmt.Errorf("invalid ws-package.json: %w", err)
	}

	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("invalid ws-package.json: %w", err)
	}
	if m.Schema != manifestSchemaV1 {
		return Manifest{}, fmt.Errorf("schema must be %s", manifestSchemaV1)
	}
	if err := validateManifestID(m.ID); err != nil {
		return Manifest{}, err
	}
	if err := validateManifestText("version", m.Version, manifestVersionMax, true, false); err != nil {
		return Manifest{}, err
	}
	if err := validateManifestText("name", m.Name, manifestNameMax, false, false); err != nil {
		return Manifest{}, err
	}
	if err := validateManifestText("description", m.Description, manifestDescMax, false, true); err != nil {
		return Manifest{}, err
	}
	if m.Homepage != "" {
		if err := validateManifestURL(m.Homepage); err != nil {
			return Manifest{}, fmt.Errorf("homepage: %w", err)
		}
	}
	if bundleRoot != "" {
		if _, err := resolveRootDir(bundleRoot); err != nil {
			return Manifest{}, err
		}
	}
	if err := validateManifestContributions(m.Contributions, bundleRoot); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func validateManifestContributions(contributions map[Kind][]string, bundleRoot string) error {
	if len(contributions) == 0 {
		return nil
	}
	keys := make([]Kind, 0, len(contributions))
	for k := range contributions {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	for _, kind := range keys {
		if kind.Tier() == "" {
			return fmt.Errorf("unknown contribution kind %q", kind)
		}
		paths := contributions[kind]
		seenRel := make(map[string]struct{}, len(paths))
		seenResolved := make(map[string]struct{}, len(paths))
		for _, rel := range paths {
			if _, dup := seenRel[rel]; dup {
				return fmt.Errorf("duplicate %s contribution path %q", kind, rel)
			}
			seenRel[rel] = struct{}{}

			resolved, err := containedPath(bundleRoot, rel)
			if err != nil {
				return fmt.Errorf("%s contribution %q: %w", kind, rel, err)
			}
			if _, dup := seenResolved[resolved]; dup {
				return fmt.Errorf("duplicate %s contribution target %q", kind, rel)
			}
			seenResolved[resolved] = struct{}{}

			if err := validateContributionShape(kind, bundleRoot, rel, resolved); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateContributionShape(kind Kind, bundleRoot, rel, resolved string) error {
	info, err := wsstate.Stat(resolved)
	if err != nil {
		return fmt.Errorf("%s contribution %q: %w", kind, rel, err)
	}
	switch kind {
	case Skills:
		if !info.IsDir() {
			return fmt.Errorf("skills contribution %q must be a directory", rel)
		}
		skillFile, err := containedPath(bundleRoot, path.Join(rel, "SKILL.md"))
		if err != nil {
			return fmt.Errorf("skills contribution %q must contain SKILL.md: %w", rel, err)
		}
		skillInfo, err := wsstate.Stat(skillFile)
		if err != nil {
			return fmt.Errorf("skills contribution %q must contain SKILL.md: %w", rel, err)
		}
		if !skillInfo.Mode().IsRegular() {
			return fmt.Errorf("skills contribution %q SKILL.md must be a regular file", rel)
		}
	case Agents:
		if !info.Mode().IsRegular() {
			return fmt.Errorf("agents contribution %q must be a regular file", rel)
		}
		base := path.Base(rel)
		if !strings.HasSuffix(base, ".md") || strings.TrimSuffix(base, ".md") == "" {
			return fmt.Errorf("agents contribution %q must be a .md file", rel)
		}
	case MCP:
		if !info.Mode().IsRegular() {
			return fmt.Errorf("mcp contribution %q must be a regular file", rel)
		}
		base := path.Base(rel)
		if !strings.HasSuffix(base, ".json") || strings.TrimSuffix(base, ".json") == "" {
			return fmt.Errorf("mcp contribution %q must be a .json file", rel)
		}
	case Avatars, Shaders, Extensions:
		if !info.IsDir() {
			return fmt.Errorf("%s contribution %q must be a directory", kind, rel)
		}
	default:
		return fmt.Errorf("unknown contribution kind %q", kind)
	}
	return nil
}

func validateManifestID(id string) error {
	if !manifestIDPattern.MatchString(id) {
		return errors.New("id must be 1-64 lowercase letters, digits, - or _")
	}
	if manifestReservedName(id) {
		return errors.New("id is a reserved device name")
	}
	return nil
}

func validateManifestText(field, value string, limit int, required, allowNewlineTab bool) error {
	if required && strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", field)
	}
	if utf8.RuneCountInString(value) > limit {
		return fmt.Errorf("%s exceeds %d characters", field, limit)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			if allowNewlineTab && (r == '\n' || r == '\t') {
				continue
			}
			return fmt.Errorf("%s must not contain control characters", field)
		}
	}
	return nil
}

func validateManifestURL(raw string) error {
	if len(raw) > manifestURLMax {
		return fmt.Errorf("URL exceeds %d bytes", manifestURLMax)
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return errors.New("URL must not contain spaces or control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Opaque != "" {
		return errors.New("URL must be an absolute http or https URL")
	}
	if u.User != nil {
		return errors.New("URL must not carry credentials")
	}
	return nil
}

// containedPath verifies that rel is a clean relative forward-slash path
// strictly inside root after resolving every symlink component along rel.
func containedPath(root, rel string) (string, error) {
	if err := validateRelativeSlashPath(rel); err != nil {
		return "", err
	}
	realRoot, err := resolveRootDir(root)
	if err != nil {
		return "", err
	}

	cur := realRoot
	for _, seg := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, seg)
		resolved, err := catalogRealPath(cur)
		if err != nil {
			return "", fmt.Errorf("resolve path %q: %w", rel, err)
		}
		if !isStrictlyUnder(realRoot, resolved) {
			return "", fmt.Errorf("path %q escapes root", rel)
		}
		cur = resolved
	}
	return cur, nil
}

func resolveRootDir(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("root path is required")
	}
	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	realRoot, err := catalogRealPath(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	info, err := wsstate.Stat(realRoot)
	if err != nil {
		return "", fmt.Errorf("stat root: %w", err)
	}
	if !info.IsDir() {
		return "", errors.New("root must be a directory")
	}
	return realRoot, nil
}

func isStrictlyUnder(realRoot, target string) bool {
	return within(realRoot, target) && filepath.Clean(realRoot) != filepath.Clean(target)
}

func validateRelativeSlashPath(rel string) error {
	if rel == "" || strings.TrimSpace(rel) == "" {
		return errors.New("path must not be empty")
	}
	if !utf8.ValidString(rel) {
		return errors.New("path must be valid UTF-8")
	}
	if strings.ContainsRune(rel, 0) {
		return errors.New("path must not contain NUL bytes")
	}
	for _, r := range rel {
		if unicode.IsControl(r) {
			return errors.New("path must not contain control characters")
		}
	}
	if strings.ContainsRune(rel, '\\') {
		return errors.New("path must use forward slashes")
	}
	if strings.HasPrefix(rel, "/") {
		return errors.New("path must be relative")
	}
	if len(rel) >= 2 && rel[1] == ':' && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) {
		return errors.New("path must not contain a drive letter")
	}
	if rel == "." || rel == ".." {
		return errors.New("path must point inside root")
	}
	if path.Clean(rel) != rel {
		return errors.New("path must be clean")
	}
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return errors.New("path must be local and relative")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return fmt.Errorf("path contains disallowed segment %q", seg)
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return fmt.Errorf("path segment %q has disallowed trailing character", seg)
		}
		if manifestReservedName(seg) {
			return fmt.Errorf("path segment %q is a reserved device name", seg)
		}
	}
	return nil
}

func manifestReservedName(name string) bool {
	base, _, _ := strings.Cut(strings.ToLower(name), ".")
	switch base {
	case "con", "prn", "aux", "nul":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) &&
		base[3] >= '1' && base[3] <= '9'
}

// within reports inclusive containment; isStrictlyUnder excludes the root itself.
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
