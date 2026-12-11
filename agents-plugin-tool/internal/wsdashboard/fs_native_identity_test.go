package wsdashboard

import (
	"fmt"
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
			// Reuse the operation guard after an earlier ordinary candidate.
			earlier, err := os.Open(alias)
			if err != nil {
				t.Fatal(err)
			}
			earlierInfo, err := earlier.Stat()
			if err != nil {
				earlier.Close()
				t.Fatal(err)
			}
			err = guard.CheckOpened(earlier, earlierInfo)
			earlier.Close()
			if err != nil {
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

// One guard represents one multi-file grep/glob operation.
func TestProviderCredentialNativeMultiFileWork(t *testing.T) {
	dir := t.TempDir()
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}}
	for i := 0; i < 24; i++ {
		guard.nativeBases = append(guard.nativeBases, filepath.Join(dir, fmt.Sprintf("credential-%d", i)))
	}
	stats := 0
	guard.nativeStat = func(path string) (os.FileInfo, error) { stats++; return os.Stat(path) }
	for i := 0; i < 64; i++ {
		name := filepath.Join(dir, fmt.Sprintf("ordinary-%d", i))
		if err := os.WriteFile(name, []byte("public"), 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			t.Fatal(err)
		}
		err = guard.CheckOpened(file, info)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if stats != 0 {
		t.Fatalf("64 ordinary files caused %d native base stats; want zero", stats)
	}
	t.Logf("64 files, 24 bases: native base stats before=1536, after=%d; directory scans=0", stats)
}

func TestProviderCredentialNativeOperationBudget(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "credential"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "ordinary")
	if err := os.WriteFile(name, []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(name, name+".alias"); err != nil {
		t.Skip(err)
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	budget := 4 // Each check spends one base stat and one directory entry stat.
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, nativeBases: []string{dir}, nativeBudget: &budget}
	for i := 0; i < 2; i++ {
		if err := guard.CheckOpened(file, info); err != nil {
			t.Fatal(err)
		}
	}
	if budget != 0 {
		t.Fatalf("remaining budget = %d", budget)
	}
	if err := guard.CheckOpened(file, info); err == nil {
		t.Fatal("operation budget reset between files")
	}
}

func TestProviderCredentialNativeSingleLinkRename(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "ordinary")
	secret := filepath.Join(dir, "credential")
	if err := os.WriteFile(name, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, secret); err != nil {
		t.Fatal(err)
	}
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, nativeBases: []string{secret}}
	if err := guard.CheckOpened(file, info); err == nil {
		t.Fatal("renamed single-link credential accepted")
	}
	if err := os.WriteFile(name, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := guard.CheckOpened(file, info); err == nil {
		t.Fatal("replaced ordinary name hid renamed credential")
	}
}
