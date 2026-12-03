package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsext"
)

const (
	extensionPanelFramePrefix = "/api/ext-panel/"
	extensionPanelCapTTL      = 15 * time.Minute
	extensionPanelMaxCaps     = 64
	extensionPanelFileCap     = 512 << 10
)

type extensionPanelGrant struct {
	cap       string
	channel   string
	pluginID  string
	panelID   string
	entry     string
	entryDir  string
	issuedAt  time.Time
	expiresAt time.Time
}

// extensionPanelStore holds short-lived, memory-only capability tokens bound to
// a specific installed extension panel. Zero disk I/O (performance.md).
type extensionPanelStore struct {
	mu     sync.Mutex
	grants map[string]extensionPanelGrant
	now    func() time.Time
}

func (s *extensionPanelStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func randomPanelHexToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *extensionPanelStore) issue(pluginID, panelID, entry string) (extensionPanelGrant, error) {
	capTok, err := randomPanelHexToken()
	if err != nil {
		return extensionPanelGrant{}, err
	}
	chTok, err := randomPanelHexToken()
	if err != nil {
		return extensionPanelGrant{}, err
	}
	now := s.clock()
	grant := extensionPanelGrant{
		cap:       capTok,
		channel:   chTok,
		pluginID:  pluginID,
		panelID:   panelID,
		entry:     entry,
		entryDir:  path.Dir(entry),
		issuedAt:  now,
		expiresAt: now.Add(extensionPanelCapTTL),
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grants == nil {
		s.grants = make(map[string]extensionPanelGrant, 8)
	}
	for k, g := range s.grants {
		if !now.Before(g.expiresAt) {
			delete(s.grants, k)
		}
	}
	for len(s.grants) >= extensionPanelMaxCaps {
		var oldestKey string
		var oldestTime time.Time
		for k, g := range s.grants {
			if oldestKey == "" || g.issuedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = g.issuedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.grants, oldestKey)
	}
	s.grants[capTok] = grant
	return grant, nil
}

func (s *extensionPanelStore) lookup(capTok string) (extensionPanelGrant, bool) {
	if len(capTok) != 32 {
		return extensionPanelGrant{}, false
	}
	now := s.clock()
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[capTok]
	if !ok {
		return extensionPanelGrant{}, false
	}
	if !now.Before(g.expiresAt) {
		delete(s.grants, capTok)
		return extensionPanelGrant{}, false
	}
	return g, true
}

func (s *extensionPanelStore) revoke(capTok, pluginID, panelID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[capTok]
	if !ok || g.pluginID != pluginID || g.panelID != panelID {
		return false
	}
	delete(s.grants, capTok)
	return true
}

func (s *extensionPanelStore) revokePlugin(pluginID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, g := range s.grants {
		if g.pluginID == pluginID {
			delete(s.grants, k)
		}
	}
}

func (s *extensionPanelStore) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grants = nil
}

// extensionPanelCapability reports a loopback read under the sandboxed
// extension panel capability route. Like previewCapability (fs_capability.go),
// opaque-origin sandboxed iframes send no cookies for relative subresources, so
// accessExempt admits this loopback-only GET/HEAD prefix and the handler
// enforces the short-lived capability, enabled-plugin check, and Fetch Metadata.
func extensionPanelCapability(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return localViewer(r) && strings.HasPrefix(r.URL.Path, extensionPanelFramePrefix)
}

// extensionPanelRuntimeContext is the strictly non-secret subset of runtime
// status exposed to a sandboxed UI panel.
type extensionPanelRuntimeContext struct {
	Running      bool                 `json:"running"`
	Status       string               `json:"status,omitempty"`
	Message      string               `json:"message,omitempty"`
	RetryAfterMS int64                `json:"retry_after_ms,omitempty"`
	Capabilities []string             `json:"capabilities,omitempty"`
	Limits       *wsext.AdapterLimits `json:"limits,omitempty"`
}

