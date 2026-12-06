package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func sceneryTestDev(t *testing.T) (*SceneryPackStore, wsconfig.Options, string) {
	t.Helper()
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "pack")
	sceneryTestWrite(t, dir, sceneryTestFiles(t, "sample", "dev"))
	dir, _ = filepath.EvalSymlinks(dir)
	return new(SceneryPackStore), opts, dir
}
func sceneryTestRegister(t *testing.T, s *SceneryPackStore, opts wsconfig.Options, dir string) *scenerySnapshot {
	t.Helper()
	result, err := s.changeDevFolder(opts, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func sceneryTestRegistryPath(t *testing.T, opts wsconfig.Options) string {
	t.Helper()
	config, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(config), sceneryDevRegistryName)
}

func TestSceneryPackDevRegistry(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	ops := map[string]int{}
	s.trace = func(op string) { ops[op]++ }
	sceneryTestRegister(t, s, opts, dir)
	registry := sceneryTestRegistryPath(t, opts)
	before, err := os.ReadFile(registry)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(before, &raw) != nil || string(raw["schema_version"]) != "1" {
		t.Fatal(string(before))
	}
	if ops["registry_write"] != 1 || ops["registry_replace"] != 1 {
		t.Fatalf("atomic whole write: %v", ops)
	}
	ops = map[string]int{}
	for i := 0; i < 3; i++ {
		s.snapshot(opts)
		s.devList(opts)
		s.reload(opts)
		s.pollDev(opts, nil)
	}
	after, _ := os.ReadFile(registry)
	if string(after) != string(before) || ops["registry_write"] != 0 || ops["registry_replace"] != 0 {
		t.Fatalf("non-mutation wrote registry: %v", ops)
	}
	if _, err = s.changeDevFolder(opts, dir, false); err != nil || ops["registry_write"] != 0 {
		t.Fatalf("idempotent registration: %v %v", err, ops)
	}

	// First use is memory-only thereafter; explicit reload adopts external edits.
	replacement := `{"schema_version":1,"future":{"retained":true},"folders":[]}`
	if err = os.WriteFile(registry, []byte(replacement), 0600); err != nil {
		t.Fatal(err)
	}
	list, _ := s.devList(opts)
	if len(list.Folders) != 1 {
		t.Fatal("reread registry without explicit reload")
	}
	if s.reload(opts).catalog.DevFolders != 0 {
		t.Fatal("explicit reload ignored registry")
	}
	sceneryTestRegister(t, s, opts, dir)
	after, _ = os.ReadFile(registry)
	if !strings.Contains(string(after), `"retained": true`) {
		t.Fatal("dropped unknown registry member")
	}
	if _, err = s.changeDevFolder(opts, dir, true); err != nil {
		t.Fatal(err)
	}
	list, _ = s.devList(opts)
	if len(list.Folders) != 0 || ops["registry_write"] != 2 {
		t.Fatalf("unregister: %+v %v", list, ops)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(registry), ".scenery-packs-dev-*"))
	if len(matches) != 0 {
		t.Fatalf("temporary files retained: %v", matches)
	}
	reopened := new(SceneryPackStore)
	if reopened.snapshot(opts).catalog.DevFolders != 0 {
		t.Fatal("unregister not durable")
	}
}

func TestSceneryPackDevNewerSchema(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	path := sceneryTestRegistryPath(t, opts)
	original := []byte(`{"schema_version":2,"folders":"future","future":true}`)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	ops := map[string]int{}
	s.trace = func(op string) { ops[op]++ }
	if cat := s.snapshot(opts).catalog; cat.DevFolders != 0 || len(cat.Errors) != 1 {
		t.Fatalf("newer registry: %+v", cat)
	}
	for _, remove := range []bool{false, true} {
		_, err := s.changeDevFolder(opts, dir, remove)
		if err == nil || !strings.Contains(err.Error(), "newer schema") {
			t.Fatalf("newer registry accepted: %v", err)
		}
	}
	if _, err := s.devList(opts); err == nil {
		t.Fatal("list hid schema refusal")
	}
	s.reload(opts)
	after, _ := os.ReadFile(path)
	if string(after) != string(original) || ops["registry_write"] != 0 {
		t.Fatalf("newer registry changed: %s %v", after, ops)
	}
}

