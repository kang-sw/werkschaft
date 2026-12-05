package wsweather

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsnetguard"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type OpenMeteoOptions struct {
	HTTPClient                *http.Client
	ForecastURL, GeocodingURL string
}
type OpenMeteoClient struct {
	client              *http.Client
	forecast, geocoding string
	production          bool
}

func NewOpenMeteoClient() *OpenMeteoClient { return NewOpenMeteoClientWithOptions(OpenMeteoOptions{}) }
func weatherRedirect(r *http.Request, via []*http.Request) error {
	r.Header.Del("Authorization")
	r.Header.Del("Referer")
	if len(via) > 3 || r.URL.Scheme != "https" || r.URL.User != nil {
		return fmt.Errorf("weather redirect refused")
	}
	return nil
}
func NewOpenMeteoClientWithOptions(o OpenMeteoOptions) *OpenMeteoClient {
	prod := o.HTTPClient == nil
	if o.HTTPClient == nil {
		d := &net.Dialer{Timeout: 5 * time.Second, Control: wsnetguard.Control(wsnetguard.RefuseLocalAndPrivate)}
		o.HTTPClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: weatherRedirect, Transport: &http.Transport{DialContext: d.DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 90 * time.Second, MaxIdleConns: 4}}
	}
	if o.ForecastURL == "" {
		o.ForecastURL = "https://api.open-meteo.com/v1/forecast"
	}
	if o.GeocodingURL == "" {
		o.GeocodingURL = "https://geocoding-api.open-meteo.com/v1/search"
	}
	return &OpenMeteoClient{o.HTTPClient, o.ForecastURL, o.GeocodingURL, prod}
}
func (c *OpenMeteoClient) Name() string { return DefaultProviderName }
func (c *OpenMeteoClient) get(ctx context.Context, endpoint string, q url.Values, out any) error {
	u, e := url.Parse(endpoint)
	if e != nil {
		return e
	}
	if u.User != nil || c.production && u.Scheme != "https" {
		return fmt.Errorf("weather URL refused")
	}
	u.RawQuery = q.Encode()
	r, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return e
	}
	r.Header.Set("User-Agent", "werkschaft-weather/1.0")
	resp, e := c.client.Do(r)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("weather HTTP status %d", resp.StatusCode)
	}
	const cap = 512 * 1024
	b, e := io.ReadAll(io.LimitReader(resp.Body, cap+1))
	if e != nil {
		return e
	}
	if len(b) > cap {
		return fmt.Errorf("weather response exceeds limit")
	}
	return json.Unmarshal(b, out)
}
func (c *OpenMeteoClient) Fetch(ctx context.Context, l Location) (ProviderSnapshot, error) {
	q := url.Values{"latitude": {fmt.Sprintf("%.1f", RoundCoord(l.Lat))}, "longitude": {fmt.Sprintf("%.1f", RoundCoord(l.Lon))}, "wind_speed_unit": {"ms"}, "timezone": {"auto"}, "current": {"weather_code,cloud_cover,wind_speed_10m,wind_direction_10m,precipitation,snow_depth,visibility,is_day"}, "daily": {"sunrise,sunset"}, "forecast_days": {"1"}}
	var r struct {
		Current struct {
			Code       int     `json:"weather_code"`
			Cloud      float64 `json:"cloud_cover"`
			Wind       float64 `json:"wind_speed_10m"`
			Direction  float64 `json:"wind_direction_10m"`
			Precip     float64 `json:"precipitation"`
			Snow       float64 `json:"snow_depth"`
			Visibility float64 `json:"visibility"`
			Day        int     `json:"is_day"`
		}
		Daily  struct{ Sunrise, Sunset []string }
		Offset int `json:"utc_offset_seconds"`
	}
	if e := c.get(ctx, c.forecast, q, &r); e != nil {
		return ProviderSnapshot{}, e
	}
	stamp := func(a []string) string {
		if len(a) == 0 {
			return ""
		}
		t, e := time.ParseInLocation("2006-01-02T15:04", a[0], time.FixedZone("", r.Offset))
		if e != nil {
			return ""
		}
		return t.Format(time.RFC3339)
	}
	v := r.Current
	return ProviderSnapshot{WMOCode: v.Code, CloudCover: v.Cloud, WindSpeed: v.Wind, WindDirection: v.Direction, Precipitation: v.Precip, SnowDepth: v.Snow, VisibilityKm: v.Visibility / 1000, IsDay: v.Day == 1, Sunrise: stamp(r.Daily.Sunrise), Sunset: stamp(r.Daily.Sunset)}, nil
}
func (c *OpenMeteoClient) SearchCities(ctx context.Context, q string, limit int) ([]CityCandidate, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	var r struct {
		Results []struct {
			Name, Country, Admin1, Timezone string
			Latitude, Longitude             float64
		}
	}
	e := c.get(ctx, c.geocoding, url.Values{"name": {strings.TrimSpace(q)}, "count": {strconv.Itoa(limit)}, "format": {"json"}}, &r)
	if e != nil {
		return nil, e
	}
	out := []CityCandidate{}
	for _, v := range r.Results {
		label := v.Name
		if v.Country != "" {
			label += ", " + v.Country
		}
		out = append(out, CityCandidate{Label: label, Name: v.Name, Country: v.Country, Admin1: v.Admin1, Lat: RoundCoord(v.Latitude), Lon: RoundCoord(v.Longitude), Coords: FormatCoords(v.Latitude, v.Longitude), Timezone: v.Timezone, Source: "geocoder"})
	}
	return out, nil
}
