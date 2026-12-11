package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wspathenv"
)

func TestLaunchdPlistFallbackPath(t *testing.T) {
	for _, env := range [][]string{{"PATH=/usr/bin:/bin"}, {"PATH=/opt/homebrew/bin/:/bin"}, {"PATH="}, nil} {
		plist := string(launchdPlist("label", "gui/1/label", "/exe", nil, "/work", env))
		for _, kv := range wspathenv.DarwinFallback(env) {
			if value, ok := strings.CutPrefix(kv, "PATH="); ok {
				want := "<key>PATH</key><string>" + value + "</string>"
				if !strings.Contains(plist, want) {
					t.Fatalf("missing %q in %s", want, plist)
				}
			}
		}
	}
}
