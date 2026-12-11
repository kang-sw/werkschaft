package wsdashboard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProviderCredentialNativeRefreshAfterPathCheck(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "created", true: "replaced"}[replace], func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			secret := filepath.Join(home, ".claude", ".credentials.json")
			if err := os.MkdirAll(filepath.Dir(secret), 0700); err != nil {
				t.Fatal(err)
			}
			if replace {
				if err := os.WriteFile(secret, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			alias := filepath.Join(t.TempDir(), "ordinary.txt")
			if err := os.WriteFile(alias, []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			guard := NewFileCredentialProtection()
			if err := guard.CheckPath(alias); err != nil {
				t.Fatal(err)
			}
			staged := secret + ".staged"
			if err := os.Link(alias, staged); err != nil {
				t.Skip(err)
			}
			if err := os.Rename(staged, secret); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(alias)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil {
				t.Fatal(err)
			}
			if err := guard.CheckOpened(file, info); err == nil {
				t.Fatal("new native credential identity accepted after cached CheckPath")
			}
		})
	}
}

func TestProviderCredentialNativeSingleLinkSkipsWalk(t *testing.T) {
	dir := t.TempDir()
	// A dangling child makes an attempted scan fail closed.
	if err := os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "dangling")); err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "ordinary.txt")
	if err := os.WriteFile(path, []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, nativeBases: []string{dir}}
	if err := guard.CheckOpened(file, info); err != nil {
		t.Fatalf("single-link read scanned credentials: %v", err)
	}
	if err := os.Link(path, path+".alias"); err != nil {
		t.Skip(err)
	}
	info, err = file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := guard.CheckOpened(file, info); err == nil {
		t.Fatal("incomplete linked-file scan did not fail closed")
	}
}

func TestProviderCredentialNativeScanBudget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	target, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	remaining := 0
	if err := scanNativeCredentialDirectory(dir, target, &remaining, 0); err == nil {
		t.Fatal("scan exceeded entry budget")
	}
	remaining = 10
	if err := scanNativeCredentialDirectory(dir, target, &remaining, 32); err == nil {
		t.Fatal("scan exceeded depth budget")
	}
}
