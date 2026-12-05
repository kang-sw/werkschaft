// Package wsweather provides opt-in, coarse-location weather in memory.
package wsweather

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultProviderName   = "open-meteo"
	LocationModeAutoTZ    = "auto_tz"
	LocationModeManual    = "manual"
	SourceDisabled        = "disabled"
	SourceProvider        = "provider"
	SourceCache           = "cache"
	SourceFallbackClock   = "fallback_clock"
	DefaultCacheTTL       = 2 * time.Hour
	DefaultManualCooldown = 15 * time.Minute
)

type Config struct {
	Enabled                              bool
	LocationMode, City, Coords, Provider string
}

func (c Config) Normalized() Config {
	c.LocationMode = strings.TrimSpace(c.LocationMode)
	if c.LocationMode != LocationModeManual {
		c.LocationMode = LocationModeAutoTZ
	}
	c.City = strings.TrimSpace(c.City)
	c.Coords = strings.TrimSpace(c.Coords)
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	if c.Provider == "" {
		c.Provider = DefaultProviderName
	}
	return c
}
func (c Config) LocationChanged(o Config) bool {
	c = c.Normalized()
	o = o.Normalized()
	return c.LocationMode != o.LocationMode || c.City != o.City || c.Coords != o.Coords || c.Provider != o.Provider
}

type Location struct {
	Mode, CityLabel string
	Lat, Lon        float64
	Timezone        string
	Unset           bool
	ResolvedBy      string
}
type WeatherState struct {
	Enabled              bool    `json:"enabled"`
	LocationMode         string  `json:"locationMode"`
	LocationUnset        bool    `json:"locationUnset"`
	WMOCode              int     `json:"wmoCode"`
	Weather              string  `json:"weather"`
	CloudCover           float64 `json:"cloudCover"`
	WindSpeed            float64 `json:"windSpeed"`
	WindDirection        float64 `json:"windDirection"`
	Precipitation        float64 `json:"precipitation"`
	SnowDepth            float64 `json:"snowDepth"`
	SnowCover            float64 `json:"snowCover"`
	VisibilityKm         float64 `json:"visibilityKm"`
	IsDay                bool    `json:"isDay"`
	Sunrise              string  `json:"sunrise"`
	Sunset               string  `json:"sunset"`
	Season               string  `json:"season"`
	Source               string  `json:"source"`
	CityLabel            string  `json:"cityLabel"`
	FetchedAt            string  `json:"fetchedAt,omitempty"`
	NextRefreshAt        string  `json:"nextRefreshAt,omitempty"`
	Stale                bool    `json:"stale"`
	Fallback             bool    `json:"fallback"`
	CooldownRemainingSec int     `json:"cooldownRemainingSec"`
}
type ProviderSnapshot struct {
	WMOCode                                                                      int
	CloudCover, WindSpeed, WindDirection, Precipitation, SnowDepth, VisibilityKm float64
	IsDay                                                                        bool
	Sunrise, Sunset                                                              string
}
type CityCandidate struct {
	Label    string  `json:"label"`
	Name     string  `json:"name"`
	Country  string  `json:"country,omitempty"`
	Admin1   string  `json:"admin1,omitempty"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Coords   string  `json:"coords"`
	Timezone string  `json:"timezone,omitempty"`
	Source   string  `json:"source"`
}
type WeatherProvider interface {
	Name() string
	Fetch(context.Context, Location) (ProviderSnapshot, error)
}
type CityGeocoder interface {
	SearchCities(context.Context, string, int) ([]CityCandidate, error)
}

func RoundCoord(v float64) float64 {
	v = math.Round(v*10) / 10
	if v == 0 {
		return 0
	}
	return v
}
func FormatCoords(lat, lon float64) string {
	return fmt.Sprintf("%.1f,%.1f", RoundCoord(lat), RoundCoord(lon))
}

var coarseCoords = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9])?,[+-]?[0-9]+(?:\.[0-9])?$`)

func ParseStrictCoarseCoords(raw string) (float64, float64, error) {
	if !coarseCoords.MatchString(raw) {
		return 0, 0, fmt.Errorf("coordinates must be coarse latitude,longitude")
	}
	p := strings.Split(raw, ",")
	lat, e := strconv.ParseFloat(p[0], 64)
	lon, f := strconv.ParseFloat(p[1], 64)
	if e != nil || f != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return 0, 0, fmt.Errorf("coordinates out of range")
	}
	return RoundCoord(lat), RoundCoord(lon), nil
}
func ValidateConfigCoords(raw string) error {
	if raw == "" {
		return nil
	}
	_, _, err := ParseStrictCoarseCoords(raw)
	return err
}
func WeatherCategoryFromWMO(c int) string {
	switch {
	case c == 0:
		return "clear"
	case c == 1 || c == 2:
		return "partly_cloudy"
	case c == 3:
		return "cloudy"
	case c == 45 || c == 48:
		return "fog"
	case c >= 51 && c <= 57:
		return "drizzle"
	case c >= 71 && c <= 77 || c == 85 || c == 86:
		return "snow"
	case c >= 95 && c <= 99:
		return "storm"
	case c >= 61 && c <= 67 || c >= 80 && c <= 82:
		return "rain"
	}
	return "clear"
}
func NormalizeSnowCover(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	return math.Min(v/0.25, 1)
}
