package mcp

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"strings"
	"testing"
)

func TestWeatherGlobalOnlyValidationAndTransfer(t *testing.T) {
	t.Parallel()

	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	for _, key := range []string{wsdashboard.ConfigKeyWeatherEnabled, wsdashboard.ConfigKeyWeatherLocationMode, wsdashboard.ConfigKeyWeatherCity, wsdashboard.ConfigKeyWeatherCoords, wsdashboard.ConfigKeyWeatherProvider} {
		for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
			if _, err := catalog.Validate(scope, wsconfigservice.Operation{Key: key, Action: "set", Value: "x"}); !errors.Is(err, wsconfigservice.ErrScope) {
				t.Fatalf("%s %s: %v", key, scope, err)
			}
			if err := resolver.Set(key, "x", wsconfig.SetOptions{ExplicitScope: scope}); err == nil {
				t.Fatalf("resolver accepted %s %s", key, scope)
			}
		}
		if err := resolver.Set(key, "private-city", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := catalog.ExportTransfer(opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "weather_") || strings.Contains(string(raw), "private-city") {
		t.Fatalf("weather exported: %s", raw)
	}
	for _, value := range []string{"", "37.5,127.0", "0.0,0.0", "-90.0,180.0", "37.5665,126.9780", "91.0,0.0", "0.0,-180.1", "NaN,0.0"} {
		_, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: wsdashboard.ConfigKeyWeatherCoords, Action: "set", Value: value})
		want := value == "" || value == "37.5,127.0" || value == "0.0,0.0" || value == "-90.0,180.0"
		if (err == nil) != want {
			t.Fatalf("coords %q: %v", value, err)
		}
	}
	cfg, err := dashboardWeatherConfig(catalog, opts)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || cfg.Coords != "" || cfg.LocationMode != "auto_tz" || cfg.Provider != "open-meteo" {
		t.Fatalf("invalid stored fallback: %+v", cfg)
	}
}
