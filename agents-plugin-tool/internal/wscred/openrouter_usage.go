package wscred

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	openRouterKeyURL     = "https://openrouter.ai/api/v1/key"
	openRouterCreditsURL = "https://openrouter.ai/api/v1/credits"
	openRouterMaxBytes   = 256 << 10
)

// ErrOpenRouterFingerprintMismatch reports that the key material no longer
// matches the fingerprint the caller expected to probe.
var ErrOpenRouterFingerprintMismatch = errors.New("the OpenRouter API key identity changed")

// OpenRouterFingerprint returns the lowercase SHA-256 hex of the trimmed API
// key. An empty or whitespace-only key is unattributed and returns "".
func OpenRouterFingerprint(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// OpenRouterKeyLimits holds safe per-key spend and limit figures returned by
// GET https://openrouter.ai/api/v1/key.
type OpenRouterKeyLimits struct {
	Limit          *float64 `json:"limit,omitempty"`
	LimitRemaining *float64 `json:"limit_remaining,omitempty"`
	LimitReset     string   `json:"limit_reset,omitempty"`
	ResetsAt       string   `json:"resets_at,omitempty"`
	Usage          *float64 `json:"usage,omitempty"`
	UsageDaily     *float64 `json:"usage_daily,omitempty"`
	UsageWeekly    *float64 `json:"usage_weekly,omitempty"`
	UsageMonthly   *float64 `json:"usage_monthly,omitempty"`
	IsFreeTier     bool     `json:"is_free_tier,omitempty"`
}

// OpenRouterCredits holds account-level credit figures returned by
// GET https://openrouter.ai/api/v1/credits when permitted.
type OpenRouterCredits struct {
	TotalCredits float64 `json:"total_credits"`
	TotalUsage   float64 `json:"total_usage"`
}

// OpenRouterUsageSnapshot is the combined safe result of probing OpenRouter's
// /api/v1/key and /api/v1/credits endpoints. No API key or raw upstream body
// ever leaves wscred.
type OpenRouterUsageSnapshot struct {
	Key               *OpenRouterKeyLimits `json:"key,omitempty"`
	Credits           *OpenRouterCredits   `json:"credits,omitempty"`
	KeyStatus         int                  `json:"key_status,omitempty"`
	CreditsStatus     int                  `json:"credits_status,omitempty"`
	CreditsRestricted bool                 `json:"credits_restricted,omitempty"`
	AsOf              int64                `json:"as_of,omitempty"`
}

// OpenRouterUsageMeta returns non-secret OpenRouter configuration metadata from
// memory (zero disk I/O after the store's initial load).
func (s *Store) OpenRouterUsageMeta() (configured bool, masked string, rejected bool, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadLocked(false) != nil {
		return false, "", false, s.openRouterGeneration
	}
	entry, ok := s.keys[ProviderOpenRouter]
	if !ok {
		return false, "", false, s.openRouterGeneration
	}
	p, _ := s.lookupProvider(ProviderOpenRouter)
	v := entry.verificationStatus()
	return true, Mask(p, entry.APIKey), v.State == "rejected", s.openRouterGeneration
}

// OpenRouterUsageFingerprint returns the shared OpenRouter key fingerprint and
// the key/verification publication generation under the store lock. An absent
// key returns "" (unattributed).
func (s *Store) OpenRouterUsageFingerprint() (fingerprint string, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadLocked(false) != nil {
		return "", s.openRouterGeneration
	}
	entry, ok := s.keys[ProviderOpenRouter]
	if !ok {
		return "", s.openRouterGeneration
	}
	return OpenRouterFingerprint(entry.APIKey), s.openRouterGeneration
}

// openRouterProbeRuntimeLocked returns the injectable probe transport and
// clock; callers hold s.mu.
func (s *Store) openRouterProbeRuntimeLocked() (http.RoundTripper, func() time.Time) {
	transport := s.openRouterTransport
	if transport == nil {
		transport = openRouterHTTPTransport
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	return transport, nowFn
}

// ProbeSharedOpenRouterUsage atomically snapshots the shared OpenRouter key
// only when it still matches expectedFingerprint. The key never leaves wscred.
func (s *Store) ProbeSharedOpenRouterUsage(ctx context.Context, expectedFingerprint string) (OpenRouterUsageSnapshot, error) {
	s.mu.Lock()
	if err := s.loadLocked(false); err != nil {
		s.mu.Unlock()
		return OpenRouterUsageSnapshot{}, err
	}
	entry, ok := s.keys[ProviderOpenRouter]
	if !ok {
		s.mu.Unlock()
		return OpenRouterUsageSnapshot{}, ErrNotConfigured
	}
	if OpenRouterFingerprint(entry.APIKey) != expectedFingerprint {
		s.mu.Unlock()
		return OpenRouterUsageSnapshot{}, ErrOpenRouterFingerprintMismatch
	}
	transport, nowFn := s.openRouterProbeRuntimeLocked()
	key := entry.APIKey
	s.mu.Unlock()
	return probeOpenRouterUsageWithKey(ctx, transport, nowFn, key, []string{key})
}

// ProbeOpenRouterUsage queries /api/v1/key and, when /key returns 2xx, also
// queries /api/v1/credits. A /credits 401/403 never marks the key rejected and
// never returns ErrOpenRouterKeyRejected: key validity remains anchored on
// /api/v1/key 2xx.
func (s *Store) ProbeOpenRouterUsage(ctx context.Context) (OpenRouterUsageSnapshot, error) {
	s.mu.Lock()
	if err := s.loadLocked(false); err != nil {
		s.mu.Unlock()
		return OpenRouterUsageSnapshot{}, err
	}
	entry, ok := s.keys[ProviderOpenRouter]
	if !ok {
		s.mu.Unlock()
		return OpenRouterUsageSnapshot{}, ErrNotConfigured
	}
	transport, nowFn := s.openRouterProbeRuntimeLocked()
	key := entry.APIKey
	s.mu.Unlock()
	return probeOpenRouterUsageWithKey(ctx, transport, nowFn, key, []string{key})
}

func probeOpenRouterUsageWithKey(ctx context.Context, transport http.RoundTripper, nowFn func() time.Time, apiKey string, redactionSecrets []string) (OpenRouterUsageSnapshot, error) {
	client := &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	snap := OpenRouterUsageSnapshot{AsOf: nowFn().UnixMilli()}

	keyStatus, keyRaw, err := fetchOpenRouterJSON(ctx, client, openRouterKeyURL, apiKey)
	snap.KeyStatus = keyStatus
	if err != nil {
		return snap, err
	}
	if keyStatus == http.StatusUnauthorized || keyStatus == http.StatusForbidden {
		return snap, ErrOpenRouterKeyRejected
	}
	if keyStatus < 200 || keyStatus >= 300 {
		return snap, errors.New("OpenRouter key usage unavailable")
	}
	if parsed, ok := parseOpenRouterKeyLimits(keyRaw, redactionSecrets); ok {
		snap.Key = parsed
	}

	creditsStatus, creditsRaw, creditsErr := fetchOpenRouterJSON(ctx, client, openRouterCreditsURL, apiKey)
	snap.CreditsStatus = creditsStatus
	if creditsErr == nil {
		switch {
		case creditsStatus >= 200 && creditsStatus < 300:
			if parsed, ok := parseOpenRouterCredits(creditsRaw); ok {
				snap.Credits = parsed
			}
		case creditsStatus == http.StatusUnauthorized || creditsStatus == http.StatusForbidden:
			// Non-management inference keys commonly receive 401/403 from /credits.
			// Never reject or fail the probe when /key already returned 2xx.
			snap.CreditsRestricted = true
		}
	}
	return snap, nil
}

func fetchOpenRouterJSON(ctx context.Context, client *http.Client, endpoint, apiKey string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, nil, errors.New("invalid OpenRouter endpoint")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, errors.New("could not reach OpenRouter")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, openRouterMaxBytes+1))
	if err != nil || len(raw) > openRouterMaxBytes {
		return resp.StatusCode, nil, errors.New("OpenRouter returned an unreadable response")
	}
	return resp.StatusCode, raw, nil
}

