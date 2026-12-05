package wsweather

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"
)

type ServiceOptions struct {
	Provider                                             WeatherProvider
	Geocoder                                             CityGeocoder
	Now                                                  func() time.Time
	DetectHostTZ                                         func() string
	CacheTTL, ManualCooldown, InitialBackoff, MaxBackoff time.Duration
}
type Service struct {
	mu                                sync.Mutex
	o                                 ServiceOptions
	cfg                               Config
	host                              string
	generation                        uint64
	cache                             ProviderSnapshot
	cacheLoc                          Location
	fetched, lastManual, backoffUntil time.Time
	backoff                           time.Duration
	flight                            chan struct{}
	flightWaiters                     int
}

func NewService(o ServiceOptions) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.DetectHostTZ == nil {
		o.DetectHostTZ = DetectHostTimezone
	}
	if o.CacheTTL <= 0 {
		o.CacheTTL = DefaultCacheTTL
	}
	if o.ManualCooldown <= 0 {
		o.ManualCooldown = DefaultManualCooldown
	}
	if o.InitialBackoff <= 0 {
		o.InitialBackoff = time.Minute
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = 30 * time.Minute
	}
	if o.Provider == nil {
		c := NewOpenMeteoClient()
		o.Provider = c
		if o.Geocoder == nil {
			o.Geocoder = c
		}
	}
	return &Service{o: o, host: o.DetectHostTZ(), cfg: Config{}.Normalized()}
}
func (s *Service) Configure(c Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c = c.Normalized()
	if s.cfg.LocationChanged(c) || s.cfg.Enabled != c.Enabled {
		s.generation++
		s.fetched = time.Time{}
		s.lastManual = time.Time{}
		s.backoffUntil = time.Time{}
		s.backoff = 0
	}
	s.cfg = c
}
func (s *Service) State(ctx context.Context, hint string) WeatherState {
	return s.state(ctx, hint, false)
}
func (s *Service) Refresh(ctx context.Context, hint string) WeatherState {
	return s.state(ctx, hint, true)
}
func (s *Service) result(l Location, now time.Time, source string, failed bool) WeatherState {
	v := LocalClockFallbackState(s.cfg, l, now, source, failed)
	if !s.fetched.IsZero() && s.cacheLoc == l {
		p := s.cache
		v.WMOCode = p.WMOCode
		v.Weather = WeatherCategoryFromWMO(p.WMOCode)
		v.CloudCover = math.Max(0, math.Min(100, p.CloudCover))
		v.WindSpeed = p.WindSpeed
		v.WindDirection = math.Mod(math.Mod(p.WindDirection, 360)+360, 360)
		v.Precipitation = p.Precipitation
		v.SnowDepth = p.SnowDepth
		v.SnowCover = NormalizeSnowCover(p.SnowDepth)
		v.VisibilityKm = p.VisibilityKm
		v.IsDay = p.IsDay
		v.Sunrise = p.Sunrise
		v.Sunset = p.Sunset
		v.FetchedAt = s.fetched.UTC().Format(time.RFC3339)
		v.Stale = failed || !now.Before(s.fetched.Add(s.o.CacheTTL))
		v.NextRefreshAt = s.fetched.Add(s.o.CacheTTL).UTC().Format(time.RFC3339)
	}
	if !s.lastManual.IsZero() && now.Before(s.lastManual.Add(s.o.ManualCooldown)) {
		v.CooldownRemainingSec = int(math.Ceil(s.lastManual.Add(s.o.ManualCooldown).Sub(now).Seconds()))
	}
	if now.Before(s.backoffUntil) {
		v.NextRefreshAt = s.backoffUntil.UTC().Format(time.RFC3339)
	}
	if v.CooldownRemainingSec > 0 && source != SourceDisabled {
		v.NextRefreshAt = s.lastManual.Add(s.o.ManualCooldown).UTC().Format(time.RFC3339)
	}
	return v
}
func (s *Service) state(ctx context.Context, hint string, manual bool) WeatherState {
	for {
		s.mu.Lock()
		now := s.o.Now()
		l := ResolveLocation(s.cfg, s.host, hint)
		if !s.cfg.Enabled {
			v := LocalClockFallbackState(s.cfg, l, now, SourceDisabled, false)
			s.mu.Unlock()
			return v
		}
		if l.Unset {
			v := LocalClockFallbackState(s.cfg, l, now, SourceFallbackClock, true)
			s.mu.Unlock()
			return v
		}
		cached := !s.fetched.IsZero() && s.cacheLoc == l
		source := SourceFallbackClock
		if cached {
			source = SourceCache
		}
		cool := !s.lastManual.IsZero() && now.Before(s.lastManual.Add(s.o.ManualCooldown))
		if manual && cool || !manual && cached && now.Before(s.fetched.Add(s.o.CacheTTL)) || now.Before(s.backoffUntil) {
			v := s.result(l, now, source, !cached || !now.Before(s.fetched.Add(s.o.CacheTTL)))
			s.mu.Unlock()
			return v
		}
		if s.flight != nil {
			ch := s.flight
			s.flightWaiters++
			s.mu.Unlock()
			select {
			case <-ch:
				s.mu.Lock()
				s.flightWaiters--
				s.mu.Unlock()
				manual = false
				continue
			case <-ctx.Done():
				s.mu.Lock()
				s.flightWaiters--
				v := s.result(l, s.o.Now(), source, true)
				s.mu.Unlock()
				return v
			}
		}
		if manual {
			s.lastManual = now
		}
		ch := make(chan struct{})
		s.flight = ch
		gen := s.generation
		provider := s.o.Provider
		cfg := s.cfg
		s.mu.Unlock()
		var p ProviderSnapshot
		var err error
		if provider.Name() != cfg.Provider {
			err = context.Canceled
		} else {
			p, err = provider.Fetch(ctx, l)
		}
		s.mu.Lock()
		if gen == s.generation {
			if err == nil {
				s.cache = p
				s.cacheLoc = l
				s.fetched = s.o.Now()
				s.backoff = 0
				s.backoffUntil = time.Time{}
				source = SourceProvider
			} else {
				if s.backoff == 0 {
					s.backoff = s.o.InitialBackoff
				} else {
					s.backoff *= 2
				}
				if s.backoff > s.o.MaxBackoff {
					s.backoff = s.o.MaxBackoff
				}
				s.backoffUntil = s.o.Now().Add(s.backoff)
			}
		}
		s.flight = nil
		close(ch)
		if gen != s.generation {
			s.mu.Unlock()
			manual = false
			continue
		}
		v := s.result(l, s.o.Now(), source, err != nil)
		s.mu.Unlock()
		return v
	}
}
func (s *Service) SearchCities(ctx context.Context, q string, limit int) ([]CityCandidate, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	out := SearchCuratedCities(q, limit)
	s.mu.Lock()
	enabled := s.cfg.Enabled
	g := s.o.Geocoder
	s.mu.Unlock()
	if !enabled || strings.TrimSpace(q) == "" || g == nil {
		return out, nil
	}
	more, err := g.SearchCities(ctx, q, limit)
	if err != nil {
		return out, nil
	}
	seen := map[string]bool{}
	merged := []CityCandidate{}
	for _, c := range append(out, more...) {
		c.Lat = RoundCoord(c.Lat)
		c.Lon = RoundCoord(c.Lon)
		c.Coords = FormatCoords(c.Lat, c.Lon)
		if ValidateConfigCoords(c.Coords) != nil {
			continue
		}
		key := c.Coords + "|" + strings.ToLower(strings.TrimSpace(c.Label))
		if !seen[key] {
			seen[key] = true
			merged = append(merged, c)
			if len(merged) == limit {
				break
			}
		}
	}
	return merged, nil
}
