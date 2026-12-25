package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Existing and missing children of a credential alias must yield the same
// protected response. Check both session and host-anchor probes and the
// sibling host-action and outside-preview routes.
func TestFSProtectedAliasDoesNotRevealChildExistence(t *testing.T) {
	o := startOutsideFixture(t)
	secret := o.write(t, o.home, ".ssh/id_rsa", "SECRET-CONTENT")
	alias := filepath.Join(o.home, "key-alias")
	if err := os.Symlink(filepath.Dir(secret), alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	for _, rid := range []string{"livesession", LocalBrowseAnchor} {
		for _, root := range []string{"~", o.home} {
			var first string
			for _, child := range []string{"id_rsa", "missing-key", "missing-parent/missing-key"} {
				query := url.Values{"root": {root}, "path": {"key-alias/" + child}}.Encode()
				r := serve(o.d, o.agent, http.MethodGet, "/s/"+rid+"/fs/stat?"+query, "")
				if r.Code != 403 || !strings.Contains(r.Body.String(), "root_protected") || strings.Contains(r.Body.String(), "SECRET-CONTENT") {
					t.Errorf("probe %s root=%q child=%q = %d %s", rid, root, child, r.Code, r.Body.String())
				}
				if first == "" {
					first = r.Body.String()
				} else if r.Body.String() != first {
					t.Errorf("probe leaks existence through response body: %q vs %q", first, r.Body.String())
				}
			}
		}
	}
	for _, route := range []string{"fs/act", "fs/outside"} {
		var first string
		for _, child := range []string{"id_rsa", "missing-key", "missing-parent/missing-key"} {
			body := actBody("key-alias/"+child, "open", "~")
			if route == "fs/outside" {
				raw, _ := json.Marshal(fsOutsideRequest{Path: filepath.Join(alias, filepath.FromSlash(child))})
				body = string(raw)
			}
			r := serve(o.d, o.agent, http.MethodPost, "/s/livesession/"+route, body)
			if r.Code != 403 || !strings.Contains(r.Body.String(), "root_protected") || strings.Contains(r.Body.String(), "SECRET-CONTENT") {
				t.Errorf("%s child=%q = %d %s", route, child, r.Code, r.Body.String())
			}
			if first == "" {
				first = r.Body.String()
			} else if r.Body.String() != first {
				t.Errorf("%s leaks existence through response body: %q vs %q", route, first, r.Body.String())
			}
		}
	}
	if commands := host.take(); len(commands) != 0 {
		t.Fatalf("protected alias ran host command: %q", commands)
	}
	// The root itself can be a missing descendant of the alias, too.
	query := url.Values{"root": {"~/key-alias/missing-parent"}, "path": {"key"}}.Encode()
	if r := serve(o.d, o.agent, http.MethodGet, "/s/"+LocalBrowseAnchor+"/fs/stat?"+query, ""); r.Code != 403 || !strings.Contains(r.Body.String(), "root_protected") {
		t.Errorf("missing root under alias = %d %s", r.Code, r.Body.String())
	}
}

func TestFSProtectedEntryPreflightRejectsNonLocalSyntax(t *testing.T) {
	deny := newDenySet()
	for _, path := range []string{"//server/share/key", `\\server\share\key`, "bad\x00path", strings.Repeat("x", openTargetMax+1)} {
		if deny.deniedEntry(filepath.VolumeName(t.TempDir())+string(filepath.Separator), path) {
			t.Errorf("invalid path reached protection lookup: %q", path)
		}
	}
	if deny.loaded || deny.statted {
		t.Fatal("invalid paths built filesystem deny identities")
	}
}

// Exercise the actual HTTP order with a valid explicit root. A deny-set build
// would prove root/attachment authorization ran before the syntax rejection;
// those are the handlers' first filesystem authorization paths.
func TestFSEndpointInvalidEntrySyntaxDoesNotInspectRoot(t *testing.T) {
	o := startOutsideFixture(t)
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	cases := []struct{ name, path string }{
		{"NUL", "bad\x00path"},
		{"UNC", `\\server\share\file`},
		{"network", "//server/share/file"},
		{"device namespace", `\\.\NUL`},
		{"extended device namespace", `\\?\GLOBALROOT\Device\NamedPipe\test`},
		{"oversize", strings.Repeat("x", openTargetMax+1)},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases, struct{ name, path string }{"reserved device", "NUL"},
			struct{ name, path string }{"nested reserved device", "docs/CON.txt"})
	}
	// Syntax rejection precedes any deny-set build for the owner and for an
	// agent's ws/daemon.curl request alike.
	for _, v := range []viewer{o.local, o.agent} {
		for _, c := range cases {
			for _, rid := range []string{"livesession", LocalBrowseAnchor} {
				for _, route := range []string{"fs/stat", "fs/act"} {
					t.Run(v.name+"/"+c.name+"/"+rid+"/"+route, func(t *testing.T) {
						method, body, target := http.MethodGet, "", "/s/"+rid+"/"+route
						if route == "fs/stat" {
							target += "?" + url.Values{"root": {o.home}, "path": {c.path}}.Encode()
						} else {
							method, body = http.MethodPost, actBody(c.path, "open", o.home)
						}
						before := deniedBasePathBuilds.Load()
						r := serve(o.d, v, method, target, body)
						if r.Code != http.StatusBadRequest {
							t.Errorf("invalid entry = %d %s, want400", r.Code, r.Body.String())
						}
						if builds := deniedBasePathBuilds.Load() - before; builds != 0 {
							t.Errorf("invalid request inspected filesystem deny identities: builds=%d", builds)
						}
					})
				}
			}
		}
	}
	if commands := host.take(); len(commands) != 0 {
		t.Fatalf("invalid request ran host command: %q", commands)
	}
	// Empty paths still select a valid root rather than becoming syntax errors.
	for _, route := range []string{"fs/stat", "fs/act"} {
		method, body, target := http.MethodGet, "", "/s/"+LocalBrowseAnchor+"/"+route
		want := http.StatusOK
		if route == "fs/stat" {
			target += "?" + url.Values{"root": {o.home}, "path": {""}}.Encode()
		} else {
			method, body, want = http.MethodPost, actBody("", "open", o.home), http.StatusNoContent
		}
		if r := serve(o.d, o.local, method, target, body); r.Code != want {
			t.Errorf("empty path %s = %d %s", route, r.Code, r.Body.String())
		}
	}
}

