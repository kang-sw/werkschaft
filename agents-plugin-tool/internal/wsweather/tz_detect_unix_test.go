//go:build !windows

package wsweather

import "testing"

func TestUnixTimezoneParsing(t *testing.T) {
	if timezoneFromPath("/usr/share/zoneinfo/Asia/Seoul") != "Asia/Seoul" || timezoneFromFile([]byte("Europe/Paris\n")) != "Europe/Paris" || timezoneFromPath("/tmp/unknown") != "" {
		t.Fatal("timezone parsing")
	}
}
