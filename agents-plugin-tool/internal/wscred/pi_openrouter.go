package wscred

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrPiOpenRouterIneligible reports that a Pi slot's literal OpenRouter
// credential is present but may not be probed right now: its OAuth expiry
// has elapsed or is malformed. It is distinct from ErrNotConfigured so
// callers can keep the slot's identity while treating it as unverified.
// The error is sanitized and never carries credential or parser detail.
var ErrPiOpenRouterIneligible = errors.New("the Pi OpenRouter credential has expired or has an invalid expiry")

// piOpenRouterCredential is the in-memory literal Pi OpenRouter credential.
// refresh is retained only as a redaction secret so a value echoed by the
// usage endpoints can never surface in reset metadata; it is never used
// for probing, fingerprinting, or refreshing (Pi owns OAuth refresh).
type piOpenRouterCredential struct {
	literal string
	expiry  PiOpenRouterExpiry
	refresh string
}

func (c piOpenRouterCredential) redactionSecrets() []string {
	secrets := make([]string, 0, 2)
	if c.literal != "" {
		secrets = append(secrets, c.literal)
	}
	if strings.TrimSpace(c.refresh) != "" {
		secrets = append(secrets, strings.TrimSpace(c.refresh))
	}
	return secrets
}

// readPiOpenRouterLiteralKey reads only the literal OpenRouter credential
// stored in <dir>/auth.json: the api_key entry's "key" for type "api_key",
// or the access token for type "oauth". Missing fields and non-literal
// values (Pi "!command" or "$ENV" interpolation) yield an empty key: this
// reader never executes commands, expands environment variables, follows
// provider aliases, writes auth.json, or attempts an OAuth refresh.
// Errors never include the credential file contents.
func readPiOpenRouterLiteralKey(dir string) (string, error) {
	cred, err := readPiOpenRouterCredential(dir)
	if err != nil {
		return "", err
	}
	return cred.literal, nil
}

func readPiOpenRouterCredential(dir string) (piOpenRouterCredential, error) {
	if strings.TrimSpace(dir) == "" {
		return piOpenRouterCredential{}, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return piOpenRouterCredential{}, nil
		}
		return piOpenRouterCredential{}, fmt.Errorf("read pi auth.json: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return piOpenRouterCredential{}, errors.New("parse pi auth.json: invalid credential file")
	}
	return piOpenRouterCredentialFromDoc(doc)
}

// piOpenRouterLiteralKeyFromDoc extracts only the literal OpenRouter
// credential from an already-decoded auth.json document. It shares the
// literal-credential rules with readPiOpenRouterLiteralKey without opening
// the credential file again.
func piOpenRouterLiteralKeyFromDoc(doc map[string]json.RawMessage) (string, error) {
	cred, err := piOpenRouterCredentialFromDoc(doc)
	if err != nil {
		return "", err
	}
	return cred.literal, nil
}

// piOpenRouterCredentialFromDoc decodes the literal OpenRouter credential
// and, for OAuth entries, its non-secret expiry window from an
// already-decoded auth.json document. Identity is preserved even when the
// expiry is elapsed or malformed: the literal access still fingerprints,
// while the expiry reports that probing is not allowed.
func piOpenRouterCredentialFromDoc(doc map[string]json.RawMessage) (piOpenRouterCredential, error) {
	if doc == nil {
		return piOpenRouterCredential{}, errors.New("parse pi auth.json: invalid credential file")
	}
	rawEntry, ok := doc["openrouter"]
	if !ok || len(rawEntry) == 0 || string(rawEntry) == "null" {
		return piOpenRouterCredential{}, nil
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(rawEntry, &entry); err != nil || entry == nil {
		return piOpenRouterCredential{}, errors.New("parse pi auth.json: invalid openrouter credential")
	}
	var typ string
	if rawType, ok := entry["type"]; ok {
		if err := json.Unmarshal(rawType, &typ); err != nil {
			return piOpenRouterCredential{}, errors.New("parse pi auth.json: invalid openrouter credential")
		}
	}
	switch strings.TrimSpace(typ) {
	case "api_key":
		literal, err := piLiteralStringField(entry, "key")
		if err != nil {
			return piOpenRouterCredential{}, err
		}
		return piOpenRouterCredential{literal: literalPiSecretValue(literal)}, nil
	case "oauth":
		access, err := piLiteralStringField(entry, "access")
		if err != nil {
			return piOpenRouterCredential{}, err
		}
		cred := piOpenRouterCredential{literal: literalPiSecretValue(access)}
		if rawExpires, ok := entry["expires"]; ok {
			cred.expiry = parsePiOpenRouterExpiry(rawExpires)
		}
		// The refresh token is read solely so it can be redacted from
		// any upstream echo; a non-string refresh is ignored rather
		// than failing an otherwise readable OAuth entry.
		if refresh, err := piLiteralStringField(entry, "refresh"); err == nil {
			cred.refresh = refresh
		}
		return cred, nil
	default:
		return piOpenRouterCredential{}, nil
	}
}

// piLiteralStringField decodes one string field of a credential entry.
// A missing or null field yields "". A non-string field is a sanitized
// parse error carrying no file contents or parser detail.
func piLiteralStringField(entry map[string]json.RawMessage, field string) (string, error) {
	raw, ok := entry[field]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", errors.New("parse pi auth.json: invalid openrouter credential")
	}
	return value, nil
}

