package wsdashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Machine-global dashboard memos (shared across all workspaces, UI tabs, and
// Companion Brain). Unknown JSON fields survive read/modify/write; schema
// version > 1 refuses writes so newer binaries are never clobbered.
const (
	memoSchemaVersion = 1
	memoEvent         = "memos"
	maxMemoBytes      = 8000
)

var (
	// ErrMemoNotFound reports that a memo ID was not present.
	ErrMemoNotFound = errors.New("memo not found")
	// ErrMemoValidation reports empty or oversized (>8000 UTF-8 bytes) text.
	ErrMemoValidation = errors.New("memo text must contain 1–8000 bytes")
)

// GlobalMemo is one machine-global memo entry.
type GlobalMemo struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Keep memo as a type alias for internal tests and readability.
type memo = GlobalMemo

type memoDoc struct {
	fields map[string]json.RawMessage
	items  []map[string]json.RawMessage
}

type cachedGlobalMemoItem struct {
	position        int
	sourceWorkspace string
	fields          map[string]json.RawMessage
}

type cachedGlobalMemos struct {
	schemaVersion int
	fields        map[string]json.RawMessage
	items         []cachedGlobalMemoItem
	loadErr       error
}

type memoEventHub struct {
	mu      sync.Mutex
	seq     uint64
	payload []byte
	wake    chan struct{}
}

func (h *memoEventHub) current() (uint64, []byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.seq, h.payload, h.wake
}

func (h *memoEventHub) publish(payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	h.payload = payload
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
}

func memoWorkspaceHash(workspace string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(workspace)))
}

func memoFile(dir, workspace string) string {
	return filepath.Join(dir, "memos", memoWorkspaceHash(workspace)+".json")
}

func globalMemoFile(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "global-memos.json")
}

func (cg *cachedGlobalMemos) memos() []GlobalMemo {
	out := []GlobalMemo{}
	if cg == nil {
		return out
	}
	for _, item := range cg.items {
		if item.fields == nil {
			continue
		}
		var m GlobalMemo
		_ = json.Unmarshal(item.fields["id"], &m.ID)
		_ = json.Unmarshal(item.fields["text"], &m.Text)
		if m.ID != "" && m.Text != "" {
			out = append(out, m)
		}
	}
	return out
}

func decodeGlobalMemoItems(rows []wsmeta.GlobalMemo) []cachedGlobalMemoItem {
	items := make([]cachedGlobalMemoItem, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		trimmed := bytes.TrimSpace(row.Body)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
			continue
		}
		var id, text string
		_ = json.Unmarshal(fields["id"], &id)
		if id == "" {
			id = row.ID
		}
		_ = json.Unmarshal(fields["text"], &text)
		if id == "" || text == "" || seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, cachedGlobalMemoItem{
			position:        row.Position,
			sourceWorkspace: row.SourceWorkspace,
			fields:          fields,
		})
	}
	return items
}

// loadMemosFromMeta populates the RAM-backed machine-global memo cache from
// wsmeta, running the 1-time idempotent migration from legacy per-workspace
// memos when not yet recorded. Zero legacy rows/files are deleted.
func (d *Daemon) loadMemosFromMeta(snap *wsmeta.Snapshot) {
	cg := &cachedGlobalMemos{schemaVersion: memoSchemaVersion}
	if snap != nil {
		if !snap.GlobalMemosMigrated && d.meta != nil {
			migrated, ran, err := d.meta.MigrateGlobalMemos(context.Background(), time.Now().UnixMilli())
			if err != nil {
				cg.loadErr = err
			} else if ran {
				snap.GlobalMemos = migrated
				snap.GlobalMemosMigrated = true
			} else if fresh, err := d.meta.Load(context.Background()); err == nil {
				snap.GlobalMemos = fresh.GlobalMemos
				snap.GlobalMemosMigrated = fresh.GlobalMemosMigrated
			}
		}
		cg.items = decodeGlobalMemoItems(snap.GlobalMemos)
	}
	d.memoMu.Lock()
	d.globalMemos = cg
	d.memoMu.Unlock()
}

