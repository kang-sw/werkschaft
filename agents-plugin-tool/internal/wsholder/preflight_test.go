package wsholder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func legacyPreflightSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		desc := info.Mode().String() + " " + fmt.Sprint(info.Size())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			desc += " -> " + target
		case info.Mode().IsRegular():
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			desc += " " + hex.EncodeToString(sum[:])
		}
		out[filepath.ToSlash(rel)] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func legacyPreflightRequireError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want containing %q", contains)
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %v, want containing %q", err, contains)
	}
}

func legacyPreflightSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func TestPreflightLegacyHoldersCleanAndInert(t *testing.T) {
	// Missing holders namespace and empty state directory pass.
	state := t.TempDir()
	if err := PreflightLegacyHolders(context.Background(), state); err != nil {
		t.Fatalf("missing holders namespace: %v", err)
	}
	if err := PreflightLegacyHolders(nil, state); err != nil {
		t.Fatalf("nil context: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, DirName)); !os.IsNotExist(err) {
		t.Fatalf("preflight created holders directory: %v", err)
	}

	// Empty holders directory passes and is unchanged.
	holders := filepath.Join(state, DirName)
	if err := os.MkdirAll(holders, 0o700); err != nil {
		t.Fatal(err)
	}
	before := legacyPreflightSnapshot(t, state)
	if err := PreflightLegacyHolders(context.Background(), state); err != nil {
		t.Fatalf("empty holders: %v", err)
	}
	if after := legacyPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("empty holders changed:\nbefore %v\nafter  %v", before, after)
	}

	// Staged scripts under holders/bin are inert and ignored.
	if err := os.MkdirAll(filepath.Join(holders, scriptDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(holders, scriptDirName, "holder.py"), []byte("print('inert')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before = legacyPreflightSnapshot(t, state)
	if err := PreflightLegacyHolders(context.Background(), state); err != nil {
		t.Fatalf("staged scripts: %v", err)
	}
	if after := legacyPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("staged scripts changed:\nbefore %v\nafter  %v", before, after)
	}

	// Empty arguments and cancellation refuse without touching state.
	if err := PreflightLegacyHolders(context.Background(), ""); err == nil {
		t.Fatal("empty stateDir accepted")
	}
	if err := PreflightLegacyHoldersDir(context.Background(), ""); err == nil {
		t.Fatal("empty holdersDir accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := PreflightLegacyHolders(canceled, state); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preflight = %v", err)
	}
	if after := legacyPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
		t.Fatalf("canceled preflight changed tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestPreflightLegacyHoldersRefusals(t *testing.T) {
	t.Run("descriptor", func(t *testing.T) {
		state := t.TempDir()
		holders := filepath.Join(state, DirName)
		if err := os.MkdirAll(holders, 0o700); err != nil {
			t.Fatal(err)
		}
		desc := filepath.Join(holders, "holder-1.json")
		if err := os.WriteFile(desc, []byte(`{"id":"holder-1"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		before := legacyPreflightSnapshot(t, state)
		err := PreflightLegacyHolders(context.Background(), state)
		legacyPreflightRequireError(t, err, "descriptor remains")
		if after := legacyPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
			t.Fatalf("descriptor refusal changed tree (cleanup/reclaim?):\nbefore %v\nafter  %v", before, after)
		}
		if raw, err := os.ReadFile(desc); err != nil || string(raw) != `{"id":"holder-1"}` {
			t.Fatalf("descriptor removed or changed: %q %v", raw, err)
		}
	})
	t.Run("holder-directory", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, DirName, "holder-2")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := legacyPreflightSnapshot(t, state)
		err := PreflightLegacyHolders(context.Background(), state)
		legacyPreflightRequireError(t, err, "holder directory remains")
		if after := legacyPreflightSnapshot(t, state); !reflect.DeepEqual(before, after) {
			t.Fatalf("directory refusal changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("holders-not-directory", func(t *testing.T) {
		state := t.TempDir()
		if err := os.WriteFile(filepath.Join(state, DirName), []byte("not a dir"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := PreflightLegacyHolders(context.Background(), state)
		legacyPreflightRequireError(t, err, "not a directory")
	})
	t.Run("holders-symlink", func(t *testing.T) {
		state := t.TempDir()
		target := t.TempDir()
		legacyPreflightSymlink(t, target, filepath.Join(state, DirName))
		err := PreflightLegacyHolders(context.Background(), state)
		legacyPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("entry-symlink", func(t *testing.T) {
		state := t.TempDir()
		holders := filepath.Join(state, DirName)
		if err := os.MkdirAll(holders, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "target")
		if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		legacyPreflightSymlink(t, target, filepath.Join(holders, "holder-link.json"))
		err := PreflightLegacyHolders(context.Background(), state)
		legacyPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("context-canceled-before-entry", func(t *testing.T) {
		state := t.TempDir()
		holders := filepath.Join(state, DirName)
		if err := os.MkdirAll(holders, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(holders, "holder.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := PreflightLegacyHolders(ctx, state); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled = %v", err)
		}
	})
}
