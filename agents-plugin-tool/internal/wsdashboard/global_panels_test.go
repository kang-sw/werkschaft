package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type globalPanelsAPIResp struct {
	OK       bool                 `json:"ok"`
	Panel    *GlobalPanel         `json:"panel"`
	Preset   *GlobalLaunchPreset  `json:"preset"`
	Panels   []GlobalPanel        `json:"panels"`
	Presets  []GlobalLaunchPreset `json:"presets"`
	Rev      uint64               `json:"rev"`
	Writable bool                 `json:"writable"`
}

func TestGlobalPanelsPreviewUpdateKeepsZoom(t *testing.T) {
	f := startPageFixture(t)
	post := func(body string) globalPanelsAPIResp {
		t.Helper()
		code, _, raw := postJSON(t, f.base+globalPanelsRoute, f.base, body)
		if code != http.StatusOK {
			t.Fatalf("POST = %d: %s", code, raw)
		}
		var resp globalPanelsAPIResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	panel := post(fmt.Sprintf(`{"action":"add","kind":"preview","data":{"root":%q,"path":"read.html"}}`, f.project)).Panel
	updated := post(fmt.Sprintf(`{"action":"update","id":%q,"data":{"root":%q,"path":"read.html","zoom":1.25}}`, panel.ID, f.project)).Panel
	var data map[string]any
	if err := json.Unmarshal(updated.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["zoom"] != 1.25 || data["path"] != "read.html" {
		t.Fatalf("preview update data = %s", updated.Data)
	}
	_, _, raw := webGet(t, f.base+globalPanelsRoute, nil)
	var saved globalPanelsAPIResp
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Panels) != 1 || !strings.Contains(string(saved.Panels[0].Data), `"zoom":1.25`) {
		t.Fatalf("persisted preview = %s", raw)
	}
}

func TestGlobalPanelsCRUDValidationAndTrustedWrite(t *testing.T) {
	f := startPageFixture(t)
	urlPath := f.base + globalPanelsRoute

	// 1. Initial GET: RAM-only, no-store, charset=utf-8, non-null empty arrays.
	code, hdr, raw := webGet(t, urlPath, nil)
	if code != http.StatusOK {
		t.Fatalf("GET global-panels = %d: %s", code, raw)
	}
	if cc := hdr.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "application/json") || !strings.Contains(ct, "charset=utf-8") {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	if !strings.Contains(raw, `"panels":[]`) || !strings.Contains(raw, `"presets":[]`) {
		t.Fatalf("empty GET should serialize [] not null: %s", raw)
	}
	var got globalPanelsAPIResp
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Rev != 0 || !got.Writable {
		t.Fatalf("initial GET = %+v, want rev=0 writable=true", got)
	}

	// 2. TrustedWrite gates: non-local -> 404, cross-origin/bad fetch -> 403, PUT -> 405.
	for _, peer := range []string{"192.168.0.2:1234", "127.0.0.1:1234"} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost"+globalPanelsRoute, strings.NewReader(`{"action":"add","kind":"scratchpad","data":{"text":"hi"}}`))
		r.RemoteAddr = peer
		if strings.HasPrefix(peer, "127.") {
			r.Host = "192.168.0.10"
		}
		r.Header.Set("Origin", "http://"+r.Host)
		w := httptest.NewRecorder()
		f.d.handleGlobalPanels(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("non-local POST (%s) = %d, want 404", peer, w.Code)
		}
	}
	// LAN GET succeeds with writable: false.
	{
		r := httptest.NewRequest(http.MethodGet, "http://localhost"+globalPanelsRoute, nil)
		r.RemoteAddr = "192.168.0.2:1234"
		w := httptest.NewRecorder()
		f.d.handleGlobalPanels(w, r)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"writable":false`) {
			t.Fatalf("LAN GET = %d %s, want 200 writable:false", w.Code, w.Body.String())
		}
	}
	for _, origin := range []string{"http://evil.example", "null", ""} {
		if code, _, _ := postJSON(t, urlPath, origin, `{"action":"add","kind":"scratchpad","data":{"text":"x"}}`); code != http.StatusForbidden {
			t.Errorf("POST origin %q = %d, want 403", origin, code)
		}
	}
	// Cross-site fetch metadata rejected with 403.
	{
		r := httptest.NewRequest(http.MethodPost, "http://localhost"+globalPanelsRoute, strings.NewReader(`{"action":"add","kind":"scratchpad","data":{"text":"x"}}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Host = "localhost:1234"
		r.Header.Set("Origin", "http://localhost:1234")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		w := httptest.NewRecorder()
		f.d.handleGlobalPanels(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("cross-site POST = %d, want 403", w.Code)
		}
	}
	if code, _, _ := webDo(t, http.MethodPut, urlPath, nil, `{}`); code != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d, want 405", code)
	}

	// 3. Oversized request body (> 64 KiB) rejected with 413.
	oversized := `{"action":"add","kind":"scratchpad","data":{"text":"` + strings.Repeat("a", globalPanelsBodyLimit+100) + `"}}`
	if code, _, _ := postJSON(t, urlPath, f.base, oversized); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body = %d, want 413", code)
	}

	// 4. Validation errors (400).
	absRoot := t.TempDir()
	badPayloads := map[string]string{
		"unknown-action":         `{"action":"bogus"}`,
		"web-javascript":         `{"action":"add","kind":"web","data":{"url":"javascript:alert(1)"}}`,
		"web-data-scheme":        `{"action":"add","kind":"web","data":{"url":"data:text/html,hi"}}`,
		"web-file-scheme":        `{"action":"add","kind":"web","data":{"url":"file:///etc/passwd"}}`,
		"web-empty-host":         `{"action":"add","kind":"web","data":{"url":"http:///onlypath"}}`,
		"web-path-rejected":      `{"action":"add","kind":"web","data":{"url":"http://127.0.0.1:3000","path":"index.html"}}`,
		"explorer-rel-root":      `{"action":"add","kind":"explorer","data":{"root":"relative/dir","dir":""}}`,
		"explorer-dir-traversal": fmt.Sprintf(`{"action":"add","kind":"explorer","data":{"root":%q,"dir":"../secret"}}`, absRoot),
		"preview-empty-path":     fmt.Sprintf(`{"action":"add","kind":"preview","data":{"root":%q,"path":""}}`, absRoot),
		"preview-traversal":      fmt.Sprintf(`{"action":"add","kind":"preview","data":{"root":%q,"path":"a/../../b"}}`, absRoot),
		"preview-out-true":       fmt.Sprintf(`{"action":"add","kind":"preview","data":{"root":%q,"path":"a.md","out":true}}`, absRoot),
		"scratchpad-text-cap":    `{"action":"add","kind":"scratchpad","data":{"text":"` + strings.Repeat("x", maxGlobalPanelTextBytes+1) + `"}}`,
		"title-cap":              `{"action":"add","kind":"scratchpad","title":"` + strings.Repeat("t", maxGlobalPanelTitleBytes+1) + `","data":{"text":"ok"}}`,
		"reserved-terminal":      `{"action":"add","kind":"terminal","data":{}}`,
		"reserved-panel":         `{"action":"add","kind":"panel","data":{}}`,
		"reserved-topic":         `{"action":"add","kind":"topic","data":{}}`,
		"bad-custom-kind":        `{"action":"add","kind":"BadKind!","data":{}}`,
		"custom-data-cap":        `{"action":"add","kind":"repo_whiteboard","data":{"blob":"` + strings.Repeat("z", maxGlobalPanelTextBytes) + `"}}`,
		"preset-bad-kind":        `{"action":"preset_add","kind":"scratchpad","label":"Bad","data":{}}`,
		"preset-empty-label":     `{"action":"preset_add","kind":"url","label":"   ","data":{"url":"https://example.com"}}`,
		"preset-url-js":          `{"action":"preset_add","kind":"url","label":"Bad","data":{"url":"javascript:void(0)"}}`,
		"preset-file-rel-abs":    `{"action":"preset_add","kind":"file","label":"Bad","data":{"abs_path":"rel/file.txt"}}`,
		"preset-file-root-only":  `{"action":"preset_add","kind":"file","label":"Bad","data":{"abs_path":"/"}}`,
		"preset-folder-rel-root": `{"action":"preset_add","kind":"folder","label":"Bad","data":{"root":"not/abs"}}`,
	}
	for name, body := range badPayloads {
		if code, _, msg := postJSON(t, urlPath, f.base, body); code != http.StatusBadRequest {
			t.Errorf("bad payload %s = %d, want 400: %s", name, code, msg)
		}
	}

	// 5. Valid add, update, reorder, remove, and preset_add/preset_remove.
	post := func(body string) globalPanelsAPIResp {
		t.Helper()
		c, _, out := postJSON(t, urlPath, f.base, body)
		if c != http.StatusOK {
			t.Fatalf("POST %s = %d: %s", body, c, out)
		}
		var resp globalPanelsAPIResp
		if err := json.Unmarshal([]byte(out), &resp); err != nil {
			t.Fatal(err)
		}
		if !resp.OK {
			t.Fatalf("POST response ok=false: %s", out)
		}
		return resp
	}

	r1 := post(`{"action":"add","kind":"web","title":"Dev","data":{"url":"http://127.0.0.1:5173/app"}}`)
	if r1.Panel == nil || !strings.HasPrefix(r1.Panel.ID, "gp-") || r1.Rev != 1 {
		t.Fatalf("add web = %+v", r1)
	}
	r2 := post(fmt.Sprintf(`{"action":"add","id":"gp-custom","kind":"explorer","title":"Src","source_workspace":%q,"data":{"root":%q,"dir":"sub/dir"}}`, absRoot, absRoot))
	if r2.Panel == nil || r2.Panel.ID != "gp-custom" || r2.Rev != 2 {
		t.Fatalf("add explorer = %+v", r2)
	}
	r3 := post(fmt.Sprintf(`{"action":"add","kind":"preview","title":"Doc","data":{"root":%q,"path":"docs/readme.md"}}`, absRoot))
	r4 := post(`{"action":"add","kind":"scratchpad","title":"Scratch","data":{"text":"line 1"}}`)
	if !strings.Contains(string(r4.Panel.Data), `"title":"Scratch"`) {
		t.Fatalf("scratchpad data.title not synced: %s", r4.Panel.Data)
	}
	r5 := post(`{"action":"add","kind":"repo_whiteboard","title":"WB","data":{"board":"main"}}`)
	if r5.Panel == nil || r5.Panel.Kind != "repo_whiteboard" {
		t.Fatalf("add custom kind = %+v", r5)
	}

	// Update scratchpad preserves kind & created_at, syncs title, rejects missing ID with 404.
	u4 := post(fmt.Sprintf(`{"action":"update","id":%q,"title":"Scratch v2","data":{"text":"line 2"}}`, r4.Panel.ID))
	if u4.Panel.Kind != "scratchpad" || u4.Panel.CreatedAt != r4.Panel.CreatedAt || u4.Panel.Title != "Scratch v2" {
		t.Fatalf("update scratchpad = %+v", u4.Panel)
	}
	if !strings.Contains(string(u4.Panel.Data), `"title":"Scratch v2"`) || !strings.Contains(string(u4.Panel.Data), `"text":"line 2"`) {
		t.Fatalf("updated scratchpad data = %s", u4.Panel.Data)
	}
	if code, _, _ := postJSON(t, urlPath, f.base, `{"action":"update","id":"gp-missing","title":"No"}`); code != http.StatusNotFound {
		t.Errorf("update missing = %d, want 404", code)
	}

	// Reorder validation & execution.
	if code, _, _ := postJSON(t, urlPath, f.base, `{"action":"reorder","order":["gp-custom"]}`); code != http.StatusBadRequest {
		t.Errorf("short reorder = %d, want 400", code)
	}
	wantOrder := []string{r5.Panel.ID, r4.Panel.ID, r3.Panel.ID, r2.Panel.ID, r1.Panel.ID}
	orderBody, _ := json.Marshal(map[string]any{"action": "reorder", "order": wantOrder})
	reordered := post(string(orderBody))
	var gotOrder []string
	for _, p := range reordered.Panels {
		gotOrder = append(gotOrder, p.ID)
	}
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("reordered = %v, want %v", gotOrder, wantOrder)
	}

	// Remove panel & missing 404.
	_ = post(fmt.Sprintf(`{"action":"remove","id":%q}`, r5.Panel.ID))
	if code, _, _ := postJSON(t, urlPath, f.base, fmt.Sprintf(`{"action":"remove","id":%q}`, r5.Panel.ID)); code != http.StatusNotFound {
		t.Errorf("remove missing = %d, want 404", code)
	}

	// Presets: url, file via abs_path (normalized to {root, path}, abs_path dropped), folder via abs_path.
	prURL := post(`{"action":"preset_add","kind":"url","label":"Local","data":{"url":"https://example.com/docs"}}`)
	fileAbs := filepath.Join(absRoot, "notes.md")
	prFile := post(fmt.Sprintf(`{"action":"preset_add","kind":"file","label":"Notes","source_workspace":%q,"data":{"abs_path":%q}}`, absRoot, fileAbs))
	if strings.Contains(string(prFile.Preset.Data), "abs_path") {
		t.Fatalf("file preset should drop abs_path: %s", prFile.Preset.Data)
	}
	var fileData map[string]string
	if err := json.Unmarshal(prFile.Preset.Data, &fileData); err != nil {
		t.Fatal(err)
	}
	if fileData["root"] != filepath.ToSlash(filepath.Clean(absRoot)) || fileData["path"] != "notes.md" {
		t.Fatalf("normalized file preset = %+v", fileData)
	}
	prFolder := post(fmt.Sprintf(`{"action":"preset_add","kind":"folder","label":"Dir","data":{"abs_path":%q}}`, absRoot))
	if strings.Contains(string(prFolder.Preset.Data), "abs_path") || !strings.Contains(string(prFolder.Preset.Data), `"dir":""`) {
		t.Fatalf("normalized folder preset = %s", prFolder.Preset.Data)
	}
	_ = post(fmt.Sprintf(`{"action":"preset_remove","id":%q}`, prURL.Preset.ID))
	if code, _, _ := postJSON(t, urlPath, f.base, fmt.Sprintf(`{"action":"preset_remove","id":%q}`, prURL.Preset.ID)); code != http.StatusNotFound {
		t.Errorf("preset_remove missing = %d, want 404", code)
	}
}

