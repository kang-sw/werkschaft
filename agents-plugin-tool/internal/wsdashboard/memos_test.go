package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoStoreOptionalRoundTripAndSchema(t *testing.T) {
	file := memoFile(t.TempDir(), "/workspace")
	doc, err := readMemoDoc(file)
	if err != nil || len(doc.memos()) != 0 {
		t.Fatalf("missing optional file: %+v, %v", doc, err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	original := `{"schema_version":1,"future":{"keep":true},"memos":[{"id":"a","text":"line 1\nline 2","color":"gold"}]}`
	if err := os.WriteFile(file, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err = readMemoDoc(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.memos(); len(got) != 1 || got[0].Text != "line 1\nline 2" {
		t.Fatalf("memos = %+v", got)
	}
	doc.items[0]["text"] = json.RawMessage(`"edited"`)
	if err := doc.save(file); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(file)
	for _, want := range []string{`"schema_version": 1`, `"future"`, `"color": "gold"`, `"text": "edited"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("saved document lacks %s: %s", want, raw)
		}
	}
	newer := strings.Replace(original, `"schema_version":1`, `"schema_version":2`, 1)
	if err := os.WriteFile(file, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err = readMemoDoc(file)
	if err != nil || len(doc.memos()) != 1 {
		t.Fatalf("newer schema tolerant read: %v", err)
	}
	if err := doc.save(file); err == nil {
		t.Fatal("newer schema accepted a write")
	}
	raw, _ = os.ReadFile(file)
	if string(raw) != newer {
		t.Fatal("newer schema was changed")
	}
	if err := os.WriteFile(file, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readMemoDoc(file); err == nil {
		t.Fatal("malformed store accepted")
	}
}

func TestMemoRoutesAndRailBadge(t *testing.T) {
	f := startPageFixture(t, withWorkspaces(t))
	if _, err := f.d.workspaces.add(f.project, false); err != nil {
		t.Fatal(err)
	}
	var data struct {
		Memos    []memo `json:"memos"`
		Writable bool   `json:"writable"`
	}
	bodyWithWS := func(ws, action, id, text string) string {
		m := map[string]string{"action": action, "id": id, "text": text}
		if ws != "" {
			m["workspace"] = ws
		}
		raw, _ := json.Marshal(m)
		return string(raw)
	}
	post := func(ws, action, id, text string) {
		t.Helper()
		code, _, raw := postJSON(t, f.base+"/rail/memos", f.base, bodyWithWS(ws, action, id, text))
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", action, code, raw)
		}
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			t.Fatal(err)
		}
	}
	for _, peer := range []string{"192.168.0.2:1234", "127.0.0.1:1234"} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/rail/memos", strings.NewReader(bodyWithWS("", "add", "", "blocked")))
		r.RemoteAddr = peer
		if strings.HasPrefix(peer, "127.") {
			r.Host = "192.168.0.10"
		}
		r.Header.Set("Origin", "http://"+r.Host)
		w := httptest.NewRecorder()
		f.d.handleMemos(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("non-local write = %d", w.Code)
		}
	}
	if code, _, _ := postJSON(t, f.base+"/rail/memos", "http://evil.example", bodyWithWS("", "add", "", "bad")); code != http.StatusForbidden {
		t.Fatalf("foreign Origin = %d", code)
	}
	post(f.project, "add", "", "first")
	post("", "add", "", "second")
	if len(data.Memos) != 2 || data.Memos[0].Text != "second" || !data.Writable {
		t.Fatalf("add order: %+v", data)
	}
	id := data.Memos[0].ID
	post("", "edit", id, "edited\nhttps://example.com")
	if data.Memos[0].Text != "edited\nhttps://example.com" {
		t.Fatalf("edit: %+v", data)
	}
	if got := f.d.GlobalMemoCount(); got != 2 {
		t.Fatalf("GlobalMemoCount = %d, want 2", got)
	}
	code, page := get(t, f.base+"/s/livesession")
	if code != http.StatusOK || !strings.Contains(page, `data-memo-count>2</span>`) {
		t.Fatalf("shell render lacks global memo count badge (code=%d): %s", code, page)
	}
	if strings.Contains(page, `aria-label="Workspace memos"`) {
		t.Fatal("rendered rail still has deprecated per-workspace memo button")
	}
	post("", "delete", id, "")
	if len(data.Memos) != 1 || data.Memos[0].Text != "first" {
		t.Fatalf("delete: %+v", data)
	}
	// LAN reads are admitted, but never advertise editing controls; optional workspace param is tolerated.
	for _, target := range []string{"http://localhost/rail/memos", "http://localhost/rail/memos?workspace=" + f.project, "http://localhost/rail/memos?workspace=unknown"} {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.RemoteAddr = "192.168.0.2:1234"
		w := httptest.NewRecorder()
		f.d.handleMemos(w, r)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"writable":false`) || !strings.Contains(w.Body.String(), `"first"`) {
			t.Fatalf("LAN read %s: %d %s", target, w.Code, w.Body)
		}
	}
	legacyPath := memoFile(f.dir, f.project)
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy memo file should not be written post-cutover: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(`broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderRailRegion(f.d.railView(f.d.pagesIn("en")), "en"); err != nil {
		t.Fatalf("optional broken store broke rail: %v", err)
	}
}

// The memo cap is 8000 UTF-8 bytes of the trimmed text, not characters: the
// client enforces the same byte count (memo_test.cjs).
func TestMemoRouteCapsTrimmedTextAtEightThousandBytes(t *testing.T) {
	f := startPageFixture(t)
	add := func(text string) (int, string) {
		raw, _ := json.Marshal(map[string]string{"workspace": f.project, "action": "add", "id": "", "text": text})
		code, _, out := postJSON(t, f.base+"/rail/memos", f.base, string(raw))
		return code, out
	}
	atLimit := strings.Repeat("가", 2666) + "ab" // 2668 characters, 8000 bytes
	if code, out := add("  " + atLimit + "\n"); code != http.StatusOK {
		t.Fatalf("8000 bytes of CJK = %d %s", code, out)
	}
	if code, out := add(atLimit + "c"); code != http.StatusBadRequest {
		t.Fatalf("8001 bytes of CJK = %d %s", code, out)
	}
}

func TestMemoScript(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	harness, err := os.ReadFile("testdata/memo_test.cjs")
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "memo panel", string(harness))
}

func TestGlobalMemoSSEBroadcastAndFallbackMigration(t *testing.T) {
	// 1. File-fallback mode (meta == nil): 1-time idempotent merge from legacy
	// <dir>/memos/*.json into <dir>/global-memos.json without deleting legacy files.
	dir := t.TempDir()
	memosDir := filepath.Join(dir, "memos")
	if err := os.MkdirAll(memosDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memosDir, "ws1.json"), []byte(`{"schema_version":1,"memos":[{"id":"fb1","text":"from ws1"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memosDir, "ws2.json"), []byte(`{"schema_version":1,"memos":[{"id":"fb1","text":"dup"},{"id":"fb2","text":"from ws2"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	fd := &Daemon{dir: dir}
	fd.loadGlobalMemosFallback()
	if got := fd.GlobalMemos(); len(got) != 2 {
		t.Fatalf("fallback migrated count = %d (%+v), want 2", len(got), got)
	}
	if _, err := os.Stat(filepath.Join(memosDir, "ws1.json")); err != nil {
		t.Fatalf("legacy fallback file must not be deleted: %v", err)
	}
	if _, err := fd.DeleteGlobalMemo(context.Background(), "fb1"); err != nil {
		t.Fatal(err)
	}
	fd2 := &Daemon{dir: dir}
	fd2.loadGlobalMemosFallback()
	if got := fd2.GlobalMemos(); len(got) != 1 || got[0].ID != "fb2" {
		t.Fatalf("reloaded fallback must not resurrect deleted memo: %+v", got)
	}

	// 2. Live SSE broadcast on /rail/events from Brain/Daemon API and UI mutations.
	f := startPageFixture(t)
	stream := openStream(t, f.base+railEventsRoute)
	events := make(chan string, 16)
	ready := make(chan struct{}, 1)
	go func() {
		for ev := range stream {
			if ev.name == "assets" {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
			if ev.name == "memos" {
				events <- ev.data
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial SSE assets event")
	}

	created, _, err := f.d.AddGlobalMemo(context.Background(), "brain added memo", "")
	if err != nil {
		t.Fatal(err)
	}
	var gotSSE string
	deadline := time.After(3 * time.Second)
	for {
		select {
		case raw := <-events:
			if strings.Contains(raw, created.ID) && strings.Contains(raw, `"count":1`) {
				gotSSE = raw
			}
		case <-deadline:
			t.Fatalf("timed out waiting for memos SSE event")
		}
		if gotSSE != "" {
			break
		}
	}
	if _, _, err := f.d.EditGlobalMemo(context.Background(), created.ID, "brain edited"); err != nil {
		t.Fatal(err)
	}
	select {
	case raw := <-events:
		if !strings.Contains(raw, "brain edited") {
			t.Fatalf("edit SSE payload = %s", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for edit memos SSE event")
	}
}
