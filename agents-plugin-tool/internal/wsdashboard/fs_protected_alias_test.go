package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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
				r := serve(o.d, o.local, http.MethodGet, "/s/"+rid+"/fs/stat?"+query, "")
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
			r := serve(o.d, o.local, http.MethodPost, "/s/livesession/"+route, body)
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
	if r := serve(o.d, o.local, http.MethodGet, "/s/"+LocalBrowseAnchor+"/fs/stat?"+query, ""); r.Code != 403 || !strings.Contains(r.Body.String(), "root_protected") {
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