func sanitizeNonNegFloat(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 {
		return nil
	}
	cp := *v
	return &cp
}

func sanitizeFiniteFloat(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	cp := *v
	return &cp
}

// parseOpenRouterKeyLimits decodes the safe per-key figures from a
// /api/v1/key body. Reset metadata is decoded tolerantly per field so a
// malformed reset value never discards known monetary numbers: a valid
// nonempty direct limit_reset / resets_at wins, and each field
// independently falls back to effective_budget.reset_interval /
// effective_budget.resets_at when the direct value is absent, null,
// empty, or invalid. Timestamps must validate as RFC3339; cadence
// strings are retained as forward-compatible nonempty text. A reset
// value containing any redaction secret (the probed access token or,
// for OAuth, the refresh token held only for this purpose) is treated
// as invalid and never surfaces. Monetary figures are taken only from
// the direct fields; effective_budget supplies reset metadata alone.
func parseOpenRouterKeyLimits(raw []byte, redactionSecrets []string) (*OpenRouterKeyLimits, bool) {
	var envelope struct {
		Data *struct {
			Limit           *float64        `json:"limit"`
			LimitRemaining  *float64        `json:"limit_remaining"`
			LimitReset      json.RawMessage `json:"limit_reset"`
			ResetsAt        json.RawMessage `json:"resets_at"`
			EffectiveBudget json.RawMessage `json:"effective_budget"`
			Usage           *float64        `json:"usage"`
			UsageDaily      *float64        `json:"usage_daily"`
			UsageWeekly     *float64        `json:"usage_weekly"`
			UsageMonthly    *float64        `json:"usage_monthly"`
			IsFreeTier      bool            `json:"is_free_tier"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Data == nil {
		return nil, false
	}
	d := envelope.Data
	var budget struct {
		ResetInterval json.RawMessage `json:"reset_interval"`
		ResetsAt      json.RawMessage `json:"resets_at"`
	}
	if len(d.EffectiveBudget) > 0 {
		// A malformed effective_budget simply yields no fallback; it
		// must never affect the directly reported figures.
		_ = json.Unmarshal(d.EffectiveBudget, &budget)
	}
	limitReset := validResetCadence(d.LimitReset, redactionSecrets)
	if limitReset == "" {
		limitReset = validResetCadence(budget.ResetInterval, redactionSecrets)
	}
	resetsAt := validResetTimestamp(d.ResetsAt, redactionSecrets)
	if resetsAt == "" {
		resetsAt = validResetTimestamp(budget.ResetsAt, redactionSecrets)
	}
	return &OpenRouterKeyLimits{
		Limit:          sanitizeNonNegFloat(d.Limit),
		LimitRemaining: sanitizeFiniteFloat(d.LimitRemaining),
		LimitReset:     limitReset,
		ResetsAt:       resetsAt,
		Usage:          sanitizeNonNegFloat(d.Usage),
		UsageDaily:     sanitizeNonNegFloat(d.UsageDaily),
		UsageWeekly:    sanitizeNonNegFloat(d.UsageWeekly),
		UsageMonthly:   sanitizeNonNegFloat(d.UsageMonthly),
		IsFreeTier:     d.IsFreeTier,
	}, true
}

// resetMetadataString extracts one reset string field. Non-string,
// null, absent, blank, and secret-bearing values are all invalid.
func resetMetadataString(raw json.RawMessage, redactionSecrets []string) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	for _, secret := range redactionSecrets {
		secret = strings.TrimSpace(secret)
		if secret != "" && strings.Contains(value, secret) {
			return "", false
		}
	}
	return value, true
}

func validResetCadence(raw json.RawMessage, redactionSecrets []string) string {
	value, ok := resetMetadataString(raw, redactionSecrets)
	if !ok {
		return ""
	}
	return value
}

func validResetTimestamp(raw json.RawMessage, redactionSecrets []string) string {
	value, ok := resetMetadataString(raw, redactionSecrets)
	if !ok {
		return ""
	}
	if !strictRFC3339Timestamp(value) {
		return ""
	}
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return ""
	}
	return value
}

func strictRFC3339Timestamp(value string) bool {
	if len(value) < len("2006-01-02T15:04:05Z") ||
		value[4] != '-' || value[7] != '-' || value[10] != 'T' ||
		value[13] != ':' || value[16] != ':' {
		return false
	}
	for _, index := range []int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18} {
		if !isASCIIDigit(value[index]) {
			return false
		}
	}

	suffix := 19
	if value[suffix] == '.' {
		suffix++
		fractionStart := suffix
		for suffix < len(value) && isASCIIDigit(value[suffix]) {
			suffix++
		}
		if suffix == fractionStart {
			return false
		}
	}
	if suffix >= len(value) {
		return false
	}
	if value[suffix] == 'Z' {
		return suffix == len(value)-1
	}
	if value[suffix] != '+' && value[suffix] != '-' {
		return false
	}
	if len(value)-suffix != len("+00:00") || value[suffix+3] != ':' ||
		!isASCIIDigit(value[suffix+1]) || !isASCIIDigit(value[suffix+2]) ||
		!isASCIIDigit(value[suffix+4]) || !isASCIIDigit(value[suffix+5]) {
		return false
	}
	hour := int(value[suffix+1]-'0')*10 + int(value[suffix+2]-'0')
	minute := int(value[suffix+4]-'0')*10 + int(value[suffix+5]-'0')
	return hour <= 23 && minute <= 59
}

func isASCIIDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

func parseOpenRouterCredits(raw []byte) (*OpenRouterCredits, bool) {
	var envelope struct {
		Data *struct {
			TotalCredits *float64 `json:"total_credits"`
			TotalUsage   *float64 `json:"total_usage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Data == nil {
		return nil, false
	}
	tc := sanitizeNonNegFloat(envelope.Data.TotalCredits)
	tu := sanitizeNonNegFloat(envelope.Data.TotalUsage)
	if tc == nil || tu == nil {
		return nil, false
	}
	return &OpenRouterCredits{
		TotalCredits: *tc,
		TotalUsage:   *tu,
	}, true
}
