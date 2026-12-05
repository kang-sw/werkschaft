package wsweather

import "strings"

type TimezoneEntry struct {
	Timezone, CityLabel, Country string
	Lat, Lon                     float64
}

var timezoneTable = []TimezoneEntry{
	{"Asia/Seoul", "Seoul", "South Korea", 37.6, 127.0},
	{"Asia/Tokyo", "Tokyo", "Japan", 35.7, 139.7},
	{"Asia/Shanghai", "Shanghai", "China", 31.2, 121.5},
	{"Asia/Taipei", "Taipei", "Taiwan", 25.0, 121.6},
	{"Asia/Hong_Kong", "Hong Kong", "China", 22.3, 114.2},
	{"Asia/Singapore", "Singapore", "Singapore", 1.4, 103.8},
	{"Asia/Kolkata", "Kolkata", "India", 22.6, 88.4},
	{"Asia/Bangkok", "Bangkok", "Thailand", 13.8, 100.5},
	{"Asia/Ho_Chi_Minh", "Ho Chi Minh City", "Vietnam", 10.8, 106.7},
	{"Asia/Kathmandu", "Kathmandu", "Nepal", 27.7, 85.3},
	{"Asia/Jakarta", "Jakarta", "Indonesia", -6.2, 106.8},
	{"Asia/Manila", "Manila", "Philippines", 14.6, 121.0},
	{"Asia/Dubai", "Dubai", "United Arab Emirates", 25.2, 55.3},
	{"Asia/Riyadh", "Riyadh", "Saudi Arabia", 24.7, 46.7},
	{"Asia/Jerusalem", "Jerusalem", "Israel", 31.8, 35.2},
	{"Asia/Tehran", "Tehran", "Iran", 35.7, 51.4},
	{"Asia/Karachi", "Karachi", "Pakistan", 24.9, 67.0},
	{"Asia/Dhaka", "Dhaka", "Bangladesh", 23.8, 90.4},
	{"Asia/Yangon", "Yangon", "Myanmar", 16.9, 96.2},
	{"Europe/London", "London", "United Kingdom", 51.5, -0.1},
	{"Europe/Berlin", "Berlin", "Germany", 52.5, 13.4},
	{"Europe/Paris", "Paris", "France", 48.9, 2.4},
	{"Europe/Madrid", "Madrid", "Spain", 40.4, -3.7},
	{"Europe/Rome", "Rome", "Italy", 41.9, 12.5},
	{"Europe/Amsterdam", "Amsterdam", "Netherlands", 52.4, 4.9},
	{"Europe/Stockholm", "Stockholm", "Sweden", 59.3, 18.1},
	{"Europe/Oslo", "Oslo", "Norway", 59.9, 10.8},
	{"Europe/Helsinki", "Helsinki", "Finland", 60.2, 24.9},
	{"Europe/Warsaw", "Warsaw", "Poland", 52.2, 21.0},
	{"Europe/Kyiv", "Kyiv", "Ukraine", 50.5, 30.5},
	{"Europe/Moscow", "Moscow", "Russia", 55.8, 37.6},
	{"Europe/Istanbul", "Istanbul", "Turkey", 41.0, 29.0},
	{"Europe/Athens", "Athens", "Greece", 38.0, 23.7},
	{"Europe/Lisbon", "Lisbon", "Portugal", 38.7, -9.1},
	{"America/New_York", "New York", "United States", 40.7, -74.0},
	{"America/Chicago", "Chicago", "United States", 41.9, -87.6},
	{"America/Denver", "Denver", "United States", 39.7, -105.0},
	{"America/Los_Angeles", "Los Angeles", "United States", 34.1, -118.2},
	{"America/Phoenix", "Phoenix", "United States", 33.4, -112.1},
	{"America/Anchorage", "Anchorage", "United States", 61.2, -149.9},
	{"Pacific/Honolulu", "Honolulu", "United States", 21.3, -157.9},
	{"America/Toronto", "Toronto", "Canada", 43.7, -79.4},
	{"America/Vancouver", "Vancouver", "Canada", 49.3, -123.1},
	{"America/Mexico_City", "Mexico City", "Mexico", 19.4, -99.1},
	{"America/Sao_Paulo", "Sao Paulo", "Brazil", -23.6, -46.6},
	{"America/Argentina/Buenos_Aires", "Buenos Aires", "Argentina", -34.6, -58.4},
	{"America/Santiago", "Santiago", "Chile", -33.4, -70.7},
	{"America/Lima", "Lima", "Peru", -12.0, -77.0},
	{"America/Bogota", "Bogota", "Colombia", 4.7, -74.1},
	{"Africa/Cairo", "Cairo", "Egypt", 30.0, 31.2},
	{"Africa/Johannesburg", "Johannesburg", "South Africa", -26.2, 28.0},
	{"Africa/Lagos", "Lagos", "Nigeria", 6.5, 3.4},
	{"Africa/Nairobi", "Nairobi", "Kenya", -1.3, 36.8},
	{"Africa/Casablanca", "Casablanca", "Morocco", 33.6, -7.6},
	{"Australia/Sydney", "Sydney", "Australia", -33.9, 151.2},
	{"Australia/Melbourne", "Melbourne", "Australia", -37.8, 145.0},
	{"Australia/Perth", "Perth", "Australia", -32.0, 115.9},
	{"Australia/Brisbane", "Brisbane", "Australia", -27.5, 153.0},
	{"Australia/Adelaide", "Adelaide", "Australia", -34.9, 138.6},
	{"Pacific/Auckland", "Auckland", "New Zealand", -36.8, 174.8},
	{"Pacific/Fiji", "Suva", "Fiji", -18.1, 178.4},
	{"Atlantic/Reykjavik", "Reykjavik", "Iceland", 64.1, -21.9},
	{"Etc/UTC", "UTC", "", 0, 0},
}
var timezoneAliases = map[string]string{"Asia/Calcutta": "Asia/Kolkata", "US/Eastern": "America/New_York", "US/Pacific": "America/Los_Angeles", "US/Central": "America/Chicago", "US/Mountain": "America/Denver", "Europe/Kiev": "Europe/Kyiv", "Asia/Saigon": "Asia/Ho_Chi_Minh", "Asia/Katmandu": "Asia/Kathmandu", "UTC": "Etc/UTC", "GMT": "Etc/UTC"}

