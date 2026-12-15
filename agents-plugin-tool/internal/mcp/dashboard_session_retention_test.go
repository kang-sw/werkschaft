package mcp

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestSessionRetentionSetting(t *testing.T) {
	t.Parallel()

	for _, pkg := range dashboardPackages {
		declared := loadDeclaredConfig(pkg.own + ";" + pkg.dashboard)
		key, ok := declared.lookup("dashboard.session_retention_days")
		if !ok || key.Type != "integer" || key.DefaultValue != int64(180) || key.DefaultScope != wsconfig.ScopeGlobal {
			t.Fatalf("setting = %+v, declared %v", key, ok)
		}
		if _, err := key.parse("0"); err == nil {
			t.Fatal("accepted zero retention")
		}
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	if got := dashboardSessionRetention(opts); got != wsdashboard.RegistryRetention {
		t.Fatalf("default %s", got)
	}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		raw  string
		want time.Duration
	}{{"45", 45 * 24 * time.Hour}, {"1", 24 * time.Hour}, {"0", wsdashboard.RegistryRetention}, {"9223372036854775807", wsdashboard.RegistryRetention}} {
		if err := writeGlobalOverrides(path, map[string]string{"dashboard.session_retention_days": tt.raw}); err != nil {
			t.Fatal(err)
		}
		if got := dashboardSessionRetention(opts); got != tt.want {
			t.Errorf("override %s: %s, want %s", tt.raw, got, tt.want)
		}
	}
}
