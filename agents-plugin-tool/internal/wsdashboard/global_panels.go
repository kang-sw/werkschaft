package wsdashboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Machine-global pinned gallery panels and saved launcher presets (shared
// across sessions, worktrees, browsers, ports, and reloads). Unknown JSON
// fields survive read/modify/write; fallback schema_version > 1 keeps RAM
// reads working while refusing writes.
const (
	globalPanelsSchemaVersion = 1
	globalPanelsEvent         = "global-panels"
	globalPanelsRoute         = "/api/gallery/global-panels"
	globalPanelsBodyLimit     = 64 << 10 // 65536 bytes

	maxGlobalPanels          = 32
	maxGlobalLaunchPresets   = 32
	maxGlobalPanelTitleBytes = 200
	maxGlobalPanelPathBytes  = 4096
	maxGlobalPanelURLBytes   = 2048
	maxGlobalPanelTextBytes  = 16384
)

var (
	// ErrGlobalPanelNotFound reports that a requested panel or preset ID was absent.
	ErrGlobalPanelNotFound = errors.New("global panel or preset not found")
	// ErrGlobalPanelValidation reports invalid request payload, kind, bounds, or order.
	ErrGlobalPanelValidation = errors.New("invalid global panel request")
	// ErrGlobalPanelReadOnly reports a write refused due to schema_version > 1 or load failure.
	ErrGlobalPanelReadOnly = errors.New("global panels store is read-only")

	globalPanelKindRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	globalPanelIDRe   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

// GlobalPanel is one machine-global pinned gallery panel wire object.
type GlobalPanel struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"`
	Title           string          `json:"title"`
	SourceWorkspace string          `json:"source_workspace"`
	Data            json.RawMessage `json:"data"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
}

// GlobalLaunchPreset is one machine-global saved launcher preset wire object.
type GlobalLaunchPreset struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"`
	Label           string          `json:"label"`
	SourceWorkspace string          `json:"source_workspace"`
	Data            json.RawMessage `json:"data"`
	CreatedAt       string          `json:"created_at"`
}

type globalPanelsSnapshot struct {
	Panels  []GlobalPanel        `json:"panels"`
	Presets []GlobalLaunchPreset `json:"presets"`
	Rev     uint64               `json:"rev"`
}

type globalPanelsResponse struct {
	OK       bool                 `json:"ok,omitempty"`
	Panel    *GlobalPanel         `json:"panel,omitempty"`
	Preset   *GlobalLaunchPreset  `json:"preset,omitempty"`
	Panels   []GlobalPanel        `json:"panels"`
	Presets  []GlobalLaunchPreset `json:"presets"`
	Rev      uint64               `json:"rev"`
	Writable bool                 `json:"writable"`
}

type globalPanelsDoc struct {
	fields  map[string]json.RawMessage
	panels  []map[string]json.RawMessage
	presets []map[string]json.RawMessage
}

type cachedGlobalPanelItem struct {
	id              string
	kind            string
	sourceWorkspace string
	fields          map[string]json.RawMessage
}

type cachedGlobalPresetItem struct {
	id     string
	kind   string
	fields map[string]json.RawMessage
}

type cachedGlobalPanels struct {
	schemaVersion int
	fields        map[string]json.RawMessage
	panels        []cachedGlobalPanelItem
	presets       []cachedGlobalPresetItem
	rev           uint64
	loadErr       error
}

type globalPanelEventHub struct {
	mu      sync.Mutex
	seq     uint64
	rev     uint64
	payload []byte
	wake    chan struct{}
}

func (h *globalPanelEventHub) current() (uint64, []byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.seq, h.payload, h.wake
}

func (h *globalPanelEventHub) publish(rev uint64, payload []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.payload != nil && rev <= h.rev {
		return false
	}
	h.rev = rev
	h.seq++
	h.payload = payload
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
	return true
}

func globalPanelsFile(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "global-panels.json")
}

func newGlobalPanelID(prefix string) (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

func setJSONField(m map[string]json.RawMessage, k string, v any) {
	m[k], _ = json.Marshal(v)
}

func jsonStringField(m map[string]json.RawMessage, k string) string {
	var s string
	_ = json.Unmarshal(m[k], &s)
	return s
}

func jsonDataField(m map[string]json.RawMessage) json.RawMessage {
	if raw := bytes.TrimSpace(m["data"]); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		return append(json.RawMessage(nil), raw...)
	}
	return json.RawMessage(`{}`)
}

func (cg *cachedGlobalPanels) readOnly() bool {
	return cg != nil && (cg.loadErr != nil || cg.schemaVersion > globalPanelsSchemaVersion)
}

func (cg *cachedGlobalPanels) snapshot() globalPanelsSnapshot {
	snap := globalPanelsSnapshot{
		Panels:  make([]GlobalPanel, 0),
		Presets: make([]GlobalLaunchPreset, 0),
	}
	if cg == nil {
		return snap
	}
	snap.Rev = cg.rev
	for _, it := range cg.panels {
		if p, ok := projectGlobalPanel(it); ok {
			snap.Panels = append(snap.Panels, p)
		}
	}
	for _, it := range cg.presets {
		if p, ok := projectGlobalPreset(it); ok {
			snap.Presets = append(snap.Presets, p)
		}
	}
	return snap
}

