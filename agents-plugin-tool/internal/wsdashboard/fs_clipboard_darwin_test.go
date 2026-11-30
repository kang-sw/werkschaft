//go:build darwin

package wsdashboard

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDarwinClipboardWritesFileURLs runs the writer's real script against a
// uniquely named pasteboard, so the developer's clipboard is never touched:
// every path becomes one pasteboard item holding a public.file-url, spaces
// and non-ASCII percent-encoded, in order.
func TestDarwinClipboardWritesFileURLs(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if _, err := exec.LookPath("osascript"); err != nil {
		t.Skip("osascript is not installed")
	}
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	// Hostile names: a leading dash, quotes, shell and JXA metacharacters, a
	// newline, a space with non-ASCII text (Han only: NSURL decomposes Hangul
	// and accented Latin to NFD, which changes the bytes but not the file). They travel as argv after "--", so
	// none may be read as an option, script text or a command.
	names := []string{"a b.txt", "日本.txt", "plain", "-flag.txt", "--", `a"b'c.txt`, "$(echo x);id.txt", "`id`.txt", "x\\y|z&w.txt", "日本 語.txt", "line\nbreak.txt"}
	var paths []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Logf("the temp volume cannot hold %q (%v); not tested", n, err)
			continue
		}
		paths = append(paths, p)
	}
	script := darwinCopyJXA + `function run(argv) {
  var pb = $.NSPasteboard.pasteboardWithUniqueName;
  try {
    var n = copyURLs(pb, argv), urls = [];
    for (var i = 0; i < n; i++) urls.push(ObjC.unwrap(pb.pasteboardItems.objectAtIndex(i).stringForType("public.file-url")));
    return JSON.stringify({ n: n, urls: urls });
  } finally { pb.releaseGlobally; }
}`
	out, err := exec.Command("osascript", append([]string{"-l", "JavaScript", "-e", script, "--"}, paths...)...).CombinedOutput()
	if err != nil {
		// Only a session with no window server (ssh, a headless runner) may
		// skip; any other failure is a script or pasteboard regression.
		low := strings.ToLower(string(out))
		for _, sig := range []string{"connection invalid", "windowserver", "window server", "no display"} {
			if strings.Contains(low, sig) {
				t.Skipf("the pasteboard is not reachable from this session: %v: %s", err, out)
			}
		}
		t.Fatalf("osascript failed: %v: %s", err, out)
	}
	var got struct {
		N    int      `json:"n"`
		URLs []string `json:"urls"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("script answered %q: %v", out, err)
	}
	if got.N != len(paths) || len(got.URLs) != len(paths) {
		t.Fatalf("pasteboard held %d items %q, want %d", got.N, got.URLs, len(paths))
	}
	// Each item is the file URL of its path, in order: decoding the URL gives
	// the original bytes back, whatever the name held.
	for i, p := range paths {
		u, err := url.Parse(got.URLs[i])
		if err != nil || u.Scheme != "file" || u.Path != p {
			t.Errorf("item %d = %q (path %q, %v), want the file URL of %q", i, got.URLs[i], func() string {
				if u != nil {
					return u.Path
				}
				return ""
			}(), err, p)
		}
	}
	for i, want := range map[int]string{0: "file://" + dir + "/a%20b.txt", 1: "file://" + dir + "/%E6%97%A5%E6%9C%AC.txt", 2: "file://" + dir + "/plain"} {
		if i < len(got.URLs) && got.URLs[i] != want {
			t.Errorf("item %d = %q, want %q", i, got.URLs[i], want)
		}
	}
}
