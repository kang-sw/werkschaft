package wsagent

import (
	"encoding/json"
	"strings"
)

// pirpcRedact also covers a key quoted inside a JSON diagnostic.
func pirpcRedact(value, key string) string {
	if key == "" {
		return value
	}
	quoted, _ := json.Marshal(key)
	value = strings.ReplaceAll(value, string(quoted[1:len(quoted)-1]), "[REDACTED]")
	return strings.ReplaceAll(value, key, "[REDACTED]")
}
