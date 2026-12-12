package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsfs"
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
	var identities []os.FileInfo
	remaining := 0
	if err := scanNativeCredentialDirectory(dir, &identities, &remaining, 0); !errors.Is(err, ErrProviderCredentialScanBudget) {
		t.Fatal("scan exceeded entry budget")
	}
	remaining = 10
	if err := scanNativeCredentialDirectory(dir, &identities, &remaining, 32); !errors.Is(err, ErrProviderCredentialScanBudget) {
		t.Fatal("scan exceeded depth budget")
	}
}

func checkNativeOpened(t *testing.T, guard *ProviderCredentialProtection, name string) error {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return guard.CheckOpened(file, info)
}

// One guard represents one multi-file grep/glob operation. The same base pass
// must cover both sizes, with no budget spent on ordinary workspace directories.
func TestProviderCredentialNativeMultiFileWork(t *testing.T) {
	counts := []int{}
	for _, count := range []int{10, 64} {
		dir := t.TempDir()
		budget := 0
		guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, nativeBudget: &budget}
		for i := 0; i < 24; i++ {
			guard.nativeBases = append(guard.nativeBases, filepath.Join(dir, fmt.Sprintf("credential-%d", i)))
		}
		stats := 0
		guard.nativeStat = func(path string) (os.FileInfo, error) { stats++; return os.Stat(path) }
		for i := 0; i < count; i++ {
			name := filepath.Join(dir, fmt.Sprintf("ordinary-%d", i))
			if err := os.WriteFile(name, []byte("public"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := checkNativeOpened(t, guard, name); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < 300; i++ {
			name := filepath.Join(dir, fmt.Sprintf("directory-%d", i))
			if err := os.Mkdir(name, 0700); err != nil {
				t.Fatal(err)
			}
			if err := checkNativeOpened(t, guard, name); err != nil {
				t.Fatalf("directory %d: %v", i, err)
			}
		}
		if stats != 24 || budget != 0 || guard.nativeScanned {
			t.Fatalf("%d files + 300 directories: stats=%d, budget=%d, scanned=%v", count, stats, budget, guard.nativeScanned)
		}
		counts = append(counts, stats)
		t.Logf("%d files + 300 directories, 24 bases: native stats=%d, directory scan entries=0", count, stats)
	}
	if counts[0] != counts[1] {
		t.Fatalf("native base stats grew with file count: %v", counts)
	}
}

func TestProviderCredentialNativeOperationBudget(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "credential")
	if err := os.WriteFile(secret, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "ordinary")
	if err := os.WriteFile(name, []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "credential-alias")
	if err := os.Link(secret, alias); err != nil {
		t.Skip(err)
	}
	if err := os.Link(name, name+".alias"); err != nil {
		t.Skip(err)
	}
	budget := 1 // Only the credential entry consumes budget; base stats are separate.
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, nativeBases: []string{dir}, nativeBudget: &budget}
	stats := 0
	guard.nativeStat = func(path string) (os.FileInfo, error) { stats++; return os.Stat(path) }
	for i := 0; i < 64; i++ {
		if err := checkNativeOpened(t, guard, name); err != nil {
			t.Fatal(err)
		}
		if err := checkNativeOpened(t, guard, alias); !errors.Is(err, errProviderCredentialPath) {
			t.Fatalf("credential alias: %v", err)
		}
	}
	if budget != 0 || stats != 1 || len(guard.nativeEntries) != 1 {
		t.Fatalf("remaining budget=%d, base stats=%d, cached entries=%d", budget, stats, len(guard.nativeEntries))
	}
}

func TestProviderCredentialNativeBudgetExhaustion(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	name := filepath.Join(t.TempDir(), "ordinary")
	if err := os.WriteFile(name, []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(name, name+".alias"); err != nil {
		t.Skip(err)
	}
	budget := 2
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, nativeBases: []string{dir}, nativeBudget: &budget}
	for i := 0; i < 2; i++ {
		err := checkNativeOpened(t, guard, name)
		if !errors.Is(err, ErrProviderCredentialScanBudget) || !strings.Contains(err.Error(), dir) || errors.Is(err, errProviderCredentialPath) {
			t.Fatalf("scan exhaustion confused with protected path: %v", err)
		}
	}
	if budget != 0 || len(guard.nativeEntries) != 2 {
		t.Fatalf("exhausted scan repeated or exceeded cap: budget=%d, entries=%d", budget, len(guard.nativeEntries))
	}
	// Ordinary handles still need only the base snapshot after a failed scan.
	if err := checkNativeOpened(t, guard, filepath.Dir(name)); err != nil {
		t.Fatal(err)
	}
}

func TestProviderCredentialNativeSymlinkCreatedAfterWarmup(t *testing.T) {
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
			name := filepath.Join(t.TempDir(), "ordinary")
			if err := os.WriteFile(name, []byte("private"), 0600); err != nil {
				t.Fatal(err)
			}
			guard := NewFileCredentialProtection()
			if err := guard.CheckPath(name); err != nil {
				t.Fatal(err)
			}
			if replace {
				if err := os.Remove(secret); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(name, secret); err != nil {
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
			if linked, err := wsfs.HasMultipleLinks(file, info); err != nil || linked {
				t.Fatalf("fixture must be single-link: linked=%v, err=%v", linked, err)
			}
			if err := guard.CheckOpened(file, info); !errors.Is(err, errProviderCredentialPath) {
				t.Fatalf("fresh native symlink identity accepted: %v", err)
			}
		})
	}
}

func TestProviderCredentialNativeSingleLinkRename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows os.Open omits FILE_SHARE_DELETE; open handle cannot be renamed")
	}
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