// extensionPanelContext is the strictly non-secret initial state delivered to a
// sandboxed UI panel via the host postMessage bridge. It never contains wscred
// secrets, runtime_session tokens, webhook secrets, auth status masks, receipts,
// or host filesystem paths.
type extensionPanelContext struct {
	PluginID         string                       `json:"plugin_id"`
	PanelID          string                       `json:"panel_id"`
	Name             string                       `json:"name"`
	Version          string                       `json:"version"`
	Enabled          bool                         `json:"enabled"`
	EffectiveRunMode string                       `json:"effective_run_mode"`
	Config           map[string]any               `json:"config"`
	Runtime          extensionPanelRuntimeContext `json:"runtime"`
}

func (d *Daemon) registerExtensionPanelRoutes(mux *http.ServeMux) {
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/panels/{panel_id}/session", d.handleExtensionPanelSession)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/panels/{panel_id}/revoke", d.handleExtensionPanelRevoke)
	mux.HandleFunc(extensionPanelFramePrefix+"{cap}/{path...}", d.handleExtensionPanelFrame)
}

func findManifestUIPanel(m ExtensionManifest, panelID string) (ExtensionUIPanel, bool) {
	for _, p := range m.UIPanels {
		if p.ID == panelID {
			return p, true
		}
	}
	return ExtensionUIPanel{}, false
}

func (d *Daemon) extensionIsEnabled(id string) bool {
	if d.extSupervisor != nil {
		if snap, ok := d.extSupervisor.Snapshot(id); ok {
			return snap.Enabled
		}
	}
	if d.extState != nil {
		if st, ok, err := d.extState.Get(id); err == nil && ok {
			return st.Enabled
		}
	}
	return false
}

func (d *Daemon) buildExtensionPanelContext(ext InstalledExtension, panel ExtensionUIPanel) extensionPanelContext {
	var snap wsext.PluginSnapshot
	if d.extSupervisor != nil {
		if s, ok := d.extSupervisor.Snapshot(ext.ID); ok {
			snap = s
		}
	}
	enabled := snap.Enabled
	effectiveMode := snap.RunMode
	nonSecretAllowed := map[string]struct{}{}
	if ext.Manifest.ConfigSchema != nil {
		for _, f := range ext.Manifest.ConfigSchema.Fields {
			if f.Type != "secret" && f.Type != "multiline_secret" {
				nonSecretAllowed[f.Key] = struct{}{}
			}
		}
	}
	cleanConfig := map[string]any{}
	if d.extState != nil {
		if st, ok, err := d.extState.Get(ext.ID); err == nil && ok {
			enabled = st.Enabled
			effectiveMode = st.EffectiveRunMode(ext.Manifest.RunMode)
			for k, v := range st.Config {
				if _, allowed := nonSecretAllowed[k]; allowed {
					cleanConfig[k] = v
				}
			}
		}
	}
	if effectiveMode == "" {
		if ext.Manifest.RunMode == wsext.RunModeOnDemand {
			effectiveMode = wsext.RunModeOnDemand
		} else {
			effectiveMode = wsext.RunModeBackground
		}
	}
	rt := extensionPanelRuntimeContext{
		Running:      snap.Running,
		Status:       snap.Status,
		Message:      snap.Message,
		RetryAfterMS: snap.RetryAfterMs,
		Capabilities: append([]string(nil), snap.Capabilities...),
	}
	cp := snap.Limits
	cp.SupportedReactions = append([]string(nil), snap.Limits.SupportedReactions...)
	rt.Limits = &cp
	return extensionPanelContext{
		PluginID:         ext.ID,
		PanelID:          panel.ID,
		Name:             ext.Manifest.Name,
		Version:          ext.Manifest.Version,
		Enabled:          enabled,
		EffectiveRunMode: effectiveMode,
		Config:           cleanConfig,
		Runtime:          rt,
	}
}