func projectGlobalPanel(it cachedGlobalPanelItem) (GlobalPanel, bool) {
	if it.fields == nil {
		return GlobalPanel{}, false
	}
	p := GlobalPanel{
		ID:              it.id,
		Kind:            it.kind,
		Title:           jsonStringField(it.fields, "title"),
		SourceWorkspace: it.sourceWorkspace,
		Data:            jsonDataField(it.fields),
		CreatedAt:       jsonStringField(it.fields, "created_at"),
		UpdatedAt:       jsonStringField(it.fields, "updated_at"),
	}
	if p.ID == "" {
		p.ID = jsonStringField(it.fields, "id")
	}
	if p.Kind == "" {
		p.Kind = jsonStringField(it.fields, "kind")
	}
	if _, ok := it.fields["source_workspace"]; ok {
		p.SourceWorkspace = jsonStringField(it.fields, "source_workspace")
	}
	if p.ID == "" || p.Kind == "" {
		return GlobalPanel{}, false
	}
	return p, true
}

func projectGlobalPreset(it cachedGlobalPresetItem) (GlobalLaunchPreset, bool) {
	if it.fields == nil {
		return GlobalLaunchPreset{}, false
	}
	p := GlobalLaunchPreset{
		ID:              it.id,
		Kind:            it.kind,
		Label:           jsonStringField(it.fields, "label"),
		SourceWorkspace: jsonStringField(it.fields, "source_workspace"),
		Data:            jsonDataField(it.fields),
		CreatedAt:       jsonStringField(it.fields, "created_at"),
	}
	if p.ID == "" {
		p.ID = jsonStringField(it.fields, "id")
	}
	if p.Kind == "" {
		p.Kind = jsonStringField(it.fields, "kind")
	}
	if p.ID == "" || p.Kind == "" {
		return GlobalLaunchPreset{}, false
	}
	return p, true
}

func decodeBodyFields(body []byte) map[string]json.RawMessage {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil
	}
	return fields
}

func decodeGlobalPanelRows(rows []wsmeta.GlobalPanelRow) []cachedGlobalPanelItem {
	items := make([]cachedGlobalPanelItem, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		fields := decodeBodyFields(row.Body)
		if fields == nil {
			continue
		}
		id, kind, sw := row.PanelID, row.Kind, row.SourceWorkspace
		if id == "" {
			id = jsonStringField(fields, "id")
		}
		if kind == "" {
			kind = jsonStringField(fields, "kind")
		}
		if sw == "" {
			sw = jsonStringField(fields, "source_workspace")
		}
		if id == "" || kind == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, cachedGlobalPanelItem{id: id, kind: kind, sourceWorkspace: sw, fields: fields})
	}
	return items
}

func decodeGlobalPresetRows(rows []wsmeta.GlobalLaunchPresetRow) []cachedGlobalPresetItem {
	items := make([]cachedGlobalPresetItem, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		fields := decodeBodyFields(row.Body)
		if fields == nil {
			continue
		}
		id, kind := row.PresetID, row.Kind
		if id == "" {
			id = jsonStringField(fields, "id")
		}
		if kind == "" {
			kind = jsonStringField(fields, "kind")
		}
		if id == "" || kind == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, cachedGlobalPresetItem{id: id, kind: kind, fields: fields})
	}
	return items
}

// loadGlobalPanelsFromMeta populates the RAM-backed global panel/preset cache
// once at daemon startup from the wsmeta snapshot.
func (d *Daemon) loadGlobalPanelsFromMeta(snap *wsmeta.Snapshot) {
	cg := &cachedGlobalPanels{schemaVersion: globalPanelsSchemaVersion}
	if snap != nil {
		cg.panels = decodeGlobalPanelRows(snap.GlobalPanels)
		cg.presets = decodeGlobalPresetRows(snap.GlobalLaunchPresets)
	}
	d.globalPanelsMu.Lock()
	d.globalPanels = cg
	d.globalPanelsMu.Unlock()
}

// loadGlobalPanelsFallback populates the RAM cache in d.meta == nil mode from
// <dir>/global-panels.json without creating the file when absent.
func (d *Daemon) loadGlobalPanelsFallback() {
	d.globalPanelsMu.Lock()
	defer d.globalPanelsMu.Unlock()
	d.ensureGlobalPanelsFallbackLocked()
}

func (d *Daemon) ensureGlobalPanelsLocked() {
	if d.globalPanels != nil {
		return
	}
	if d.meta != nil {
		d.globalPanels = &cachedGlobalPanels{schemaVersion: globalPanelsSchemaVersion}
		return
	}
	d.ensureGlobalPanelsFallbackLocked()
}

func (d *Daemon) ensureGlobalPanelsFallbackLocked() {
	cg := &cachedGlobalPanels{
		schemaVersion: globalPanelsSchemaVersion,
		fields:        map[string]json.RawMessage{},
	}
	file := globalPanelsFile(d.dir)
	if file == "" {
		d.globalPanels = cg
		return
	}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		d.globalPanels = cg
		return
	}
	if err != nil {
		cg.loadErr = err
		d.globalPanels = cg
		return
	}
	doc, parseErr := parseGlobalPanelsDocBytes(raw)
	if parseErr != nil {
		cg.loadErr = parseErr
		d.globalPanels = cg
		return
	}
	var ver int
	_ = json.Unmarshal(doc.fields["schema_version"], &ver)
	if ver > 0 {
		cg.schemaVersion = ver
	}
	cg.fields = doc.fields
	cg.panels = panelItemsFromDocMaps(doc.panels)
	cg.presets = presetItemsFromDocMaps(doc.presets)
	d.globalPanels = cg
}

