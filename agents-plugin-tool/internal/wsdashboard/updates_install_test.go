package wsdashboard

import "testing"

func TestHarnessUpdateSemver(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"2.1.326 (Claude Code)", "2.1.326"},
		{"codex-cli 0.177.1", "0.177.1"},
		{"1.6.4", "1.6.4"},
		{"agy 1.6.4\n", "1.6.4"},
		{"v1.2.3", "1.2.3"},
		{"tool v2.0.0-beta.1+build.5", "2.0.0-beta.1+build.5"},
		{"tool/3.4.5 linux", "3.4.5"},
		{"", ""},
		{"unknown", ""},
		{"1.2", ""},
		{"1.2.3.4", ""},
		{"version 01.x.3", ""},
	}
	for _, c := range cases {
		if got := harnessSemver(c.raw); got != c.want {
			t.Errorf("harnessSemver(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestHarnessUpdateAvailable(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"2.1.326", "2.1.340", true},
		{"0.177.1", "0.178.0", true},
		{"1.9.9", "2.0.0", true},
		{"2.1.340", "2.1.340", false},               // equal
		{"2.1.340+local", "2.1.340", false},         // build metadata only
		{"2.2.0", "2.1.340", false},                 // local newer
		{"2.2.0-dev", "2.1.340", false},             // local dev ahead
		{"2.1.340-dev", "2.1.340", false},           // dev build of the same core
		{"2.1.339-dev", "2.1.340", true},            // dev build of an older core
		{"0.0.0", "0.177.1", false},                 // source-build placeholder
		{"0.0.0-dev", "0.177.1", false},             // source-build placeholder
		{"2.1.326", "2.1.400-beta.1", false},        // latest prerelease is never offered
		{"", "2.1.340", false},                      // invalid current
		{"2.1.326", "", false},                      // invalid latest
		{"garbage", "2.1.340", false},               // invalid current
		{"2.1.326", "latest", false},                // invalid latest
		{"2.1.326 (Claude Code)", "2.1.340", false}, // raw text is not a version
	}
	for _, c := range cases {
		if got := harnessUpdateAvailable(c.current, c.latest); got != c.want {
			t.Errorf("harnessUpdateAvailable(%q, %q) = %v, want %v", c.current, c.latest, got, c.want)
		}
	}
}
