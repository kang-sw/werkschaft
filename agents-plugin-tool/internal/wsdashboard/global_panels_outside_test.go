package wsdashboard

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the gallery isolated from session fixtures and the real daemon. These
// direct HTTP handlers share the same viewer and persistence contracts.
func outsidePanelsDaemon(t *testing.T, dir string, sqlite bool) *Daemon {
	t.Helper()
	d := &Daemon{dir: dir}
	if sqlite {
		store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
			t.Fatal(err)
		}
		d.meta = store
		snap, err := store.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		d.loadGlobalPanelsFromMeta(snap)
	} else {
		d.loadGlobalPanelsFallback()
	}
	return d
}

func outsidePanelsRequest(d *Daemon, method, route, body string, alter func(*http.Request) *http.Request) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:43210"+route, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:43211"
	r.Header.Set("Origin", "http://localhost:43210")
	r.Header.Set("Content-Type", "application/json")
	if alter != nil {
		r = alter(r)
	}
	w := httptest.NewRecorder()
	if route == outsidePanelRoute {
		d.handleOutsidePreviewPanel(w, r)
	} else {
		d.handleGlobalPanels(w, r)
	}
	return w
}

func outsidePanelsJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func outsidePanelsOK(t *testing.T, w *httptest.ResponseRecorder) globalPanelsAPIResp {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("gallery response = %d: %s", w.Code, w.Body.String())
	}
	var resp globalPanelsAPIResp
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func outsidePanelsPin(t *testing.T, d *Daemon, path, title string) GlobalPanel {
	t.Helper()
	w := outsidePanelsRequest(d, http.MethodPost, outsidePanelRoute,
		outsidePanelsJSON(t, map[string]any{"path": path, "title": title, "line": 12}), nil)
	resp := outsidePanelsOK(t, w)
	outsidePanelsNoPrivate(t, w.Body.Bytes(), path, title)
	if resp.Panel == nil || resp.Panel.Kind != outsidePreviewKind {
		t.Fatalf("pin did not return outside panel: %s", w.Body.String())
	}
	return *resp.Panel
}

func outsidePanelsNoPrivate(t *testing.T, raw []byte, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		// Compare JSON's escaped representation too (Windows paths).
		encoded, _ := json.Marshal(secret)
		if bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, encoded[1:len(encoded)-1]) {
			t.Errorf("private value %q reached shared data: %s", secret, raw)
		}
	}
}

func outsidePanelsPublicRows(t *testing.T, d *Daemon) []byte {
	t.Helper()
	if d.meta != nil {
		snap, err := d.meta.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return []byte(outsidePanelsJSON(t, snap.GlobalPanels))
	}
	raw, err := os.ReadFile(globalPanelsFile(d.dir))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Read the actual publication hub as an emitted-event consumer, rather than
// serializing a locally constructed snapshot. This is the payload sent by SSE.
func outsidePanelsEvent(t *testing.T, d *Daemon, previous uint64, wake <-chan struct{}) (uint64, globalPanelsSnapshot, []byte) {
	t.Helper()
	wstestutil.WaitSignal(t, "global-panels publication", wake)
	seq, raw, _ := d.globalPanelsHub.current()
	if seq <= previous || len(raw) == 0 {
		t.Fatalf("global-panels event did not advance: %d -> %d, %s", previous, seq, raw)
	}
	var event globalPanelsSnapshot
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatal(err)
	}
	return seq, event, raw
}

