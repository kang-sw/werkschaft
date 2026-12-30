package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	outsidePreviewKind  = "preview_outside"
	outsidePreviewTitle = "Outside preview"
	outsidePreviewsName = "global-panel-previews.json"
)

var (
	outsidePreviewRefRE = regexp.MustCompile(`^op-[0-9a-f]{24}$`)
	errOutsidePreviews  = errors.New("outside preview store unavailable")
)

type outsidePreviewData struct {
	Ref  string `json:"ref"`
	Line int    `json:"line,omitempty"`
}

// Outside data is deliberately closed even though other kinds preserve unknown
// fields. It is the only public part of the private mapping.
func validateOutsidePreviewData(raw json.RawMessage) (outsidePreviewData, error) {
	m, err := decodeJSONObject(raw, false)
	if err != nil {
		return outsidePreviewData{}, err
	}
	for key := range m {
		if key != "ref" && key != "line" {
			return outsidePreviewData{}, fmt.Errorf("%w: unexpected outside preview field", ErrGlobalPanelValidation)
		}
	}
	var data outsidePreviewData
	if json.Unmarshal(m["ref"], &data.Ref) != nil || !outsidePreviewRefRE.MatchString(data.Ref) {
		return data, fmt.Errorf("%w: invalid outside preview ref", ErrGlobalPanelValidation)
	}
	if rawLine, ok := m["line"]; ok {
		if json.Unmarshal(rawLine, &data.Line) != nil || data.Line <= 0 {
			return data, fmt.Errorf("%w: outside preview line must be a positive integer", ErrGlobalPanelValidation)
		}
	}
	return data, nil
}

func projectOutsidePanel(p GlobalPanel) GlobalPanel {
	p.Title = outsidePreviewTitle
	p.SourceWorkspace = ""
	// Read old/untrusted entries by whitelist, never forwarding unknown fields.
	m := decodeBodyFields(p.Data)
	data := outsidePreviewData{}
	if ref := jsonStringField(m, "ref"); outsidePreviewRefRE.MatchString(ref) {
		data.Ref = ref
	}
	if line := m["line"]; len(line) != 0 {
		_ = json.Unmarshal(line, &data.Line)
		if data.Line < 0 {
			data.Line = 0
		}
	}
	p.Data, _ = json.Marshal(data)
	// These fields normally come from us, but a legacy file is untrusted too.
	if !globalPanelIDRe.MatchString(p.ID) {
		p.ID = ""
	}
	if _, err := time.Parse(time.RFC3339, p.CreatedAt); err != nil {
		p.CreatedAt = ""
	}
	if _, err := time.Parse(time.RFC3339, p.UpdatedAt); err != nil {
		p.UpdatedAt = ""
	}
	return p
}

func (cg *cachedGlobalPanels) hydrateOutsidePanels(snap *globalPanelsSnapshot) {
	for i, p := range snap.Panels {
		if p.Kind != outsidePreviewKind {
			continue
		}
		data, err := validateOutsidePreviewData(p.Data)
		preview, ok := cg.outside[p.ID]
		if err != nil || !ok || preview.Ref != data.Ref {
			continue
		}
		p.Title = preview.Title
		p.Data, _ = json.Marshal(struct {
			outsidePreviewData
			Path string `json:"path"`
			Out  bool   `json:"out"`
		}{data, preview.Path, true})
		snap.Panels[i] = p
	}
}

type outsidePreviewRecord struct {
	Ref   string `json:"ref"`
	Path  string `json:"path"`
	Title string `json:"title"`
}

type outsidePreviewsDoc struct {
	SchemaVersion int                             `json:"schema_version"`
	Previews      map[string]outsidePreviewRecord `json:"previews"`
}

// Restrict an existing file before reading or replacing it, including failure
// paths. Atomic writes use a separately restricted 0600 temporary file.
func protectOutsidePreviewsFile(file string) error {
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errOutsidePreviews
	}
	if err := wscred.RestrictPrivateFile(file); err != nil {
		return errOutsidePreviews
	}
	return nil
}

