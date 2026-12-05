package wsweather

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeProvider struct {
	calls            atomic.Int32
	fail             atomic.Bool
	entered, release chan struct{}
}

func (p *fakeProvider) Name() string { return DefaultProviderName }
func (p *fakeProvider) Fetch(ctx context.Context, l Location) (ProviderSnapshot, error) {
	p.calls.Add(1)
	if p.entered != nil {
		p.entered <- struct{}{}
		select {
		case <-p.release:
		case <-ctx.Done():
			return ProviderSnapshot{}, ctx.Err()
		}
	}
	if p.fail.Load() {
		return ProviderSnapshot{}, errors.New("offline")
	}
	return ProviderSnapshot{WMOCode: 73, SnowDepth: 0.125, WindDirection: 360}, nil
}
func TestCoordinatesAndResolution(t *testing.T) {
	for _, raw := range []string{"NaN,0", "Inf,0", "37.5665,126.9780", "91,0", "0,-181", "1.00,2", "1, 2", "1,2,3", "1e1,2"} {
		if ValidateConfigCoords(raw) == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{"", "-90.0,180.0", "37.6,127.0"} {
		if err := ValidateConfigCoords(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if FormatCoords(-0.01, 127.04) != "0.0,127.0" {
		t.Fatal("rounding")
	}
	if Lookup := ResolveLocation(Config{}, "Asia/Seoul", "Europe/Paris"); Lookup.ResolvedBy != "os_tz" || Lookup.Lat != 37.6 {
		t.Fatal(Lookup)
	}
	if l := ResolveLocation(Config{}, "Local", "US/Eastern"); l.ResolvedBy != "client_tz" {
		t.Fatal(l)
	}
	if l := ResolveLocation(Config{LocationMode: "manual", City: "Tokyo"}, "Asia/Seoul", ""); l.ResolvedBy != "manual" || l.Lat != 35.7 {
		t.Fatal(l)
	}
	if l := ResolveLocation(Config{LocationMode: "manual", City: "missing"}, "Asia/Seoul", ""); !l.Unset {
		t.Fatal(l)
	}
	if _, ok := LookupTimezone("../../etc/passwd"); ok {
		t.Fatal("unknown timezone")
	}
	for k, z := range windowsZones {
		if got, ok := WindowsTimeZoneToIANA(k); !ok || got != z {
			t.Fatal(k)
		}
		if _, ok := LookupTimezone(z); !ok {
			t.Fatal(z)
		}
	}
	t.Setenv("TZ", ":Asia/Seoul")
	if DetectHostTimezone() != "Asia/Seoul" {
		t.Fatal("TZ")
	}
}
func TestServiceCacheCooldownBackoff(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	p := &fakeProvider{}
	s := NewService(ServiceOptions{Provider: p, Now: func() time.Time { return now }, DetectHostTZ: func() string { return "Asia/Seoul" }})
	if v := s.State(ctx, ""); v.Source != SourceDisabled || v.Fallback {
		t.Fatal(v)
	}
	s.Refresh(ctx, "")
	if p.calls.Load() != 0 {
		t.Fatal("disabled fetch")
	}
	cfg := Config{Enabled: true}
	s.Configure(cfg)
	if v := s.State(ctx, ""); v.Source != SourceProvider || v.SnowCover != 0.5 {
		t.Fatal(v)
	}
	if v := s.State(ctx, ""); v.Source != SourceCache || v.Stale {
		t.Fatal(v)
	}
	s.Refresh(ctx, "")
	if v := s.Refresh(ctx, ""); v.CooldownRemainingSec != 900 || p.calls.Load() != 2 {
		t.Fatal(v, p.calls.Load())
	}
	now = now.Add(3 * time.Hour)
	p.fail.Store(true)
	if v := s.State(ctx, ""); v.Source != SourceCache || !v.Stale || !v.Fallback {
		t.Fatal(v)
	}
	s.State(ctx, "")
	if p.calls.Load() != 3 {
		t.Fatal("backoff")
	}
	now = now.Add(time.Minute)
	s.State(ctx, "")
	if s.backoff != 2*time.Minute {
		t.Fatal(s.backoff)
	}
	cfg.LocationMode = "manual"
	cfg.Coords = "0,0"
	s.Configure(cfg)
	if v := s.State(ctx, ""); v.Source != SourceFallbackClock || v.Stale {
		t.Fatal(v)
	}
	if p.calls.Load() != 5 {
		t.Fatal("location did not invalidate")
	}
	cfg.Coords = ""
	s.Configure(cfg)
	s.State(ctx, "")
	if p.calls.Load() != 5 {
		t.Fatal("unset fetch")
	}
}
func TestConcurrentStateCoalesces(t *testing.T) {
	p := &fakeProvider{entered: make(chan struct{}, 1), release: make(chan struct{})}
	s := NewService(ServiceOptions{Provider: p, DetectHostTZ: func() string { return "Asia/Seoul" }})
	s.Configure(Config{Enabled: true})
	var wg sync.WaitGroup
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func() { defer wg.Done(); s.State(context.Background(), "") }()
	}
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(p.release) }) })
	wstestutil.WaitSignal(t, "provider entered", p.entered)
	wstestutil.Wait(t, "second caller waiting on in-flight provider", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.flightWaiters == 1, "no in-flight waiter observed"
	})
	releaseOnce.Do(func() { close(p.release) })
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "all callers completed", done)
	if p.calls.Load() != 1 {
		t.Fatal(p.calls.Load())
	}
}