func TestGlobalPanelsOutsideValidator(t *testing.T) {
	ref := "op-0123456789abcdef01234567"
	for _, raw := range []string{
		`{"ref":"op-0123456789abcdef01234567"}`,
		`{"ref":"op-0123456789abcdef01234567","line":12}`,
	} {
		if _, err := validateOutsidePreviewData(json.RawMessage(raw)); err != nil {
			t.Fatalf("valid outside data %s: %v", raw, err)
		}
	}
	for name, raw := range map[string]string{
		"empty": `{}`, "null": `null`, "array": `[]`, "malformed": `{`,
		"missing-ref": `{"line":12}`, "null-ref": `{"ref":null}`,
		"path-ref": `{"ref":"/private/report.md"}`, "url-ref": `{"ref":"http://localhost/ocap/token"}`,
		"wrong-type": `{"ref":4}`, "short": `{"ref":"op-abc"}`,
		"uppercase":       `{"ref":"op-0123456789ABCDEF01234567"}`,
		"zero-line":       fmt.Sprintf(`{"ref":%q,"line":0}`, ref),
		"negative-line":   fmt.Sprintf(`{"ref":%q,"line":-1}`, ref),
		"fractional-line": fmt.Sprintf(`{"ref":%q,"line":1.5}`, ref),
		"string-line":     fmt.Sprintf(`{"ref":%q,"line":"12"}`, ref),
		"null-line":       fmt.Sprintf(`{"ref":%q,"line":null}`, ref),
		"path":            fmt.Sprintf(`{"ref":%q,"path":"/private/report.md"}`, ref),
		"title":           fmt.Sprintf(`{"ref":%q,"title":"Private report"}`, ref),
		"workspace":       fmt.Sprintf(`{"ref":%q,"source_workspace":"/private/project"}`, ref),
		"cap":             fmt.Sprintf(`{"ref":%q,"cap":"http://localhost/ocap/token"}`, ref),
		"unknown":         fmt.Sprintf(`{"ref":%q,"future":true}`, ref),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := validateOutsidePreviewData(json.RawMessage(raw)); !errors.Is(err, ErrGlobalPanelValidation) {
				t.Fatalf("invalid outside data accepted or wrong error: %s, %v", raw, err)
			}
		})
	}
}

