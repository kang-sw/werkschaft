package wsweather

import (
	"math"
	"time"
	_ "time/tzdata"
)

// Load the finite zone set once at package startup. State and refresh never
// reopen zoneinfo files, including when a browser supplies a timezone hint.
var solarZones = func() map[string]*time.Location {
	zones := make(map[string]*time.Location, len(timezoneTable))
	for _, entry := range timezoneTable {
		if zone, err := time.LoadLocation(entry.Timezone); err == nil {
			zones[entry.Timezone] = zone
		}
	}
	return zones
}()

func DeriveSeason(lat float64, now time.Time) string {
	m := int(now.Month())
	if lat < 0 {
		m = (m+5)%12 + 1
	}
	switch m {
	case 3, 4, 5:
		return "spring"
	case 6, 7, 8:
		return "summer"
	case 9, 10, 11:
		return "autumn"
	default:
		return "winter"
	}
}

// solarTimes uses the fractional-year solar declination and equation of time.
// Polar days/nights have no rise or set timestamps; IsDay remains meaningful.
func solarTimes(loc Location, now time.Time) (string, string, bool) {
	if z := solarZones[loc.Timezone]; z != nil {
		now = now.In(z)
	} else if !loc.Unset {
		// Offline manual-coordinate locations carry no IANA zone; evaluate in the
		// longitude's nominal solar offset so sunrise/sunset stay ordered on the
		// location's local calendar day and carry an explicit RFC3339 offset.
		offsetSec := int(math.Round(loc.Lon/15.0)) * 3600
		now = now.In(time.FixedZone("", offsetSec))
	}
	// Calculate the solar instants from UTC midnight for this local calendar
	// date. Building midnight in the local zone and then applying the offset
	// from now mixes the two sides of a DST transition.
	utcMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	g := 2 * math.Pi / 365 * float64(now.YearDay()-1)
	eq := 229.18 * (0.000075 + 0.001868*math.Cos(g) - 0.032077*math.Sin(g) - 0.014615*math.Cos(2*g) - 0.040849*math.Sin(2*g))
	dec := 0.006918 - 0.399912*math.Cos(g) + 0.070257*math.Sin(g) - 0.006758*math.Cos(2*g) + 0.000907*math.Sin(2*g) - 0.002697*math.Cos(3*g) + 0.00148*math.Sin(3*g)
	lat := math.Max(-89.9999, math.Min(89.9999, loc.Lat)) * math.Pi / 180
	c := (math.Cos(90.833*math.Pi/180) / (math.Cos(lat) * math.Cos(dec))) - math.Tan(lat)*math.Tan(dec)
	if c > 1 {
		return "", "", false
	}
	if c < -1 {
		return "", "", true
	}
	angle := math.Acos(math.Max(-1, math.Min(1, c))) * 180 / math.Pi
	noon := 720 - 4*loc.Lon - eq
	rise := utcMidnight.Add(time.Duration((noon - 4*angle) * float64(time.Minute))).In(now.Location())
	set := utcMidnight.Add(time.Duration((noon + 4*angle) * float64(time.Minute))).In(now.Location())
	return rise.Format(time.RFC3339), set.Format(time.RFC3339), !now.Before(rise) && now.Before(set)
}
func LocalClockFallbackState(cfg Config, loc Location, now time.Time, source string, fallback bool) WeatherState {
	cfg = cfg.Normalized()
	rise, set, day := solarTimes(loc, now)
	if loc.Unset {
		rise = ""
		set = ""
		day = now.Hour() >= 6 && now.Hour() < 18
	}
	return WeatherState{Enabled: cfg.Enabled, LocationMode: cfg.LocationMode, LocationUnset: loc.Unset, Weather: "clear", IsDay: day, Sunrise: rise, Sunset: set, Season: DeriveSeason(loc.Lat, now), Source: source, CityLabel: loc.CityLabel, Fallback: fallback}
}
