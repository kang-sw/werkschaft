//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wsweather"
)

type weatherBrowserProvider struct{ fetches, searches atomic.Int64 }

func (*weatherBrowserProvider) Name() string { return wsweather.DefaultProviderName }
func (p *weatherBrowserProvider) Fetch(context.Context, wsweather.Location) (wsweather.ProviderSnapshot, error) {
	p.fetches.Add(1)
	return wsweather.ProviderSnapshot{WMOCode: 63, CloudCover: 85, Precipitation: 4, Sunrise: "2026-12-05T04:15:00+09:00", Sunset: "2026-12-05T21:15:00+09:00"}, nil
}
func (p *weatherBrowserProvider) SearchCities(context.Context, string, int) ([]wsweather.CityCandidate, error) {
	p.searches.Add(1)
	return []wsweather.CityCandidate{{Label: "Mock Seoul", Lat: 37.5665, Lon: 126.978, Timezone: "Asia/Seoul"}}, nil
}

func TestWeatherBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium subprocess acceptance")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	backend := settingsTestBackend(t)
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: wsconfig.ItemWorkflowMode, Type: "enum", Enum: []string{"wsflow", "vanilla"}, Default: "wsflow"},
		{Key: ConfigKeyWeatherEnabled, Type: "boolean", Default: "false", GlobalOnly: true, Decode: func(v string) (any, error) { return v == "true", nil }},
		{Key: ConfigKeyWeatherLocationMode, Type: "string", Default: "auto_tz", GlobalOnly: true},
		{Key: ConfigKeyWeatherCity, Type: "string", Default: "", GlobalOnly: true},
		{Key: ConfigKeyWeatherCoords, Type: "string", Default: "", GlobalOnly: true},
		{Key: ConfigKeyWeatherProvider, Type: "string", Default: "open-meteo", GlobalOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	backend.Catalog = catalog
	// Home's project snapshot includes the active rail session, and
	// /api/config/* refuses a session context it cannot read (configLayers),
	// so the fixture's live sessions need a session layer.
	backend.Session = func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		return wsconfigservice.SessionLayer{}, nil, "", true
	}
	backend.LoadWeather = func() (wsweather.Config, error) {
		v, e := wsconfig.GlobalOverrides(backend.Options)
		return wsweather.Config{Enabled: v[ConfigKeyWeatherEnabled] == "true", LocationMode: v[ConfigKeyWeatherLocationMode], City: v[ConfigKeyWeatherCity], Coords: v[ConfigKeyWeatherCoords]}, e
	}
	p := &weatherBrowserProvider{}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Config = backend
		// Home probes harness availability even when this acceptance only
		// exercises its optional weather card; this fixture has no harnesses.
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/support/choices" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"harnesses":[]}`))
		})
		o.WeatherOptions = &wsweather.ServiceOptions{Provider: p, Geocoder: p, DetectHostTZ: func() string { return "Asia/Seoul" }}
	})
	counts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]int64{"fetches": p.fetches.Load(), "searches": p.searches.Load()})
	}))
	defer counts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/weather.browser.cjs", f.base, counts.URL, "/s/"+gallerySceneryAssetName()).CombinedOutput()
	t.Log(string(out))
	t.Logf("mock provider fetches=%d geocoder searches=%d", p.fetches.Load(), p.searches.Load())
	if err != nil {
		t.Fatalf("weather Chromium acceptance: %v", err)
	}
}