func TestGlobalPanelsOutsidePinPrivacyAndValidation(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite=%t", sqlite), func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			d := outsidePanelsDaemon(t, dir, sqlite)
			path := filepath.Join(wstestutil.CanonicalTempDir(t), "private-report.md")
			writeFile(t, path, "outside report")
			title, workspace, cap := "Private report title", "/private/source-workspace", "http://localhost/ocap/private-token"
			seq, _, wake := d.globalPanelsHub.current()
			panel := outsidePanelsPin(t, d, path, title)
			var data outsidePreviewData
			if err := json.Unmarshal(panel.Data, &data); err != nil || !outsidePreviewRefRE.MatchString(data.Ref) || data.Line != 12 {
				t.Fatalf("public data = %s, %v", panel.Data, err)
			}
			_, event, raw := outsidePanelsEvent(t, d, seq, wake)
			if len(event.Panels) != 1 || event.Panels[0].Title != outsidePreviewTitle || event.Panels[0].SourceWorkspace != "" {
				t.Fatalf("shared placeholder = %+v", event.Panels)
			}
			outsidePanelsNoPrivate(t, raw, path, title, workspace, cap)
			outsidePanelsNoPrivate(t, []byte(outsidePanelsJSON(t, panel)), path, title, workspace, cap)
			outsidePanelsNoPrivate(t, outsidePanelsPublicRows(t, d), path, title, workspace, cap)
			if !sqlite {
				info, err := os.Stat(filepath.Join(dir, outsidePreviewsName))
				if err != nil {
					t.Fatal(err)
				}
				if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
					t.Fatalf("private fallback permissions = %v", info.Mode())
				}
			}
			owner := outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", nil)
			hydrated := outsidePanelsOK(t, owner)
			var private struct {
				Ref  string
				Path string
				Out  bool
				Line int
			}
			if len(hydrated.Panels) != 1 {
				t.Fatalf("owner panels = %+v", hydrated.Panels)
			}
			if err := json.Unmarshal(hydrated.Panels[0].Data, &private); err != nil || private.Path != path || !private.Out || private.Ref != data.Ref || private.Line != 12 || hydrated.Panels[0].Title != title {
				t.Fatalf("owner hydration = %s, %v", owner.Body.String(), err)
			}
			if owner.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private hydration must not be cached")
			}
			// Re-publishing an owner-hydrated snapshot still uses the shared
			// placeholder, including stale/untrusted title/workspace/cap data.
			hydrated.Panels[0].SourceWorkspace = workspace
			hydrated.Panels[0].Data = json.RawMessage(outsidePanelsJSON(t, map[string]any{"ref": data.Ref, "line": 12, "path": path, "cap": cap}))
			seq, _, wake = d.globalPanelsHub.current()
			d.notifyGlobalPanelsChanged(globalPanelsSnapshot{Panels: hydrated.Panels, Presets: []GlobalLaunchPreset{}, Rev: hydrated.Rev + 1})
			_, _, raw = outsidePanelsEvent(t, d, seq, wake)
			outsidePanelsNoPrivate(t, raw, path, title, workspace, cap)
			for name, alter := range map[string]func(*http.Request) *http.Request{
				"LAN": func(r *http.Request) *http.Request { r.RemoteAddr = "192.0.2.2:1234"; return r },
				"PWA": func(r *http.Request) *http.Request {
					r.Host = "192.0.2.1:43210"
					r.Header.Set("Origin", "http://"+r.Host)
					return r
				},
				"agent":          agentCurl,
				"render":         func(r *http.Request) *http.Request { r.Header.Set(screenshotRenderHeader, "1"); return r },
				"foreign-origin": func(r *http.Request) *http.Request { r.Header.Set("Origin", "http://elsewhere.invalid"); return r },
				"missing-origin": func(r *http.Request) *http.Request { r.Header.Del("Origin"); return r },
				"cross-site":     func(r *http.Request) *http.Request { r.Header.Set("Sec-Fetch-Site", "cross-site"); return r },
			} {
				t.Run(name, func(t *testing.T) {
					w := outsidePanelsRequest(d, http.MethodPost, outsidePanelRoute,
						outsidePanelsJSON(t, map[string]any{"path": path, "title": title}), alter)
					if w.Code != http.StatusNotFound {
						t.Fatalf("untrusted pin = %d: %s", w.Code, w.Body.String())
					}
					shared := outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", alter)
					resp := outsidePanelsOK(t, shared)
					if len(resp.Panels) != 1 || resp.Panels[0].Title != outsidePreviewTitle {
						t.Fatalf("untrusted GET = %s", shared.Body.String())
					}
					outsidePanelsNoPrivate(t, shared.Body.Bytes(), path, title, workspace, cap)
				})
			}
			for _, route := range []string{outsidePanelRoute, outsidePanelRoute + "/child"} {
				if !isDaemonCurlForbiddenPath(route) {
					t.Errorf("daemon.curl permits private pin route %s", route)
				}
				if _, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: http.MethodPost, Path: route, Body: "{}"}); err == nil {
					t.Errorf("real daemon.curl entry accepted %s", route)
				}
			}
			for name, extra := range map[string]map[string]any{
				"fabricated-ref": {"data": map[string]any{"ref": "op-fedcba9876543210fedcba98"}},
				"raw-path":       {"data": map[string]any{"ref": data.Ref, "path": path}},
				"raw-title":      {"data": map[string]any{"ref": data.Ref, "title": title}},
				"raw-workspace":  {"data": map[string]any{"ref": data.Ref, "source_workspace": workspace}},
				"raw-cap":        {"data": map[string]any{"ref": data.Ref, "cap": cap}},
				"top-title":      {"title": title}, "top-workspace": {"source_workspace": workspace},
				"top-path": {"path": path}, "top-cap": {"cap": cap},
				"unknown": {"future": true},
			} {
				t.Run(name, func(t *testing.T) {
					extra["action"], extra["id"] = "update", panel.ID
					w := outsidePanelsRequest(d, http.MethodPost, globalPanelsRoute, outsidePanelsJSON(t, extra), nil)
					if w.Code != http.StatusBadRequest {
						t.Fatalf("injection = %d: %s", w.Code, w.Body.String())
					}
					outsidePanelsNoPrivate(t, w.Body.Bytes(), path, title, workspace, cap)
				})
			}
			w := outsidePanelsRequest(d, http.MethodPost, globalPanelsRoute,
				outsidePanelsJSON(t, map[string]any{"action": "add", "kind": outsidePreviewKind, "data": map[string]any{"ref": data.Ref}}), nil)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("fabricated generic add = %d: %s", w.Code, w.Body.String())
			}
			// Explicit line updates return only the public projection too.
			w = outsidePanelsRequest(d, http.MethodPost, globalPanelsRoute,
				outsidePanelsJSON(t, map[string]any{"action": "update", "id": panel.ID, "data": map[string]any{"ref": data.Ref, "line": 27}}), nil)
			outsidePanelsOK(t, w)
			outsidePanelsNoPrivate(t, w.Body.Bytes(), path, title, workspace, cap)
			outsidePanelsNoPrivate(t, outsidePanelsPublicRows(t, d), path, title, workspace, cap)
		})
	}
}