type fakeGeocoder struct {
	calls int
	err   bool
}

func (g *fakeGeocoder) SearchCities(context.Context, string, int) ([]CityCandidate, error) {
	g.calls++
	if g.err {
		return nil, errors.New("offline")
	}
	return []CityCandidate{{Label: "Seoul", Lat: 37.5665, Lon: 126.978}, {Label: "Other", Lat: 1.234, Lon: 2.345}}, nil
}
func TestSearchPrivacyAndDedup(t *testing.T) {
	g := &fakeGeocoder{}
	s := NewService(ServiceOptions{Provider: &fakeProvider{}, Geocoder: g, DetectHostTZ: func() string { return "" }})
	s.SearchCities(context.Background(), "Seoul", 10)
	if g.calls != 0 {
		t.Fatal("disabled geocoder")
	}
	s.Configure(Config{Enabled: true})
	s.SearchCities(context.Background(), " ", 10)
	if g.calls != 0 {
		t.Fatal("empty geocoder")
	}
	v, e := s.SearchCities(context.Background(), "Seoul", 10)
	if e != nil || len(v) != 2 || v[1].Coords != "1.2,2.3" {
		t.Fatal(v, e)
	}
	g.err = true
	v, e = s.SearchCities(context.Background(), "Seoul", 10)
	if e != nil || len(v) != 1 {
		t.Fatal(v, e)
	}
}
func TestAstroAndWMO(t *testing.T) {
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	if DeriveSeason(37, now) != "summer" || DeriveSeason(-37, now) != "winter" {
		t.Fatal("season")
	}
	for _, lat := range []float64{-90, -89, 0, 37.6, 89, 90} {
		r, s, _ := solarTimes(Location{Lat: lat, Lon: 0}, now)
		for _, stamp := range []string{r, s} {
			if stamp != "" {
				if _, e := time.Parse(time.RFC3339, stamp); e != nil {
					t.Fatal(e)
				}
			}
		}
	}
	r, s, day := solarTimes(Location{Lat: 0}, now)
	if r == "" || s == "" || !day {
		t.Fatal(r, s, day)
	}
	// Offline manual coordinates without an IANA timezone must emit ordered
	// local solar timestamps with an explicit offset rather than daemon-host UTC.
	utcEveningSeoul := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	mr, ms, mday := solarTimes(Location{Lat: 37.6, Lon: 127.0}, utcEveningSeoul)
	rt, re := time.Parse(time.RFC3339, mr)
	st, se := time.Parse(time.RFC3339, ms)
	if re != nil || se != nil || mday {
		t.Fatalf("manual offline solarTimes: rise=%q(%v) set=%q(%v) day=%v", mr, re, ms, se, mday)
	}
	_, roff := rt.Zone()
	_, soff := st.Zone()
	if roff != 8*3600 || soff != 8*3600 || !(rt.Hour() < st.Hour()) {
		t.Fatalf("expected +08:00 ordered sunrise<sunset, got rise=%q set=%q", mr, ms)
	}
	for c, w := range map[int]string{0: "clear", 2: "partly_cloudy", 3: "cloudy", 45: "fog", 51: "drizzle", 61: "rain", 73: "snow", 95: "storm"} {
		if WeatherCategoryFromWMO(c) != w {
			t.Fatal(c)
		}
	}
	if NormalizeSnowCover(math.NaN()) != 0 || NormalizeSnowCover(1) != 1 {
		t.Fatal("snow")
	}
}