func panelItemsFromDocMaps(rawItems []map[string]json.RawMessage) []cachedGlobalPanelItem {
	items := make([]cachedGlobalPanelItem, 0, len(rawItems))
	seen := make(map[string]bool, len(rawItems))
	for _, fields := range rawItems {
		if fields == nil {
			continue
		}
		id, kind, sw := jsonStringField(fields, "id"), jsonStringField(fields, "kind"), jsonStringField(fields, "source_workspace")
		if id == "" || kind == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, cachedGlobalPanelItem{id: id, kind: kind, sourceWorkspace: sw, fields: fields})
	}
	return items
}

func presetItemsFromDocMaps(rawItems []map[string]json.RawMessage) []cachedGlobalPresetItem {
	items := make([]cachedGlobalPresetItem, 0, len(rawItems))
	seen := make(map[string]bool, len(rawItems))
	for _, fields := range rawItems {
		if fields == nil {
			continue
		}
		id, kind := jsonStringField(fields, "id"), jsonStringField(fields, "kind")
		if id == "" || kind == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, cachedGlobalPresetItem{id: id, kind: kind, fields: fields})
	}
	return items
}

func parseGlobalPanelsDocBytes(raw []byte) (globalPanelsDoc, error) {
	doc := globalPanelsDoc{
		fields:  map[string]json.RawMessage{},
		panels:  []map[string]json.RawMessage{},
		presets: []map[string]json.RawMessage{},
	}
	if err := json.Unmarshal(raw, &doc.fields); err != nil || doc.fields == nil {
		return doc, fmt.Errorf("invalid global panels document")
	}
	var version int
	if err := json.Unmarshal(doc.fields["schema_version"], &version); err != nil || version < 1 {
		return doc, fmt.Errorf("invalid global panels schema_version")
	}
	if rawPanels := bytes.TrimSpace(doc.fields["panels"]); len(rawPanels) != 0 && !bytes.Equal(rawPanels, []byte("null")) {
		if err := json.Unmarshal(rawPanels, &doc.panels); err != nil {
			return doc, err
		}
	}
	if rawPresets := bytes.TrimSpace(doc.fields["presets"]); len(rawPresets) != 0 && !bytes.Equal(rawPresets, []byte("null")) {
		if err := json.Unmarshal(rawPresets, &doc.presets); err != nil {
			return doc, err
		}
	}
	return doc, nil
}

func (cg *cachedGlobalPanels) saveFallback(dir string) error {
	file := globalPanelsFile(dir)
	if file == "" {
		return nil
	}
	if cg.schemaVersion > globalPanelsSchemaVersion {
		return fmt.Errorf("%w: schema_version %d is newer than supported %d", ErrGlobalPanelReadOnly, cg.schemaVersion, globalPanelsSchemaVersion)
	}
	panels := make([]map[string]json.RawMessage, 0, len(cg.panels))
	for _, it := range cg.panels {
		panels = append(panels, it.fields)
	}
	presets := make([]map[string]json.RawMessage, 0, len(cg.presets))
	for _, it := range cg.presets {
		presets = append(presets, it.fields)
	}
	fields := cg.fields
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	setJSONField(fields, "schema_version", globalPanelsSchemaVersion)
	setJSONField(fields, "panels", panels)
	setJSONField(fields, "presets", presets)
	raw, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	parent := filepath.Dir(file)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	return writePrivateFile(parent, filepath.Base(file), append(raw, '\n'))
}

func (d *Daemon) notifyGlobalPanelsChanged(snap globalPanelsSnapshot) {
	if d == nil {
		return
	}
	if payload, err := json.Marshal(snap); err == nil {
		d.globalPanelsHub.publish(snap.Rev, payload)
	}
}

func validateGlobalPanelKind(kind string) error {
	switch kind {
	case "web", "explorer", "preview", "scratchpad":
		return nil
	case "terminal", "panel", "topic":
		return fmt.Errorf("%w: kind %q is session-only", ErrGlobalPanelValidation, kind)
	}
	if !globalPanelKindRe.MatchString(kind) {
		return fmt.Errorf("%w: invalid panel kind %q", ErrGlobalPanelValidation, kind)
	}
	return nil
}

func validateGlobalPresetKind(kind string) error {
	switch kind {
	case "url", "file", "folder":
		return nil
	default:
		return fmt.Errorf("%w: invalid preset kind %q", ErrGlobalPanelValidation, kind)
	}
}

func validateGlobalID(id string) error {
	if !globalPanelIDRe.MatchString(id) {
		return fmt.Errorf("%w: invalid id %q", ErrGlobalPanelValidation, id)
	}
	return nil
}

func validateSourceWorkspace(sw string) (string, error) {
	sw = strings.TrimSpace(sw)
	if len(sw) > maxGlobalPanelPathBytes || strings.ContainsRune(sw, 0) {
		return "", fmt.Errorf("%w: invalid source_workspace", ErrGlobalPanelValidation)
	}
	return sw, nil
}

func validateHTTPURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxGlobalPanelURLBytes {
		return "", fmt.Errorf("%w: url must be 1-%d bytes", ErrGlobalPanelValidation, maxGlobalPanelURLBytes)
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x1f || s[i] == 0x7f {
			return "", fmt.Errorf("%w: url contains control characters", ErrGlobalPanelValidation)
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" {
		return "", fmt.Errorf("%w: malformed url", ErrGlobalPanelValidation)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("%w: url must use http or https with a host", ErrGlobalPanelValidation)
	}
	return s, nil
}

func validateAbsHostPath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxGlobalPanelPathBytes || strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("%w: invalid absolute root path", ErrGlobalPanelValidation)
	}
	native := filepath.FromSlash(s)
	if !filepath.IsAbs(native) {
		return "", fmt.Errorf("%w: root must be an absolute host path", ErrGlobalPanelValidation)
	}
	return filepath.ToSlash(filepath.Clean(native)), nil
}

func validateRelCleanPath(raw string, required bool) (string, error) {
	if len(raw) > maxGlobalPanelPathBytes || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: invalid relative path", ErrGlobalPanelValidation)
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		if required {
			return "", fmt.Errorf("%w: path is required", ErrGlobalPanelValidation)
		}
		return "", nil
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if strings.HasPrefix(s, "/") || filepath.IsAbs(filepath.FromSlash(raw)) || (len(s) >= 2 && s[1] == ':') {
		return "", fmt.Errorf("%w: path must be relative", ErrGlobalPanelValidation)
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path traversal is not allowed", ErrGlobalPanelValidation)
		}
	}
	cleaned := path.Clean(s)
	if cleaned == "." {
		if required {
			return "", fmt.Errorf("%w: path is required", ErrGlobalPanelValidation)
		}
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: path traversal is not allowed", ErrGlobalPanelValidation)
	}
	return cleaned, nil
}

func decodeJSONObject(raw json.RawMessage, allowEmpty bool) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		if allowEmpty {
			return map[string]json.RawMessage{}, nil
		}
		return nil, fmt.Errorf("%w: data object is required", ErrGlobalPanelValidation)
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: data must be a JSON object", ErrGlobalPanelValidation)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &m); err != nil || m == nil {
		return nil, fmt.Errorf("%w: malformed data object", ErrGlobalPanelValidation)
	}
	return m, nil
}

func unmarshalOptionalString(m map[string]json.RawMessage, key string) (string, bool, error) {
	raw, ok := m[key]
	if !ok {
		return "", false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false, nil
	}
	var val string
	if err := json.Unmarshal(trimmed, &val); err != nil {
		return "", true, fmt.Errorf("%w: %s must be a string", ErrGlobalPanelValidation, key)
	}
	return val, true, nil
}

func validateWebData(m map[string]json.RawMessage) (json.RawMessage, error) {
	if pathVal, present, err := unmarshalOptionalString(m, "path"); err != nil {
		return nil, err
	} else if present && strings.TrimSpace(pathVal) != "" {
		return nil, fmt.Errorf("%w: global web panel does not accept path targets", ErrGlobalPanelValidation)
	}
	delete(m, "path")
	rawURL, present, err := unmarshalOptionalString(m, "url")
	if err != nil || !present {
		return nil, fmt.Errorf("%w: web url is required", ErrGlobalPanelValidation)
	}
	cleanURL, err := validateHTTPURL(rawURL)
	if err != nil {
		return nil, err
	}
	setJSONField(m, "url", cleanURL)
	return json.Marshal(m)
}

func validateExplorerData(m map[string]json.RawMessage) (json.RawMessage, error) {
	rawRoot, present, err := unmarshalOptionalString(m, "root")
	if err != nil || !present {
		return nil, fmt.Errorf("%w: explorer root is required", ErrGlobalPanelValidation)
	}
	cleanRoot, err := validateAbsHostPath(rawRoot)
	if err != nil {
		return nil, err
	}
	rawDir, _, err := unmarshalOptionalString(m, "dir")
	if err != nil {
		return nil, err
	}
	cleanDir, err := validateRelCleanPath(rawDir, false)
	if err != nil {
		return nil, err
	}
	setJSONField(m, "root", cleanRoot)
	setJSONField(m, "dir", cleanDir)
	return json.Marshal(m)
}

func validatePreviewData(m map[string]json.RawMessage) (json.RawMessage, error) {
	if rawOut, hasOut := m["out"]; hasOut {
		trimmed := bytes.TrimSpace(rawOut)
		if !bytes.Equal(trimmed, []byte("false")) && !bytes.Equal(trimmed, []byte("null")) &&
			!bytes.Equal(trimmed, []byte(`""`)) && !bytes.Equal(trimmed, []byte("0")) {
			return nil, fmt.Errorf("%w: outside-link previews cannot be global", ErrGlobalPanelValidation)
		}
		delete(m, "out")
	}
	rawRoot, present, err := unmarshalOptionalString(m, "root")
	if err != nil || !present {
		return nil, fmt.Errorf("%w: preview root is required", ErrGlobalPanelValidation)
	}
	cleanRoot, err := validateAbsHostPath(rawRoot)
	if err != nil {
		return nil, err
	}
	rawPath, present, err := unmarshalOptionalString(m, "path")
	if err != nil || !present {
		return nil, fmt.Errorf("%w: preview path is required", ErrGlobalPanelValidation)
	}
	cleanPath, err := validateRelCleanPath(rawPath, true)
	if err != nil {
		return nil, err
	}
	setJSONField(m, "root", cleanRoot)
	setJSONField(m, "path", cleanPath)
	return json.Marshal(m)
}

