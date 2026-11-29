package wscred

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PiSlotProvider is the non-secret summary of one stored Pi credential.
type PiSlotProvider struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Name is the catalog display name, filled by the dashboard (never read from auth.json).
	Name string `json:"name,omitempty"`
}

// piStoredCredentialType decodes only the "type" discriminator of an auth.json
// entry so no secret field (key, access, refresh, env) is ever materialized
// into a returned value.
type piStoredCredentialType struct {
	Type string `json:"type"`
}

// ReadPiSlotProviders lists the providers stored in <dir>/auth.json together
// with their credential type ("api_key" or "oauth"), sorted by ID. It returns
// nil, nil when auth.json does not exist. Empty entries, entries that are not
// objects and entries with another type are ignored.
func ReadPiSlotProviders(dir string) ([]PiSlotProvider, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read pi auth.json: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse pi auth.json: %w", err)
	}
	out := make([]PiSlotProvider, 0, len(doc))
	for id, entry := range doc {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		var t piStoredCredentialType
		if json.Unmarshal(entry, &t) != nil {
			continue
		}
		if t.Type != "api_key" && t.Type != "oauth" {
			continue
		}
		out = append(out, PiSlotProvider{ID: id, Type: t.Type})
	}
	if len(out) == 0 {
		return nil, nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
