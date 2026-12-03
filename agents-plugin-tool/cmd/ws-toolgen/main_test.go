package main

import (
	"os"
	"path/filepath"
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