// Windows device recognition expects a cleaned spelling; a normal relative
// path that collapses back inside the root must retain its prior behavior.
func TestFSEntrySyntaxPreservesInRootNormalization(t *testing.T) {
	o := startOutsideFixture(t)
	o.write(t, o.home, "notes.txt", "NOTES")
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	path := "docs/../notes.txt"
	if !validEntrySyntax(path) {
		t.Fatal("normalizable local path rejected")
	}
	if r := statRequest(o, o.home, path); r.Code != 200 {
		t.Errorf("normalized stat = %d %s", r.Code, r.Body.String())
	}
	if r := actRequestAs(o.d, http.MethodPost, o.local.peer, o.local.host, "http://"+o.local.host, "", actBody(path, "open", o.home)); r.Code != 204 {
		t.Errorf("normalized act = %d %s", r.Code, r.Body.String())
	}
}

func TestFSProtectedDanglingBaseAlias(t *testing.T) {
	o := startOutsideFixture(t)
	public := filepath.Join(o.home, "public")
	if err := os.MkdirAll(public, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(o.home, "absent"), filepath.Join(o.home, ".ssh")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(o.home, ".ssh", "missing"), filepath.Join(public, "key")); err != nil {
		t.Fatal(err)
	}
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	for _, route := range []string{"fs/stat", "fs/outside", "fs/act"} {
		path := filepath.Join(public, "key")
		method, body, target := http.MethodPost, "", "/s/livesession/"+route
		switch route {
		case "fs/stat":
			method = http.MethodGet
			target += "?" + url.Values{"root": {o.home}, "path": {path}}.Encode()
		case "fs/act":
			body = actBody(path, "open", o.home)
		default:
			raw, _ := json.Marshal(fsOutsideRequest{Path: path})
			body = string(raw)
		}
		r := serve(o.d, o.agent, method, target, body)
		if r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "root_protected") {
			t.Fatalf("%s: got %d %s", route, r.Code, r.Body.String())
		}
	}
	if commands := host.take(); len(commands) != 0 {
		t.Fatalf("host commands: %q", commands)
	}
}

