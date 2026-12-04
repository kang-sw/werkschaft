package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExtensionSourceCacheRetention(t *testing.T) {
	for _, eviction := range []string{"replace", "expire", "close"} {
		t.Run(eviction, func(t *testing.T) {
			dir := t.TempDir()
			b := &extensionSourceBundle{cloneDir: dir, cleanupDir: dir, origin: extensionSourceOrigin{Source: "source"}}
			var c extensionSourceCache
			defer c.close()
			c.put(b, time.Now())
			first, ok := c.peek("source", time.Now())
			if !ok {
				t.Fatal("cache miss")
			}
			second, ok := c.peek("source", time.Now())
			if !ok {
				t.Fatal("cache miss")
			}
			switch eviction {
			case "replace":
				c.put(&extensionSourceBundle{}, time.Now())
			case "expire":
				c.expire(b)
			case "close":
				c.close()
			}
			assertExtensionClone(t, dir, true)
			first.Release()
			assertExtensionClone(t, dir, true)
			second.Release()
			assertExtensionClone(t, dir, false)
			b.Close() // retirement is idempotent
		})
	}
}

func assertExtensionClone(t *testing.T, dir string, exists bool) {
	t.Helper()
	_, err := os.Stat(dir)
	if exists && err != nil {
		t.Fatalf("active clone removed: %v", err)
	}
	if !exists && !os.IsNotExist(err) {
		t.Fatalf("retired clone still present: %v", err)
	}
}

func TestExtensionInstallRetainsSourceDuringEviction(t *testing.T) {
	for _, eviction := range []string{"replace", "expire"} {
		t.Run(eviction, func(t *testing.T) {
			opts, _ := extensionTestOpts(t)
			dir := t.TempDir()
			extDir := filepath.Join(dir, "tree-ext")
			if err := os.MkdirAll(extDir, 0o700); err != nil {
				t.Fatal(err)
			}
			manifest := []byte(`{"id":"tree-ext","name":"Tree Extension","version":"1.0.0","protocol":"ws-ext/v1","runtime":"exec","command":["adapter"],"run_mode":"background"}`)
			if err := os.WriteFile(filepath.Join(extDir, extensionManifestName), manifest, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(extDir, "adapter"), []byte("adapter fixture"), 0o700); err != nil {
				t.Fatal(err)
			}
			b := &extensionSourceBundle{cloneDir: dir, cleanupDir: dir, origin: extensionSourceOrigin{Source: "source"}}
			var c extensionSourceCache
			defer c.close()
			c.put(b, time.Now())
			held, ok := c.peek("source", time.Now())
			if !ok {
				t.Fatal("cache miss")
			}
			entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			// External fetch is a deterministic boundary inside Install before completion.
			plan := ExtensionInstallPlan{sourceBundle: held, CloneDir: held.cloneDir,
				Inflate: newCompanionInflate(), Origin: held.origin,
				Market: ExtensionMarketplace{Extensions: []ExtensionMarketplaceEntry{{ID: "test-ext", URL: "https://example.com/ext.zip"}, {ID: "tree-ext", Path: "tree-ext"}}},
				External: func(_ ExtensionMarketplaceEntry, _ *companionInflate) (*companionArchive, error) {
					close(entered)
					<-resume
					if _, err := os.Stat(dir); err != nil {
						t.Errorf("active install clone: %v", err)
					}
					return nil, errors.New("fixture fetch failure")
				},
			}
			go func() {
				defer close(done)
				result, err := (&ExtensionStore{}).Install(opts, plan, ExtensionInstallOptions{TrustConsent: true})
				if err != nil {
					t.Errorf("install: %v", err)
				}
				if len(result.Installed) != 1 || result.Installed[0].ID != "tree-ext" {
					t.Errorf("clone install after eviction: %+v", result)
				}
			}()
			var release sync.Once
			cleanup := func() { release.Do(func() { close(resume) }); wstestutil.WaitSignal(t, "install completed", done) }
			defer cleanup()
			wstestutil.WaitSignal(t, "install entered external fetch", entered)
			if eviction == "replace" {
				c.put(&extensionSourceBundle{}, time.Now())
			} else {
				c.expire(b)
			}
			assertExtensionClone(t, dir, true)
			cleanup()
			assertExtensionClone(t, dir, false)
		})
	}
}
