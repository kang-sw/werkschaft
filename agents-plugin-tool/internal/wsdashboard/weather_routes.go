package wsdashboard

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsweather"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func weatherJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
func (d *Daemon) handleWeatherState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !configRouteMethod(w, r, http.MethodGet) {
		return
	}
	if !localBrowseViewer(r) {
		writeConfigError(w, configForbidden)
		return
	}
	weatherJSON(w, d.weather.State(r.Context(), r.URL.Query().Get("tz")))
}
func (d *Daemon) handleWeatherRefresh(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	if local, own := TrustedWrite(r); !local || !own {
		writeConfigError(w, configForbidden)
		return
	}
	hint := r.URL.Query().Get("tz")
	var body struct {
		TZ string `json:"tz"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeConfigError(w, badConfigRequest)
		return
	}
	if strings.TrimSpace(string(raw)) != "" && json.Unmarshal(raw, &body) != nil {
		writeConfigError(w, badConfigRequest)
		return
	}
	if hint == "" {
		hint = body.TZ
	}
	weatherJSON(w, d.weather.Refresh(r.Context(), hint))
}
func (d *Daemon) handleWeatherCities(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !configRouteMethod(w, r, http.MethodGet) {
		return
	}
	if !localBrowseViewer(r) {
		writeConfigError(w, configForbidden)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	cities, err := d.weather.SearchCities(r.Context(), r.URL.Query().Get("q"), limit)
	if err != nil {
		writeConfigError(w, configUnavailable)
		return
	}
	if cities == nil {
		cities = []wsweather.CityCandidate{}
	}
	enabled := d.weatherEnabled.Load()
	weatherJSON(w, struct {
		Cities  []wsweather.CityCandidate `json:"cities"`
		Enabled bool                      `json:"enabled"`
	}{cities, enabled})
}