func TestSolarTimesAcrossDSTTransitions(t *testing.T) {
	cases := []struct {
		name, date, wantZone                  string
		wantOffset, wantRiseHour, wantSetHour int
	}{
		{"spring-forward", "2026-03-08", "EDT", -4 * 60 * 60, 7, 18},
		{"fall-back", "2026-11-01", "EST", -5 * 60 * 60, 6, 16},
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsedDay, err := time.ParseInLocation("2006-01-02", tc.date, loc)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(parsedDay.Year(), parsedDay.Month(), parsedDay.Day(), 12, 0, 0, 0, loc)
			rise, set, day := solarTimes(Location{Timezone: "America/New_York", Lat: 40.7, Lon: -74.0}, now)
			riseAt, riseErr := time.Parse(time.RFC3339, rise)
			setAt, setErr := time.Parse(time.RFC3339, set)
			if riseErr != nil || setErr != nil || !day {
				t.Fatalf("rise=%q (%v), set=%q (%v), isDay=%v", rise, riseErr, set, setErr, day)
			}
			_, riseOffset := riseAt.Zone()
			_, setOffset := setAt.Zone()
			if riseOffset != tc.wantOffset || setOffset != tc.wantOffset || riseAt.Hour() != tc.wantRiseHour || setAt.Hour() != tc.wantSetHour {
				t.Fatalf("rise=%q set=%q, want %s offset %d with %02d:xx-%02d:xx", rise, set, tc.wantZone, tc.wantOffset, tc.wantRiseHour, tc.wantSetHour)
			}
		})
	}
}

func TestOpenMeteoLocalServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "werkschaft-weather/1.0" {
			t.Error("user agent")
		}
		if r.URL.Path == "/geo" {
			w.Write([]byte(`{"results":[{"name":"Seoul","latitude":37.5665,"longitude":126.978}]}`))
			return
		}
		if r.URL.Query().Get("wind_speed_unit") != "ms" || r.URL.Query().Get("latitude") != "37.6" {
			t.Error(r.URL)
		}
		w.Write([]byte(`{"utc_offset_seconds":32400,"current":{"weather_code":61,"visibility":12340,"wind_speed_10m":3.5,"snow_depth":0.1},"daily":{"sunrise":["2026-06-01T05:11"],"sunset":["2026-06-01T19:45"]}}`))
	}))
	defer srv.Close()
	c := NewOpenMeteoClientWithOptions(OpenMeteoOptions{HTTPClient: srv.Client(), ForecastURL: srv.URL, GeocodingURL: srv.URL + "/geo"})
	v, e := c.Fetch(context.Background(), Location{Lat: 37.5665, Lon: 126.978})
	if e != nil || v.VisibilityKm != 12.34 || v.Sunrise != "2026-06-01T05:11:00+09:00" || v.WindSpeed != 3.5 {
		t.Fatal(v, e)
	}
	cities, e := c.SearchCities(context.Background(), "Seoul", 10)
	if e != nil || cities[0].Coords != "37.6,127.0" {
		t.Fatal(cities, e)
	}
}
func TestHTTPBounds(t *testing.T) {
	oversize := strings.Repeat(" ", 512*1024) + "{}"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(oversize)) }))
	c := NewOpenMeteoClientWithOptions(OpenMeteoOptions{HTTPClient: srv.Client(), ForecastURL: srv.URL})
	if _, e := c.Fetch(context.Background(), Location{}); e == nil || e.Error() != "weather response exceeds limit" {
		t.Fatalf("oversize response error = %v", e)
	}
	srv.Close()

	atLimit := strings.Repeat(" ", 512*1024-2) + "{}"
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(atLimit)) }))
	c = NewOpenMeteoClientWithOptions(OpenMeteoOptions{HTTPClient: srv.Client(), ForecastURL: srv.URL})
	if _, e := c.Fetch(context.Background(), Location{}); e != nil {
		t.Fatalf("at-limit response rejected: %v", e)
	}
	srv.Close()

	for _, body := range []string{"invalid"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		c := NewOpenMeteoClientWithOptions(OpenMeteoOptions{HTTPClient: srv.Client(), ForecastURL: srv.URL})
		if _, e := c.Fetch(context.Background(), Location{}); e == nil {
			t.Fatal("accepted invalid JSON")
		}
		srv.Close()
	}
	c = NewOpenMeteoClientWithOptions(OpenMeteoOptions{ForecastURL: "http://127.0.0.1"})
	if _, e := c.Fetch(context.Background(), Location{}); e == nil {
		t.Fatal("HTTP allowed")
	}
	for _, target := range []string{"http://example.com", "https://u:p@example.com"} {
		r, _ := http.NewRequest("GET", target, nil)
		if weatherRedirect(r, nil) == nil {
			t.Fatal(target)
		}
	}
	r, _ := http.NewRequest("GET", "https://example.com", nil)
	r.Header.Set("Authorization", "secret")
	r.Header.Set("Referer", "secret")
	if weatherRedirect(r, make([]*http.Request, 4)) == nil {
		t.Fatal("redirect count")
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" {
		t.Fatal("headers")
	}
}
