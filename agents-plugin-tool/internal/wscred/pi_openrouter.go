package wscred

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// readPiOpenRouterLiteralKey reads only the literal OpenRouter api_key stored
// in <dir>/auth.json. OAuth entries, missing fields, and non-literal values
// (Pi "!command" or "$ENV" interpolation) yield an empty key: this reader
// never executes commands, expands environment variables, or follows provider
// aliases. Errors never include the credential file contents.
func readPiOpenRouterLiteralKey(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("read pi auth.json: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return "", errors.New("parse pi auth.json: invalid credential file")
	}
	return piOpenRouterLiteralKeyFromDoc(doc)
}

// piOpenRouterLiteralKeyFromDoc extracts only the literal OpenRouter api_key
// from an already-decoded auth.json document. It shares the literal-key rules
// with readPiOpenRouterLiteralKey without opening the credential file again.
func piOpenRouterLiteralKeyFromDoc(doc map[string]json.RawMessage) (string, error) {
	if doc == nil {
		return "", errors.New("parse pi auth.json: invalid credential file")
	}
	rawEntry, ok := doc["openrouter"]
	if !ok || len(rawEntry) == 0 || string(rawEntry) == "null" {
		return "", nil
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(rawEntry, &entry); err != nil || entry == nil {
		return "", errors.New("parse pi auth.json: invalid openrouter credential")
	}
	var typ string
	if rawType, ok := entry["type"]; ok {
		if err := json.Unmarshal(rawType, &typ); err != nil {
			return "", errors.New("parse pi auth.json: invalid openrouter credential")
		}
	}
	if strings.TrimSpace(typ) != "api_key" {
		return "", nil
	}
	rawKey, ok := entry["key"]
	if !ok || len(rawKey) == 0 || string(rawKey) == "null" {
		return "", nil
	}
	var key string
	if err := json.Unmarshal(rawKey, &key); err != nil {
		return "", errors.New("parse pi auth.json: invalid openrouter credential")
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.HasPrefix(key, "!") || strings.Contains(key, "$") {
		return "", nil
	}
	return key, nil
}

// ReadPiOpenRouterFingerprint returns the non-secret fingerprint of the
// literal OpenRouter api_key in <dir>/auth.json, or "" when the file or an
// eligible api_key credential is absent. Malformed files return a sanitized
// error that carries no key material.
func ReadPiOpenRouterFingerprint(dir string) (string, error) {
	key, err := readPiOpenRouterLiteralKey(dir)
	if err != nil {
		return "", err
	}
	return OpenRouterFingerprint(key), nil
}

// ProbePiOpenRouterUsage re-reads the slot's native auth.json, checks that the
// literal key still matches expectedFingerprint, and only then probes
// OpenRouter with the store's injectable transport. The key stays inside
// wscred and no key material escapes in the snapshot or an error.
func (s *Store) ProbePiOpenRouterUsage(ctx context.Context, dir, expectedFingerprint string) (OpenRouterUsageSnapshot, error) {
	key, err := readPiOpenRouterLiteralKey(dir)
	if err != nil {
		return OpenRouterUsageSnapshot{}, err
	}
	if key == "" {
		return OpenRouterUsageSnapshot{}, ErrNotConfigured
	}
	if OpenRouterFingerprint(key) != expectedFingerprint {
		return OpenRouterUsageSnapshot{}, ErrOpenRouterFingerprintMismatch
	}
	s.mu.Lock()
	transport, nowFn := s.openRouterProbeRuntimeLocked()
	s.mu.Unlock()
	return probeOpenRouterUsageWithKey(ctx, transport, nowFn, key)
}
