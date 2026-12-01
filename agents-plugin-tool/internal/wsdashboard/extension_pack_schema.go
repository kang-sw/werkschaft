package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	extensionMarketplaceSchema = "ws-extension-marketplace/v1"
	extensionManifestName      = "ws-extension.json"
	extensionManifestCap       = 256 << 10
	extensionProtocolV1        = "ws-ext/v1"
	extensionRuntimePython     = "python"
	extensionRuntimeExec       = "exec"
	extensionRunModeBackground = "background"
	extensionRunModeOnDemand   = "on-demand"
	extensionCommandMaxArgs    = 64
	extensionCommandArgMax     = 2048
	extensionConfigFieldMax    = 64
	extensionUIPanelMax        = 8
	extensionUIPanelHeightMin  = 120
	extensionUIPanelHeightMax  = 800
	extensionUIPanelDefaultH   = 260
)

var (
	// SemVer 2.0.0: MAJOR.MINOR.PATCH[-prerelease][+build].
	extensionSemVerRe    = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-((?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)
	extensionConfigKeyRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

// ExtensionMarketplace is a parsed ws-extension-marketplace/v1 manifest.
// Unknown fields are ignored and can never alter installer policy or consent.
type ExtensionMarketplace struct {
	Name       string                      `json:"name"`
	Owner      *companionMarketplaceOwner  `json:"owner,omitempty"`
	Extensions []ExtensionMarketplaceEntry `json:"extensions"`
	prefix     string                      // archive root prefix ("", or "<top>/")
}

// ExtensionMarketplaceEntry is one listed extension in marketplace.json.
// Exactly one of Path (directory in the same source) or URL with SHA256
// (external zip archive) is set.
type ExtensionMarketplaceEntry struct {
	ID          string
	Name        string
	Version     string
	Author      string
	License     string
	Description string
	Path        string
	URL         string
	SHA256      string
	Err         error
}

// ExtensionConfigField describes one declarative setting field in ws-extension.json.
type ExtensionConfigField struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// ExtensionConfigSchema holds declarative config fields for an extension.
type ExtensionConfigSchema struct {
	Fields []ExtensionConfigField `json:"fields"`
}

// ExtensionUIPanel describes an optional non-secret sandboxed iframe UI panel
// declared in ws-extension.json.
type ExtensionUIPanel struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Entry       string `json:"entry"`
	Description string `json:"description,omitempty"`
	Slot        string `json:"slot,omitempty"`
	Height      int    `json:"height,omitempty"`
}

// ExtensionManifest is the validated ws-extension.json manifest.
// Note: the manifest has NO consent or installer-policy fields; any such field
// in raw JSON is ignored.
type ExtensionManifest struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	Version        string                 `json:"version"`
	Protocol       string                 `json:"protocol"`
	Runtime        string                 `json:"runtime"`
	Entrypoint     string                 `json:"entrypoint,omitempty"`
	Command        []string               `json:"command,omitempty"`
	Description    string                 `json:"description,omitempty"`
	Author         string                 `json:"author,omitempty"`
	License        string                 `json:"license,omitempty"`
	RunMode        string                 `json:"run_mode,omitempty"`
	ConfigSchema   *ExtensionConfigSchema `json:"config_schema,omitempty"`
	MinHostVersion string                 `json:"min_host_version,omitempty"`
	WebhookIngress bool                   `json:"webhook_ingress,omitempty"`
	UIPanels       []ExtensionUIPanel     `json:"ui_panels,omitempty"`
}

func validExtensionSemVer(v string) bool {
	return len(v) <= 64 && extensionSemVerRe.MatchString(v)
}

func validExtensionID(id string) error {
	if !companionPackID.MatchString(id) {
		return errors.New("id must be 1-64 lowercase letters, digits, - or _")
	}
	if id == companionDefaultID || id == "auto" {
		return errors.New("extension ID is reserved")
	}
	if companionReservedName(id) {
		return errors.New("extension ID is a reserved device name")
	}
	return nil
}

