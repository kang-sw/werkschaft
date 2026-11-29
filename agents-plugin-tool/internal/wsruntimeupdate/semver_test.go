package wsruntimeupdate

import (
	"testing"
)

func mustSemver(t *testing.T, value string) semver {
	t.Helper()
	v, ok := parseSemver(value)
	if !ok {
		t.Fatalf("parseSemver(%q) rejected", value)
	}
	return v
}

func TestParseSemver(t *testing.T) {
	for _, ok := range []string{
		"0.53.2-dev", " 0.55.1\n", "0.55.1+build.7", "0.55.1-canary.1+sha.0abc", "1.0.0-0a", "1.0.0-x-y",
		"1.0.0+001", "1.0.0--", "9007199254740991.0.0",
	} {
		if _, got := parseSemver(ok); !got {
			t.Errorf("parseSemver(%q) rejected", ok)
		}
	}
	for _, bad := range []string{
		"", "latest", "0.55", "0.55.1.2", "v0.55.1", "0.055.1", "00.55.1", "0.55.1-", "0.55.1+", "0.55.1-canary.01",
		"0.55.1-a..b", "0.55.1+a..b", "0.55.1-a_b", "0.55.1+b+c", "0.55.1-rc+", "9007199254740992.0.0", "-1.0.0",
	} {
		if _, got := parseSemver(bad); got {
			t.Errorf("parseSemver(%q) accepted", bad)
		}
	}
}

// TestCompareSemver: each row's versions are in strictly ascending SemVer
// precedence (semver.org §11), plus pairs that must compare equal.
func TestCompareSemver(t *testing.T) {
	ascending := [][]string{
		{"1.0.0", "2.0.0", "2.1.0", "2.1.1"},
		{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"},
		{"0.55.1-canary.1", "0.55.1-canary.2", "0.55.1-canary.10", "0.55.1"},
		{"0.55.0", "0.55.1-canary.3", "0.55.1", "0.55.2-dev", "0.55.2"},
		// numeric < alphanumeric; alphanumeric by ASCII ('-' < digits < upper < lower)
		{"1.0.0-1", "1.0.0-999", "1.0.0--", "1.0.0-0a", "1.0.0-Z", "1.0.0-a", "1.0.0-a-1", "1.0.0-a1"},
		// more fields win only when every shared field is equal
		{"1.0.0-a", "1.0.0-a.0", "1.0.0-a.0.0", "1.0.0-a.1", "1.0.0-b"},
		// numeric identifiers beyond 64 bits stay exact
		{"1.0.0-9999999999999999999", "1.0.0-99999999999999999999", "1.0.0-100000000000000000000"},
		{"0.9.9", "0.10.0", "1.0.0-rc.1", "9007199254740991.0.0"},
	}
	for _, row := range ascending {
		for i := range row {
			for j := range row {
				want := 0
				switch {
				case i < j:
					want = -1
				case i > j:
					want = 1
				}
				if got := compareSemver(mustSemver(t, row[i]), mustSemver(t, row[j])); got != want {
					t.Errorf("compare(%s, %s) = %d, want %d", row[i], row[j], got, want)
				}
			}
		}
	}
	for _, pair := range [][2]string{
		{"1.0.0+a", "1.0.0+b"}, {"1.0.0", "1.0.0+build.9"}, {"1.0.0-rc.1+x", "1.0.0-rc.1"}, {" 0.55.1 ", "0.55.1"},
	} {
		if got := compareSemver(mustSemver(t, pair[0]), mustSemver(t, pair[1])); got != 0 {
			t.Errorf("compare(%s, %s) = %d, want 0", pair[0], pair[1], got)
		}
	}
}

// TestFetchCurrentVersionPrecedence: the feed installs only when its version
// has strictly higher SemVer precedence than --current-version.
func TestFetchCurrentVersionPrecedence(t *testing.T) {
	for _, tc := range []struct{ offered, current, want string }{
		{"0.55.1-canary.2", "0.55.1-canary.1", StatusInstalled},
		{"0.55.1-canary.10", "0.55.1-canary.2", StatusInstalled},
		{"0.55.1", "0.55.1-canary.3", StatusInstalled},
		{"0.55.1", "0.55.1-dev", StatusInstalled},
		{"0.55.1", "0.55.0+build.4", StatusInstalled},
		{"0.55.1-canary.4", "0.55.1", StatusUpToDate},
		{"0.55.1", "0.55.1", StatusUpToDate},
		{"0.55.1-canary.2", "0.55.1-canary.2", StatusUpToDate},
		{"0.55.1-canary.2", "0.55.1-canary.2+sha.1", StatusUpToDate},
		{"0.55.1-canary.2", "0.55.1-canary.10", StatusUpToDate},
		{"0.55.1", "0.55.1+build.3", StatusUpToDate},
	} {
		t.Run(tc.offered+"_over_"+tc.current, func(t *testing.T) {
			feed := newTestFeed(t)
			platform := "linux-amd64"
			archive := buildTarGz(t, runtimePackage(t, tc.offered, platform))
			feed.publish(archive, platform, formatTarGz, func(m map[string]any) { m["version"] = tc.offered })
			opts := feed.options(t.TempDir(), platform)
			opts.CurrentVersion = tc.current
			res := fetchOK(t, opts, tc.want)
			if res.Version != tc.offered {
				t.Fatalf("result version %q, want %q", res.Version, tc.offered)
			}
			if hits := feed.archiveHits.Load(); (tc.want == StatusInstalled) != (hits == 1) {
				t.Fatalf("archive hits %d for status %s", hits, tc.want)
			}
		})
	}
}

// TestResolvePubkey: the environment supplies the key only when no key is
// built in; the explicit argument always wins.
func TestResolvePubkey(t *testing.T) {
	saved := DefaultPubkey
	t.Cleanup(func() { DefaultPubkey = saved })
	env := func(value string) func(string) string {
		return func(name string) string {
			if name == PubkeyEnv {
				return value
			}
			return ""
		}
	}
	for _, tc := range []struct {
		name, builtin, explicit, env, key string
		notice                            bool
	}{
		{"dev env", "", "", " ENV ", "ENV", false},
		{"dev none", "", "", "", "", false},
		{"dev explicit", "", "ARG", "ENV", "ARG", false},
		{"release ignores env", "BUILTIN", "", "ENV", "BUILTIN", true},
		{"release no env", "BUILTIN", "", "", "BUILTIN", false},
		{"release explicit", "BUILTIN", "ARG", "ENV", "ARG", false},
	} {
		DefaultPubkey = tc.builtin
		key, notice := ResolvePubkey(tc.explicit, env(tc.env))
		if key != tc.key || (notice != "") != tc.notice {
			t.Errorf("%s: ResolvePubkey = %q, %q; want %q, notice %v", tc.name, key, notice, tc.key, tc.notice)
		}
	}
	DefaultPubkey = "BUILTIN"
	if key, notice := ResolvePubkey("", nil); key != "BUILTIN" || notice != "" {
		t.Errorf("nil getenv: %q, %q", key, notice)
	}
}