func loadOutsidePreviewsFile(dir string) (map[string]wsmeta.OutsidePreview, error) {
	previews := map[string]wsmeta.OutsidePreview{}
	if globalPanelsFile(dir) == "" {
		return previews, nil
	}
	file := filepath.Join(dir, outsidePreviewsName)
	if err := protectOutsidePreviewsFile(file); err != nil {
		return nil, err
	}
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return previews, nil
	}
	if err != nil {
		return nil, errOutsidePreviews
	}
	defer f.Close()
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	var doc outsidePreviewsDoc
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &doc) != nil || doc.SchemaVersion != 1 {
		return nil, errOutsidePreviews
	}
	for id, p := range doc.Previews {
		previews[id] = wsmeta.OutsidePreview{Ref: p.Ref, Path: p.Path, Title: p.Title}
	}
	return previews, nil
}

func saveOutsidePreviewsFile(dir string, previews map[string]wsmeta.OutsidePreview) error {
	if globalPanelsFile(dir) == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errOutsidePreviews
	}
	if err := protectOutsidePreviewsFile(filepath.Join(dir, outsidePreviewsName)); err != nil {
		return err
	}
	doc := outsidePreviewsDoc{SchemaVersion: 1, Previews: make(map[string]outsidePreviewRecord, len(previews))}
	for id, p := range previews {
		doc.Previews[id] = outsidePreviewRecord{Ref: p.Ref, Path: p.Path, Title: p.Title}
	}
	raw, err := json.Marshal(doc)
	if err != nil || writePrivateFile(dir, outsidePreviewsName, append(raw, '\n')) != nil {
		return errOutsidePreviews
	}
	return nil
}

// Small mutable state (performance storage type 2): load the private SQLite
// table once with the active panel cache; fallback JSON is only for nil meta.
// Join on both ID and ref so downgrade deletions or rewrites cannot hydrate a
// different panel. No request read/stream consults either persistence surface.
func (d *Daemon) loadOutsidePreviewsLocked(cg *cachedGlobalPanels) {
	var previews map[string]wsmeta.OutsidePreview
	var err error
	if d.meta != nil {
		previews, err = d.meta.LoadOutsidePreviews(context.Background())
	} else {
		previews, err = loadOutsidePreviewsFile(d.dir)
	}
	cg.outside = map[string]wsmeta.OutsidePreview{}
	if err != nil {
		cg.outsideErr = errOutsidePreviews
		return
	}
	for _, item := range cg.panels {
		if item.kind != outsidePreviewKind {
			continue
		}
		data, err := validateOutsidePreviewData(item.fields["data"])
		preview, ok := previews[item.id]
		clean, valid := outsidePath(preview.Path)
		if err != nil || !ok || !valid || clean != preview.Path || preview.Ref != data.Ref || !validOutsidePreviewTitle(preview.Title) {
			continue
		}
		cg.outside[item.id] = preview
	}
	if d.meta == nil && cg.loadErr == nil && cg.schemaVersion == globalPanelsSchemaVersion && len(cg.outside) != len(previews) {
		cg.outsideErr = saveOutsidePreviewsFile(d.dir, cg.outside)
	}
}

func validOutsidePreviewTitle(title string) bool {
	return len(title) <= maxGlobalPanelTitleBytes && utf8.ValidString(title) && !strings.ContainsFunc(title, unicode.IsControl)
}

func (d *Daemon) handleOutsidePreviewPanel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !d.outsideOwner(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, globalPanelsBodyLimit))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "malformed request body", http.StatusBadRequest)
		}
		return
	}
	m, err := decodeJSONObject(raw, false)
	var req struct {
		Path  string `json:"path"`
		Title string `json:"title"`
		Line  int    `json:"line"`
	}
	if err == nil {
		for key, val := range m {
			if (key != "path" && key != "title" && key != "line") || bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
				err = ErrGlobalPanelValidation
			}
		}
	}
	if err != nil || json.Unmarshal(raw, &req) != nil || !validOutsidePreviewTitle(req.Title) || (m["line"] != nil && req.Line <= 0) {
		http.Error(w, "invalid outside preview request", http.StatusBadRequest)
		return
	}
	g, ok := grantOutside(d.fileViewer(r).newDenySet(), req.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = g.Name
		if !validOutsidePreviewTitle(title) {
			title = outsidePreviewTitle
		}
	}
	panel, snap, err := d.addOutsidePreviewPanel(r.Context(), filepath.Join(g.Root, g.Name), title, req.Line)
	if err != nil {
		if !errors.Is(err, ErrGlobalPanelValidation) && !errors.Is(err, ErrGlobalPanelNotFound) {
			err = errOutsidePreviews
		}
		writeGlobalPanelError(w, r, err)
		return
	}
	writeGlobalPanelsJSON(w, http.StatusOK, globalPanelsResponse{
		OK: true, Panel: &panel, Panels: snap.Panels, Presets: snap.Presets, Rev: snap.Rev, Writable: true,
	})
}