func TestSceneryPackDevPathsAndCollisions(t *testing.T) {
	s, opts, dir := sceneryTestDev(t)
	paths, err := extensionPaths(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{paths.home, paths.extensions, paths.staging, filepath.Join(paths.home, "scenery-packs")} {
		if err = os.MkdirAll(bad, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err = normalizeSceneryDevFolder(bad, opts); err == nil || !strings.Contains(err.Error(), "shader pack folder") || strings.Contains(err.Error(), "local extension") {
			t.Fatalf("excluded %q: %v", bad, err)
		}
		alias := filepath.Join(t.TempDir(), "alias")
		if err = os.Symlink(bad, alias); err != nil {
			t.Logf("symlink case unavailable: %v", err)
		} else if _, err = normalizeSceneryDevFolder(alias, opts); err == nil {
			t.Fatalf("alias of managed path accepted: %s", alias)
		}
	}
	for _, bad := range []string{"relative", "https://host/pack", strings.Repeat("x", 4097), dir + "\n"} {
		if _, err = normalizeSceneryDevFolder(bad, opts); err == nil || !strings.Contains(err.Error(), "shader pack folder") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err = normalizeLocalExtensionDir("relative", paths); err == nil || err.Error() != "local extension path must be an absolute local directory outside managed extension directories" {
		t.Fatalf("local extension wording: %v", err)
	}
	if _, err = normalizeLocalExtensionDir(strings.Repeat("x", 4097), paths); err == nil || err.Error() != "local extension path exceeds 4096 bytes" {
		t.Fatalf("local extension limit wording: %v", err)
	}
	// Global config itself remains allowed for extensions, as before.
	canonicalHome, _ := filepath.EvalSymlinks(paths.home)
	if got, err := normalizeLocalExtensionDir(paths.home, paths); err != nil || got != canonicalHome {
		t.Fatalf("local extension behavior changed: %s %v", got, err)
	}
	initial := sceneryTestRegister(t, s, opts, dir)
	other := filepath.Join(t.TempDir(), "other")
	sceneryTestWrite(t, other, sceneryTestFiles(t, "sample", "duplicate"))
	if _, err = s.changeDevFolder(opts, other, false); err == nil || !strings.Contains(err.Error(), "earlier shader pack folder") {
		t.Fatalf("duplicate accepted: %v", err)
	}
	sceneryTestWrite(t, other, sceneryTestFiles(t, "another", "unique"))
	sceneryTestRegister(t, s, opts, other)
	sceneryTestWrite(t, other, sceneryTestFiles(t, "sample", "collision"))
	other, _ = filepath.EvalSymlinks(other)
	collision := s.rebuildDev(opts, other)
	if !sceneryTestHasError(collision, "dev", "duplicate_id") || collision.byID["sample"].entry.Rev != initial.byID["sample"].entry.Rev {
		t.Fatalf("later collision won: %+v", collision.catalog)
	}
	// Missing sources can still be unregistered.
	if err = os.Rename(other, other+"-gone"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.changeDevFolder(opts, other, true); err != nil {
		t.Fatal(err)
	}
}

func TestSceneryPackDevLimitAndInvalid(t *testing.T) {
	s, opts, _ := sceneryTestDev(t)
	invalid := t.TempDir()
	if _, err := s.changeDevFolder(opts, invalid, false); err == nil {
		t.Fatal("empty folder registered")
	}
	for i := 0; i < sceneryDevMaxFolders; i++ {
		dir := t.TempDir()
		sceneryTestWrite(t, dir, sceneryTestFiles(t, fmt.Sprintf("pack-%d", i), ""))
		sceneryTestRegister(t, s, opts, dir)
	}
	ninth := t.TempDir()
	sceneryTestWrite(t, ninth, sceneryTestFiles(t, "ninth", ""))
	if _, err := s.changeDevFolder(opts, ninth, false); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("ninth folder: %v", err)
	}
}

func TestSceneryPackDevHTTP(t *testing.T) {
	d := authFixture(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	d.config = &ConfigBackend{Options: opts}
	cookie := authCookie(t, d)
	dir := t.TempDir()
	sceneryTestWrite(t, dir, sceneryTestFiles(t, "sample", ""))
	body, _ := json.Marshal(map[string]string{"path": dir})
	request := func(method, origin string, local bool) *httptest.ResponseRecorder {
		r := authRequest(method, sceneryPacksRoute+"/dev", string(body))
		r.Header.Set("Origin", origin)
		r.AddCookie(cookie)
		if !local {
			r.RemoteAddr = "192.0.2.1:1234"
		}
		// Route gate coverage with a remote request; outer auth is covered below.
		w := httptest.NewRecorder()
		mux := http.NewServeMux()
		d.registerSceneryPackRoutes(mux)
		mux.ServeHTTP(w, r)
		return w
	}
	for _, method := range []string{"POST", "DELETE"} {
		sceneryTestJSONError(t, request(method, "http://evil.test", true), 403)
		sceneryTestJSONError(t, request(method, "", true), 403)
		sceneryTestJSONError(t, request(method, companionTestOrigin, false), 404)
	}
	if d.sceneryPacks.active.Load() != nil {
		t.Fatal("refused writes scanned store")
	}
	if w := companionTestRequest(d, nil, "POST", sceneryPacksRoute+"/dev", companionTestOrigin); w.Code != 401 {
		t.Fatalf("unguarded Dev write: %d", w.Code)
	}
	if w := request("POST", companionTestOrigin, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"sample"`) {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	if w := companionTestRequest(d, cookie, "GET", sceneryPacksRoute+"/dev", ""); w.Code != 200 {
		t.Fatalf("GET dev: %d %s", w.Code, w.Body)
	}
	if w := request("DELETE", companionTestOrigin, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"folders":[]`) {
		t.Fatalf("unregister: %d %s", w.Code, w.Body)
	}
	sceneryTestJSONError(t, request("PUT", companionTestOrigin, true), 405)
	for _, bad := range []string{`{}`, `{"path":"relative"}`, `{"path":2}`, string(body) + ` {}`} {
		r := authRequest("POST", sceneryPacksRoute+"/dev", bad)
		r.Header.Set("Origin", companionTestOrigin)
		w := httptest.NewRecorder()
		d.handleSceneryPackDev(w, r)
		sceneryTestJSONError(t, w, 400)
	}
	// Keep the equality import tied to the exact transport member set.
	list, _ := d.sceneryPacks.devList(opts)
	if !reflect.DeepEqual(list, sceneryDevList{Folders: []sceneryDevFolder{}}) {
		t.Fatalf("%+v", list)
	}
}

// Force mtimes safely older than the read, rather than waiting for a coarse
// filesystem clock. Separate tests cover equal-size, equal-mtime racy edits.
func sceneryTestOldTimes(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1000000000, 0)
	for _, entry := range entries {
		if err = os.Chtimes(filepath.Join(dir, entry.Name()), old, old); err != nil {
			t.Fatal(err)
		}
	}
}