func TestGlobalPanelsOutsideRAMOnlyHydrationAndLastRemoval(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite=%t", sqlite), func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			d := outsidePanelsDaemon(t, dir, sqlite)
			path := filepath.Join(wstestutil.CanonicalTempDir(t), "ram-only.md")
			writeFile(t, path, "RAM")
			panel := outsidePanelsPin(t, d, path, "RAM private title")
			var restore func()
			if sqlite {
				if err := d.meta.Close(); err != nil {
					t.Fatal(err)
				}
				// No closed-store access can supply the metadata below.
				restore = func() {}
			} else {
				// Move both persistence files away and replace their names with
				// directories: an accidental read cannot get the old document.
				for _, name := range []string{"global-panels.json", outsidePreviewsName} {
					file := filepath.Join(dir, name)
					if err := os.Rename(file, file+".saved"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(file, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				restore = func() {
					for _, name := range []string{"global-panels.json", outsidePreviewsName} {
						file := filepath.Join(dir, name)
						if err := os.Remove(file); err != nil {
							t.Fatal(err)
						}
						if err := os.Rename(file+".saved", file); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			owner := outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", nil)
			resp := outsidePanelsOK(t, owner)
			if len(resp.Panels) != 1 || resp.Panels[0].Title != "RAM private title" || !bytes.Contains(owner.Body.Bytes(), []byte("ram-only.md")) {
				t.Fatalf("RAM hydration failed: %s", owner.Body.String())
			}
			shared := outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", agentCurl)
			outsidePanelsOK(t, shared)
			outsidePanelsNoPrivate(t, shared.Body.Bytes(), path, "RAM private title")
			seq, _, wake := d.globalPanelsHub.current()
			d.notifyGlobalPanelsChanged(globalPanelsSnapshot{Panels: resp.Panels, Presets: []GlobalLaunchPreset{}, Rev: resp.Rev + 1})
			_, _, raw := outsidePanelsEvent(t, d, seq, wake)
			outsidePanelsNoPrivate(t, raw, path, "RAM private title")
			restore()
			// The prior RAM-only publication consumed a revision. A fresh
			// process has a fresh hub, as it would after reopening the store.
			d = outsidePanelsDaemonAfterClose(t, d, sqlite)
			seq, _, wake = d.globalPanelsHub.current()
			deleted := outsidePanelsRequest(d, http.MethodPost, globalPanelsRoute,
				outsidePanelsJSON(t, map[string]any{"action": "remove", "id": panel.ID}), nil)
			deletion := outsidePanelsOK(t, deleted)
			if deletion.Panels == nil || len(deletion.Panels) != 0 {
				t.Fatalf("last removal reply = %s", deleted.Body.String())
			}
			_, event, raw := outsidePanelsEvent(t, d, seq, wake)
			if event.Panels == nil || len(event.Panels) != 0 || !bytes.Contains(raw, []byte(`"panels":[]`)) {
				t.Fatalf("last removal SSE must contain panels:[]: %s", raw)
			}
			if len(d.globalPanels.outside) != 0 {
				t.Fatal("current delete retained private RAM mapping")
			}
			if sqlite {
				mappings, err := d.meta.LoadOutsidePreviews(context.Background())
				if err != nil || len(mappings) != 0 {
					t.Fatalf("current delete retained SQLite mapping: %+v, %v", mappings, err)
				}
			} else {
				mappings, err := loadOutsidePreviewsFile(dir)
				if err != nil || len(mappings) != 0 {
					t.Fatalf("current delete retained fallback mapping: %+v, %v", mappings, err)
				}
			}
		})
	}
}

func outsidePanelsDaemonAfterClose(t *testing.T, d *Daemon, sqlite bool) *Daemon {
	t.Helper()
	if d.meta != nil {
		if err := d.meta.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return outsidePanelsDaemon(t, d.dir, sqlite)
}

func TestGlobalPanelsOutsideFallbackMainFailureRetainsPrivateMapping(t *testing.T) {
	for _, failure := range []string{"malformed", "unreadable", "future-schema"} {
		t.Run(failure, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			d := outsidePanelsDaemon(t, dir, false)
			path := filepath.Join(wstestutil.CanonicalTempDir(t), "retain.md")
			writeFile(t, path, "retain")
			panel := outsidePanelsPin(t, d, path, "Retained private title")
			mainFile, privateFile := globalPanelsFile(dir), filepath.Join(dir, outsidePreviewsName)
			mainBefore, err := os.ReadFile(mainFile)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(privateFile)
			if err != nil {
				t.Fatal(err)
			}
			switch failure {
			case "malformed":
				if err := os.WriteFile(mainFile, []byte("{broken"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				// A directory gives a deterministic read failure on every OS,
				// including privileged test runners that bypass chmod(000).
				if err := os.Remove(mainFile); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(mainFile, 0o700); err != nil {
					t.Fatal(err)
				}
			case "future-schema":
				if err := os.WriteFile(mainFile, []byte(`{"schema_version":2,"panels":[],"presets":[]}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			reloaded := outsidePanelsDaemon(t, dir, false)
			if !reloaded.globalPanels.readOnly() {
				t.Fatal("main document failure did not refuse mutations")
			}
			w := outsidePanelsRequest(reloaded, http.MethodPost, outsidePanelRoute,
				outsidePanelsJSON(t, map[string]any{"path": path}), nil)
			if w.Code == http.StatusOK {
				t.Fatal("pin overwrote unavailable main document")
			}
			after, err := os.ReadFile(privateFile)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("main document failure erased private fallback: before=%s after=%s err=%v", before, after, err)
			}
			if failure == "unreadable" {
				if err := os.Remove(mainFile); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(mainFile, mainBefore, 0o600); err != nil {
				t.Fatal(err)
			}
			recovered := outsidePanelsDaemon(t, dir, false)
			owner := outsidePanelsOK(t, outsidePanelsRequest(recovered, http.MethodGet, globalPanelsRoute, "", nil))
			if len(owner.Panels) != 1 || owner.Panels[0].ID != panel.ID || owner.Panels[0].Title != "Retained private title" {
				t.Fatalf("restored main document lost private hydration: %+v", owner.Panels)
			}
		})
	}
}

// v0.57.1 treats kinds generically, preserves field maps on a fallback save,
// projects body data unchanged for GET/SSE, and writes/deletes SQLite rows
// without consulting the later private table. Keep this simulation independent
// of current outside-specific projectors, validators and deletion helpers.
func outsidePanelsLegacyRewrite(t *testing.T, d *Daemon, deletedID, path, title string) {
	t.Helper()
	var panels []map[string]json.RawMessage
	var fields map[string]json.RawMessage
	var db *sql.DB
	if d.meta != nil {
		if err := d.meta.Close(); err != nil {
			t.Fatal(err)
		}
		var err error
		db, err = sql.Open("sqlite", filepath.Join(d.dir, wsmeta.DBName))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var version string
		if err := db.QueryRow("SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version != "1" {
			t.Fatalf("legacy schema = %q, %v", version, err)
		}
		rows, err := db.Query("SELECT body_json FROM global_panels ORDER BY position")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var body []byte
			var panel map[string]json.RawMessage
			if err := rows.Scan(&body); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(body, &panel); err != nil {
				t.Fatal(err)
			}
			panels = append(panels, panel)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		raw, err := os.ReadFile(globalPanelsFile(d.dir))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var version int
		if err := json.Unmarshal(fields["schema_version"], &version); err != nil || version != 1 {
			t.Fatalf("legacy schema = %d, %v", version, err)
		}
		if err := json.Unmarshal(fields["panels"], &panels); err != nil {
			t.Fatal(err)
		}
	}
	oldProjection := []GlobalPanel{}
	kept := []map[string]json.RawMessage{}
	for _, panel := range panels {
		raw := []byte(outsidePanelsJSON(t, panel))
		var oldPanel GlobalPanel
		if err := json.Unmarshal(raw, &oldPanel); err != nil {
			t.Fatal(err)
		}
		oldProjection = append(oldProjection, oldPanel)
		if oldPanel.ID == deletedID {
			if db != nil {
				if _, err := db.Exec("DELETE FROM global_panels WHERE panel_id=?", deletedID); err != nil {
					t.Fatal(err)
				}
			}
			continue
		}
		if oldPanel.ID == "gp-other" {
			panel["title"] = json.RawMessage(`"Changed by old writer"`)
		}
		kept = append(kept, panel)
		if db != nil {
			if _, err := db.Exec("UPDATE global_panels SET body_json=? WHERE panel_id=?", []byte(outsidePanelsJSON(t, panel)), oldPanel.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The old GET and global-panels SSE project the same unfiltered data.
	for _, payload := range []any{
		globalPanelsAPIResp{Panels: oldProjection, Presets: []GlobalLaunchPreset{}},
		globalPanelsSnapshot{Panels: oldProjection, Presets: []GlobalLaunchPreset{}, Rev: 1},
	} {
		raw := []byte(outsidePanelsJSON(t, payload))
		outsidePanelsNoPrivate(t, raw, path, title)
		if !bytes.Contains(raw, []byte(`"kind":"preview_outside"`)) || !bytes.Contains(raw, []byte(`"ref":"op-`)) {
			t.Fatalf("legacy GET/SSE lost unknown outside entry: %s", raw)
		}
	}
	if db == nil {
		fields["panels"] = json.RawMessage(outsidePanelsJSON(t, kept))
		// Re-encoding all raw field maps models the older fallback writer.
		if err := os.WriteFile(globalPanelsFile(d.dir), []byte(outsidePanelsJSON(t, fields)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGlobalPanelsOutsideLegacyRoundTrip(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite=%t", sqlite), func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			d := outsidePanelsDaemon(t, dir, sqlite)
			path := filepath.Join(wstestutil.CanonicalTempDir(t), "recovered.md")
			writeFile(t, path, "recover")
			panel := outsidePanelsPin(t, d, path, "Private recovery title")
			gone := outsidePanelsPin(t, d, path, "Removed by old writer")
			futureBody := []byte(`{"id":"gp-other","kind":"future_widget","title":"Original","source_workspace":"","data":{"nested":{"keep":[1,true,"future"]}},"future_outer":{"keep":true}}`)
			if sqlite {
				if err := d.meta.AddGlobalPanel(context.Background(), "gp-other", "future_widget", "", futureBody); err != nil {
					t.Fatal(err)
				}
				snap, err := d.meta.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				d.loadGlobalPanelsFromMeta(snap)
			} else {
				var item map[string]json.RawMessage
				if err := json.Unmarshal(futureBody, &item); err != nil {
					t.Fatal(err)
				}
				d.globalPanels.panels = append(d.globalPanels.panels, panelItemsFromDocMaps([]map[string]json.RawMessage{item})...)
				d.globalPanels.fields["future_root"] = json.RawMessage(`{"keep":[1,true]}`)
				d.globalPanels.presets = presetItemsFromDocMaps([]map[string]json.RawMessage{
					{"id": json.RawMessage(`"gpr-future"`), "kind": json.RawMessage(`"future_preset"`), "data": json.RawMessage(`{"keep":true}`), "future_preset_field": json.RawMessage(`[1,2]`)},
				})
				if err := d.globalPanels.saveFallback(dir); err != nil {
					t.Fatal(err)
				}
			}
			privateBefore := d.globalPanels.outside[panel.ID]
			outsidePanelsLegacyRewrite(t, d, gone.ID, path, "Private recovery title")
			d = outsidePanelsDaemon(t, dir, sqlite)
			ownerW := outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", nil)
			owner := outsidePanelsOK(t, ownerW)
			if len(owner.Panels) != 2 || owner.Panels[0].ID != panel.ID || owner.Panels[0].Title != "Private recovery title" {
				t.Fatalf("re-upgrade owner hydration = %s", ownerW.Body.String())
			}
			var data struct{ Path string }
			if err := json.Unmarshal(owner.Panels[0].Data, &data); err != nil || data.Path != path {
				t.Fatalf("re-upgrade path = %+v, %v", data, err)
			}
			if !reflect.DeepEqual(d.globalPanels.outside, map[string]wsmeta.OutsidePreview{panel.ID: privateBefore}) {
				t.Fatalf("orphan mapping was not swept/ignored: %+v", d.globalPanels.outside)
			}
			// Check the semantic fields of both the unknown kind and the
			// unknown top-level extension after the older writer's mutation.
			item := d.globalPanels.panels[1]
			var actual, expected map[string]any
			if err := json.Unmarshal([]byte(outsidePanelsJSON(t, item.fields)), &actual); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(futureBody, &expected); err != nil {
				t.Fatal(err)
			}
			expected["title"] = "Changed by old writer"
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("unknown fields lost across old save: %+v", actual)
			}
			shared := outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", func(r *http.Request) *http.Request { r.RemoteAddr = "192.0.2.2:1234"; return r })
			outsidePanelsOK(t, shared)
			outsidePanelsNoPrivate(t, shared.Body.Bytes(), path, "Private recovery title", "Removed by old writer")
			if !sqlite {
				mappings, err := loadOutsidePreviewsFile(dir)
				if err != nil || len(mappings) != 1 {
					t.Fatalf("fallback orphan sweep = %+v, %v", mappings, err)
				}
				if string(d.globalPanels.fields["future_root"]) != `{"keep":[1,true]}` || len(d.globalPanels.presets) != 1 {
					t.Fatal("legacy save lost unknown root/preset fields")
				}
			}
			// A new-binary write to a different panel must retain the opaque
			// outside entry and unknown fields, and still publish placeholders.
			seq, _, wake := d.globalPanelsHub.current()
			w := outsidePanelsRequest(d, http.MethodPost, globalPanelsRoute,
				`{"action":"update","id":"gp-other","title":"Changed after re-upgrade"}`, nil)
			outsidePanelsOK(t, w)
			outsidePanelsNoPrivate(t, w.Body.Bytes(), path, "Private recovery title")
			_, _, event := outsidePanelsEvent(t, d, seq, wake)
			outsidePanelsNoPrivate(t, event, path, "Private recovery title")
			d = outsidePanelsDaemonAfterClose(t, d, sqlite)
			recovered := outsidePanelsOK(t, outsidePanelsRequest(d, http.MethodGet, globalPanelsRoute, "", nil))
			if len(recovered.Panels) != 2 || recovered.Panels[0].Title != "Private recovery title" || recovered.Panels[1].Kind != "future_widget" {
				t.Fatalf("new write/reopen lost recovery or unknown kind: %+v", recovered.Panels)
			}
			if !bytes.Contains(outsidePanelsPublicRows(t, d), []byte("future_outer")) {
				t.Fatal("new write discarded unknown top-level fields")
			}
		})
	}
}

func TestGlobalPanelsOutsidePinInputAndFallbackRollback(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite=%t", sqlite), func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			d := outsidePanelsDaemon(t, dir, sqlite)
			path := filepath.Join(wstestutil.CanonicalTempDir(t), "input.md")
			writeFile(t, path, "pin input")
			for name, input := range map[string]map[string]any{
				"ref":             {"ref": "op-0123456789abcdef01234567"},
				"workspace":       {"source_workspace": "/private/workspace"},
				"cap":             {"cap": "http://localhost/ocap/private-token"},
				"unknown":         {"future": true},
				"null-title":      {"title": nil},
				"null-line":       {"line": nil},
				"zero-line":       {"line": 0},
				"fractional-line": {"line": 1.5},
				"title-control":   {"title": "invalid\nprivate title"},
			} {
				t.Run(name, func(t *testing.T) {
					input["path"] = path
					w := outsidePanelsRequest(d, http.MethodPost, outsidePanelRoute, outsidePanelsJSON(t, input), nil)
					if w.Code != http.StatusBadRequest {
						t.Fatalf("invalid pin = %d: %s", w.Code, w.Body.String())
					}
				})
			}
			if len(d.globalPanels.panels) != 0 || len(d.globalPanels.outside) != 0 || d.globalPanels.rev != 0 {
				t.Fatal("refused pin mutated cache")
			}
			if sqlite {
				mappings, err := d.meta.LoadOutsidePreviews(context.Background())
				if err != nil || len(mappings) != 0 {
					t.Fatalf("refused pin persisted mappings: %+v, %v", mappings, err)
				}
				return
			}
			// The mapping is written before the main fallback. Force the latter
			// to fail without depending on POSIX permissions or disk capacity.
			if err := os.Mkdir(globalPanelsFile(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			beforeSeq, _, _ := d.globalPanelsHub.current()
			w := outsidePanelsRequest(d, http.MethodPost, outsidePanelRoute,
				outsidePanelsJSON(t, map[string]any{"path": path, "title": "Rollback title"}), nil)
			if w.Code == http.StatusOK {
				t.Fatal("pin succeeded despite failed main fallback write")
			}
			if len(d.globalPanels.panels) != 0 || len(d.globalPanels.outside) != 0 || d.globalPanels.rev != 0 {
				t.Fatal("failed durable pin retained partial RAM state")
			}
			afterSeq, _, _ := d.globalPanelsHub.current()
			if afterSeq != beforeSeq {
				t.Fatal("failed durable pin emitted a shared event")
			}
			mappings, err := loadOutsidePreviewsFile(dir)
			if err != nil || len(mappings) != 0 {
				t.Fatalf("failed durable pin retained private mapping: %+v, %v", mappings, err)
			}
			if err := os.Remove(globalPanelsFile(dir)); err != nil {
				t.Fatal(err)
			}
			outsidePanelsPin(t, d, path, "Recovery title")
		})
	}
}
