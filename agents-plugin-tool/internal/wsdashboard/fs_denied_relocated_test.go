package wsdashboard

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// assertOrdinaryLocalReads pins that path stays readable for the owner and
// under an agent's full credential deny set alike.
func assertOrdinaryLocalReads(t *testing.T, o *outsideFixture, path string) {
	t.Helper()
	routes := []string{"file", "fs/preview"}
	if _, image := imageType(path); image {
		routes = append(routes, "fs/raw", "image")
	}
	for _, v := range []viewer{o.local, o.agent} {
		for _, route := range routes {
			if r := o.readAs(v, "/s/livesession/"+route+"?path="+url.QueryEscape(path)); r.Code != 200 {
				t.Errorf("%s: ordinary %s %q = %d %s", v.name, route, path, r.Code, r.Body.String())
			}
		}
		if code, _ := o.open(t, v, path); code != 200 {
			t.Errorf("%s: ordinary mint %q = %d", v.name, path, code)
		}
		if r := o.readAs(v, "/s/livesession/fs/list?root="+url.QueryEscape(filepath.Dir(path))); r.Code != 200 {
			t.Errorf("%s: ordinary listing = %d %s", v.name, r.Code, r.Body.String())
		}
	}
}

func TestFSLocalBrokenCredentialBaseDoesNotDenyOtherReads(t *testing.T) {
	for _, c := range []struct{ parent, leaf string }{
		{".codex", "auth.json"}, {".claude", ".credentials.json"}, {".config", "gh"},
	} {
		t.Run(c.parent, func(t *testing.T) {
			o := startOutsideFixture(t)
			o.write(t, o.home, c.parent, "THIS-IS-A-FILE-NOT-A-DIRECTORY")
			ordinary := o.write(t, o.away, "ordinary.png", "ORDINARY")
			assertOrdinaryLocalReads(t, o, ordinary)
			assertSensitiveReadsRefused(t, o, filepath.Join(o.home, c.parent, c.leaf))
		})
	}
}

func TestFSLocalUnreadableCredentialBaseDoesNotDenyOtherReads(t *testing.T) {
	o := startOutsideFixture(t)
	secret := o.write(t, o.home, ".claude/.credentials.json", "DENIED")
	parent := filepath.Dir(secret)
	if err := os.Chmod(parent, 0); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(parent, 0o700)
	if _, err := os.Stat(secret); err == nil {
		t.Skip("host still permits reading the restricted directory")
	}
	assertOrdinaryLocalReads(t, o, o.write(t, o.away, "ordinary.txt", "ORDINARY"))
	assertSensitiveReadsRefused(t, o, secret)
}

func TestFSLocalPostOpenRejectsNewCredentialHardlink(t *testing.T) {
	o := startOutsideFixture(t)
	alias := o.write(t, o.project, "alias.png", "CREDENTIAL")
	base := filepath.Join(o.home, ".codex", "auth.json")
	if err := os.MkdirAll(filepath.Dir(base), 0o700); err != nil {
		t.Fatal(err)
	}
	if alwaysDenied(alias, homeDirs()) {
		t.Fatal("alias denied before it becomes a credential")
	}
	called := false
	f, _, _, ok := openContainedChecked(o.project, "alias.png", func(full, real string) bool {
		called = true
		if alwaysDenied(full, homeDirs()) || alwaysDenied(real, homeDirs()) {
			t.Fatal("pre-open check unexpectedly denied alias")
		}
		// Introduce the credential identity after path authorization but
		// before Open; Lstat and f.Stat still see the same ordinary inode.
		if err := os.Link(alias, base); err != nil {
			t.Skipf("hardlinks unavailable: %v", err)
		}
		return true
	})
	if f != nil {
		f.Close()
	}
	if !called || ok {
		t.Errorf("post-open credential identity check: callback=%v, opened=%v", called, ok)
	}
	assertSensitiveReadsRefused(t, o, alias)
}

