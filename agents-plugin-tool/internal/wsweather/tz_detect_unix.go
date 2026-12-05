//go:build !windows

package wsweather

import (
	"os"
	"path/filepath"
	"strings"
)

func timezoneFromPath(p string) string {
	_, z, ok := strings.Cut(filepath.ToSlash(p), "zoneinfo/")
	if ok {
		if e, found := LookupTimezone(z); found {
			return e.Timezone
		}
	}
	return ""
}
func timezoneFromFile(b []byte) string {
	if e, ok := LookupTimezone(strings.TrimSpace(string(b))); ok {
		return e.Timezone
	}
	return ""
}
func detectOSTimezone() string {
	if p, e := filepath.EvalSymlinks("/etc/localtime"); e == nil {
		if z := timezoneFromPath(p); z != "" {
			return z
		}
	}
	b, _ := os.ReadFile("/etc/timezone")
	return timezoneFromFile(b)
}
