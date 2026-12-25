package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFsMkdir(t *testing.T) {
	rig := newWriteRig(t)
	for _, rid := range []string{LocalBrowseAnchor, "livesession"} {
		t.Run(rid, func(t *testing.T) {
			root := rig.f.project
			post := func(dir, name string) *httptest.ResponseRecorder {
				req := fsMkdirRequest{Dir: dir, Name: name}
				if rid == LocalBrowseAnchor {
					req.Root = root
				}
				raw, _ := json.Marshal(req)
				return dragRequestAs(rig.f.d, rid+"/fs/mkdir", "127.0.0.1:50000", rig.local, "http://"+rig.local, "", "", string(raw))
			}
			name := "created-" + rid
			res := post("", name)
			if res.Code != 201 {
				t.Fatalf("create = %d %s", res.Code, res.Body.String())
			}
			var entry struct {
				Name, Path, Rel string
				Dir             bool
			}
			if err := json.Unmarshal(res.Body.Bytes(), &entry); err != nil || entry.Name != name || entry.Rel != name || !entry.Dir {
				t.Fatalf("metadata: %s", res.Body.String())
			}
			if info, err := os.Stat(entry.Path); err != nil || !info.IsDir() {
				t.Fatalf("created directory: %v", err)
			}
			if res := post("", name); res.Code != 409 || !strings.Contains(res.Body.String(), `"code":"exists"`) {
				t.Fatalf("duplicate = %d %s", res.Code, res.Body.String())
			}
			if res := post(filepath.Join(root, name), "nested"); res.Code != 201 {
				t.Fatalf("absolute parent = %d %s", res.Code, res.Body.String())
			}
			for _, bad := range []string{"", " ", "\u2003", ".", "..", ".git", "a/b", `a\b`, "a\x00", "a\n", "CON", "prn.txt", "AUX", "NUL", "COM1", "COM9", "LPT1", "LPT9", "COM¹", "COM².txt", "COM³", "LPT¹", "LPT².txt", "LPT³"} {
				if res := post("", bad); res.Code != 400 {
					t.Errorf("name %q = %d %s", bad, res.Code, res.Body.String())
				}
			}
			for _, dir := range []string{"..", "../outside", "missing", ".git"} {
				if res := post(dir, "blocked"); res.Code != 400 {
					t.Errorf("dir %q = %d %s", dir, res.Code, res.Body.String())
				}
			}
			if rig.symlinks {
				link := filepath.Join(root, "mkdir-escape-"+rid)
				if err := os.Symlink(rig.outside, link); err != nil {
					t.Fatal(err)
				}
				if res := post(filepath.Base(link), "blocked"); res.Code != 400 {
					t.Errorf("symlink = %d %s", res.Code, res.Body.String())
				}
			}
			for _, gate := range []struct{ peer, host, origin, fetch string }{
				{"192.168.7.30:50000", rig.lanHost, "http://" + rig.lanHost, ""},
				{"127.0.0.1:50000", rig.local, "http://evil.example", ""},
				{"127.0.0.1:50000", rig.local, "", ""},
				{"127.0.0.1:50000", rig.local, "http://" + rig.local, "cross-site"},
			} {
				r := httptest.NewRequest(http.MethodPost, "http://"+gate.host+"/s/"+rid+"/fs/mkdir", strings.NewReader(`{}`))
				r.RemoteAddr = gate.peer
				r.Header.Set("Origin", gate.origin)
				r.Header.Set("Sec-Fetch-Site", gate.fetch)
				w := httptest.NewRecorder()
				rig.f.d.handleFSMkdir(w, r, rid)
				if w.Code != 403 {
					t.Errorf("gate %+v = %d", gate, w.Code)
				}
			}
		})
	}
}

func TestFsMkdirDeniedPaths(t *testing.T) {
	home := t.TempDir()
	sandboxHome(t, home)
	writeFile(t, filepath.Join(home, ".ssh", "id_rsa"), "secret")
	rig := newWriteRig(t)
	for _, rid := range []string{LocalBrowseAnchor, "livesession"} {
		for _, req := range []fsMkdirRequest{
			{Root: home, Dir: ".ssh", Name: "blocked"},
			{Root: filepath.Join(home, ".ssh"), Name: "blocked"},
			{Root: home, Name: ".ssh"},
			{Root: "relative", Name: "blocked"},
			{Root: `//server/share`, Name: "blocked"},
		} {
			raw, _ := json.Marshal(req)
			var marks []func(*http.Request) *http.Request
			if req.Root == home || req.Root == filepath.Join(home, ".ssh") {
				// The credential rows are pinned for an agent's ws/daemon.curl
				// request; syntax rows stay the owner's.
				marks = append(marks, agentCurl)
			}
			res := dragRequestAs(rig.f.d, rid+"/fs/mkdir", "127.0.0.1:50000", rig.local, "http://"+rig.local, "", "", string(raw), marks...)
			want := 400
			if req.Root == filepath.Join(home, ".ssh") {
				want = 403
			}
			if res.Code != want {
				t.Errorf("%s %+v = %d %s", rid, req, res.Code, res.Body.String())
			}
		}
	}
}

func TestFsMkdirRequestLimits(t *testing.T) {
	rig := newWriteRig(t)
	for _, rid := range []string{LocalBrowseAnchor, "livesession"} {
		for _, tc := range []struct {
			method, body string
			status       int
		}{
			{http.MethodGet, `{}`, http.StatusMethodNotAllowed},
			{http.MethodPost, `{"name":"x","padding":"` + strings.Repeat("a", 17<<10) + `"}`, http.StatusBadRequest},
		} {
			r := httptest.NewRequest(tc.method, "http://"+rig.local+"/s/"+rid+"/fs/mkdir", strings.NewReader(tc.body))
			r.RemoteAddr = "127.0.0.1:50000"
			r.Header.Set("Origin", "http://"+rig.local)
			w := httptest.NewRecorder()
			rig.f.d.handleFSMkdir(w, r, rid)
			if w.Code != tc.status {
				t.Errorf("%s %s = %d %s", rid, tc.method, w.Code, w.Body.String())
			}
		}
	}
}

func TestFsMkdirRootErrorEnvelope(t *testing.T) {
	home := t.TempDir()
	sandboxHome(t, home)
	rig := newWriteRig(t)
	for _, rid := range []string{LocalBrowseAnchor, "livesession"} {
		for _, tc := range []struct {
			root    string
			status  int
			message string
		}{
			{filepath.Join(home, ".ssh"), 403, "protected system or credential folder path is blocked"},
			{filepath.Join(home, "missing"), 400, "folder does not exist (or its link or volume is unavailable)"},
			{"relative", 400, "root must be an absolute folder path"},
		} {
			raw, _ := json.Marshal(fsMkdirRequest{Root: tc.root, Name: "new-folder"})
			var marks []func(*http.Request) *http.Request
			if tc.status == 403 {
				marks = append(marks, agentCurl) // credential denial: agent curl
			}
			res := dragRequestAs(rig.f.d, rid+"/fs/mkdir", "127.0.0.1:50000", rig.local, "http://"+rig.local, "", "", string(raw), marks...)
			if res.Code != tc.status {
				t.Fatalf("%s %q: %d %s", rid, tc.root, res.Code, res.Body.String())
			}
			if ct := res.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("Content-Type = %q", ct)
			}
			var got struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Code != "invalid_root" || got.Error != tc.message {
				t.Fatalf("%s %q: %+v, want invalid_root / %q", rid, tc.root, got, tc.message)
			}
		}
	}
}