func escapedPanelEntryPath(entry string) string {
	segs := strings.Split(entry, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

func (d *Daemon) handleExtensionPanelSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	panelID := r.PathValue("panel_id")
	if validExtensionPanelID(panelID) != nil {
		companionWriteError(w, http.StatusNotFound, "panel not found")
		return
	}
	ext, found := d.findInstalledExtension(id)
	if !found {
		companionWriteError(w, http.StatusNotFound, "extension not found")
		return
	}
	panel, hasPanel := findManifestUIPanel(ext.Manifest, panelID)
	if !hasPanel {
		companionWriteError(w, http.StatusNotFound, "panel not found")
		return
	}
	if !d.extensionIsEnabled(id) {
		companionWriteError(w, http.StatusForbidden, "enable the extension before opening its UI panel")
		return
	}
	grant, err := d.extPanels.issue(id, panel.ID, panel.Entry)
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, "could not create panel session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cap":       grant.cap,
		"channel":   grant.channel,
		"frame_url": extensionPanelFramePrefix + grant.cap + "/" + escapedPanelEntryPath(panel.Entry),
		"panel":     panel,
		"context":   d.buildExtensionPanelContext(ext, panel),
	})
}

func (d *Daemon) handleExtensionPanelRevoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	panelID := r.PathValue("panel_id")
	if validExtensionPanelID(panelID) != nil {
		companionWriteError(w, http.StatusNotFound, "panel not found")
		return
	}
	var req struct {
		Cap string `json:"cap"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	revoked := d.extPanels.revoke(strings.TrimSpace(req.Cap), id, panelID)
	writeJSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}

func extensionPanelCSP(prefix string) string {
	return "sandbox allow-scripts; default-src 'none'" +
		"; script-src " + prefix + " 'unsafe-inline'" +
		"; style-src " + prefix + " 'unsafe-inline'" +
		"; img-src " + prefix + " data: blob:" +
		"; font-src " + prefix + " data:" +
		"; connect-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
}

func extensionPanelAssetMIME(relPath string) (string, bool) {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8", true
	case ".css":
		return "text/css; charset=utf-8", true
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8", true
	case ".json":
		return "application/json; charset=utf-8", true
	case ".svg":
		return "image/svg+xml", true
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".webp":
		return "image/webp", true
	case ".gif":
		return "image/gif", true
	case ".woff2":
		return "font/woff2", true
	case ".woff":
		return "font/woff", true
	default:
		return "", false
	}
}

func validateExtensionPanelAssetPath(relPath, entryDir string) (string, bool) {
	if relPath == "" || len(relPath) > companionArchivePathMax || strings.ContainsAny(relPath, "\\\x00") {
		return "", false
	}
	if companionRelativePath(relPath) != nil || relPath == "." {
		return "", false
	}
	if strings.EqualFold(relPath, extensionManifestName) {
		return "", false
	}
	if entryDir != "" && entryDir != "." {
		if !strings.HasPrefix(relPath, entryDir+"/") {
			return "", false
		}
	}
	for _, seg := range strings.Split(relPath, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || companionReservedName(seg) || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return "", false
		}
		for _, r := range seg {
			if unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune(";,?*#'\"", r) {
				return "", false
			}
		}
	}
	mime, ok := extensionPanelAssetMIME(relPath)
	return mime, ok
}

func (d *Daemon) handleExtensionPanelFrame(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !companionReadMethod(w, r) {
		return
	}
	if !capHost.MatchString(r.Host) || capRefused(r) {
		http.NotFound(w, r)
		return
	}
	capTok := r.PathValue("cap")
	relPath := r.PathValue("path")
	grant, ok := d.extPanels.lookup(capTok)
	if !ok {
		http.NotFound(w, r)
		return
	}
	// Verify active plugin registration and enabled state strictly from memory
	// (no O(N) disk scan of <config-home>/extensions/ on subresource GETs per
	// performance.md Rules 1 & 4). Disable, upgrade, and uninstall handlers
	// revoke active plugin capabilities immediately.
	if d.extSupervisor != nil {
		snap, exists := d.extSupervisor.Snapshot(grant.pluginID)
		if !exists || !snap.Enabled {
			d.extPanels.revokePlugin(grant.pluginID)
			http.NotFound(w, r)
			return
		}
	} else if !d.extensionIsEnabled(grant.pluginID) {
		d.extPanels.revokePlugin(grant.pluginID)
		http.NotFound(w, r)
		return
	}

	mime, ok := validateExtensionPanelAssetPath(relPath, grant.entryDir)
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := d.extensions.ReadPanelFile(d.companionOptions(), grant.pluginID, relPath, extensionPanelFileCap)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	// Keep the CSP source prefix strictly bounded to host + hex capability token
	// (never interpolating manifest-derived directory names into CSP headers).
	prefix := scheme + r.Host + extensionPanelFramePrefix + grant.cap + "/"

	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", extensionPanelCSP(prefix))
	if capCORS(r) {
		w.Header().Set("Access-Control-Allow-Origin", "null")
		w.Header().Set("Vary", "Origin")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// ReadPanelFile reads one static UI panel asset from <config-home>/extensions/<id>/<relPath>
// using pinned directory handles at every path segment so symlinks or reparse
// points can never escape the extension root.
func (s *ExtensionStore) ReadPanelFile(opts wsconfig.Options, id, relPath string, limit int) ([]byte, error) {
	if validExtensionID(id) != nil {
		return nil, fs.ErrNotExist
	}
	if limit <= 0 {
		limit = extensionPanelFileCap
	}
	paths, err := extensionPaths(opts)
	if err != nil {
		return nil, err
	}
	open := s.open
	if open == nil {
		open = openCompanionPackEntry
	}
	segs := strings.Split(relPath, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `\:`) {
			return nil, errors.New("unsafe panel file path")
		}
	}
	var cur companionPackFile
	root, err := open(nil, paths.extensions, true)
	if err == nil {
		defer root.Close()
		if !companionDirectory(root) {
			return nil, errors.New("extensions root is not a plain directory")
		}
		cur, err = open(root, id, true)
		if errors.Is(err, fs.ErrNotExist) {
			entries, listErr := root.ReadDir(-1)
			if listErr != nil {
				return nil, listErr
			}
			for _, entry := range entries {
				if strings.EqualFold(entry.Name(), id) {
					cur, err = open(root, entry.Name(), true)
					// An existing managed entry is authoritative even if it cannot be opened.
					if err != nil {
						return nil, err
					}
					break
				}
			}
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if cur == nil {
		s.mu.Lock()
		r, loadErr := s.loadLocalRegistryLocked(paths, false)
		var reg LocalExtensionRegistration
		var found bool
		if loadErr == nil {
			reg, found = r.registration(id)
		}
		s.mu.Unlock()
		if loadErr != nil {
			return nil, loadErr
		}
		if !found {
			return nil, fs.ErrNotExist
		}
		dir, err := normalizeLocalExtensionDir(reg.SourceDir, paths)
		if err != nil {
			return nil, err
		}
		if dir != reg.SourceDir {
			return nil, errors.New("registered local source resolves to a different directory")
		}
		cur, err = open(nil, dir, true)
		if err != nil {
			return nil, err
		}
	}
	defer func() {
		if cur != nil {
			_ = cur.Close()
		}
	}()
	if !companionDirectory(cur) {
		return nil, errors.New("extension dir is not a plain directory")
	}
	for _, seg := range segs[:len(segs)-1] {
		next, err := open(cur, seg, true)
		if err != nil {
			return nil, err
		}
		if !companionDirectory(next) {
			_ = next.Close()
			return nil, errors.New("panel subdir is not a plain directory")
		}
		_ = cur.Close()
		cur = next
	}
	return readCompanionLocalFile(open, cur, segs[len(segs)-1], limit)
}
