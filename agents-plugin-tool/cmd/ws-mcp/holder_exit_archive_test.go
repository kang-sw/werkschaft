package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

func TestHolderExitMissingSessionCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	err := persistHolderExit(dir, nil)(wsholder.Descriptor{Session: json.RawMessage(`{"kind":"lead","reply_id":"cold"}`)}, wsholder.Exit{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wsdashboard.SessionDir(dir, "cold")); !os.IsNotExist(err) {
		t.Fatal("missing session directory created", err)
	}
}
