package wsconfig

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestTransferRevisionAtomicAndRaw(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	for _, scope := range []Scope{ScopeGlobal, ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			path, _ := storedScopePath(opts, scope)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			raw := []byte("{\n\"schema_version\":1,\"future\":{\"secret\":\"keep\"},\"overrides\":{\"workflow.lang\":\"en\"}}\n")
			if err := os.WriteFile(path, raw, 0644); err != nil {
				t.Fatal(err)
			}
			cfg, revision, err := ReadStoredConfig(opts, scope)
			if err != nil || cfg.Overrides["workflow.lang"] != "en" {
				t.Fatalf("raw read: %+v %v", cfg, err)
			}
			sentinel := errors.New("late validation")
			_, err = UpdateStoredConfigIf(opts, scope, revision, func(cfg *Config) error {
				SetStoredOverride(cfg, "workflow.lang", "ko")
				return sentinel
			})
			if !errors.Is(err, sentinel) {
				t.Fatal(err)
			}
			unchanged, _ := os.ReadFile(path)
			if !bytes.Equal(unchanged, raw) {
				t.Fatal("late failure changed bytes")
			}
			next, err := UpdateStoredConfigIf(opts, scope, revision, func(*Config) error { return nil })
			if err != nil || next != revision {
				t.Fatalf("no-op: %v", err)
			}
			unchanged, _ = os.ReadFile(path)
			if !bytes.Equal(unchanged, raw) {
				t.Fatal("no-op rewrote")
			}
			next, err = UpdateStoredConfigIf(opts, scope, revision, func(cfg *Config) error { SetStoredOverride(cfg, "workflow.lang", "ko"); return nil })
			if err != nil || next == revision {
				t.Fatalf("save: %s %v", next, err)
			}
			saved, _ := os.ReadFile(path)
			if !bytes.Contains(saved, []byte(`"future"`)) || !bytes.Contains(saved, []byte(`"keep"`)) {
				t.Fatal("lost unknown fields")
			}
			_, err = UpdateStoredConfigIf(opts, scope, revision, func(*Config) error { t.Error("stale callback called"); return nil })
			if !errors.Is(err, ErrConfigStale) {
				t.Fatal(err)
			}
			// Reopening uses the same legacy reader; no migration or new schema.
			reopened, err := loadConfigFile(path, string(scope))
			if err != nil || reopened.SchemaVersion != schemaVersion || reopened.Overrides["workflow.lang"] != "ko" {
				t.Fatalf("reopen: %+v %v", reopened, err)
			}
		})
	}
}

func TestTransferScalarRace(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	resolver := NewResolver(opts, nil, nil, nil)
	if err := resolver.Set("workflow.lang", "en", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	_, revision, _ := ReadStoredConfig(opts, ScopeGlobal)
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	results := make(chan error, 2)
	go func() {
		defer wg.Done()
		<-start
		_, err := UpdateStoredConfigIf(opts, ScopeGlobal, revision, func(cfg *Config) error { SetStoredOverride(cfg, "workflow.lang", "ko"); return nil })
		results <- err
	}()
	go func() {
		defer wg.Done()
		<-start
		writer := NewResolver(opts, nil, nil, nil)
		results <- writer.Set("workflow.profile", "direct", SetOptions{ExplicitScope: ScopeGlobal})
	}()
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil && !errors.Is(err, ErrConfigStale) {
			t.Fatal(err)
		}
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil || cfg.Overrides["workflow.profile"] != "direct" {
		t.Fatalf("unrelated scalar lost: %+v %v", cfg, err)
	}
}

func TestTransferUnknownBytesInvalidateRevision(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir()}
	path, _ := GlobalPath(opts)
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	_ = os.WriteFile(path, []byte(`{"schema_version":1,"future":1}`), 0644)
	_, revision, _ := ReadStoredConfig(opts, ScopeGlobal)
	_ = os.WriteFile(path, []byte(`{"schema_version":1,"future":2}`), 0644)
	_, err := UpdateStoredConfigIf(opts, ScopeGlobal, revision, func(*Config) error { t.Fatal("stale unknown accepted"); return nil })
	if !errors.Is(err, ErrConfigStale) {
		t.Fatal(err)
	}
}

func TestTransferPublicationFailureKeepsBytes(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir()}
	_, rev, _ := ReadStoredConfig(opts, ScopeGlobal)
	_, err := UpdateStoredConfigIf(opts, ScopeGlobal, rev, func(cfg *Config) error { SetStoredOverride(cfg, "workflow.lang", "en"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	path, _ := GlobalPath(opts)
	before, _ := os.ReadFile(path)
	_, rev, _ = ReadStoredConfig(opts, ScopeGlobal)
	failure := errors.New("publication refused")
	_, err = updateStoredConfigIf(opts, ScopeGlobal, rev, func(cfg *Config) error { SetStoredOverride(cfg, "workflow.lang", "ko"); return nil }, func() error { return failure })
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("publication failure changed target")
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp"))
	if len(files) != 0 {
		t.Fatalf("temporary files leaked: %v", files)
	}
}

func TestTransferEmptyStoredFile(t *testing.T) {
	projectRoot := t.TempDir()
	opts := Options{ProjectRoot: projectRoot, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	for _, scope := range []Scope{ScopeGlobal, ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			path, _ := storedScopePath(opts, scope)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0644); err != nil {
				t.Fatal(err)
			}
			_, revision, err := ReadStoredConfig(opts, scope)
			if err != nil {
				t.Fatal(err)
			}
			next, err := UpdateStoredConfigIf(opts, scope, revision, func(cfg *Config) error {
				SetStoredOverride(cfg, "workflow.lang", "ko")
				return nil
			})
			if err != nil || next == revision {
				t.Fatalf("empty file apply: %s %v", next, err)
			}
			cfg, got, err := ReadStoredConfig(opts, scope)
			if err != nil || got != next || cfg.Overrides["workflow.lang"] != "ko" {
				t.Fatalf("empty file reopen: %+v %s %v", cfg, got, err)
			}
		})
	}
}
