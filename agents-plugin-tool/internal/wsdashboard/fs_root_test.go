package wsdashboard

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFsRootReasonsAndSecurity(t *testing.T) {
	home := t.TempDir()
	sandboxHome(t, home)
	file := filepath.Join(home, "file")
	writeFile(t, file, "x")
	protected := filepath.Join(home, ".ssh")
	if err := os.Mkdir(protected, 0700); err != nil {
		t.Fatal(err)
	}
	fileURL := func(p string) string {
		p = filepath.ToSlash(p)
		if runtime.GOOS == "windows" {
			p = "/" + p
		}
		return (&url.URL{Scheme: "file", Path: p}).String()
	}
	cases := []struct {
		raw, code string
		status    int
	}{
		{"", "root_absolute", 400}, {"relative", "root_absolute", 400}, {"C:relative", "root_absolute", 400},
		{strings.Repeat("x", filesQueryMax+1), "invalid_root", 400}, {"/a\x00b", "invalid_root", 400},
		{"//host/share", "network_root", 400}, {`\\host\share`, "network_root", 400}, {`\\?\UNC\host\share`, "network_root", 400},
		{"file://remotehost/share", "network_root", 400}, {"file:///a%00b", "invalid_root", 400},
		{filepath.Join(home, "missing"), "root_missing", 400}, {file, "root_file", 400},
		{protected, "root_protected", 403}, {" \"" + protected + "\"\n", "root_protected", 403},
		{fileURL(protected), "root_protected", 403}, {"'~/.ssh'", "root_protected", 403},
		{" 'file:////host/share' ", "network_root", 400},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases, struct {
			raw, code string
			status    int
		}{`C:\NUL`, "network_root", 400}, struct {
			raw, code string
			status    int
		}{home + `\NUL\..`, "network_root", 400})
	}
	for _, c := range cases {
		t.Run(c.code+fmt.Sprint(len(c.raw)), func(t *testing.T) {
			_, p := validateBrowseRoot(newDenySet(), c.raw)
			if p == nil || p.code != c.code || p.status != c.status {
				t.Fatalf("%q: %+v", c.raw, p)
			}
			w := httptest.NewRecorder()
			_, ok := fsWriteRoot(w, newDenySet(), home, c.raw)
			// Empty optional roots retain the existing session-root default.
			if c.raw != "" && (ok || w.Code != c.status || !strings.Contains(w.Body.String(), p.message)) {
				t.Fatalf("write response: %d %s", w.Code, w.Body.String())
			}
		})
	}
	// A ".." element is lexical traversal on every OS, never a Windows device.
	sep := string(filepath.Separator)
	traversal := []string{home + sep + "sub" + sep + "..", home + "/sub/../"}
	for _, raw := range append([]string{home, " \n" + home + "\t", "'" + home + "'", "\"" + home + "\"", fileURL(home), "~/"}, traversal...) {
		got, p := validateBrowseRoot(newDenySet(), raw)
		if p != nil || got != filepath.Clean(home) {
			t.Fatalf("%q: %q %+v", raw, got, p)
		}
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(home, "broken")
		if err := os.Symlink(filepath.Join(home, "gone"), link); err != nil {
			t.Fatal(err)
		}
		if _, p := validateBrowseRoot(newDenySet(), link); p == nil || p.code != "root_missing" {
			t.Fatalf("broken link: %+v", p)
		}
		alias := filepath.Join(home, "alias")
		if err := os.Symlink(protected, alias); err != nil {
			t.Fatal(err)
		}
		if _, p := validateBrowseRoot(newDenySet(), alias); p == nil || p.code != "root_protected" {
			t.Fatalf("protected link: %+v", p)
		}
	}
}

func TestFsRootOSReasons(t *testing.T) {
	for _, c := range []struct {
		err    error
		code   string
		status int
	}{
		{fmt.Errorf("resolve: %w", fs.ErrPermission), "root_permission", 403},
		{fmt.Errorf("stat: %w", fs.ErrNotExist), "root_missing", 400},
		{fmt.Errorf("symlink loop"), "root_access", 400},
	} {
		p := rootOSFailure(c.err)
		if p.code != c.code || p.status != c.status {
			t.Fatalf("%+v", p)
		}
	}
}

func TestFsRootFileURLPlatforms(t *testing.T) {
	for _, c := range []struct{ raw, goos, want string }{
		{"file:///Users/a/My%20Folder", "darwin", "/Users/a/My Folder"},
		{"file://localhost/tmp/a%23b", "linux", "/tmp/a#b"},
		{"file:///C:/Users/a/My%20Folder", "windows", "C:/Users/a/My Folder"},
		{"file://LOCALHOST/C:/Users/a", "windows", "C:/Users/a"},
	} {
		got, p := normalizeBrowseRoot(c.raw, c.goos)
		if p != nil || got != c.want {
			t.Fatalf("%+v: %q %+v", c, got, p)
		}
	}
	for _, raw := range []string{"file:///a%zz", "file:relative", "file:///tmp/a?x", "file://localhost:12/tmp/a"} {
		if _, p := normalizeBrowseRoot(raw, "linux"); p == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestFsRootPostNormalization(t *testing.T) {
	home := t.TempDir()
	sandboxHome(t, home)
	rig := newWriteRig(t)
	uriPath := filepath.ToSlash(home)
	if runtime.GOOS == "windows" {
		uriPath = "/" + uriPath
	}
	uri := (&url.URL{Scheme: "file", Path: uriPath}).String()
	for i, raw := range []string{"~", "~/", " " + home + "\n", "'" + home + "'", "\"" + home + "\"", uri} {
		body, _ := json.Marshal(fsMkdirRequest{Root: raw, Name: fmt.Sprintf("folder%d", i)})
		res := dragRequestAs(rig.f.d, LocalBrowseAnchor+"/fs/mkdir", "127.0.0.1:50000", rig.local, "http://"+rig.local, "", "", string(body))
		if res.Code != 201 {
			t.Fatalf("root %q: %d %s", raw, res.Code, res.Body.String())
		}
		if info, err := os.Stat(filepath.Join(home, fmt.Sprintf("folder%d", i))); err != nil || !info.IsDir() {
			t.Fatalf("normalized destination: %v", err)
		}
	}
}
