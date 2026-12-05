package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsweather"
	"strconv"
)

func dashboardWeatherConfig(catalog *wsconfigservice.Catalog, opts wsconfig.Options) (wsweather.Config, error) {
	cfg := wsdashboard.DefaultWeatherConfig()
	overrides, err := wsconfig.GlobalOverrides(opts)
	if err != nil {
		return cfg, err
	}
	resolved := func(key string) string {
		entry := catalog.Entry(key, nil, wsconfig.ScopeGlobal, wsconfigservice.Layers{})
		if raw, ok := overrides[key]; ok {
			m, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: key, Action: "set", Value: raw})
			if err == nil {
				return m.Scalar
			}
		}
		switch v := entry.Default.(type) {
		case string:
			return v
		case bool:
			return strconv.FormatBool(v)
		}
		return ""
	}
	cfg.Enabled = resolved(wsdashboard.ConfigKeyWeatherEnabled) == "true"
	cfg.LocationMode = resolved(wsdashboard.ConfigKeyWeatherLocationMode)
	cfg.City = resolved(wsdashboard.ConfigKeyWeatherCity)
	cfg.Coords = resolved(wsdashboard.ConfigKeyWeatherCoords)
	cfg.Provider = resolved(wsdashboard.ConfigKeyWeatherProvider)
	return cfg.Normalized(), nil
}
