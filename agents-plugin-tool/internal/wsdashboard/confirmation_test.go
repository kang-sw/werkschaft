//go:build browser

package wsdashboard

import (
	"fmt"
	"io/fs"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

const nativeConfirmSentinel = "__WS_NATIVE_CONFIRM__"

var nativeConfirmCallPattern = regexp.MustCompile(`\b` + nativeConfirmSentinel + `\s*(?:\?\.\s*)?\(`)

// nativeConfirmCalls rewrites free global confirm references to a sentinel
// while leaving lexical locals, class/object methods, and comments alone.
func transformNativeConfirmCalls(name, source string) ([]string, error) {
	res := api.Transform(source, api.TransformOptions{
		Loader:     api.LoaderJS,
		Sourcefile: name,
		Target:     api.ES2019,
		Supported:  map[string]bool{"dynamic-import": false},
		Define: map[string]string{
			"confirm":            nativeConfirmSentinel,
			"window.confirm":     nativeConfirmSentinel,
			"globalThis.confirm": nativeConfirmSentinel,
			"self.confirm":       nativeConfirmSentinel,
		},
		LogLevel: api.LogLevelSilent,
	})
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("%s: %v", name, res.Errors)
	}
	return nativeConfirmCallPattern.FindAllString(string(res.Code), -1), nil
}

func nativeConfirmCalls(t *testing.T, name, source string) []string {
	t.Helper()
	calls, err := transformNativeConfirmCalls(name, source)
	if err != nil {
		t.Fatal(err)
	}
	return calls
}

func TestDashboardConfirmation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	files, err := fs.Glob(dashboardFS, "assets/*.js")
	if err != nil {
		t.Fatal(err)
	}
	type assetSource struct{ name, source string }
	sources := make([]assetSource, 0, len(files))
	for _, f := range files {
		name := strings.TrimPrefix(f, "assets/")
		sources = append(sources, assetSource{name: name, source: mustAsset(t, name)})
	}
	// The companion script is served only as the loader-order join of its parts.
	sources = append(sources, assetSource{name: "dashboard-companion.js", source: mustAsset(t, "dashboard-companion.js")})
	var parsed []string
	var fragments []assetSource
	for _, src := range sources {
		calls, err := transformNativeConfirmCalls(src.name, src.source)
		if err != nil {
			fragments = append(fragments, src)
			continue
		}
		parsed = append(parsed, src.source)
		if len(calls) > 0 {
			t.Errorf("%s still uses native confirmation: %v", src.name, calls)
		}
	}
	for _, frag := range fragments {
		covered := false
		for _, bundle := range parsed {
			if strings.Contains(bundle, frag.source) {
				covered = true
				break
			}
		}
		if !covered {
			_, err := transformNativeConfirmCalls(frag.name, frag.source)
			t.Fatalf("transform %s: %v", frag.name, err)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run node --test testdata/confirmation.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/confirmation.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("confirmation cases failed: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestDashboardConfirmationNativeCallMatcher(t *testing.T) {
	cases := []struct {
		name       string
		source     string
		wantNative bool
	}{
		{name: "bare native call", source: `confirm("delete?");`, wantNative: true},
		{name: "window native call", source: `window.confirm("delete?");`, wantNative: true},
		{name: "globalThis native call", source: `globalThis.confirm("delete?");`, wantNative: true},
		{name: "self native call", source: `self.confirm("delete?");`, wantNative: true},
		{name: "nested native call", source: `function outer() { function inner() { return window.confirm("delete?"); } return inner(); }`, wantNative: true},
		{name: "nested arrow native call", source: `const f = () => confirm("delete?");`, wantNative: true},
		{name: "shadowed param plus native call", source: `function local(confirm) { return confirm("local"); } function global() { return confirm("native"); }`, wantNative: true},
		{name: "local function", source: `function confirm(held) { return held; } confirm(false);`},
		{name: "nested local function", source: `function outer() { function confirm(held) { return held; } return confirm(false); }`},
		{name: "class method", source: `class Controller { confirm(on) { this.confirmed = on; return true; } } const c = new Controller(); c.confirm(true);`},
		{name: "this method call", source: `class Controller { run(info) { return this.confirm(info.on); } confirm(on) { return on; } }`},
		{name: "object method", source: `const o = { confirm(held) { return held; } }; o.confirm(true);`},
		{name: "comments and strings", source: `// zero window.confirm
/* confirm(1) */ const s = "confirm(1) window.confirm(1)";`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := nativeConfirmCalls(t, tc.name, tc.source)
			if (len(got) > 0) != tc.wantNative {
				t.Fatalf("native calls = %v, wantNative = %v", got, tc.wantNative)
			}
		})
	}
}
