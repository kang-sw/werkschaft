package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"testing"
)

func TestFSBuiltinConfigDefault(t *testing.T) {
	if got := builtinConfigDefaults()[wsconfig.ItemFSNativeToolRemoval]; got != "on" {
		t.Fatalf("FS native tool removal builtin = %q, want on", got)
	}
}