// parseExtensionMarketplace validates a ws-extension-marketplace/v1 JSON document.
func parseExtensionMarketplace(raw []byte) (ExtensionMarketplace, error) {
	var m ExtensionMarketplace
	if !utf8.Valid(raw) {
		return m, errors.New("marketplace.json must be UTF-8")
	}
	obj, err := parseCompanionObject(raw)
	if err != nil {
		return m, err
	}
	var schema string
	var owner companionObject
	var extensions []json.RawMessage
	if err := obj.fields(map[string]any{
		"schema":     &schema,
		"name":       &m.Name,
		"owner":      &owner,
		"extensions": &extensions,
	}); err != nil {
		return m, err
	}
	if schema != extensionMarketplaceSchema {
		return m, fmt.Errorf("schema must be %s", extensionMarketplaceSchema)
	}
	if err := companionText("name", m.Name, 64, true); err != nil {
		return m, err
	}
	if owner != nil {
		m.Owner = &companionMarketplaceOwner{}
		if err := owner.fields(map[string]any{"name": &m.Owner.Name, "url": &m.Owner.URL}); err != nil {
			return m, fmt.Errorf("owner: %w", err)
		}
		if err := companionText("owner.name", m.Owner.Name, 64, false); err != nil {
			return m, err
		}
		if m.Owner.URL != "" {
			if err := companionHTTPSURL(m.Owner.URL); err != nil {
				return m, fmt.Errorf("owner.url: %w", err)
			}
		}
	}
	if _, present := obj["extensions"]; !present {
		return m, errors.New("extensions is required")
	}
	if len(extensions) > extensionMarketplaceEntryMax {
		return m, fmt.Errorf("a marketplace lists at most %d extensions", extensionMarketplaceEntryMax)
	}
	seen := make(map[string]struct{}, len(extensions))
	for i, itemRaw := range extensions {
		entry := parseExtensionMarketplaceEntry(itemRaw)
		if entry.Err == nil {
			if _, dup := seen[entry.ID]; dup {
				return m, fmt.Errorf("extension ID %s is listed more than once", entry.ID)
			}
			seen[entry.ID] = struct{}{}
		}
		if entry.Err != nil {
			entry.Err = companionFail(entry.ID, fmt.Sprintf("extensions[%d]", i), "%s", entry.Err.Error())
		}
		m.Extensions = append(m.Extensions, entry)
	}
	return m, nil
}

func parseExtensionMarketplaceEntry(raw json.RawMessage) ExtensionMarketplaceEntry {
	var e ExtensionMarketplaceEntry
	obj, err := parseCompanionObject(raw)
	if err != nil {
		e.Err = err
		return e
	}
	if e.Err = obj.fields(map[string]any{
		"id":          &e.ID,
		"name":        &e.Name,
		"version":     &e.Version,
		"author":      &e.Author,
		"license":     &e.License,
		"description": &e.Description,
		"path":        &e.Path,
		"url":         &e.URL,
		"sha256":      &e.SHA256,
	}); e.Err != nil {
		return e
	}
	if e.Err = validExtensionID(e.ID); e.Err != nil {
		return e
	}
	for _, field := range []struct {
		name, value string
		max         int
		required    bool
	}{
		{"name", e.Name, 64, true},
		{"version", e.Version, 64, true},
		{"author", e.Author, 64, false},
		{"license", e.License, 64, false},
		{"description", e.Description, 280, false},
	} {
		if e.Err = companionText(field.name, field.value, field.max, field.required); e.Err != nil {
			return e
		}
	}
	if !validExtensionSemVer(e.Version) {
		e.Err = errors.New("version must be valid SemVer (e.g. 1.0.0)")
		return e
	}
	switch {
	case (e.Path == "") == (e.URL == ""):
		e.Err = errors.New("exactly one of path and url is required")
	case e.Path != "":
		if e.SHA256 != "" {
			e.Err = errors.New("sha256 applies only to a url entry")
		} else if err := validateExtensionRelativeDir(e.Path); err != nil {
			e.Err = err
		}
	default:
		if err := companionHTTPSURL(e.URL); err != nil {
			e.Err = fmt.Errorf("url: %w", err)
		} else if !companionSHA256.MatchString(e.SHA256) {
			e.Err = errors.New("a url entry requires sha256 as 64 lowercase hex characters")
		}
	}
	return e
}

func validateExtensionRelativeDir(rel string) error {
	if len(rel) > companionArchivePathMax || strings.ContainsAny(rel, "\\\x00") || companionRelativePath(rel) != nil || rel == "." {
		return errors.New("path must be a clean relative directory inside the archive")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".git" || companionReservedName(seg) || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return errors.New("path contains a disallowed directory segment")
		}
	}
	return nil
}

