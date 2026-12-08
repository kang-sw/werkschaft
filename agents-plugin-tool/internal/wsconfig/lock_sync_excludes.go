package wsconfig

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// ParseLockSyncExcludes validates a JSON array with the remote sync grammar.
func ParseLockSyncExcludes(raw string) ([]string, error) {
	if !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return nil, fmt.Errorf("%s must be a JSON string array", wslockremote.SyncExcludesConfigKey)
	}
	var values []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		var pattern string
		if string(value) == "null" {
			return nil, fmt.Errorf("exclude must be a string")
		}
		if err := json.Unmarshal(value, &pattern); err != nil {
			return nil, err
		}
		out = append(out, pattern)
	}
	return out, wslockremote.ValidateExcludes(out)
}

// LockSyncExcludes unions all file layers and the profile in sorted order.
// Empty narrower layers retain inherited patterns.
func LockSyncExcludes(opts Options, profile []string) ([]string, error) {
	layers, err := FileLayers(opts)
	if err != nil {
		return nil, err
	}
	unique := map[string]bool{}
	for _, pattern := range profile {
		unique[pattern] = true
	}
	for _, scope := range []Scope{ScopeGlobal, ScopeRepo, ScopeProject} {
		if raw, ok := layers[scope].Overrides[wslockremote.SyncExcludesConfigKey]; ok {
			patterns, err := ParseLockSyncExcludes(raw)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", scope, wslockremote.SyncExcludesConfigKey, err)
			}
			for _, pattern := range patterns {
				unique[pattern] = true
			}
		}
	}
	out := make([]string, 0, len(unique))
	for pattern := range unique {
		out = append(out, pattern)
	}
	sort.Strings(out)
	return out, wslockremote.ValidateExcludes(out)
}