// literalPiSecretValue applies the literal-credential safety rules shared
// by api_key values and OAuth access tokens: trim surrounding space and
// reject empty values, Pi "!command" execution, and "$ENV" references.
func literalPiSecretValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "!") || strings.Contains(value, "$") {
		return ""
	}
	return value
}

// parsePiOpenRouterExpiry validates an OAuth "expires" field as an exact
// Unix-millisecond integer. Missing and null values leave the zero expiry
// (no recorded expiry). Any other present value that is not an exact
// integer millisecond count is recorded as invalid, preserving identity
// while forbidding probing. Parsing never widens through float64 for the
// integer form, so the largest exact millisecond count (the
// no-expiry sentinel 9007199254740991) is preserved without narrowing.
func parsePiOpenRouterExpiry(raw json.RawMessage) PiOpenRouterExpiry {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return PiOpenRouterExpiry{}
	}
	if millis, ok := exactUnixMillis(text); ok {
		return PiOpenRouterExpiry{millis: millis, present: true}
	}
	return PiOpenRouterExpiry{present: true, invalid: true}
}

func exactUnixMillis(text string) (int64, bool) {
	if millis, err := strconv.ParseInt(text, 10, 64); err == nil {
		return millis, true
	}
	// Accept only exact integral values written with a decimal point or
	// exponent (for example 1700000000000.0 or 1.7e12). Bound the input
	// and exponent so a hostile token cannot force huge allocations.
	if len(text) > 64 {
		return 0, false
	}
	if idx := strings.IndexAny(text, "eE"); idx >= 0 {
		exp := strings.TrimLeft(text[idx+1:], "+-")
		exp = strings.TrimLeft(exp, "0")
		if len(exp) > 3 {
			return 0, false
		}
	}
	rat, ok := new(big.Rat).SetString(text)
	if !ok || !rat.IsInt() {
		return 0, false
	}
	num := rat.Num()
	if !num.IsInt64() {
		return 0, false
	}
	return num.Int64(), true
}

// ReadPiOpenRouterFingerprint returns the non-secret fingerprint of the
// literal OpenRouter credential in <dir>/auth.json: the trimmed api_key
// for type "api_key", or the trimmed OAuth access token for type "oauth".
// It returns "" when the file or an eligible literal credential is absent.
// Identity is preserved even when an OAuth expiry has elapsed or is
// malformed; probe eligibility is reported separately. Malformed files
// return a sanitized error that carries no key material.
func ReadPiOpenRouterFingerprint(dir string) (string, error) {
	cred, err := readPiOpenRouterCredential(dir)
	if err != nil {
		return "", err
	}
	return OpenRouterFingerprint(cred.literal), nil
}

// ProbePiOpenRouterUsage re-reads the slot's native auth.json, checks that
// the literal credential still matches expectedFingerprint, and checks its
// expiry against the store clock. Only then does it probe OpenRouter with
// the store's injectable transport. A present-but-ineligible credential
// (elapsed or malformed OAuth expiry) yields ErrPiOpenRouterIneligible
// with no network call. The credential stays inside wscred and no key
// material escapes in the snapshot or an error; auth.json is never written.
func (s *Store) ProbePiOpenRouterUsage(ctx context.Context, dir, expectedFingerprint string) (OpenRouterUsageSnapshot, error) {
	cred, err := readPiOpenRouterCredential(dir)
	if err != nil {
		return OpenRouterUsageSnapshot{}, err
	}
	if cred.literal == "" {
		return OpenRouterUsageSnapshot{}, ErrNotConfigured
	}
	fingerprint := OpenRouterFingerprint(cred.literal)
	if fingerprint == "" || fingerprint != expectedFingerprint {
		return OpenRouterUsageSnapshot{}, ErrOpenRouterFingerprintMismatch
	}
	s.mu.Lock()
	transport, nowFn := s.openRouterProbeRuntimeLocked()
	s.mu.Unlock()
	if !cred.expiry.Allows(nowFn()) {
		return OpenRouterUsageSnapshot{}, ErrPiOpenRouterIneligible
	}
	return probeOpenRouterUsageWithKey(ctx, transport, nowFn, cred.literal, cred.redactionSecrets())
}