func validateScratchpadData(m map[string]json.RawMessage, topTitle string, topTitleExplicit bool) (json.RawMessage, string, error) {
	dataTitle, hasDataTitle, err := unmarshalOptionalString(m, "title")
	if err != nil {
		return nil, "", err
	}
	dataTitle = strings.TrimSpace(dataTitle)
	if len(dataTitle) > maxGlobalPanelTitleBytes {
		return nil, "", fmt.Errorf("%w: scratchpad title exceeds %d bytes", ErrGlobalPanelValidation, maxGlobalPanelTitleBytes)
	}
	text, _, err := unmarshalOptionalString(m, "text")
	if err != nil {
		return nil, "", err
	}
	if len(text) > maxGlobalPanelTextBytes || !utf8.ValidString(text) {
		return nil, "", fmt.Errorf("%w: scratchpad text exceeds %d UTF-8 bytes", ErrGlobalPanelValidation, maxGlobalPanelTextBytes)
	}
	resolvedTitle := topTitle
	if topTitleExplicit {
		if topTitle == "" && hasDataTitle && dataTitle != "" {
			resolvedTitle = dataTitle
		}
	} else if hasDataTitle {
		resolvedTitle = dataTitle
	}
	setJSONField(m, "title", resolvedTitle)
	setJSONField(m, "text", text)
	encoded, err := json.Marshal(m)
	return encoded, resolvedTitle, err
}

func validatePanelPayload(kind string, rawData json.RawMessage, topTitle string, topTitleExplicit bool) (json.RawMessage, string, error) {
	if err := validateGlobalPanelKind(kind); err != nil {
		return nil, "", err
	}
	m, err := decodeJSONObject(rawData, kind == "scratchpad")
	if err != nil {
		return nil, "", err
	}
	switch kind {
	case "web":
		enc, err := validateWebData(m)
		return enc, topTitle, err
	case "explorer":
		enc, err := validateExplorerData(m)
		return enc, topTitle, err
	case "preview":
		enc, err := validatePreviewData(m)
		return enc, topTitle, err
	case "scratchpad":
		return validateScratchpadData(m, topTitle, topTitleExplicit)
	default:
		var compact bytes.Buffer
		if err := json.Compact(&compact, rawData); err != nil {
			return nil, "", fmt.Errorf("%w: malformed custom data", ErrGlobalPanelValidation)
		}
		if compact.Len() > maxGlobalPanelTextBytes {
			return nil, "", fmt.Errorf("%w: custom panel data exceeds %d bytes", ErrGlobalPanelValidation, maxGlobalPanelTextBytes)
		}
		return json.RawMessage(compact.Bytes()), topTitle, nil
	}
}