// validateExtensionManifest validates ws-extension.json. If expectedID is
// non-empty, manifest.ID must match it. If tree is non-nil, entrypoint (for
// python) or relative slash-containing command[0] (for exec) must exist as a
// regular file in tree.
func validateExtensionManifest(raw []byte, expectedID string, tree *extensionFileTree) (ExtensionManifest, error) {
	var m ExtensionManifest
	if !utf8.Valid(raw) {
		return m, errors.New("ws-extension.json must be UTF-8")
	}
	if len(raw) > extensionManifestCap {
		return m, errors.New("ws-extension.json exceeds byte limit")
	}
	obj, err := parseCompanionObject(raw)
	if err != nil {
		return m, err
	}
	var configSchemaObj companionObject
	var rawUIPanels []json.RawMessage
	if err := obj.fields(map[string]any{
		"id":               &m.ID,
		"name":             &m.Name,
		"version":          &m.Version,
		"protocol":         &m.Protocol,
		"runtime":          &m.Runtime,
		"entrypoint":       &m.Entrypoint,
		"command":          &m.Command,
		"description":      &m.Description,
		"author":           &m.Author,
		"license":          &m.License,
		"run_mode":         &m.RunMode,
		"config_schema":    &configSchemaObj,
		"min_host_version": &m.MinHostVersion,
		"webhook_ingress":  &m.WebhookIngress,
		"ui_panels":        &rawUIPanels,
	}); err != nil {
		return m, err
	}
	if err := validExtensionID(m.ID); err != nil {
		return m, err
	}
	if expectedID != "" && m.ID != expectedID {
		return m, fmt.Errorf("manifest id %q does not match expected id %q", m.ID, expectedID)
	}
	for _, field := range []struct {
		name, value string
		max         int
		required    bool
	}{
		{"name", m.Name, 64, true},
		{"version", m.Version, 64, true},
		{"protocol", m.Protocol, 64, true},
		{"runtime", m.Runtime, 32, true},
		{"description", m.Description, 280, false},
		{"author", m.Author, 64, false},
		{"license", m.License, 64, false},
		{"min_host_version", m.MinHostVersion, 64, false},
	} {
		if err := companionText(field.name, field.value, field.max, field.required); err != nil {
			return m, err
		}
	}
	if !validExtensionSemVer(m.Version) {
		return m, errors.New("version must be valid SemVer (e.g. 1.0.0)")
	}
	if m.MinHostVersion != "" && !validExtensionSemVer(m.MinHostVersion) {
		return m, errors.New("min_host_version must be valid SemVer (e.g. 0.54.0)")
	}
	if m.Protocol != extensionProtocolV1 {
		return m, fmt.Errorf("protocol must be %s", extensionProtocolV1)
	}
	switch m.Runtime {
	case extensionRuntimePython:
		if len(m.Command) > 0 {
			return m, errors.New("command is only valid for runtime exec")
		}
		if err := validateExtensionEntrypoint(m.Entrypoint, tree); err != nil {
			return m, err
		}
	case extensionRuntimeExec:
		if m.Entrypoint != "" {
			return m, errors.New("entrypoint is only valid for runtime python")
		}
		if err := validateExtensionCommand(m.Command, tree); err != nil {
			return m, err
		}
	default:
		return m, fmt.Errorf("runtime must be %q or %q", extensionRuntimePython, extensionRuntimeExec)
	}
	if m.RunMode != "" && m.RunMode != extensionRunModeBackground && m.RunMode != extensionRunModeOnDemand {
		return m, fmt.Errorf("run_mode must be %q or %q", extensionRunModeBackground, extensionRunModeOnDemand)
	}
	if configSchemaObj != nil {
		cs, err := parseExtensionConfigSchema(configSchemaObj)
		if err != nil {
			return m, fmt.Errorf("config_schema: %w", err)
		}
		m.ConfigSchema = cs
	}
	if _, present := obj["ui_panels"]; present {
		panels, err := parseExtensionUIPanels(rawUIPanels, tree)
		if err != nil {
			return m, fmt.Errorf("ui_panels: %w", err)
		}
		m.UIPanels = panels
	}
	return m, nil
}

func validateExtensionEntrypoint(entrypoint string, tree *extensionFileTree) error {
	if strings.TrimSpace(entrypoint) == "" {
		return errors.New("entrypoint is required for runtime python")
	}
	if len(entrypoint) > companionArchivePathMax || strings.ContainsAny(entrypoint, "\\\x00") || companionRelativePath(entrypoint) != nil || entrypoint == "." {
		return errors.New("entrypoint must be a clean relative file path inside the extension")
	}
	for _, seg := range strings.Split(entrypoint, "/") {
		if seg == ".git" || companionReservedName(seg) || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return errors.New("entrypoint contains a disallowed path segment")
		}
		for _, r := range seg {
			if unicode.IsControl(r) {
				return errors.New("entrypoint must not contain control characters")
			}
		}
	}
	if tree != nil {
		if _, ok := tree.files[entrypoint]; !ok {
			return fmt.Errorf("entrypoint %q does not exist in extension tree", entrypoint)
		}
	}
	return nil
}

