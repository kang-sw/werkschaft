package wslockremote

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSyncExplicitEnvironmentDoesNotUseHostFallback(t *testing.T) {
	fallback := func(string) string { t.Fatal("explicit environment consulted host"); return "" }
	if got := envLookup([]string{}, fallback, "SystemRoot"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := envLookup([]string{"SystemRoot="}, fallback, "SystemRoot"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := envLookup([]string{"SystemRoot=caller"}, fallback, "SystemRoot"); got != "caller" {
		t.Fatalf("got %q", got)
	}
}

func TestSyncClientRelativePathContexts(t *testing.T) {
	original := []string{"PATH=bin"}
	for i := 0; i < 2; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0700); err != nil {
				t.Fatal(err)
			}
			name := "fixture-client"
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			client := filepath.Join(bin, name)
			if err := os.WriteFile(client, []byte("fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			r := sftpClientResolver{goos: runtime.GOOS}
			got, _, err := r.resolve(original, name, "custom-ssh", dir)
			if err != nil || got != client {
				t.Fatalf("client=%q want=%q err=%v", got, client, err)
			}
			got, _, err = r.resolve(original, filepath.Join("bin", name), "custom-ssh", dir)
			if err != nil || got != client {
				t.Fatalf("relative client=%q want=%q err=%v", got, client, err)
			}
			if original[0] != "PATH=bin" {
				t.Fatal("caller environment mutated")
			}
		})
	}
}