func validatePresetPayload(kind string, rawData json.RawMessage) (json.RawMessage, error) {
	if err := validateGlobalPresetKind(kind); err != nil {
		return nil, err
	}
	m, err := decodeJSONObject(rawData, false)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "url":
		return validateWebData(m)
	case "file":
		absPath, hasAbs, err := unmarshalOptionalString(m, "abs_path")
		if err != nil {
			return nil, err
		}
		delete(m, "abs_path")
		if hasAbs && strings.TrimSpace(absPath) != "" {
			s := strings.TrimSpace(absPath)
			if len(s) > maxGlobalPanelPathBytes || strings.ContainsRune(s, 0) {
				return nil, fmt.Errorf("%w: invalid abs_path", ErrGlobalPanelValidation)
			}
			native := filepath.FromSlash(s)
			if !filepath.IsAbs(native) {
				return nil, fmt.Errorf("%w: abs_path must be absolute", ErrGlobalPanelValidation)
			}
			dir, base := filepath.Split(filepath.Clean(native))
			if base == "" || base == "." || base == ".." || base == "/" || base == `\` {
				return nil, fmt.Errorf("%w: abs_path must name a file", ErrGlobalPanelValidation)
			}
			cleanRoot, err := validateAbsHostPath(filepath.Clean(dir))
			if err != nil {
				return nil, err
			}
			cleanPath, err := validateRelCleanPath(base, true)
			if err != nil {
				return nil, err
			}
			setJSONField(m, "root", cleanRoot)
			setJSONField(m, "path", cleanPath)
			return json.Marshal(m)
		}
		return validatePreviewData(m)
	case "folder":
		absPath, hasAbs, err := unmarshalOptionalString(m, "abs_path")
		if err != nil {
			return nil, err
		}
		delete(m, "abs_path")
		if hasAbs && strings.TrimSpace(absPath) != "" {
			cleanRoot, err := validateAbsHostPath(absPath)
			if err != nil {
				return nil, err
			}
			setJSONField(m, "root", cleanRoot)
			setJSONField(m, "dir", "")
			return json.Marshal(m)
		}
		return validateExplorerData(m)
	default:
		return nil, fmt.Errorf("%w: unsupported preset kind %q", ErrGlobalPanelValidation, kind)
	}
}

func cloneFieldMap(src map[string]json.RawMessage) map[string]json.RawMessage {
	dst := make(map[string]json.RawMessage, len(src)+2)
	for k, v := range src {
		dst[k] = append(json.RawMessage(nil), v...)
	}
	return dst
}

func findGlobalPanelIndexLocked(items []cachedGlobalPanelItem, id string) int {
	for i, it := range items {
		if id != "" && it.id == id {
			return i
		}
	}
	return -1
}

func findGlobalPresetIndexLocked(items []cachedGlobalPresetItem, id string) int {
	for i, it := range items {
		if id != "" && it.id == id {
			return i
		}
	}
	return -1
}

type globalPanelsPostReq struct {
	Action          string          `json:"action"`
	ID              string          `json:"id"`
	Kind            string          `json:"kind"`
	Title           *string         `json:"title"`
	Label           string          `json:"label"`
	SourceWorkspace *string         `json:"source_workspace"`
	Data            json.RawMessage `json:"data"`
	Order           []string        `json:"order"`
}

func writeGlobalPanelsJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeGlobalPanelError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrGlobalPanelValidation):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, ErrGlobalPanelNotFound):
		http.NotFound(w, r)
	default:
		http.Error(w, err.Error(), http.StatusConflict)
	}
}

func (d *Daemon) handleGlobalPanels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodGet {
		d.globalPanelsMu.Lock()
		d.ensureGlobalPanelsLocked()
		cg := d.globalPanels
		loadErr := cg.loadErr
		readOnly := cg.readOnly()
		snap := cg.snapshot()
		d.globalPanelsMu.Unlock()
		if loadErr != nil {
			http.Error(w, loadErr.Error(), http.StatusConflict)
			return
		}
		writeGlobalPanelsJSON(w, http.StatusOK, globalPanelsResponse{
			Panels:   snap.Panels,
			Presets:  snap.Presets,
			Rev:      snap.Rev,
			Writable: localViewer(r) && !readOnly,
		})
		return
	}
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if !own || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, globalPanelsBodyLimit))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}
	var req globalPanelsPostReq
	if err := json.Unmarshal(raw, &req); err != nil {
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}

	var (
		panel  *GlobalPanel
		preset *GlobalLaunchPreset
		snap   globalPanelsSnapshot
	)
	switch req.Action {
	case "add":
		var p GlobalPanel
		p, snap, err = d.addGlobalPanel(r.Context(), req)
		panel = &p
	case "update":
		var p GlobalPanel
		p, snap, err = d.updateGlobalPanel(r.Context(), req)
		panel = &p
	case "remove":
		snap, err = d.removeGlobalPanel(r.Context(), req.ID)
	case "reorder":
		snap, err = d.reorderGlobalPanels(r.Context(), req.Order)
	case "preset_add":
		var pr GlobalLaunchPreset
		pr, snap, err = d.addGlobalLaunchPreset(r.Context(), req)
		preset = &pr
	case "preset_remove":
		snap, err = d.removeGlobalLaunchPreset(r.Context(), req.ID)
	default:
		http.Error(w, "unknown global panels action", http.StatusBadRequest)
		return
	}
	if err != nil {
		writeGlobalPanelError(w, r, err)
		return
	}
	writeGlobalPanelsJSON(w, http.StatusOK, globalPanelsResponse{
		OK:       true,
		Panel:    panel,
		Preset:   preset,
		Panels:   snap.Panels,
		Presets:  snap.Presets,
		Rev:      snap.Rev,
		Writable: true,
	})
}

func (d *Daemon) mutateGlobalPanels(fn func(cg *cachedGlobalPanels) error) (globalPanelsSnapshot, error) {
	var snap globalPanelsSnapshot
	err := func() error {
		d.globalPanelsMu.Lock()
		defer d.globalPanelsMu.Unlock()
		d.ensureGlobalPanelsLocked()
		cg := d.globalPanels
		if cg.loadErr != nil {
			return cg.loadErr
		}
		if cg.schemaVersion > globalPanelsSchemaVersion {
			return fmt.Errorf("%w: schema_version %d is newer than supported %d", ErrGlobalPanelReadOnly, cg.schemaVersion, globalPanelsSchemaVersion)
		}
		if err := fn(cg); err != nil {
			return err
		}
		cg.rev++
		snap = cg.snapshot()
		return nil
	}()
	if err != nil {
		return globalPanelsSnapshot{}, err
	}
	d.notifyGlobalPanelsChanged(snap)
	return snap, nil
}

func (d *Daemon) addGlobalPanel(ctx context.Context, req globalPanelsPostReq) (GlobalPanel, globalPanelsSnapshot, error) {
	kind := strings.TrimSpace(req.Kind)
	var title string
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
	}
	if len(title) > maxGlobalPanelTitleBytes {
		return GlobalPanel{}, globalPanelsSnapshot{}, fmt.Errorf("%w: title exceeds %d bytes", ErrGlobalPanelValidation, maxGlobalPanelTitleBytes)
	}
	var sw string
	if req.SourceWorkspace != nil {
		var err error
		if sw, err = validateSourceWorkspace(*req.SourceWorkspace); err != nil {
			return GlobalPanel{}, globalPanelsSnapshot{}, err
		}
	}
	dataBytes, resolvedTitle, err := validatePanelPayload(kind, req.Data, title, req.Title != nil)
	if err != nil {
		return GlobalPanel{}, globalPanelsSnapshot{}, err
	}
	reqID := strings.TrimSpace(req.ID)
	if reqID != "" {
		if err := validateGlobalID(reqID); err != nil {
			return GlobalPanel{}, globalPanelsSnapshot{}, err
		}
	}

	var created GlobalPanel
	snap, err := d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		if len(cg.panels) >= maxGlobalPanels {
			return fmt.Errorf("%w: at most %d global panels are supported", ErrGlobalPanelValidation, maxGlobalPanels)
		}
		id := reqID
		if id != "" {
			if findGlobalPanelIndexLocked(cg.panels, id) >= 0 {
				return fmt.Errorf("%w: duplicate panel id %q", ErrGlobalPanelValidation, id)
			}
		} else if id, err = newGlobalPanelID("gp-"); err != nil {
			return err
		}
		now := time.Now().UTC().Format(time.RFC3339)
		fields := map[string]json.RawMessage{"data": dataBytes}
		setJSONField(fields, "id", id)
		setJSONField(fields, "kind", kind)
		setJSONField(fields, "title", resolvedTitle)
		setJSONField(fields, "source_workspace", sw)
		setJSONField(fields, "created_at", now)
		setJSONField(fields, "updated_at", now)

		item := cachedGlobalPanelItem{id: id, kind: kind, sourceWorkspace: sw, fields: fields}
		if d.meta != nil {
			body, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			if err := d.meta.AddGlobalPanel(ctx, id, kind, sw, body); err != nil {
				return err
			}
			cg.panels = append(cg.panels, item)
		} else {
			prev := cg.panels
			cg.panels = append(append([]cachedGlobalPanelItem(nil), cg.panels...), item)
			if err := cg.saveFallback(d.dir); err != nil {
				cg.panels = prev
				return err
			}
		}
		created, _ = projectGlobalPanel(item)
		return nil
	})
	return created, snap, err
}

func (d *Daemon) updateGlobalPanel(ctx context.Context, req globalPanelsPostReq) (GlobalPanel, globalPanelsSnapshot, error) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return GlobalPanel{}, globalPanelsSnapshot{}, ErrGlobalPanelNotFound
	}
	if req.Title != nil && len(strings.TrimSpace(*req.Title)) > maxGlobalPanelTitleBytes {
		return GlobalPanel{}, globalPanelsSnapshot{}, fmt.Errorf("%w: title exceeds %d bytes", ErrGlobalPanelValidation, maxGlobalPanelTitleBytes)
	}
	var (
		nextSW  string
		hasNext bool
	)
	if req.SourceWorkspace != nil {
		var err error
		if nextSW, err = validateSourceWorkspace(*req.SourceWorkspace); err != nil {
			return GlobalPanel{}, globalPanelsSnapshot{}, err
		}
		hasNext = true
	}

	var updated GlobalPanel
	snap, err := d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		idx := findGlobalPanelIndexLocked(cg.panels, id)
		if idx < 0 {
			return ErrGlobalPanelNotFound
		}
		existing := cg.panels[idx]
		nextFields := cloneFieldMap(existing.fields)
		title := jsonStringField(existing.fields, "title")
		if req.Title != nil {
			title = strings.TrimSpace(*req.Title)
		}
		sw := existing.sourceWorkspace
		if hasNext {
			sw = nextSW
		}
		if len(bytes.TrimSpace(req.Data)) > 0 {
			dataBytes, resolvedTitle, err := validatePanelPayload(existing.kind, req.Data, title, req.Title != nil)
			if err != nil {
				return err
			}
			title = resolvedTitle
			nextFields["data"] = dataBytes
		} else if existing.kind == "scratchpad" && req.Title != nil {
			if m, err := decodeJSONObject(existing.fields["data"], true); err == nil {
				setJSONField(m, "title", title)
				if enc, err := json.Marshal(m); err == nil {
					nextFields["data"] = enc
				}
			}
		}
		setJSONField(nextFields, "id", existing.id)
		setJSONField(nextFields, "kind", existing.kind)
		setJSONField(nextFields, "title", title)
		setJSONField(nextFields, "source_workspace", sw)
		setJSONField(nextFields, "updated_at", time.Now().UTC().Format(time.RFC3339))

		nextItem := cachedGlobalPanelItem{id: existing.id, kind: existing.kind, sourceWorkspace: sw, fields: nextFields}
		if d.meta != nil {
			body, err := json.Marshal(nextFields)
			if err != nil {
				return err
			}
			if err := d.meta.UpdateGlobalPanel(ctx, existing.id, existing.kind, sw, body); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return ErrGlobalPanelNotFound
				}
				return err
			}
			cg.panels[idx] = nextItem
		} else {
			prev := cg.panels[idx]
			cg.panels[idx] = nextItem
			if err := cg.saveFallback(d.dir); err != nil {
				cg.panels[idx] = prev
				return err
			}
		}
		updated, _ = projectGlobalPanel(nextItem)
		return nil
	})
	return updated, snap, err
}

func (d *Daemon) removeGlobalPanel(ctx context.Context, id string) (globalPanelsSnapshot, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return globalPanelsSnapshot{}, ErrGlobalPanelNotFound
	}
	return d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		idx := findGlobalPanelIndexLocked(cg.panels, id)
		if idx < 0 {
			return ErrGlobalPanelNotFound
		}
		if d.meta != nil {
			deleted, err := d.meta.DeleteGlobalPanel(ctx, id)
			if err != nil {
				return err
			}
			if !deleted {
				return ErrGlobalPanelNotFound
			}
			cg.panels = append(cg.panels[:idx], cg.panels[idx+1:]...)
			return nil
		}
		prev := cg.panels
		cg.panels = append(append([]cachedGlobalPanelItem(nil), cg.panels[:idx]...), cg.panels[idx+1:]...)
		if err := cg.saveFallback(d.dir); err != nil {
			cg.panels = prev
			return err
		}
		return nil
	})
}

func (d *Daemon) reorderGlobalPanels(ctx context.Context, order []string) (globalPanelsSnapshot, error) {
	return d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		if len(order) != len(cg.panels) {
			return fmt.Errorf("%w: reorder length mismatch", ErrGlobalPanelValidation)
		}
		byID := make(map[string]cachedGlobalPanelItem, len(cg.panels))
		for _, it := range cg.panels {
			byID[it.id] = it
		}
		seen := make(map[string]bool, len(order))
		reordered := make([]cachedGlobalPanelItem, 0, len(order))
		for _, id := range order {
			it, ok := byID[id]
			if !ok {
				return fmt.Errorf("%w: unknown panel id %q in order", ErrGlobalPanelValidation, id)
			}
			if seen[id] {
				return fmt.Errorf("%w: duplicate panel id %q in order", ErrGlobalPanelValidation, id)
			}
			seen[id] = true
			reordered = append(reordered, it)
		}
		if d.meta != nil {
			if err := d.meta.ReorderGlobalPanels(ctx, order); err != nil {
				return err
			}
			cg.panels = reordered
			return nil
		}
		prev := cg.panels
		cg.panels = reordered
		if err := cg.saveFallback(d.dir); err != nil {
			cg.panels = prev
			return err
		}
		return nil
	})
}

func (d *Daemon) addGlobalLaunchPreset(ctx context.Context, req globalPanelsPostReq) (GlobalLaunchPreset, globalPanelsSnapshot, error) {
	kind := strings.TrimSpace(req.Kind)
	label := strings.TrimSpace(req.Label)
	if label == "" || len(label) > maxGlobalPanelTitleBytes {
		return GlobalLaunchPreset{}, globalPanelsSnapshot{}, fmt.Errorf("%w: label must be 1-%d bytes", ErrGlobalPanelValidation, maxGlobalPanelTitleBytes)
	}
	var sw string
	if req.SourceWorkspace != nil {
		var err error
		if sw, err = validateSourceWorkspace(*req.SourceWorkspace); err != nil {
			return GlobalLaunchPreset{}, globalPanelsSnapshot{}, err
		}
	}
	dataBytes, err := validatePresetPayload(kind, req.Data)
	if err != nil {
		return GlobalLaunchPreset{}, globalPanelsSnapshot{}, err
	}
	reqID := strings.TrimSpace(req.ID)
	if reqID != "" {
		if err := validateGlobalID(reqID); err != nil {
			return GlobalLaunchPreset{}, globalPanelsSnapshot{}, err
		}
	}

	var created GlobalLaunchPreset
	snap, err := d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		if len(cg.presets) >= maxGlobalLaunchPresets {
			return fmt.Errorf("%w: at most %d global presets are supported", ErrGlobalPanelValidation, maxGlobalLaunchPresets)
		}
		id := reqID
		if id != "" {
			if findGlobalPresetIndexLocked(cg.presets, id) >= 0 {
				return fmt.Errorf("%w: duplicate preset id %q", ErrGlobalPanelValidation, id)
			}
		} else if id, err = newGlobalPanelID("gpr-"); err != nil {
			return err
		}
		fields := map[string]json.RawMessage{"data": dataBytes}
		setJSONField(fields, "id", id)
		setJSONField(fields, "kind", kind)
		setJSONField(fields, "label", label)
		setJSONField(fields, "source_workspace", sw)
		setJSONField(fields, "created_at", time.Now().UTC().Format(time.RFC3339))

		item := cachedGlobalPresetItem{id: id, kind: kind, fields: fields}
		if d.meta != nil {
			body, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			if err := d.meta.AddGlobalLaunchPreset(ctx, id, kind, body); err != nil {
				return err
			}
			cg.presets = append(cg.presets, item)
		} else {
			prev := cg.presets
			cg.presets = append(append([]cachedGlobalPresetItem(nil), cg.presets...), item)
			if err := cg.saveFallback(d.dir); err != nil {
				cg.presets = prev
				return err
			}
		}
		created, _ = projectGlobalPreset(item)
		return nil
	})
	return created, snap, err
}

func (d *Daemon) removeGlobalLaunchPreset(ctx context.Context, id string) (globalPanelsSnapshot, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return globalPanelsSnapshot{}, ErrGlobalPanelNotFound
	}
	return d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		idx := findGlobalPresetIndexLocked(cg.presets, id)
		if idx < 0 {
			return ErrGlobalPanelNotFound
		}
		if d.meta != nil {
			deleted, err := d.meta.DeleteGlobalLaunchPreset(ctx, id)
			if err != nil {
				return err
			}
			if !deleted {
				return ErrGlobalPanelNotFound
			}
			cg.presets = append(cg.presets[:idx], cg.presets[idx+1:]...)
			return nil
		}
		prev := cg.presets
		cg.presets = append(append([]cachedGlobalPresetItem(nil), cg.presets[:idx]...), cg.presets[idx+1:]...)
		if err := cg.saveFallback(d.dir); err != nil {
			cg.presets = prev
			return err
		}
		return nil
	})
}