func validateExtensionCommand(command []string, tree *extensionFileTree) error {
	if len(command) == 0 {
		return errors.New("command must be a non-empty array for runtime exec")
	}
	if len(command) > extensionCommandMaxArgs {
		return fmt.Errorf("command exceeds %d arguments", extensionCommandMaxArgs)
	}
	exe := command[0]
	if strings.TrimSpace(exe) == "" {
		return errors.New("command[0] is required")
	}
	if len(exe) > companionArchivePathMax {
		return fmt.Errorf("command[0] exceeds %d bytes", companionArchivePathMax)
	}
	if !utf8.ValidString(exe) || strings.ContainsAny(exe, "\\\x00") {
		return errors.New("command[0] must be UTF-8 without backslashes or NUL")
	}
	for _, r := range exe {
		if unicode.IsControl(r) {
			return errors.New("command[0] must not contain control characters")
		}
	}
	if strings.HasPrefix(exe, "/") || (len(exe) >= 2 && exe[1] == ':' && (exe[0]|0x20) >= 'a' && (exe[0]|0x20) <= 'z') {
		return errors.New("command[0] must not be an absolute path")
	}
	if strings.Contains(exe, "/") {
		if companionRelativePath(exe) != nil || exe == "." {
			return errors.New("command[0] must be a clean relative path or executable name")
		}
		for _, seg := range strings.Split(exe, "/") {
			if seg == ".git" || companionReservedName(seg) || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
				return errors.New("command[0] contains a disallowed path segment")
			}
		}
		if tree != nil {
			if _, ok := tree.files[exe]; !ok {
				return fmt.Errorf("command[0] %q does not exist in extension tree", exe)
			}
		}
	} else {
		if exe == "." || exe == ".." || companionReservedName(exe) {
			return errors.New("command[0] is not a valid executable name")
		}
		for _, r := range exe {
			if unicode.IsSpace(r) {
				return errors.New("command[0] must not contain spaces")
			}
		}
	}
	for i := 1; i < len(command); i++ {
		arg := command[i]
		if !utf8.ValidString(arg) || len(arg) > extensionCommandArgMax {
			return fmt.Errorf("command[%d] is invalid or exceeds %d bytes", i, extensionCommandArgMax)
		}
		for _, r := range arg {
			if r == 0 || unicode.IsControl(r) {
				return fmt.Errorf("command[%d] must not contain NUL or control characters", i)
			}
		}
	}
	return nil
}

func parseExtensionConfigSchema(obj companionObject) (*ExtensionConfigSchema, error) {
	var rawFields []json.RawMessage
	if err := obj.fields(map[string]any{"fields": &rawFields}); err != nil {
		return nil, err
	}
	if _, present := obj["fields"]; !present {
		return nil, errors.New("fields is required")
	}
	if len(rawFields) > extensionConfigFieldMax {
		return nil, fmt.Errorf("at most %d config fields are allowed", extensionConfigFieldMax)
	}
	cs := &ExtensionConfigSchema{Fields: make([]ExtensionConfigField, 0, len(rawFields))}
	seen := make(map[string]struct{}, len(rawFields))
	for i, raw := range rawFields {
		fobj, err := parseCompanionObject(raw)
		if err != nil {
			return nil, fmt.Errorf("fields[%d]: %w", i, err)
		}
		var f ExtensionConfigField
		if err := fobj.fields(map[string]any{
			"key":         &f.Key,
			"type":        &f.Type,
			"label":       &f.Label,
			"description": &f.Description,
			"placeholder": &f.Placeholder,
			"required":    &f.Required,
		}); err != nil {
			return nil, fmt.Errorf("fields[%d]: %w", i, err)
		}
		if !extensionConfigKeyRe.MatchString(f.Key) {
			return nil, fmt.Errorf("fields[%d]: invalid key %q", i, f.Key)
		}
		if _, dup := seen[f.Key]; dup {
			return nil, fmt.Errorf("fields[%d]: duplicate key %q", i, f.Key)
		}
		seen[f.Key] = struct{}{}
		switch f.Type {
		case "secret", "multiline_secret", "external_url", "string", "bool":
		default:
			return nil, fmt.Errorf("fields[%d]: unsupported type %q", i, f.Type)
		}
		for _, tf := range []struct {
			name, val string
			max       int
		}{
			{"label", f.Label, 128},
			{"description", f.Description, 512},
			{"placeholder", f.Placeholder, 256},
		} {
			if err := companionText(tf.name, tf.val, tf.max, false); err != nil {
				return nil, fmt.Errorf("fields[%d]: %w", i, err)
			}
		}
		cs.Fields = append(cs.Fields, f)
	}
	return cs, nil
}

