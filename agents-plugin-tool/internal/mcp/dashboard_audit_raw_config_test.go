package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestAuditRawConfigSetCheck(t *testing.T) {
	t.Parallel()

	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	global := wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}
	if !wsconfig.GlobalOnly(wsauditstore.KeyRawCapMiB) {
		t.Fatal("RAW key is not global-only")
	}
	if err := r.Set(wsauditstore.KeyRawCapMiB, "512", global); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(wsauditstore.KeyRawCapMiB, "10241", global); err == nil || !strings.Contains(err.Error(), wsauditstore.KeyRawCapMiB) {
		t.Fatalf("inconsistent RAW accepted: %v", err)
	}
	got, err := r.Get("", wsauditstore.KeyRawCapMiB)
	if err != nil || got.Value != "512" {
		t.Fatalf("failed write changed RAW: %+v %v", got, err)
	}
}
