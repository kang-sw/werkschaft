package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsweather"
)

type weatherRouteProvider struct {
	calls    int
	fail     bool
	location wsweather.Location
}

func (p *weatherRouteProvider) Name() string { return wsweather.DefaultProviderName }
func (p *weatherRouteProvider) Fetch(_ context.Context, l wsweather.Location) (wsweather.ProviderSnapshot, error) {
	p.calls++
	p.location = l
	if p.fail {
		return wsweather.ProviderSnapshot{}, errors.New("offline")
	}
	return wsweather.ProviderSnapshot{WMOCode: 3, CloudCover: 75}, nil
}
func (p *weatherRouteProvider) SearchCities(context.Context, string, int) ([]wsweather.CityCandidate, error) {
	p.calls++
	return nil, nil
}
func weatherRouteFixture(t *testing.T, enabled bool) (*Daemon, *weatherRouteProvider, *time.Time, *wsweather.Config) {
	t.Helper()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	p := &weatherRouteProvider{}
	cfg := wsweather.Config{Enabled: enabled, LocationMode: wsweather.LocationModeAutoTZ, Provider: wsweather.DefaultProviderName}
	d := authFixture(t)
	d.log = io.Discard
	d.weather = wsweather.NewService(wsweather.ServiceOptions{Provider: p, Geocoder: p, Now: func() time.Time { return now }, DetectHostTZ: func() string { return "" }})
	d.config = settingsTestBackend(t)
	d.config.LoadWeather = func() (wsweather.Config, error) { return cfg, nil }
	if err := d.refreshWeather(); err != nil {
		t.Fatal(err)
	}
	return d, p, &now, &cfg
}
func weatherRouteCall(t *testing.T, d *Daemon, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return settingsRequest(t, d, method, path, body, "http://127.0.0.1:43210")
}
func weatherRouteState(t *testing.T, rec *httptest.ResponseRecorder) wsweather.WeatherState {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("response %d: %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}
	var state wsweather.WeatherState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	return state
}
func TestWeatherRoutesOffAndGuards(t *testing.T) {
	d, p, _, _ := weatherRouteFixture(t, false)
	for _, route := range []struct{ method, path string }{{"GET", "/api/weather/state?tz=Asia/Seoul"}, {"POST", "/api/weather/refresh?tz=Asia/Seoul"}, {"GET", "/api/weather/cities?q=Seoul"}} {
		rec := weatherRouteCall(t, d, route.method, route.path, "")
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %s", route.path, rec.Code, rec.Body)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["enabled"] != false {
			t.Fatalf("enabled: %v", payload)
		}
		if route.path == "/api/weather/cities?q=Seoul" && payload["cities"] == nil {
			t.Fatal("nil cities")
		}
		req := authRequest(route.method, route.path, "")
		if got := authServe(d, req); got.Code == 200 {
			t.Fatal("unauthenticated request accepted")
		}
		req = authRequest(route.method, route.path, "")
		req.Host = "192.0.2.1:43210"
		req.RemoteAddr = "192.0.2.2:12345"
		if got := authServe(d, req); got.Code == 200 {
			t.Fatal("nonlocal request accepted")
		}
	}
	if p.calls != 0 {
		t.Fatalf("OFF made %d outbound calls", p.calls)
	}
	rec := settingsRequest(t, d, "POST", "/api/weather/refresh", "", "http://evil.example")
	if rec.Code != 403 {
		t.Fatalf("foreign origin: %d", rec.Code)
	}
}
func TestWeatherRoutesTimezoneCacheCooldownAndBackoff(t *testing.T) {
	d, p, now, _ := weatherRouteFixture(t, true)
	state := weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state?tz=invalid", ""))
	if !state.LocationUnset || p.calls != 0 {
		t.Fatalf("invalid hint: %+v calls=%d", state, p.calls)
	}
	for _, request := range []struct{ path, body string }{
		{"/api/weather/refresh?tz=invalid", ""},
		{"/api/weather/refresh", `{"tz":"invalid"}`},
	} {
		state = weatherRouteState(t, weatherRouteCall(t, d, "POST", request.path, request.body))
		if !state.LocationUnset || p.calls != 0 {
			t.Fatalf("invalid refresh hint: %+v calls=%d", state, p.calls)
		}
	}

	state = weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state?tz=Asia/Seoul", ""))
	if p.calls != 1 || p.location.Timezone != "Asia/Seoul" {
		t.Fatalf("hint ignored: %+v calls=%d", p.location, p.calls)
	}
	*now = now.Add(119 * time.Minute)
	weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state?tz=Asia/Seoul", ""))
	if p.calls != 1 {
		t.Fatal("cache missed before 2h")
	}
	*now = now.Add(time.Minute)
	weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state?tz=Asia/Seoul", ""))
	if p.calls != 2 {
		t.Fatal("cache failed to expire")
	}
	weatherRouteState(t, weatherRouteCall(t, d, "POST", "/api/weather/refresh", `{"tz":"Asia/Seoul"}`))
	if p.calls != 3 {
		t.Fatal("manual refresh did not fetch")
	}
	state = weatherRouteState(t, weatherRouteCall(t, d, "POST", "/api/weather/refresh?tz=Asia/Seoul", ""))
	if p.calls != 3 || state.CooldownRemainingSec != 900 {
		t.Fatalf("cooldown: %+v calls=%d", state, p.calls)
	}
	*now = now.Add(15 * time.Minute)
	weatherRouteState(t, weatherRouteCall(t, d, "POST", "/api/weather/refresh?tz=Asia/Seoul", ""))
	if p.calls != 4 {
		t.Fatal("cooldown failed to expire")
	}
	// A new location clears cached data and cooldown; provider failure falls back locally.
	cfg := wsweather.Config{Enabled: true, LocationMode: "manual", City: "Tokyo", Coords: "35.7,139.7"}
	d.config.LoadWeather = func() (wsweather.Config, error) { return cfg, nil }
	if err := d.refreshWeather(); err != nil {
		t.Fatal(err)
	}
	p.fail = true
	state = weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state", ""))
	if !state.Fallback || state.Source != wsweather.SourceFallbackClock {
		t.Fatalf("fallback: %+v", state)
	}
	calls := p.calls
	for i := 0; i < 10; i++ {
		weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state", ""))
	}
	if p.calls != calls {
		t.Fatal("backoff allowed repeated calls")
	}
	*now = now.Add(31 * time.Minute)
	weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state", ""))
	if p.calls != calls+1 {
		t.Fatal("backoff never recovered")
	}
}
func TestWeatherConfigMutationAndNotification(t *testing.T) {
	d, p, _, cfg := weatherRouteFixture(t, true)
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: ConfigKeyWeatherCoords, Type: "string", Default: "", GlobalOnly: true, Normalize: func(v string) (string, error) {
			if err := wsweather.ValidateConfigCoords(v); err != nil {
				return "", wsconfigservice.InvalidValue{Reason: err}
			}
			return v, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d.config.Catalog = catalog
	d.config.LoadWeather = func() (wsweather.Config, error) {
		overrides, err := wsconfig.GlobalOverrides(d.config.Options)
		result := *cfg
		result.LocationMode = "manual"
		result.Coords = overrides[ConfigKeyWeatherCoords]
		return result, err
	}
	for _, value := range []string{"37.5665,126.9780", "91.0,0.0", "bad", "37.5,127.0", ""} {
		raw, _ := json.Marshal(value)
		rec := weatherRouteCall(t, d, "POST", "/api/config/set", `{"scope":"global","key":"dashboard.weather_coords","value":`+string(raw)+`}`)
		want := 400
		if value == "" || value == "37.5,127.0" {
			want = 200
		}
		if rec.Code != want {
			t.Fatalf("coords %q: %d %s", value, rec.Code, rec.Body)
		}
	}
	// Seed a manual refresh and cooldown, then change location through the write route.
	weatherRouteCall(t, d, "POST", "/api/config/set", `{"scope":"global","key":"dashboard.weather_coords","value":"37.5,127.0"}`)
	weatherRouteState(t, weatherRouteCall(t, d, "POST", "/api/weather/refresh", ""))
	calls := p.calls
	weatherRouteCall(t, d, "POST", "/api/config/set", `{"scope":"global","key":"dashboard.weather_coords","value":"35.7,139.7"}`)
	weatherRouteState(t, weatherRouteCall(t, d, "POST", "/api/weather/refresh", ""))
	if p.calls != calls+1 {
		t.Fatal("set did not invalidate cooldown/cache")
	}
	// MCP invalidation reads persisted values using the authenticated machine route.
	resolver := wsconfig.NewResolver(d.config.Options, nil, nil, nil)
	if err := resolver.Set(ConfigKeyWeatherCoords, "51.5,-0.1", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	path, err := wsconfig.GlobalPath(d.config.Options)
	if err != nil {
		t.Fatal(err)
	}
	req := authRequest("POST", companionChangedPath, "")
	req.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
	req.Header.Set(companionConfigHeader, companionConfigID(path))
	rec := authServe(d, req)
	if rec.Code != 204 {
		t.Fatalf("notification: %d %s", rec.Code, rec.Body)
	}
	weatherRouteState(t, weatherRouteCall(t, d, "POST", "/api/weather/refresh", ""))
	if p.calls != calls+2 {
		t.Fatal("notification did not invalidate cooldown/cache")
	}
	rec = weatherRouteCall(t, d, "POST", "/api/config/reset", `{"scope":"global","key":"dashboard.weather_coords"}`)
	if rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
	state := weatherRouteState(t, weatherRouteCall(t, d, "GET", "/api/weather/state", ""))
	if !state.LocationUnset {
		t.Fatal("reset did not reload")
	}
}
func TestWeatherRefreshBoundedBody(t *testing.T) {
	d, _, _, _ := weatherRouteFixture(t, false)
	for _, body := range []string{"{", `{"tz":"` + strings.Repeat("x", 5000) + `"}`} {
		if rec := weatherRouteCall(t, d, "POST", "/api/weather/refresh", body); rec.Code != 400 {
			t.Fatalf("body: %d", rec.Code)
		}
	}
}