func validExtensionPanelID(id string) error {
	if !companionPackID.MatchString(id) {
		return errors.New("panel id must be 1-64 lowercase letters, digits, - or _")
	}
	if companionReservedName(id) {
		return errors.New("panel id is a reserved device name")
	}
	return nil
}

func parseExtensionUIPanels(rawPanels []json.RawMessage, tree *extensionFileTree) ([]ExtensionUIPanel, error) {
	if len(rawPanels) > extensionUIPanelMax {
		return nil, fmt.Errorf("at most %d ui_panels are allowed", extensionUIPanelMax)
	}
	if len(rawPanels) == 0 {
		return nil, nil
	}
	panels := make([]ExtensionUIPanel, 0, len(rawPanels))
	seen := make(map[string]struct{}, len(rawPanels))
	for i, raw := range rawPanels {
		pobj, err := parseCompanionObject(raw)
		if err != nil {
			return nil, fmt.Errorf("ui_panels[%d]: %w", i, err)
		}
		var p ExtensionUIPanel
		if err := pobj.fields(map[string]any{
			"id":          &p.ID,
			"title":       &p.Title,
			"entry":       &p.Entry,
			"description": &p.Description,
			"slot":        &p.Slot,
			"height":      &p.Height,
		}); err != nil {
			return nil, fmt.Errorf("ui_panels[%d]: %w", i, err)
		}
		if err := validExtensionPanelID(p.ID); err != nil {
			return nil, fmt.Errorf("ui_panels[%d]: %w", i, err)
		}
		if _, dup := seen[p.ID]; dup {
			return nil, fmt.Errorf("ui_panels[%d]: duplicate panel id %q", i, p.ID)
		}
		seen[p.ID] = struct{}{}
		if err := companionText("title", p.Title, 64, true); err != nil {
			return nil, fmt.Errorf("ui_panels[%d]: %w", i, err)
		}
		if err := companionText("description", p.Description, 280, false); err != nil {
			return nil, fmt.Errorf("ui_panels[%d]: %w", i, err)
		}
		if p.Slot == "" {
			p.Slot = "settings"
		} else if p.Slot != "settings" {
			return nil, fmt.Errorf("ui_panels[%d]: unsupported slot %q (must be \"settings\")", i, p.Slot)
		}
		if p.Height != 0 && (p.Height < extensionUIPanelHeightMin || p.Height > extensionUIPanelHeightMax) {
			return nil, fmt.Errorf("ui_panels[%d]: height must be between %d and %d", i, extensionUIPanelHeightMin, extensionUIPanelHeightMax)
		}
		if err := validateExtensionUIPanelEntry(p.Entry, tree); err != nil {
			return nil, fmt.Errorf("ui_panels[%d]: %w", i, err)
		}
		panels = append(panels, p)
	}
	return panels, nil
}

func validateExtensionUIPanelEntry(entry string, tree *extensionFileTree) error {
	if strings.TrimSpace(entry) == "" {
		return errors.New("entry is required")
	}
	if len(entry) > companionArchivePathMax || strings.ContainsAny(entry, "\\\x00") || companionRelativePath(entry) != nil || entry == "." {
		return errors.New("entry must be a clean relative HTML file path inside the extension")
	}
	for _, seg := range strings.Split(entry, "/") {
		if strings.HasPrefix(seg, ".") || companionReservedName(seg) || strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return errors.New("entry contains a disallowed path segment")
		}
		for _, r := range seg {
			if unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune(";,?*#'\"", r) {
				return errors.New("entry contains a disallowed character")
			}
		}
	}
	lower := strings.ToLower(entry)
	if !strings.HasSuffix(lower, ".html") && !strings.HasSuffix(lower, ".htm") {
		return errors.New("entry must be an .html or .htm file")
	}
	if tree != nil {
		if _, ok := tree.files[entry]; !ok {
			return fmt.Errorf("entry %q does not exist in extension tree", entry)
		}
	}
	return nil
}