// loadGlobalMemosFallback populates the RAM cache in d.meta == nil mode from
// <dir>/global-memos.json, performing a 1-time idempotent merge of any legacy
// <dir>/memos/*.json files when global-memos.json does not yet exist.
func (d *Daemon) loadGlobalMemosFallback() {
	d.memoMu.Lock()
	defer d.memoMu.Unlock()
	d.ensureGlobalMemosFallbackLocked()
}

func (d *Daemon) ensureGlobalMemosLocked() {
	if d.globalMemos != nil {
		return
	}
	if d.meta != nil {
		d.globalMemos = &cachedGlobalMemos{schemaVersion: memoSchemaVersion}
		return
	}
	d.ensureGlobalMemosFallbackLocked()
}

func (d *Daemon) ensureGlobalMemosFallbackLocked() {
	cg := &cachedGlobalMemos{
		schemaVersion: memoSchemaVersion,
		fields:        map[string]json.RawMessage{},
	}
	file := globalMemoFile(d.dir)
	if file == "" {
		d.globalMemos = cg
		return
	}
	raw, err := os.ReadFile(file)
	if err == nil {
		doc, parseErr := parseMemoDocBytes(raw)
		if parseErr != nil {
			cg.loadErr = parseErr
			d.globalMemos = cg
			return
		}
		var ver int
		_ = json.Unmarshal(doc.fields["schema_version"], &ver)
		if ver > 0 {
			cg.schemaVersion = ver
		}
		cg.fields = doc.fields
		cg.items = itemsFromDocMaps(doc.items)
		d.globalMemos = cg
		return
	}
	if !errors.Is(err, os.ErrNotExist) {
		cg.loadErr = err
		d.globalMemos = cg
		return
	}

	// 1-time idempotent migration from <dir>/memos/*.json without deleting legacy files.
	legacyDir := filepath.Join(d.dir, "memos")
	entries, readErr := os.ReadDir(legacyDir)
	seen := map[string]bool{}
	var migratedMaps []map[string]json.RawMessage
	if readErr == nil {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			doc, err := readMemoDoc(filepath.Join(legacyDir, ent.Name()))
			if err != nil {
				continue
			}
			for _, item := range doc.items {
				var id, text string
				_ = json.Unmarshal(item["id"], &id)
				_ = json.Unmarshal(item["text"], &text)
				if id == "" || text == "" || seen[id] {
					continue
				}
				seen[id] = true
				migratedMaps = append(migratedMaps, item)
			}
		}
	}
	doc := memoDoc{fields: map[string]json.RawMessage{}, items: migratedMaps}
	if doc.items == nil {
		doc.items = []map[string]json.RawMessage{}
	}
	if err := doc.save(file); err != nil {
		cg.loadErr = err
		d.globalMemos = cg
		return
	}
	cg.fields = doc.fields
	cg.items = itemsFromDocMaps(doc.items)
	d.globalMemos = cg
}

func itemsFromDocMaps(rawItems []map[string]json.RawMessage) []cachedGlobalMemoItem {
	items := make([]cachedGlobalMemoItem, 0, len(rawItems))
	seen := make(map[string]bool, len(rawItems))
	for i, fields := range rawItems {
		if fields == nil {
			continue
		}
		var id, text string
		_ = json.Unmarshal(fields["id"], &id)
		_ = json.Unmarshal(fields["text"], &text)
		if id == "" || text == "" || seen[id] {
			continue
		}
		seen[id] = true
		var sw string
		_ = json.Unmarshal(fields["source_workspace"], &sw)
		items = append(items, cachedGlobalMemoItem{
			position:        i,
			sourceWorkspace: sw,
			fields:          fields,
		})
	}
	return items
}

