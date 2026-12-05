package wsweather

import (
	"os"
	"strings"
)

func DetectHostTimezone() string {
	if e, ok := LookupTimezone(strings.TrimPrefix(os.Getenv("TZ"), ":")); ok {
		return e.Timezone
	}
	return detectOSTimezone()
}
