package wsholdergo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverPathClassification(t *testing.T) {
	writeFile := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, kind string
		setup      func(*testing.T) string
		wantErr    bool
	}{
		{
			name: "missing_holders_go",
			setup: func(t *testing.T) string {
				return t.TempDir()
			},
		},
		{
			name: "missing_pty_suffix",
			kind: "pty",
			setup: func(t *testing.T) string {
				root := t.TempDir()
				if err := os.Mkdir(filepath.Join(root, "holders-go"), 0700); err != nil {
					t.Fatal(err)
				}
				return root
			},
		},
		{
			name: "missing_pty_without_holders_go",
			kind: "pty",
			setup: func(t *testing.T) string {
				return t.TempDir()
			},
		},
		{
			name: "missing_cache_root",
			setup: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "absent", "cache")
			},
		},
		{
			name: "leaf_file_core",
			setup: func(t *testing.T) string {
				root := t.TempDir()
				writeFile(t, filepath.Join(root, "holders-go"))
				return root
			},
			wantErr: true,
		},
		{
			name: "leaf_file_pty",
			kind: "pty",
			setup: func(t *testing.T) string {
				root := t.TempDir()
				writeFile(t, filepath.Join(root, "holders-go", "pty"))
				return root
			},
			wantErr: true,
		},
		{
			name: "intermediate_file_core",
			setup: func(t *testing.T) string {
				root := filepath.Join(t.TempDir(), "cache")
				writeFile(t, root)
				return root
			},
			wantErr: true,
		},
		{
			name: "intermediate_file_pty",
			kind: "pty",
			setup: func(t *testing.T) string {
				root := filepath.Join(t.TempDir(), "cache")
				writeFile(t, root)
				return root
			},
			wantErr: true,
		},
		{
			name: "intermediate_holders_go_file_pty",
			kind: "pty",
			setup: func(t *testing.T) string {
				root := t.TempDir()
				writeFile(t, filepath.Join(root, "holders-go"))
				return root
			},
			wantErr: true,
		},
		{
			name: "ancestor_file_above_cache_root",
			setup: func(t *testing.T) string {
				blocked := filepath.Join(t.TempDir(), "blocked")
				writeFile(t, blocked)
				return filepath.Join(blocked, "cache")
			},
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.setup(t)
			var ops []FileOperation
			entries, err := Discover(testContext(t), DiscoveryOptions{
				Kind: tc.kind, CacheDir: root,
				Observe: func(op FileOperation) { ops = append(ops, op) },
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Discover(kind=%q, root=%q) = %+v, nil; want non-nil error", tc.kind, root, entries)
				}
				if len(entries) != 0 {
					t.Fatalf("Discover(kind=%q, root=%q) entries = %+v on error", tc.kind, root, entries)
				}
			} else {
				if err != nil {
					t.Fatalf("Discover(kind=%q, root=%q) error = %v; want empty result", tc.kind, root, err)
				}
				if len(entries) != 0 {
					t.Fatalf("Discover(kind=%q, root=%q) entries = %+v; want empty", tc.kind, root, entries)
				}
			}
			if len(ops) != 1 || ops[0] != (FileOperation{"state", "read_dir"}) {
				t.Fatalf("Discover(kind=%q, root=%q) observer ops = %+v; want one state/read_dir", tc.kind, root, ops)
			}
		})
	}
}

func TestMissingDiscoveryDirSyntheticWindowsErrNotExist(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		filepath.Join(root, "absent", "holders-go"),
		filepath.Join(root, "absent", "holders-go", "pty"),
	} {
		if err := missingDiscoveryDir(dir, os.ErrNotExist); err != nil {
			t.Fatalf("missing dir %q error = %v; want nil", dir, err)
		}
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		filepath.Join(file, "holders-go"),
		filepath.Join(file, "holders-go", "pty"),
	} {
		if err := missingDiscoveryDir(dir, os.ErrNotExist); err == nil {
			t.Fatalf("file ancestor dir %q accepted as missing", dir)
		}
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "holders-go"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := missingDiscoveryDir(filepath.Join(other, "holders-go", "pty"), os.ErrNotExist); err == nil {
		t.Fatal("file holders-go ancestor accepted as missing")
	}
}