func TestFSLocalDeniedRelocatedCredentials(t *testing.T) {
	if testing.Short() {
		t.Skip("exercises multiple daemon and symlink fixtures across credential locations")
	}

	for _, c := range []struct {
		key, child string
		directory  bool
	}{
		{"GH_CONFIG_DIR", "", true}, {"GLAB_CONFIG_DIR", "", true},
		{"XDG_CONFIG_HOME", "gh", true}, {"XDG_CONFIG_HOME", "glab-cli", true}, {"XDG_CONFIG_HOME", "gcloud", true},
		{"APPDATA", "GitHub CLI", true}, {"APPDATA", "glab-cli", true}, {"APPDATA", "gcloud", true},
		{"CODEX_HOME", "auth.json", false}, {"CLAUDE_CONFIG_DIR", ".credentials.json", false},
		{"AWS_SHARED_CREDENTIALS_FILE", "", false}, {"AWS_CONFIG_FILE", "", false},
	} {
		t.Run(c.key+"/"+c.child, func(t *testing.T) {
			o := startOutsideFixture(t)
			location := filepath.Join(o.away, "relocated")
			base := filepath.Join(location, c.child)
			secret := base
			if c.directory {
				secret = filepath.Join(base, "secret.png")
			}
			o.write(t, filepath.Dir(secret), filepath.Base(secret), "DENIED-RELOCATED")
			t.Setenv(c.key, location)
			assertSensitiveReadsRefused(t, o, secret)
			if c.directory {
				assertSensitiveDirRefused(t, o, base)
			}
			alias := filepath.Join(o.project, "credential-alias.png")
			if !c.directory {
				if err := os.Link(secret, alias); err != nil {
					t.Skipf("hardlinks unavailable: %v", err)
				}
			} else {
				if err := os.Symlink(base, filepath.Join(o.project, "credential-dir")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				alias = filepath.Join(o.project, "credential-dir", "secret.png")
			}
			assertSensitiveReadsRefused(t, o, alias)
			if c.child != "" && !c.directory {
				assertOrdinaryLocalReads(t, o, o.write(t, location, "history.txt", "ORDINARY-HISTORY"))
			}
		})
	}
}

func TestFSLocalDeniedKubeConfigList(t *testing.T) {
	o := startOutsideFixture(t)
	first := o.write(t, o.away, "kube/first", "DENIED-KUBE-ONE")
	second := o.write(t, o.away, "kube/second", "DENIED-KUBE-TWO")
	sep := string(os.PathListSeparator)
	t.Setenv("KUBECONFIG", first+sep+sep+second)
	for _, path := range []string{first, second} {
		assertSensitiveReadsRefused(t, o, path)
	}
	assertOrdinaryLocalReads(t, o, o.write(t, o.away, "ordinary.txt", "ORDINARY"))
}

func TestFSLocalDeniedGlabCLIHome(t *testing.T) {
	o := startOutsideFixture(t)
	t.Setenv("GLAB_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	secret := o.write(t, o.home, ".config/glab-cli/config.yml", "DENIED-GLAB")
	assertSensitiveReadsRefused(t, o, secret)
	assertSensitiveDirRefused(t, o, filepath.Dir(secret))
}

func TestFSLocalDeniedHomeRelativeEnvironment(t *testing.T) {
	o := startOutsideFixture(t)
	secret := o.write(t, o.home, "relocated-gh/secret.png", "DENIED")
	t.Setenv("GH_CONFIG_DIR", "~/relocated-gh")
	assertSensitiveReadsRefused(t, o, secret)
	assertSensitiveDirRefused(t, o, filepath.Dir(secret))
}

// TestFSLocalDeniedHTTPAuthStore mirrors the keyring protection for the HTTP
// auth store and its staged write, under the default and a relocated cache.
func TestFSLocalDeniedHTTPAuthStore(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for name, cacheHome := range map[string]string{"default": "", "relocated": filepath.Join(wstestutil.CanonicalTempDir(t), "cache")} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(wsstate.EnvCacheHome, cacheHome)
			credPath, err := wscred.DefaultPath("")
			if err != nil {
				t.Fatal(err)
			}
			for _, base := range []string{wshttpauth.FileName, wshttpauth.FileName + ".staged"} {
				store := filepath.Join(filepath.Dir(credPath), base)
				writeCredentialFile(t, store, "fixture store")
				if !newDenySet().denied(store) {
					t.Fatalf("%s is readable", base)
				}
				alias := filepath.Join(wstestutil.CanonicalTempDir(t), "store.png")
				if err := os.Link(store, alias); err != nil {
					t.Skipf("hardlinks unavailable: %v", err)
				}
				info, err := os.Stat(alias)
				if err != nil || !newDenySet().opened(info) {
					t.Fatalf("an opened %s hardlink is not denied: %v", base, err)
				}
				if root := t.TempDir(); !lanSecretName(root, filepath.Join(root, "x", base)) {
					t.Fatalf("LAN download admits %s", base)
				}
			}
		})
	}
}
