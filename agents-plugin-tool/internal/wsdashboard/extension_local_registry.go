package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const localRegistryFileName = "extensions-local.json"
const localRegistrySchemaVersion = 1

var ErrLocalRegistryNewerSchema = errors.New("extensions-local.json was written by a newer ws version")
var localExtensionScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+:`)

type LocalExtensionRegistration struct {
	ID           string                `json:"id"`
	SourceDir    string                `json:"source_dir"`
	RegisteredAt string                `json:"registered_at"`
	TrustConsent ExtensionTrustConsent `json:"trust_consent"`
}
type LocalExtensionInspectResult struct {
	Path              string            `json:"path"`
	Manifest          ExtensionManifest `json:"manifest"`
	ManifestSHA256    string            `json:"manifest_sha256"`
	AlreadyRegistered bool              `json:"already_registered"`
	ExistingSourceDir string            `json:"existing_source_dir"`
}

// The registry is type 5 recovery metadata, shared with external config editors.
// ExtensionStore.mu protects its memory-first snapshot; mutations reload first.
type localExtensionRegistry struct {
	path    string
	top     map[string]json.RawMessage
	entries map[string]json.RawMessage
	version int
}

func (s *ExtensionStore) loadLocalRegistryLocked(paths extensionInstallPaths, force bool) (*localExtensionRegistry, error) {
	path := filepath.Join(paths.home, localRegistryFileName)
	if !force && s.localReg != nil && s.localReg.path == path {
		return s.localReg, nil
	}
	r := &localExtensionRegistry{path: path, version: localRegistrySchemaVersion, top: map[string]json.RawMessage{}, entries: map[string]json.RawMessage{}}
	raw, err := wsstate.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err = json.Unmarshal(raw, &r.top); err != nil || r.top == nil {
			return nil, errors.New("invalid extensions-local.json")
		}
		if v, ok := r.top["schema_version"]; ok {
			if err = json.Unmarshal(v, &r.version); err != nil {
				return nil, err
			}
		}
		if v, ok := r.top["extensions"]; ok {
			if err = json.Unmarshal(v, &r.entries); err != nil || r.entries == nil {
				return nil, errors.New("invalid local extensions map")
			}
		}
		for key, v := range r.entries {
			var reg LocalExtensionRegistration
			if json.Unmarshal(v, &reg) != nil || validExtensionID(key) != nil || reg.ID != key {
				return nil, fmt.Errorf("invalid local registration %q", key)
			}
		}
	}
	s.localReg = r
	return r, nil
}
func (r *localExtensionRegistry) registration(id string) (LocalExtensionRegistration, bool) {
	for k, raw := range r.entries {
		if strings.EqualFold(k, id) {
			var reg LocalExtensionRegistration
			_ = json.Unmarshal(raw, &reg)
			return reg, true
		}
	}
	return LocalExtensionRegistration{}, false
}
func (r *localExtensionRegistry) writable() error {
	if r.version > localRegistrySchemaVersion {
		return fmt.Errorf("%w: %w", companionRefuse(http.StatusConflict, "local registry uses a newer schema"), ErrLocalRegistryNewerSchema)
	}
	return nil
}
func (s *ExtensionStore) prepareWriteLocked(paths extensionInstallPaths) (*localExtensionRegistry, error) {
	r, err := s.loadLocalRegistryLocked(paths, true)
	if err != nil {
		return nil, err
	}
	if err = r.writable(); err != nil {
		return nil, err
	}
	return r, nil
}
func (s *ExtensionStore) writeLocalRegistryLocked(r *localExtensionRegistry, entries map[string]json.RawMessage) error {
	top := map[string]json.RawMessage{}
	for k, v := range r.top {
		top[k] = v
	}
	top["schema_version"] = json.RawMessage("1")
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	top["extensions"] = raw
	raw, err = json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(r.path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(r.path), ".extensions-local-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(raw, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = wsstate.AtomicReplaceFile(f.Name(), r.path); err != nil {
		return err
	}
	s.localReg = &localExtensionRegistry{path: r.path, top: top, entries: entries, version: localRegistrySchemaVersion}
	return nil
}
func normalizeLocalExtensionDir(rawPath string, paths extensionInstallPaths) (string, error) {
	return normalizeLocalDataDir(rawPath, []string{paths.extensions, paths.staging}, "local extension path", "managed extension directories")
}

func normalizeLocalDataDir(rawPath string, excludedRoots []string, noun, managed string) (string, error) {
	if len(rawPath) > 4096 {
		return "", fmt.Errorf("%s exceeds 4096 bytes", noun)
	}
	rawPath = strings.Trim(rawPath, " ")
	bad := func() (string, error) {
		return "", fmt.Errorf("%s must be an absolute local directory outside %s", noun, managed)
	}
	if strings.TrimSpace(rawPath) == "" || !utf8.ValidString(rawPath) || len(rawPath) > 4096 || localExtensionScheme.MatchString(rawPath) || strings.Contains(rawPath, "://") || strings.HasPrefix(rawPath, `\`) || strings.HasPrefix(rawPath, "//") || !filepath.IsAbs(rawPath) {
		return bad()
	}
	for _, r := range rawPath {
		if unicode.IsControl(r) {
			return bad()
		}
	}
	dir, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return "", err
	}
	dir = filepath.Clean(dir)
	if strings.HasPrefix(dir, `\`) || strings.HasPrefix(dir, "//") {
		return bad()
	}
	if !filepath.IsAbs(dir) {
		return bad()
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if info.Mode().Type() != fs.ModeDir {
		return bad()
	}
	for _, root := range excludedRoots {
		root, _ = filepath.Abs(root)
		// Resolve existing ancestors too when the excluded directory is not created yet.
		tail := []string{}
		for {
			resolved, e := filepath.EvalSymlinks(root)
			if e == nil {
				root = resolved
				break
			}
			parent := filepath.Dir(root)
			if parent == root {
				break
			}
			tail = append(tail, filepath.Base(root))
			root = parent
		}
		for i := len(tail) - 1; i >= 0; i-- {
			root = filepath.Join(root, tail[i])
		}
		rel, e := filepath.Rel(root, dir)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return bad()
		}
	}
	return dir, nil
}
func inspectLocalExtensionDir(open companionPackOpen, dir, expectedID string) (ExtensionManifest, string, error) {
	if open == nil {
		open = openCompanionPackEntry
	}
	root, err := open(nil, dir, true)
	if err != nil {
		return ExtensionManifest{}, "", err
	}
	defer root.Close()
	if !companionDirectory(root) {
		return ExtensionManifest{}, "", errors.New("local extension root must be a plain directory")
	}
	read := func(name string) error {
		cur := root
		var held []companionPackFile
		defer func() {
			for i := len(held) - 1; i >= 0; i-- {
				_ = held[i].Close()
			}
		}()
		parts := strings.Split(name, "/")
		for i, seg := range parts {
			if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `\:`) {
				return errors.New("unsafe local extension file path")
			}
			f, e := open(cur, seg, i < len(parts)-1)
			if e != nil {
				return e
			}
			held = append(held, f)
			if i < len(parts)-1 && !companionDirectory(f) {
				return errors.New("local extension path must use plain directories")
			}
			cur = f
		}
		info, e := cur.Stat()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return errors.New("local extension reference must be a regular file")
		}
		return nil
	}
	raw, err := readCompanionLocalFile(open, root, extensionManifestName, extensionManifestCap)
	if err != nil {
		return ExtensionManifest{}, "", err
	}
	m, err := validateExtensionManifest(raw, expectedID, nil)
	if err != nil {
		return m, "", err
	}
	refs := []string{}
	if m.Runtime == extensionRuntimePython {
		refs = append(refs, m.Entrypoint)
	} else if len(m.Command) > 0 && strings.Contains(m.Command[0], "/") {
		refs = append(refs, m.Command[0])
	}
	for _, p := range m.UIPanels {
		refs = append(refs, p.Entry)
	}
	for _, ref := range refs {
		if err = read(ref); err != nil {
			return m, "", fmt.Errorf("%s: %w", ref, err)
		}
	}
	hash := sha256.Sum256(raw)
	return m, hex.EncodeToString(hash[:]), nil
}

// localDirectoriesLocked reads the managed directory inventory only.
func (s *ExtensionStore) localDirectoriesLocked(paths extensionInstallPaths) (map[string]bool, error) {
	if err := s.checkExtensionsRoot(paths); err != nil {
		return nil, err
	}
	dirs, err := s.localDirs(paths)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for id := range dirs.folded {
		out[id] = true
	}
	return out, nil
}
func (s *ExtensionStore) inspectLocalLocked(paths extensionInstallPaths, rawPath string, r *localExtensionRegistry) (LocalExtensionInspectResult, error) {
	var out LocalExtensionInspectResult
	dir, err := normalizeLocalExtensionDir(rawPath, paths)
	if err != nil {
		return out, companionRefuse(400, "%s", err)
	}
	m, hash, err := inspectLocalExtensionDir(s.open, dir, "")
	if err != nil {
		return out, companionRefuse(400, "%s", err)
	}
	if err := s.checkExtensionsRoot(paths); err != nil {
		return out, err
	}
	dirs, err := s.localDirs(paths)
	if err != nil {
		return out, err
	}
	if _, ok := dirs.folded[strings.ToLower(m.ID)]; ok {
		return out, companionRefuse(409, "extension ID collides with an installed directory")
	}
	old, exists := r.registration(m.ID)
	count := dirs.visited
	for id := range r.entries {
		if _, shadowed := dirs.folded[strings.ToLower(id)]; !shadowed && !strings.EqualFold(id, m.ID) {
			count++
		}
	}
	if count >= extensionMaxInstalled {
		return out, companionRefuse(409, "extension limit reached")
	}
	return LocalExtensionInspectResult{Path: dir, Manifest: m, ManifestSHA256: hash, AlreadyRegistered: exists, ExistingSourceDir: old.SourceDir}, nil
}
func (s *ExtensionStore) InspectLocal(opts wsconfig.Options, rawPath string) (LocalExtensionInspectResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	paths, err := extensionPaths(opts)
	if err != nil {
		return LocalExtensionInspectResult{}, err
	}
	r, err := s.loadLocalRegistryLocked(paths, false)
	if err != nil {
		return LocalExtensionInspectResult{}, err
	}
	return s.inspectLocalLocked(paths, rawPath, r)
}
func synthesizeLocalExtensionReceipt(reg LocalExtensionRegistration, m ExtensionManifest) *ExtensionReceipt {
	return &ExtensionReceipt{Kind: extensionReceiptKind, Source: reg.SourceDir, SourceKind: "local_dir", Version: m.Version, InstalledAt: reg.RegisteredAt, TrustConsent: reg.TrustConsent}
}
func (s *ExtensionStore) RegisterLocal(opts wsconfig.Options, rawPath string, trustConsent bool, expectedManifestSHA256 string) (InstalledExtension, bool, error) {
	if !trustConsent {
		return InstalledExtension{}, false, companionRefuse(400, "%s", errExtensionTrustConsentRequired.Error())
	}
	if !companionSHA256.MatchString(expectedManifestSHA256) {
		return InstalledExtension{}, false, companionRefuse(400, "expected_manifest_sha256 must be 64 lowercase hex characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	paths, err := extensionPaths(opts)
	if err != nil {
		return InstalledExtension{}, false, err
	}
	r, err := s.prepareWriteLocked(paths)
	if err != nil {
		return InstalledExtension{}, false, err
	}
	if err = r.writable(); err != nil {
		return InstalledExtension{}, false, err
	}
	out, err := s.inspectLocalLocked(paths, rawPath, r)
	if err != nil {
		return InstalledExtension{}, false, err
	}
	if !strings.EqualFold(out.ManifestSHA256, expectedManifestSHA256) {
		return InstalledExtension{}, false, companionRefuse(409, "ws-extension.json changed since inspect; inspect again before confirming")
	}
	now := s.clock().UTC().Format(time.RFC3339)
	reg := LocalExtensionRegistration{ID: out.Manifest.ID, SourceDir: out.Path, RegisteredAt: now, TrustConsent: ExtensionTrustConsent{GrantedAt: now, ManifestSHA256: out.ManifestSHA256, Runtime: out.Manifest.Runtime, Entrypoint: out.Manifest.Entrypoint, Command: out.Manifest.Command}}
	fields := map[string]json.RawMessage{}
	if old, ok := r.entries[reg.ID]; ok {
		_ = json.Unmarshal(old, &fields)
	}
	encoded, _ := json.Marshal(reg)
	var fresh map[string]json.RawMessage
	_ = json.Unmarshal(encoded, &fresh)
	for k, v := range fresh {
		fields[k] = v
	}
	entries := map[string]json.RawMessage{}
	for k, v := range r.entries {
		entries[k] = v
	}
	entries[reg.ID], err = json.Marshal(fields)
	if err != nil {
		return InstalledExtension{}, false, err
	}
	if err = s.writeLocalRegistryLocked(r, entries); err != nil {
		return InstalledExtension{}, false, err
	}
	return InstalledExtension{ID: reg.ID, Dir: reg.SourceDir, Manifest: out.Manifest, Receipt: synthesizeLocalExtensionReceipt(reg, out.Manifest), LocalDev: true}, out.AlreadyRegistered, nil
}
func (s *ExtensionStore) UnregisterLocal(opts wsconfig.Options, id string) (bool, error) {
	if err := validExtensionID(id); err != nil {
		return false, companionRefuse(400, "%s", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	paths, err := extensionPaths(opts)
	if err != nil {
		return false, err
	}
	return s.unregisterLocalLocked(paths, id)
}

func (s *ExtensionStore) unregisterLocalLocked(paths extensionInstallPaths, id string) (shadowed bool, err error) {
	r, err := s.prepareWriteLocked(paths)
	if err != nil {
		return false, err
	}
	if err = r.writable(); err != nil {
		return false, err
	}
	reg, ok := r.registration(id)
	if !ok {
		return false, companionRefuse(404, "local-dev extension not found")
	}
	dirs, err := s.localDirectoriesLocked(paths)
	if err != nil {
		return false, err
	}
	entries := map[string]json.RawMessage{}
	for k, v := range r.entries {
		if k != reg.ID {
			entries[k] = v
		}
	}
	return dirs[strings.ToLower(id)], s.writeLocalRegistryLocked(r, entries)
}
func (s *ExtensionStore) RefreshLocalSpec(opts wsconfig.Options, id string) (ExtensionManifest, wsext.PluginSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	paths, err := extensionPaths(opts)
	if err != nil {
		return ExtensionManifest{}, wsext.PluginSpec{}, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
	}
	r, err := s.loadLocalRegistryLocked(paths, false)
	if err != nil {
		return ExtensionManifest{}, wsext.PluginSpec{}, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
	}
	reg, ok := r.registration(id)
	if !ok {
		return ExtensionManifest{}, wsext.PluginSpec{}, companionRefuse(404, "local-dev extension not found")
	}
	dirs, err := s.localDirectoriesLocked(paths)
	if err != nil {
		return ExtensionManifest{}, wsext.PluginSpec{}, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
	}
	if dirs[strings.ToLower(id)] {
		return ExtensionManifest{}, wsext.PluginSpec{}, companionRefuse(409, "local extension is shadowed")
	}
	dir, err := normalizeLocalExtensionDir(reg.SourceDir, paths)
	if err != nil {
		return ExtensionManifest{}, wsext.PluginSpec{}, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
	}
	if dir != reg.SourceDir {
		return ExtensionManifest{}, wsext.PluginSpec{}, fmt.Errorf("%w: registered local source resolves to a different directory; inspect and register it again", wsext.ErrPluginSpecInvalid)
	}
	m, _, err := inspectLocalExtensionDir(s.open, dir, reg.ID)
	if err != nil {
		return m, wsext.PluginSpec{}, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
	}
	return m, ToExtensionPluginSpec(InstalledExtension{ID: reg.ID, Dir: dir, Manifest: m, LocalDev: true, Receipt: synthesizeLocalExtensionReceipt(reg, m)}), nil
}
func (s *ExtensionStore) RefreshLocalSpecForStart(opts wsconfig.Options, spec wsext.PluginSpec) (wsext.PluginSpec, error) {
	s.mu.Lock()
	r := s.localReg
	if r == nil {
		paths, err := extensionPaths(opts)
		if err != nil {
			s.mu.Unlock()
			return spec, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
		}
		r, err = s.loadLocalRegistryLocked(paths, false)
		if err != nil {
			s.mu.Unlock()
			return spec, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
		}
	}
	var reg LocalExtensionRegistration
	var ok bool
	if r != nil {
		reg, ok = r.registration(spec.ID)
	}
	s.mu.Unlock()
	if !ok || reg.SourceDir != spec.Dir {
		return spec, nil
	}
	_, next, err := s.RefreshLocalSpec(opts, spec.ID)
	if err != nil {
		if errors.Is(err, wsext.ErrPluginSpecInvalid) {
			return spec, err
		}
		return spec, fmt.Errorf("%w: %s", wsext.ErrPluginSpecInvalid, err)
	}
	return next, nil
}
