package wscred

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PiOpenRouterSummary is the non-secret OpenRouter verification and balance
// summary for one Pi slot's credential. It is rendered from daemon
// memory only and never carries key material.
type PiOpenRouterSummary struct {
	Verification      string   `json:"verification"`
	CheckedAt         int64    `json:"checked_at,omitempty"`
	Balance           *float64 `json:"balance,omitempty"`
	LimitRemaining    *float64 `json:"limit_remaining,omitempty"`
	LimitReset        string   `json:"limit_reset,omitempty"`
	ResetsAt          string   `json:"resets_at,omitempty"`
	CreditsRestricted bool     `json:"credits_restricted,omitempty"`
}

// PiSlotProvider is the non-secret summary of one stored Pi credential.
type PiSlotProvider struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Name is the catalog display name, filled by the dashboard (never read from auth.json).
	Name string `json:"name,omitempty"`
	// OpenRouter is the additive verification/balance summary filled by
	// the dashboard from memory.
	OpenRouter *PiOpenRouterSummary `json:"openrouter,omitempty"`
}

// PiSlotSnapshot is the non-secret provider list plus the OpenRouter
// identity and expiry of one Pi slot's auth.json. The fingerprint stays server-side.
type PiSlotSnapshot struct {
	Providers        []PiSlotProvider
	Fingerprint      string
	OpenRouterExpiry PiOpenRouterExpiry `json:"-"`
}

// PiOpenRouterExpiry keeps the credential's probe window separate from its
// fingerprint. The zero value permits probing a key with no recorded expiry.
type PiOpenRouterExpiry struct {
	millis  int64
	present bool
	invalid bool
}

// Allows reports whether a literal credential may be probed at now. Callers
// must also require a nonempty fingerprint, even when expiry is absent.
func (e PiOpenRouterExpiry) Allows(now time.Time) bool {
	return !e.invalid && (!e.present || e.millis > now.UnixMilli())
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
	snap, err := ReadPiSlotSnapshot(dir)
	if err != nil {
		return nil, err
	}
	return snap.Providers, nil
}

// ReadPiSlotSnapshot reads the provider summary and the literal OpenRouter
// credential fingerprint and expiry from <dir>/auth.json. The fingerprint
// covers both api_key values and OAuth access tokens and is preserved even
// when the OAuth expiry is elapsed or malformed; OpenRouterExpiry reports
// probe eligibility separately. Missing files yield an empty snapshot;
// errors remain sanitized.
func ReadPiSlotSnapshot(dir string) (PiSlotSnapshot, error) {
	if strings.TrimSpace(dir) == "" {
		return PiSlotSnapshot{}, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PiSlotSnapshot{}, nil
		}
		return PiSlotSnapshot{}, fmt.Errorf("read pi auth.json: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return PiSlotSnapshot{}, fmt.Errorf("parse pi auth.json: %w", err)
	}
	providers := make([]PiSlotProvider, 0, len(doc))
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
		providers = append(providers, PiSlotProvider{ID: id, Type: t.Type})
	}
	if len(providers) == 0 {
		return PiSlotSnapshot{}, nil
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i].ID < providers[j].ID })
	// Provider listing preserves the pre-existing contract for every stored
	// credential type; an unreadable or non-literal OpenRouter credential
	// simply yields an empty fingerprint instead of hiding unrelated
	// providers. Parse the literal OpenRouter entry from the already-decoded
	// document so one snapshot never pairs two auth.json revisions.
	fingerprint := ""
	var expiry PiOpenRouterExpiry
	if cred, err := piOpenRouterCredentialFromDoc(doc); err == nil {
		fingerprint = OpenRouterFingerprint(cred.literal)
		expiry = cred.expiry
	}
	return PiSlotSnapshot{Providers: providers, Fingerprint: fingerprint, OpenRouterExpiry: expiry}, nil
}
