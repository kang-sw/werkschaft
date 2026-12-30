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
	"strings"
	"time"
)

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
	fields          map[string]json.RawMessage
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
		if d.outsideOwner(r) {
			cg.hydrateOutsidePanels(&snap)
		}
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
	req.fields = decodeBodyFields(raw)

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
	if kind == outsidePreviewKind {
		return GlobalPanel{}, globalPanelsSnapshot{}, fmt.Errorf("%w: outside previews require the owner pin route", ErrGlobalPanelValidation)
	}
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
		if existing.kind == outsidePreviewKind {
			data, err := validateOutsidePreviewUpdate(existing, req)
			if err != nil {
				return err
			}
			// Rebuild only this kind's closed public shape. Older/untrusted
			// metadata must not survive a successful write into shared storage.
			nextFields := map[string]json.RawMessage{"data": data}
			setJSONField(nextFields, "id", existing.id)
			setJSONField(nextFields, "kind", outsidePreviewKind)
			setJSONField(nextFields, "title", outsidePreviewTitle)
			setJSONField(nextFields, "source_workspace", "")
			p, _ := projectGlobalPanel(existing)
			setJSONField(nextFields, "created_at", p.CreatedAt)
			setJSONField(nextFields, "updated_at", time.Now().UTC().Format(time.RFC3339))
			nextItem := cachedGlobalPanelItem{id: existing.id, kind: outsidePreviewKind, fields: nextFields}
			if d.meta != nil {
				body, _ := json.Marshal(nextFields)
				if err := d.meta.UpdateGlobalPanel(ctx, existing.id, existing.kind, "", body); err != nil {
					if errors.Is(err, os.ErrNotExist) {
						return ErrGlobalPanelNotFound
					}
					return errOutsidePreviews
				}
				cg.panels[idx] = nextItem
			} else {
				cg.panels[idx] = nextItem
				if err := cg.saveFallback(d.dir); err != nil {
					cg.panels[idx] = existing
					return errOutsidePreviews
				}
			}
			updated, _ = projectGlobalPanel(nextItem)
			return nil
		}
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
			delete(cg.outside, id)
			return nil
		}
		prev := cg.panels
		cg.panels = append(append([]cachedGlobalPanelItem(nil), cg.panels[:idx]...), cg.panels[idx+1:]...)
		if err := cg.saveFallback(d.dir); err != nil {
			cg.panels = prev
			return err
		}
		if _, ok := cg.outside[id]; ok {
			// Remove the public reference first. Failed cleanup leaves an
			// orphan excluded from RAM and swept on the next startup.
			delete(cg.outside, id)
			cg.outsideErr = saveOutsidePreviewsFile(d.dir, cg.outside)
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