func TestProviderCredentialManagedSlots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cache := t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	root, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	guard := NewFileCredentialProtection() // slots created after construction
	for _, target := range []string{"codex/a/auth.json", "claude/a/.credentials.json", "pi-rpc/a/auth.json", "agy/a/.gemini/antigravity-cli/antigravity-oauth-token"} {
		guard = NewFileCredentialProtection()
		secret := filepath.Join(root, filepath.FromSlash(target))
		if err := os.MkdirAll(filepath.Dir(secret), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(secret, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Link(secret, alias); err != nil {
			t.Skip(err)
		}
		if err := checkNativeOpened(t, guard, alias); !errors.Is(err, errProviderCredentialPath) {
			t.Fatalf("%s: %v", target, err)
		}
	}
	brain := filepath.Join(root, "agy", "a", ".gemini", "antigravity-cli", "brain")
	if err := os.MkdirAll(brain, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4097; i++ {
		if err := os.WriteFile(filepath.Join(brain, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	guard = NewFileCredentialProtection()
	if !guard.DeniesName(filepath.Join(brain, "0")) {
		t.Fatal("slot lexical denial lost")
	}
	name := filepath.Join(t.TempDir(), "ordinary")
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(name, name+".alias"); err != nil {
		t.Skip(err)
	}
	if err := checkNativeOpened(t, guard, name); err != nil {
		t.Fatal(err)
	}
	for _, component := range []string{"agy/a/.gemini/antigravity-cli", "agy/a/.gemini", "agy/a", "agy", "."} {
		t.Run(component, func(t *testing.T) {
			slots := t.TempDir()
			link := filepath.Join(slots, filepath.FromSlash(component))
			if component == "." {
				link = filepath.Join(t.TempDir(), "slots")
			}
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(root, link); err != nil {
				t.Skip(err)
			}
			g := &ProviderCredentialProtection{deny: &denySet{loaded: true}, managedSlotRoots: []string{slots}}
			if component == "." {
				g.managedSlotRoots = []string{link}
			}
			if err := checkNativeOpened(t, g, name); !errors.Is(err, errProviderCredentialPath) {
				t.Fatalf("symlink accepted: %v", err)
			}
		})
	}
	budget := 1
	g := &ProviderCredentialProtection{deny: &denySet{loaded: true}, managedSlotRoots: []string{root}, nativeBudget: &budget}
	if err := checkNativeOpened(t, g, name); !errors.Is(err, ErrProviderCredentialScanBudget) || !strings.Contains(err.Error(), root) {
		t.Fatalf("budget: %v", err)
	}
}

func TestProviderCredentialManagedSlotHierarchyEntries(t *testing.T) {
	for _, relative := range []string{".DS_Store", "agy/.DS_Store"} {
		for _, linked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/link=%v", relative, linked), func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				t.Setenv("WS_CACHE_HOME", t.TempDir())
				root, err := wscred.DefaultSlotsRoot("")
				if err != nil {
					t.Fatal(err)
				}
				stray := filepath.Join(root, filepath.FromSlash(relative))
				if err := os.MkdirAll(filepath.Dir(stray), 0700); err != nil {
					t.Fatal(err)
				}
				name := filepath.Join(t.TempDir(), "ordinary")
				if err := os.WriteFile(name, nil, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(name, name+".alias"); err != nil {
					t.Skip(err)
				}
				if linked {
					if err := os.Symlink(name, stray); err != nil {
						t.Skip(err)
					}
				} else if err := os.WriteFile(stray, nil, 0600); err != nil {
					t.Fatal(err)
				}
				err = checkNativeOpened(t, NewFileCredentialProtection(), name)
				if linked && !errors.Is(err, errProviderCredentialPath) {
					t.Fatalf("hierarchy link accepted: %v", err)
				}
				if !linked && err != nil {
					t.Fatalf("ordinary hierarchy file blocked workspace: %v", err)
				}
			})
		}
	}
}

func TestProviderCredentialManagedSlotFileSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, target+".alias"); err != nil {
		t.Skip(err)
	}
	secret := filepath.Join(root, "codex", "slot", "auth.json")
	if err := os.MkdirAll(filepath.Dir(secret), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, secret); err != nil {
		t.Skip(err)
	}
	guard := &ProviderCredentialProtection{deny: &denySet{loaded: true}, managedSlotRoots: []string{root}}
	if err := checkNativeOpened(t, guard, target); !errors.Is(err, errProviderCredentialPath) {
		t.Fatalf("credential file link identity accepted: %v", err)
	}
}

func TestProviderCredentialManagedSlotPrefixesCountOnce(t *testing.T) {
	root := t.TempDir()
	slot := filepath.Join(root, "agy", "slot")
	if err := os.MkdirAll(filepath.Join(slot, ".gemini", "antigravity-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	var identities []os.FileInfo
	// 3 hierarchy dirs; 2 root targets; .pi; .gemini; 2 Gemini
	// targets; antigravity-cli; OAuth token. Missing prefixes are cached too.
	budget := 11
	if err := scanManagedSlotCredentials(root, &identities, &budget, 0); err != nil {
		t.Fatal(err)
	}
	if budget != 0 {
		t.Fatalf("unexpected visited-path count: remaining=%d", budget)
	}
}

func TestProviderCredentialManagedCustomCacheHarnessSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root, err := wscred.DefaultSlotsRoot("")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "agy")); err != nil {
		t.Skip(err)
	}
	name := filepath.Join(t.TempDir(), "ordinary")
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(name, name+".alias"); err != nil {
		t.Skip(err)
	}
	if err := checkNativeOpened(t, NewFileCredentialProtection(), name); !errors.Is(err, errProviderCredentialPath) {
		t.Fatalf("custom-cache harness link accepted: %v", err)
	}
}