func readMemoDoc(file string) (memoDoc, error) {
	doc := memoDoc{fields: map[string]json.RawMessage{}, items: []map[string]json.RawMessage{}}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	return parseMemoDocBytes(raw)
}

func parseMemoDocBytes(raw []byte) (memoDoc, error) {
	doc := memoDoc{fields: map[string]json.RawMessage{}, items: []map[string]json.RawMessage{}}
	if err := json.Unmarshal(raw, &doc.fields); err != nil || doc.fields == nil {
		return doc, fmt.Errorf("invalid memo document")
	}
	var version int
	if err := json.Unmarshal(doc.fields["schema_version"], &version); err != nil {
		return doc, fmt.Errorf("invalid memo schema_version")
	}
	if raw := doc.fields["memos"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &doc.items); err != nil {
			return doc, err
		}
	}
	return doc, nil
}

func (doc memoDoc) memos() []memo {
	out := []memo{}
	for _, item := range doc.items {
		var m memo
		_ = json.Unmarshal(item["id"], &m.ID)
		_ = json.Unmarshal(item["text"], &m.Text)
		if m.ID != "" && m.Text != "" {
			out = append(out, m)
		}
	}
	return out
}

func (doc memoDoc) save(file string) error {
	var version int
	_ = json.Unmarshal(doc.fields["schema_version"], &version)
	if version > memoSchemaVersion {
		return fmt.Errorf("memo schema_version %d is newer than supported %d", version, memoSchemaVersion)
	}
	doc.fields["schema_version"], _ = json.Marshal(memoSchemaVersion)
	doc.fields["memos"], _ = json.Marshal(doc.items)
	raw, err := json.MarshalIndent(doc.fields, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writePrivateFile(dir, filepath.Base(file), append(raw, '\n'))
}

func (cg *cachedGlobalMemos) saveFallback(dir string) error {
	file := globalMemoFile(dir)
	if file == "" {
		return nil
	}
	items := make([]map[string]json.RawMessage, 0, len(cg.items))
	for _, it := range cg.items {
		items = append(items, it.fields)
	}
	fields := cg.fields
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	doc := memoDoc{fields: fields, items: items}
	return doc.save(file)
}

// GlobalMemos returns all machine-global memos from RAM (0 disk I/O).
func (d *Daemon) GlobalMemos() []GlobalMemo {
	if d == nil {
		return []GlobalMemo{}
	}
	d.memoMu.Lock()
	defer d.memoMu.Unlock()
	d.ensureGlobalMemosLocked()
	if d.globalMemos.loadErr != nil {
		return []GlobalMemo{}
	}
	return d.globalMemos.memos()
}

// GlobalMemoCount returns the total count of machine-global memos from RAM (0 disk I/O).
func (d *Daemon) GlobalMemoCount() int {
	if d == nil {
		return 0
	}
	d.memoMu.Lock()
	defer d.memoMu.Unlock()
	d.ensureGlobalMemosLocked()
	if d.globalMemos.loadErr != nil {
		return 0
	}
	return len(d.globalMemos.memos())
}

func (d *Daemon) notifyMemoChanged(memos []GlobalMemo) {
	if d == nil {
		return
	}
	payload, err := json.Marshal(struct {
		Memos []GlobalMemo `json:"memos"`
		Count int          `json:"count"`
	}{Memos: memos, Count: len(memos)})
	if err == nil {
		d.memosHub.publish(payload)
	}
	d.daemonBridge.notifyLive()
}

// AddGlobalMemo adds one trimmed memo (1–8000 UTF-8 bytes), persists via one
// SQLite WAL transaction (or fallback file), updates the RAM cache, and
// publishes an SSE memos event plus Companion live notification.
func (d *Daemon) AddGlobalMemo(ctx context.Context, text, sourceWorkspace string) (GlobalMemo, []GlobalMemo, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxMemoBytes {
		return GlobalMemo{}, nil, ErrMemoValidation
	}
	text = d.liveTokens().Mask(text)
	sourceWorkspace = strings.TrimSpace(sourceWorkspace)
	var (
		created GlobalMemo
		all     []GlobalMemo
	)
	if err := func() error {
		d.memoMu.Lock()
		defer d.memoMu.Unlock()
		d.ensureGlobalMemosLocked()
		cg := d.globalMemos
		if cg.loadErr != nil {
			return cg.loadErr
		}
		if cg.schemaVersion > memoSchemaVersion {
			return fmt.Errorf("memo schema_version %d is newer than supported %d", cg.schemaVersion, memoSchemaVersion)
		}
		id, err := newToken()
		if err != nil {
			return fmt.Errorf("cannot create memo: %w", err)
		}
		idRaw, _ := json.Marshal(id)
		textRaw, _ := json.Marshal(text)
		fields := map[string]json.RawMessage{"id": idRaw, "text": textRaw}
		if sourceWorkspace != "" {
			fields["source_workspace"], _ = json.Marshal(sourceWorkspace)
		}
		pos := 0
		if d.meta != nil {
			body, err := json.Marshal(fields)
			if err != nil {
				return fmt.Errorf("cannot encode memo: %w", err)
			}
			pos, err = d.meta.AddGlobalMemo(ctx, wsmeta.GlobalMemo{
				ID:              id,
				SourceWorkspace: sourceWorkspace,
				Body:            body,
			})
			if err != nil {
				return err
			}
		} else {
			prevItems := cg.items
			cg.items = append([]cachedGlobalMemoItem{{sourceWorkspace: sourceWorkspace, fields: fields}}, cg.items...)
			if err := cg.saveFallback(d.dir); err != nil {
				cg.items = prevItems
				return err
			}
		}
		if d.meta != nil {
			cg.items = append([]cachedGlobalMemoItem{{
				position:        pos,
				sourceWorkspace: sourceWorkspace,
				fields:          fields,
			}}, cg.items...)
		}
		created = GlobalMemo{ID: id, Text: text}
		all = cg.memos()
		return nil
	}(); err != nil {
		return GlobalMemo{}, nil, err
	}
	d.notifyMemoChanged(all)
	return created, all, nil
}

// EditGlobalMemo edits an existing memo's text while preserving all unknown JSON
// fields and position, updates RAM, and broadcasts SSE/live updates.
func (d *Daemon) EditGlobalMemo(ctx context.Context, id, text string) (GlobalMemo, []GlobalMemo, error) {
	id = strings.TrimSpace(id)
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxMemoBytes {
		return GlobalMemo{}, nil, ErrMemoValidation
	}
	text = d.liveTokens().Mask(text)
	var (
		updated GlobalMemo
		all     []GlobalMemo
	)
	if err := func() error {
		d.memoMu.Lock()
		defer d.memoMu.Unlock()
		d.ensureGlobalMemosLocked()
		cg := d.globalMemos
		if cg.loadErr != nil {
			return cg.loadErr
		}
		if cg.schemaVersion > memoSchemaVersion {
			return fmt.Errorf("memo schema_version %d is newer than supported %d", cg.schemaVersion, memoSchemaVersion)
		}
		idx := findMemoIndexLocked(cg.items, id)
		if idx < 0 {
			return ErrMemoNotFound
		}
		nextFields := make(map[string]json.RawMessage, len(cg.items[idx].fields)+1)
		for k, v := range cg.items[idx].fields {
			nextFields[k] = v
		}
		nextFields["text"], _ = json.Marshal(text)
		if d.meta != nil {
			body, err := json.Marshal(nextFields)
			if err != nil {
				return fmt.Errorf("cannot encode memo: %w", err)
			}
			if err := d.meta.UpdateGlobalMemo(ctx, cg.items[idx].position, wsmeta.GlobalMemo{
				ID:              id,
				SourceWorkspace: cg.items[idx].sourceWorkspace,
				Body:            body,
			}); err != nil {
				return err
			}
			cg.items[idx].fields = nextFields
		} else {
			prevFields := cg.items[idx].fields
			cg.items[idx].fields = nextFields
			if err := cg.saveFallback(d.dir); err != nil {
				cg.items[idx].fields = prevFields
				return err
			}
		}
		updated = GlobalMemo{ID: id, Text: text}
		all = cg.memos()
		return nil
	}(); err != nil {
		return GlobalMemo{}, nil, err
	}
	d.notifyMemoChanged(all)
	return updated, all, nil
}

// DeleteGlobalMemo removes one machine-global memo by id and broadcasts SSE/live updates.
func (d *Daemon) DeleteGlobalMemo(ctx context.Context, id string) ([]GlobalMemo, error) {
	id = strings.TrimSpace(id)
	var all []GlobalMemo
	if err := func() error {
		d.memoMu.Lock()
		defer d.memoMu.Unlock()
		d.ensureGlobalMemosLocked()
		cg := d.globalMemos
		if cg.loadErr != nil {
			return cg.loadErr
		}
		if cg.schemaVersion > memoSchemaVersion {
			return fmt.Errorf("memo schema_version %d is newer than supported %d", cg.schemaVersion, memoSchemaVersion)
		}
		idx := findMemoIndexLocked(cg.items, id)
		if idx < 0 {
			return ErrMemoNotFound
		}
		if d.meta != nil {
			if err := d.meta.DeleteGlobalMemo(ctx, cg.items[idx].position); err != nil {
				return err
			}
			cg.items = append(cg.items[:idx], cg.items[idx+1:]...)
		} else {
			prevItems := cg.items
			cg.items = append(append([]cachedGlobalMemoItem(nil), cg.items[:idx]...), cg.items[idx+1:]...)
			if err := cg.saveFallback(d.dir); err != nil {
				cg.items = prevItems
				return err
			}
		}
		all = cg.memos()
		return nil
	}(); err != nil {
		return nil, err
	}
	d.notifyMemoChanged(all)
	return all, nil
}

func findMemoIndexLocked(items []cachedGlobalMemoItem, targetID string) int {
	if targetID == "" {
		return -1
	}
	for i, item := range items {
		if item.fields == nil {
			continue
		}
		var id string
		_ = json.Unmarshal(item.fields["id"], &id)
		if id == targetID {
			return i
		}
	}
	return -1
}

func (d *Daemon) handleMemos(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Workspace string `json:"workspace"`
		Action    string `json:"action"`
		ID        string `json:"id"`
		Text      string `json:"text"`
	}
	if r.Method == http.MethodGet {
		d.memoMu.Lock()
		d.ensureGlobalMemosLocked()
		loadErr := d.globalMemos.loadErr
		memos := d.globalMemos.memos()
		d.memoMu.Unlock()
		if loadErr != nil {
			http.Error(w, loadErr.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Memos    []GlobalMemo `json:"memos"`
			Writable bool         `json:"writable"`
		}{memos, localViewer(r)})
		return
	}
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !workspaceBody(w, r, &req) {
		return
	}
	var (
		all []GlobalMemo
		err error
	)
	switch req.Action {
	case "add":
		_, all, err = d.AddGlobalMemo(r.Context(), req.Text, req.Workspace)
	case "edit":
		_, all, err = d.EditGlobalMemo(r.Context(), req.ID, req.Text)
	case "delete":
		all, err = d.DeleteGlobalMemo(r.Context(), req.ID)
	default:
		http.Error(w, "unknown memo action", http.StatusBadRequest)
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrMemoValidation):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, ErrMemoNotFound):
			http.NotFound(w, r)
		default:
			http.Error(w, err.Error(), http.StatusConflict)
		}
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Memos    []GlobalMemo `json:"memos"`
		Writable bool         `json:"writable"`
	}{all, localViewer(r)})
}
