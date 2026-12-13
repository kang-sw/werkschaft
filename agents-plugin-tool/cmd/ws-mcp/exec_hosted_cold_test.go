package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
)

// An unopenable cold path must cost only cold history, never hosted exec.
func TestHostedExecColdOpenFailureKeepsHosted(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, hostedExecOutputName)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	// Nonempty directory cannot be opened as a SQLite database.
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	holders := wsholdertest.New(wsholder.Options{Dir: filepath.Join(state, wsholder.DirName)})
	t.Cleanup(holders.Close)
	var log lockedBuffer
	link := &hostedExecLink{}
	h := openHostedExecWithHolders(state, holders, nil, link, &log, nil)
	if h == nil {
		t.Fatalf("hosted unavailable: %s", log.String())
	}
	t.Cleanup(func() { _ = h.Close() })
	if link.unavailable.Load() || !strings.Contains(log.String(), "cold exec output unavailable") {
		t.Fatalf("failure fallback: %s", log.String())
	}
	if _, err := os.Stat(filepath.Join(path, "keep")); err != nil {
		t.Fatal("cold open failure destroyed path")
	}
}
