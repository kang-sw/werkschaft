package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateAndCheck(t *testing.T) {
	dir := t.TempDir()
	declaration := `declare namespace ws {
/** Read the state.
 * @tier 1
 * @brief Read state.
 */
function state(): string;
}`
	if err := os.WriteFile(filepath.Join(dir, "state.d.ts"), []byte(declaration), 0644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "generated.go")
	if err := run(dir, out, true); err == nil {
		t.Fatal("check accepted missing output")
	}
	if err := run(dir, out, false); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(dir, out, true); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("check rewrote output")
	}
	stale := []byte("stale\n")
	if err := os.WriteFile(out, stale, 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(dir, out, true); err == nil {
		t.Fatal("check accepted stale output")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(stale) {
		t.Fatal("check modified stale output")
	}
}

func TestCheckRejectsEditedBoundGoFieldWithoutWriting(t *testing.T) {
	root := t.TempDir()
	declarations := filepath.Join(root, "internal", "mcp", "toolsot")
	results := filepath.Join(root, "internal", "result")
	for _, dir := range []string{declarations, results} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(root, "go.mod"):       "module fixture.local/toolgen\ngo 1.23\n",
		filepath.Join(results, "result.go"): "package result\ntype Result struct { Before string `json:\"before\"` }\n",
		filepath.Join(declarations, "result.d.ts"): `namespace ws {
/** Read state.
 * @tier 1
 * @brief Read state.
 * @returnsGo result.Result
 */
function state(): Record<string, unknown>;
}`,
	}
	for name, source := range files {
		if err := os.WriteFile(name, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(root, "generated.go")
	if err := run(declarations, out, false); err != nil {
		t.Fatal(err)
	}
	if err := run(declarations, out, true); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(before, []byte("before: string;")) {
		t.Fatal("bound field not documented")
	}
	if err := os.WriteFile(filepath.Join(results, "result.go"), []byte("package result\ntype Result struct { After bool `json:\"after\"` }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(declarations, out, true); err == nil || !strings.Contains(err.Error(), "is stale") {
		t.Fatalf("check accepted field edit: %v", err)
	}
	stillStale, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(before, stillStale) {
		t.Fatal("check rewrote stale output", err)
	}
	if err := run(declarations, out, false); err != nil {
		t.Fatal(err)
	}
	if err := run(declarations, out, true); err != nil {
		t.Fatal("regeneration did not restore freshness", err)
	}
}