func LookupTimezone(z string) (TimezoneEntry, bool) {
	if a, ok := timezoneAliases[z]; ok {
		z = a
	}
	for _, e := range timezoneTable {
		if e.Timezone == z {
			return e, true
		}
	}
	return TimezoneEntry{}, false
}
func CuratedCities() []CityCandidate {
	out := make([]CityCandidate, 0, len(timezoneTable))
	for _, e := range timezoneTable {
		out = append(out, CityCandidate{Label: e.CityLabel, Name: e.CityLabel, Country: e.Country, Lat: e.Lat, Lon: e.Lon, Coords: FormatCoords(e.Lat, e.Lon), Timezone: e.Timezone, Source: "curated"})
	}
	return out
}
func SearchCuratedCities(q string, limit int) []CityCandidate {
	q = strings.ToLower(strings.TrimSpace(q))
	out := []CityCandidate{}
	if limit <= 0 {
		limit = 10
	}
	for _, c := range CuratedCities() {
		if strings.Contains(strings.ToLower(c.Name+" "+c.Label+" "+c.Country+" "+c.Timezone), q) {
			out = append(out, c)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}
func ResolveLocation(cfg Config, host, hint string) Location {
	cfg = cfg.Normalized()
	l := Location{Mode: cfg.LocationMode, Unset: true, ResolvedBy: "fallback_clock"}
	if cfg.LocationMode == LocationModeManual {
		if a, b, err := ParseStrictCoarseCoords(cfg.Coords); err == nil {
			l.Lat = a
			l.Lon = b
			l.CityLabel = cfg.City
			if l.CityLabel == "" {
				l.CityLabel = FormatCoords(a, b)
			}
			l.Unset = false
			l.ResolvedBy = "manual"
			return l
		}
		var matches []CityCandidate
		for _, c := range CuratedCities() {
			if strings.EqualFold(cfg.City, c.Name) || strings.EqualFold(cfg.City, c.Label) {
				matches = append(matches, c)
			}
		}
		if len(matches) == 1 {
			c := matches[0]
			return Location{Mode: cfg.LocationMode, CityLabel: c.Label, Lat: c.Lat, Lon: c.Lon, Timezone: c.Timezone, ResolvedBy: "manual"}
		}
		return l
	}
	for i, z := range []string{host, hint} {
		if e, ok := LookupTimezone(z); ok {
			by := "os_tz"
			if i == 1 {
				by = "client_tz"
			}
			return Location{Mode: cfg.LocationMode, CityLabel: e.CityLabel, Lat: e.Lat, Lon: e.Lon, Timezone: e.Timezone, ResolvedBy: by}
		}
	}
	return l
}