func (d *Daemon) addOutsidePreviewPanel(ctx context.Context, path, title string, line int) (GlobalPanel, globalPanelsSnapshot, error) {
	var created GlobalPanel
	snap, err := d.mutateGlobalPanels(func(cg *cachedGlobalPanels) error {
		if cg.outsideErr != nil {
			return errOutsidePreviews
		}
		if len(cg.panels) >= maxGlobalPanels {
			return fmt.Errorf("%w: too many global panels", ErrGlobalPanelValidation)
		}
		id, err := newGlobalPanelID("op-")
		if err != nil {
			return errOutsidePreviews
		}
		ref, err := newGlobalPanelID("op-")
		if err != nil {
			return errOutsidePreviews
		}
		data, _ := json.Marshal(outsidePreviewData{Ref: ref, Line: line})
		now := time.Now().UTC().Format(time.RFC3339)
		fields := map[string]json.RawMessage{"data": data}
		setJSONField(fields, "id", id)
		setJSONField(fields, "kind", outsidePreviewKind)
		setJSONField(fields, "title", outsidePreviewTitle)
		setJSONField(fields, "source_workspace", "")
		setJSONField(fields, "created_at", now)
		setJSONField(fields, "updated_at", now)
		item := cachedGlobalPanelItem{id: id, kind: outsidePreviewKind, fields: fields}
		preview := wsmeta.OutsidePreview{Ref: ref, Path: path, Title: title}
		if d.meta != nil {
			body, _ := json.Marshal(fields)
			if err := d.meta.AddOutsidePreviewPanel(ctx, id, body, preview); err != nil {
				return errOutsidePreviews
			}
		} else {
			// Publish mapping first: a crash can leave only an ignored orphan,
			// never a durable panel whose mapping was not written yet.
			if cg.outside == nil {
				cg.outside = map[string]wsmeta.OutsidePreview{}
			}
			cg.outside[id] = preview
			if err := saveOutsidePreviewsFile(d.dir, cg.outside); err != nil {
				delete(cg.outside, id)
				return err
			}
			prev := cg.panels
			cg.panels = append(append([]cachedGlobalPanelItem(nil), prev...), item)
			if err := cg.saveFallback(d.dir); err != nil {
				cg.panels = prev
				delete(cg.outside, id)
				cg.outsideErr = saveOutsidePreviewsFile(d.dir, cg.outside)
				return errOutsidePreviews
			}
			created, _ = projectGlobalPanel(item)
			return nil
		}
		if cg.outside == nil {
			cg.outside = map[string]wsmeta.OutsidePreview{}
		}
		cg.outside[id] = preview
		cg.panels = append(cg.panels, item)
		created, _ = projectGlobalPanel(item)
		return nil
	})
	return created, snap, err
}

func validateOutsidePreviewUpdate(existing cachedGlobalPanelItem, req globalPanelsPostReq) (json.RawMessage, error) {
	for key := range req.fields {
		if key != "action" && key != "id" && key != "kind" && key != "data" {
			return nil, fmt.Errorf("%w: unexpected outside preview field", ErrGlobalPanelValidation)
		}
	}
	if req.Title != nil || req.SourceWorkspace != nil || req.Label != "" || req.Order != nil || (req.Kind != "" && req.Kind != outsidePreviewKind) {
		return nil, fmt.Errorf("%w: outside preview metadata is private", ErrGlobalPanelValidation)
	}
	old, err := validateOutsidePreviewData(existing.fields["data"])
	if err != nil {
		return nil, err
	}
	data := existing.fields["data"]
	if len(bytes.TrimSpace(req.Data)) != 0 {
		next, err := validateOutsidePreviewData(req.Data)
		if err != nil {
			return nil, err
		}
		if next.Ref != old.Ref {
			return nil, fmt.Errorf("%w: outside preview ref cannot change", ErrGlobalPanelValidation)
		}
		data, _ = json.Marshal(next)
	}
	return data, nil
}
