//go:build darwin

package wsdashboard

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// TestDarwinClipboardWritesFileURLs runs the writer's real script against a
// uniquely named pasteboard, so the developer's clipboard is never touched:
// every path becomes one pasteboard item holding a public.file-url, spaces
// and non-ASCII percent-encoded, in order.
func TestDarwinClipboardWritesFileURLs(t *testing.T) {
	if _, err := exec.LookPath("osascript"); err != nil {
		t.Skip("osascript is not installed")
	}
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	paths := []string{filepath.Join(dir, "a b.txt"), filepath.Join(dir, "日本.txt"), filepath.Join(dir, "plain")}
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
		t.Skipf("the pasteboard is not reachable from this session: %v: %s", err, out)
	}
	var got struct {
		N    int      `json:"n"`
		URLs []string `json:"urls"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("script answered %q: %v", out, err)
	}
	want := []string{
		"file://" + dir + "/a%20b.txt",
		"file://" + dir + "/%E6%97%A5%E6%9C%AC.txt",
		"file://" + dir + "/plain",
	}
	if got.N != len(paths) || !reflect.DeepEqual(got.URLs, want) {
		t.Errorf("pasteboard held %d items %q, want %d items %q", got.N, got.URLs, len(paths), want)
	}
}
