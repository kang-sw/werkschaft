package wsdashboard

import "github.com/kang-sw/devenv/internal/wsweather"

const (
	ConfigKeyWeatherEnabled      = "dashboard.weather_enabled"
	ConfigKeyWeatherLocationMode = "dashboard.weather_location_mode"
	ConfigKeyWeatherCity         = "dashboard.weather_city"
	ConfigKeyWeatherCoords       = "dashboard.weather_coords"
	ConfigKeyWeatherProvider     = "dashboard.weather_provider"
)

func IsWeatherConfigKey(key string) bool {
	switch key {
	case ConfigKeyWeatherEnabled, ConfigKeyWeatherLocationMode, ConfigKeyWeatherCity, ConfigKeyWeatherCoords, ConfigKeyWeatherProvider:
		return true
	}
	return false
}
func DefaultWeatherConfig() wsweather.Config { return (wsweather.Config{}).Normalized() }

func (d *Daemon) refreshWeather() error {
	if d.config == nil || d.config.LoadWeather == nil {
		return nil
	}
	cfg, err := d.config.LoadWeather()
	if err != nil {
		return err
	}
	d.weather.Configure(cfg)
	d.weatherEnabled.Store(cfg.Enabled)
	return nil
}