// TestFSProtectedSymlinkChainBoundary pins the hop budget to filepath's: a
// chain of up to 255 links resolves identically whether the protected target
// exists or not, and a 256-link chain fails identically for both.
func TestFSProtectedSymlinkChainBoundary(t *testing.T) {
	for _, n := range []int{41, 255, 256} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			o := startOutsideFixture(t)
			o.write(t, o.home, ".ssh/existing", "SECRET")
			chains := filepath.Join(o.home, "chains")
			if err := os.MkdirAll(chains, 0700); err != nil {
				t.Fatal(err)
			}
			for _, leaf := range []string{"existing", "missing"} {
				dir := filepath.Join(chains, leaf)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				for i := 0; i < n; i++ {
					target := "l" + strconv.Itoa(i+1)
					if i == n-1 {
						target = "../../.ssh/" + leaf
					}
					if err := os.Symlink(target, filepath.Join(dir, "l"+strconv.Itoa(i))); err != nil {
						t.Skipf("symlinks unavailable: %v", err)
					}
				}
			}
			host := &hostRecorder{}
			o.d.hostFiles = host.host("linux", false)
			for _, route := range []string{"fs/stat", "fs/outside", "fs/act"} {
				codes := map[string]int{}
				bodies := map[string]string{}
				for _, leaf := range []string{"existing", "missing"} {
					path := filepath.Join(chains, leaf, "l0")
					method, body, target := http.MethodPost, "", "/s/livesession/"+route
					switch route {
					case "fs/stat":
						method = http.MethodGet
						target += "?" + url.Values{"root": {o.home}, "path": {path}}.Encode()
					case "fs/act":
						body = actBody(path, "open", o.home)
					default:
						raw, _ := json.Marshal(fsOutsideRequest{Path: path})
						body = string(raw)
					}
					r := serve(o.d, o.agent, method, target, body)
					codes[leaf], bodies[leaf] = r.Code, r.Body.String()
				}
				if codes["existing"] != codes["missing"] {
					t.Fatalf("%s: existence oracle: existing %d %s, missing %d %s", route,
						codes["existing"], bodies["existing"], codes["missing"], bodies["missing"])
				}
				if n <= 255 {
					if codes["existing"] != http.StatusForbidden || !strings.Contains(bodies["existing"], "root_protected") ||
						!strings.Contains(bodies["missing"], "root_protected") {
						t.Fatalf("%s: %d-link chain: %d %s / %d %s", route, n,
							codes["existing"], bodies["existing"], codes["missing"], bodies["missing"])
					}
				} else if codes["existing"] == http.StatusForbidden || bodies["existing"] != bodies["missing"] {
					t.Fatalf("%s: 256-link chain: %d %s / %d %s", route,
						codes["existing"], bodies["existing"], codes["missing"], bodies["missing"])
				}
			}
			if commands := host.take(); len(commands) != 0 {
				t.Fatalf("host commands: %q", commands)
			}
		})
	}
}

func TestFSProtectedDanglingLeafAliases(t *testing.T) {
	o := startOutsideFixture(t)
	secret := o.write(t, o.home, ".ssh/existing", "SECRET")
	public := filepath.Join(o.home, "public")
	if err := os.MkdirAll(public, 0700); err != nil {
		t.Fatal(err)
	}
	link := func(name, target string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(public, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	link("absolute", filepath.Join(filepath.Dir(secret), "missing"))
	link("relative", "../.ssh/missing")
	link("existing", secret)
	link("b", "../.ssh/missing")
	link("a", "b")
	link("directory", "../.ssh")
	link("indirect", "directory/missing-parent/leaf")
	nested := filepath.Join(o.home, "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	for _, leaf := range []string{"existing", "missing"} {
		if err := os.Symlink("../.ssh/"+leaf, filepath.Join(nested, leaf)); err != nil {
			t.Fatal(err)
		}
	}
	link("d", nested)
	link("dir-hop", "d")
	for _, leaf := range []string{"existing", "missing"} {
		link("target-"+leaf, "d/../.ssh/"+leaf)
		link("multi-target-"+leaf, "dir-hop/../.ssh/"+leaf)
	}
	link("broken", "missing")
	link("loop1", "loop2")
	link("loop2", "loop1")
	host := &hostRecorder{}
	o.d.hostFiles = host.host("linux", false)
	for _, route := range []string{"fs/stat", "fs/outside", "fs/act"} {
		var protectedBody string
		for _, name := range []string{"existing", "absolute", "relative", "a", "b", "directory/missing", "indirect", "d/existing", "d/missing", "target-existing", "target-missing", "multi-target-existing", "multi-target-missing", "broken", "loop1"} {
			t.Run(route+"/"+name, func(t *testing.T) {
				method, body, target := http.MethodPost, "", "/s/livesession/"+route
				path := filepath.Join(public, filepath.FromSlash(name))
				switch route {
				case "fs/stat":
					method = http.MethodGet
					target += "?" + url.Values{"root": {o.home}, "path": {path}}.Encode()
				case "fs/act":
					body = actBody(path, "open", o.home)
				default:
					raw, _ := json.Marshal(fsOutsideRequest{Path: path})
					body = string(raw)
				}
				r := serve(o.d, o.agent, method, target, body)
				want := http.StatusForbidden
				if name == "broken" || name == "loop1" {
					want = http.StatusNotFound
					if route == "fs/act" {
						want = http.StatusBadRequest
					}
				}
				if r.Code != want {
					t.Fatalf("got %d %s, want %d", r.Code, r.Body.String(), want)
				}
				if want == http.StatusForbidden {
					if !strings.Contains(r.Body.String(), "root_protected") {
						t.Fatal(r.Body.String())
					}
					if protectedBody == "" {
						protectedBody = r.Body.String()
					} else if protectedBody != r.Body.String() {
						t.Fatal("protected response reveals existence")
					}
				}
			})
		}
	}
	if commands := host.take(); len(commands) != 0 {
		t.Fatalf("host commands: %q", commands)
	}
}