func TestGlobalPanelsCapsAndZeroDiskIOGet(t *testing.T) {
	f := startPageFixture(t)
	urlPath := f.base + globalPanelsRoute

	// Fill up to maxGlobalPanels (32), verify 33rd returns 400.
	for i := 0; i < maxGlobalPanels; i++ {
		body := fmt.Sprintf(`{"action":"add","kind":"scratchpad","title":"P%d","data":{"text":"t%d"}}`, i, i)
		if code, _, msg := postJSON(t, urlPath, f.base, body); code != http.StatusOK {
			t.Fatalf("add panel %d = %d: %s", i, code, msg)
		}
	}
	if code, _, _ := postJSON(t, urlPath, f.base, `{"action":"add","kind":"scratchpad","title":"Over","data":{"text":"x"}}`); code != http.StatusBadRequest {
		t.Fatalf("33rd panel = %d, want 400", code)
	}

	// Fill up to maxGlobalLaunchPresets (32), verify 33rd returns 400.
	for i := 0; i < maxGlobalLaunchPresets; i++ {
		body := fmt.Sprintf(`{"action":"preset_add","kind":"url","label":"U%d","data":{"url":"https://example.com/%d"}}`, i, i)
		if code, _, msg := postJSON(t, urlPath, f.base, body); code != http.StatusOK {
			t.Fatalf("add preset %d = %d: %s", i, code, msg)
		}
	}
	if code, _, _ := postJSON(t, urlPath, f.base, `{"action":"preset_add","kind":"url","label":"Over","data":{"url":"https://example.com/over"}}`); code != http.StatusBadRequest {
		t.Fatalf("33rd preset = %d, want 400", code)
	}

	// Verify GET performs 0 disk/SQLite I/O: load into RAM from meta, close meta,
	// then issue GET and confirm it serves straight from RAM without touching SQLite.
	dir := t.TempDir()
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.AddGlobalPanel(context.Background(), "gp-ram", "scratchpad", "", []byte(`{"id":"gp-ram","kind":"scratchpad","title":"RAM","data":{"title":"RAM","text":"fast"},"future_keep":123}`)); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	ramDaemon := &Daemon{dir: dir, meta: store}
	ramDaemon.loadGlobalPanelsFromMeta(snap)
	// Close the underlying SQLite store so any disk read would fail.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+globalPanelsRoute, nil)
	req.RemoteAddr = "127.0.0.1:9999"
	req.Host = "localhost:9999"
	rec := httptest.NewRecorder()
	ramDaemon.handleGlobalPanels(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"gp-ram"`) {
		t.Fatalf("RAM-only GET after meta.Close = %d %s", rec.Code, rec.Body.String())
	}
}

func TestGlobalPanelsUnknownFieldPreservationAndJSONFallback(t *testing.T) {
	// 1. SQLite path: unknown fields in body_json survive update + reload.
	dir := t.TempDir()
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.AddGlobalPanel(context.Background(), "gp-x", "scratchpad", "/repo/a",
		[]byte(`{"id":"gp-x","kind":"scratchpad","title":"Old","source_workspace":"/repo/a","data":{"title":"Old","text":"a","future_inner":true},"future_outer":"preserve-me","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`)); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	d := &Daemon{dir: dir, meta: store}
	d.loadGlobalPanelsFromMeta(snap)
	newTitle := "New"
	if _, _, err := d.updateGlobalPanel(context.Background(), globalPanelsPostReq{
		Action: "update",
		ID:     "gp-x",
		Title:  &newTitle,
		Data:   json.RawMessage(`{"text":"b"}`),
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	snap2, err := store.Load(context.Background())
	_ = store.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap2.GlobalPanels) != 1 || !strings.Contains(string(snap2.GlobalPanels[0].Body), `"future_outer":"preserve-me"`) {
		t.Fatalf("SQLite update dropped unknown field: %s", snap2.GlobalPanels[0].Body)
	}

	// 2. JSON fallback (d.meta == nil): unknown root & item fields survive write,
	//    GET reads strictly from RAM, and schema_version > 1 keeps reads while refusing writes (409).
	fbDir := t.TempDir()
	fbFile := globalPanelsFile(fbDir)
	initial := `{"schema_version":1,"future_root":{"keep":true},"panels":[{"id":"gp-fb","kind":"scratchpad","title":"FB","source_workspace":"","data":{"title":"FB","text":"v1"},"extra_panel":"gold","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}],"presets":[{"id":"gpr-fb","kind":"url","label":"Home","source_workspace":"","data":{"url":"https://example.com"},"extra_preset":"silver","created_at":"2026-01-01T00:00:00Z"}]}`
	if err := os.WriteFile(fbFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	fd := &Daemon{dir: fbDir}
	fd.loadGlobalPanelsFallback()

	// Update panel in fallback mode and verify unknown root + item fields survive on disk.
	updTitle := "FB Updated"
	if _, _, err := fd.updateGlobalPanel(context.Background(), globalPanelsPostReq{
		Action: "update",
		ID:     "gp-fb",
		Title:  &updTitle,
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(fbFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"schema_version": 1`, `"future_root"`, `"extra_panel": "gold"`, `"extra_preset": "silver"`, `"FB Updated"`} {
		if !strings.Contains(string(saved), want) {
			t.Errorf("fallback file missing %s: %s", want, saved)
		}
	}

	// Corrupt file on disk after load; GET must still serve from RAM (0 disk I/O).
	if err := os.WriteFile(fbFile, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	rGet := httptest.NewRequest(http.MethodGet, "http://localhost"+globalPanelsRoute, nil)
	rGet.RemoteAddr = "127.0.0.1:5000"
	rGet.Host = "localhost:5000"
	wGet := httptest.NewRecorder()
	fd.handleGlobalPanels(wGet, rGet)
	if wGet.Code != http.StatusOK || !strings.Contains(wGet.Body.String(), `"FB Updated"`) {
		t.Fatalf("fallback RAM GET = %d %s", wGet.Code, wGet.Body.String())
	}

	// schema_version > 1: readable in RAM with writable: false; POST returns 409 and preserves file bytes.
	newer := strings.Replace(initial, `"schema_version":1`, `"schema_version":2`, 1)
	if err := os.WriteFile(fbFile, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	fdNew := &Daemon{dir: fbDir}
	fdNew.loadGlobalPanelsFallback()

	wRead := httptest.NewRecorder()
	fdNew.handleGlobalPanels(wRead, rGet)
	if wRead.Code != http.StatusOK || !strings.Contains(wRead.Body.String(), `"writable":false`) || !strings.Contains(wRead.Body.String(), `"gp-fb"`) {
		t.Fatalf("schema_version=2 GET = %d %s, want 200 writable:false", wRead.Code, wRead.Body.String())
	}

	rPost := httptest.NewRequest(http.MethodPost, "http://localhost"+globalPanelsRoute, strings.NewReader(`{"action":"add","kind":"scratchpad","data":{"text":"blocked"}}`))
	rPost.RemoteAddr = "127.0.0.1:5000"
	rPost.Host = "localhost:5000"
	rPost.Header.Set("Origin", "http://localhost:5000")
	wPost := httptest.NewRecorder()
	fdNew.handleGlobalPanels(wPost, rPost)
	if wPost.Code != http.StatusConflict {
		t.Fatalf("schema_version=2 POST = %d, want 409", wPost.Code)
	}
	after, _ := os.ReadFile(fbFile)
	if string(after) != newer {
		t.Fatal("schema_version=2 file was modified on refused write")
	}
}

func TestGlobalPanelsConcurrentRaceAndLiveSSEBroadcast(t *testing.T) {
	f := startPageFixture(t)
	urlPath := f.base + globalPanelsRoute

	// Open BOTH a framed session iframe stream (?frame=1) and an unframed rail stream.
	framedStream := openStream(t, f.base+"/s/livesession/events?frame=1")
	railStream := openStream(t, f.base+railEventsRoute)

	type streamWatcher struct {
		name   string
		ready  chan struct{}
		events chan string
	}
	watch := func(name string, ch <-chan sseEvent) *streamWatcher {
		w := &streamWatcher{name: name, ready: make(chan struct{}, 1), events: make(chan string, 64)}
		go func() {
			for ev := range ch {
				if ev.name == "assets" {
					select {
					case w.ready <- struct{}{}:
					default:
					}
				}
				if ev.name == globalPanelsEvent {
					w.events <- ev.data
				}
			}
		}()
		return w
	}
	fw := watch("framed-session", framedStream)
	rw := watch("rail", railStream)

	wstestutil.WaitSignal(t, "framed session stream assets", fw.ready)
	wstestutil.WaitSignal(t, "rail stream assets", rw.ready)

	// Mutate via HTTP POST and verify BOTH streams receive event: global-panels.
	code, _, out := postJSON(t, urlPath, f.base, `{"action":"add","kind":"scratchpad","title":"Live","data":{"text":"synced"}}`)
	if code != http.StatusOK {
		t.Fatalf("POST add = %d: %s", code, out)
	}
	var added globalPanelsAPIResp
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatal(err)
	}

	waitForEvent := func(w *streamWatcher, needle string) {
		t.Helper()
		deadline := wstestutil.Deadline(t, 5*time.Second)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		for {
			select {
			case raw := <-w.events:
				if strings.Contains(raw, needle) && strings.Contains(raw, `"panels"`) && strings.Contains(raw, `"presets"`) && strings.Contains(raw, `"rev"`) {
					return
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for %s SSE event containing %q", w.name, needle)
			}
		}
	}
	waitForEvent(fw, added.Panel.ID)
	waitForEvent(rw, added.Panel.ID)

	// Concurrent mutations + reads under -race.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < 3; i++ {
				body := fmt.Sprintf(`{"action":"add","kind":"scratchpad","title":"W%d-%d","data":{"text":"v"}}`, idx, i)
				c, _, resp := postJSON(t, urlPath, f.base, body)
				if c != http.StatusOK {
					t.Errorf("concurrent add = %d: %s", c, resp)
					return
				}
				var parsed globalPanelsAPIResp
				if err := json.Unmarshal([]byte(resp), &parsed); err != nil || parsed.Panel == nil {
					t.Errorf("concurrent decode: %v %s", err, resp)
					return
				}
				gc, _, _ := webGet(t, urlPath, nil)
				if gc != http.StatusOK {
					t.Errorf("concurrent GET = %d", gc)
				}
				rc, _, _ := postJSON(t, urlPath, f.base, fmt.Sprintf(`{"action":"remove","id":%q}`, parsed.Panel.ID))
				if rc != http.StatusOK {
					t.Errorf("concurrent remove = %d", rc)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestGlobalPanelEventHubMonotonicRev(t *testing.T) {
	var hub globalPanelEventHub

	// 1. Publishing a newer rev advances seq, updates payload, and closes prior wake.
	seq0, payload0, wake0 := hub.current()
	if seq0 != 0 || payload0 != nil {
		t.Fatalf("initial current = (%d, %q), want (0, nil)", seq0, payload0)
	}
	if !hub.publish(2, []byte(`{"rev":2}`)) {
		t.Fatal("publish(2) = false, want true")
	}
	wstestutil.WaitSignal(t, "wake0 closed after rev 2", wake0)
	seq1, payload1, wake1 := hub.current()
	if seq1 != 1 || string(payload1) != `{"rev":2}` {
		t.Fatalf("after rev 2 current = (%d, %q), want (1, {\"rev\":2})", seq1, payload1)
	}

	// 2. Out-of-order older rev (1) and duplicate rev (2) are ignored without overwriting
	//    h.payload or waking waiting clients.
	if hub.publish(1, []byte(`{"rev":1}`)) {
		t.Fatal("publish(1) after rev 2 = true, want false")
	}
	if hub.publish(2, []byte(`{"rev":2,"dup":true}`)) {
		t.Fatal("publish(2) duplicate = true, want false")
	}
	seqAfterStale, payloadAfterStale, wakeAfterStale := hub.current()
	if seqAfterStale != seq1 || string(payloadAfterStale) != `{"rev":2}` {
		t.Fatalf("stale publishes mutated hub: (%d, %q)", seqAfterStale, payloadAfterStale)
	}
	if wakeAfterStale != wake1 {
		t.Fatal("stale publish replaced wake channel")
	}
	select {
	case <-wake1:
		t.Fatal("stale publish closed wake channel")
	default:
	}

	// 3. Strictly newer rev (3) supersedes rev 2 and wakes listeners.
	if !hub.publish(3, []byte(`{"rev":3}`)) {
		t.Fatal("publish(3) = false, want true")
	}
	wstestutil.WaitSignal(t, "wake1 closed after rev 3", wake1)
	seq2, payload2, _ := hub.current()
	if seq2 != 2 || string(payload2) != `{"rev":3}` {
		t.Fatalf("after rev 3 current = (%d, %q), want (2, {\"rev\":3})", seq2, payload2)
	}

	// 4. Concurrent scrambled-order publishers + readers under -race always settle on maxRev.
	var raceHub globalPanelEventHub
	const maxRev uint64 = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for r := uint64(1); r <= maxRev; r++ {
		wg.Add(1)
		go func(rev uint64) {
			defer wg.Done()
			<-start
			body := []byte(fmt.Sprintf(`{"rev":%d}`, rev))
			raceHub.publish(rev, body)
		}(r)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var lastRev uint64
			for j := 0; j < 32; j++ {
				_, raw, _ := raceHub.current()
				if len(raw) == 0 {
					continue
				}
				var p struct {
					Rev uint64 `json:"rev"`
				}
				if err := json.Unmarshal(raw, &p); err != nil {
					t.Errorf("unmarshal hub payload %q: %v", raw, err)
					return
				}
				if p.Rev < lastRev {
					t.Errorf("observed rev regression: %d -> %d", lastRev, p.Rev)
					return
				}
				lastRev = p.Rev
			}
		}()
	}
	close(start)
	wg.Wait()

	_, finalRaw, _ := raceHub.current()
	var finalSnap struct {
		Rev uint64 `json:"rev"`
	}
	if err := json.Unmarshal(finalRaw, &finalSnap); err != nil {
		t.Fatalf("unmarshal final hub payload %q: %v", finalRaw, err)
	}
	if finalSnap.Rev != maxRev {
		t.Fatalf("final hub rev = %d, want %d (payload=%s)", finalSnap.Rev, maxRev, finalRaw)
	}

	// 5. Daemon notifyGlobalPanelsChanged ignores a delayed older snapshot so a third SSE
	//    client never receives a rolled-back revision.
	f := startPageFixture(t)
	urlPath := f.base + globalPanelsRoute
	code, _, out1 := postJSON(t, urlPath, f.base, `{"action":"add","kind":"scratchpad","title":"Rev1","data":{"text":"one"}}`)
	if code != http.StatusOK {
		t.Fatalf("POST rev1 = %d: %s", code, out1)
	}
	var resp1 globalPanelsAPIResp
	if err := json.Unmarshal([]byte(out1), &resp1); err != nil {
		t.Fatal(err)
	}
	code, _, out2 := postJSON(t, urlPath, f.base, `{"action":"add","kind":"scratchpad","title":"Rev2","data":{"text":"two"}}`)
	if code != http.StatusOK {
		t.Fatalf("POST rev2 = %d: %s", code, out2)
	}
	var resp2 globalPanelsAPIResp
	if err := json.Unmarshal([]byte(out2), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Rev <= resp1.Rev {
		t.Fatalf("expected rev2 (%d) > rev1 (%d)", resp2.Rev, resp1.Rev)
	}
	// Simulate request 1 resuming after request 2 already published rev 2.
	f.d.notifyGlobalPanelsChanged(globalPanelsSnapshot{Panels: resp1.Panels, Presets: resp1.Presets, Rev: resp1.Rev})
	_, hubPayload, _ := f.d.globalPanelsHub.current()
	var gotSnap globalPanelsSnapshot
	if err := json.Unmarshal(hubPayload, &gotSnap); err != nil {
		t.Fatalf("unmarshal daemon hub payload: %v", err)
	}
	if gotSnap.Rev != resp2.Rev || len(gotSnap.Panels) != 2 {
		t.Fatalf("stale notifyGlobalPanelsChanged regressed hub: rev=%d panels=%d, want rev=%d panels=2", gotSnap.Rev, len(gotSnap.Panels), resp2.Rev)
	}
}
