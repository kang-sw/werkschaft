package wscred

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	extensionPluginsKey             = "plugins"
	extensionConfigSecretsKey       = "config_secrets"
	extensionRuntimeSessionKey      = "runtime_session"
	extensionWebhookSecretKey       = "webhook_secret"
	extensionUpdatedAtKey           = "updated_at"
	extensionWebhookSecretBytes     = 32 // 256-bit secret encoded as 64 lowercase hex chars
	maxExtensionConfigSecretBytes   = 64 << 10
	maxExtensionRuntimeSessionBytes = 256 << 10
	maxExtensionPluginSecretKeys    = 64
)

var (
	extensionPluginIDRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	extensionConfigSecretKeyRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

// ExtensionPluginSecretStatus is the redacted display state of one user-managed
// config_secrets key for an extension plugin. It never carries raw secret text.
type ExtensionPluginSecretStatus struct {
	Key        string `json:"key"`
	Configured bool   `json:"configured"`
	Masked     string `json:"masked,omitempty"`
}

// ExtensionPluginAuthStatus is the redacted 2-tier credential summary for one
// extension plugin, safe to expose to dashboard views and diagnostics.
type ExtensionPluginAuthStatus struct {
	PluginID          string                        `json:"plugin_id"`
	ConfigSecrets     []ExtensionPluginSecretStatus `json:"config_secrets"`
	HasRuntimeSession bool                          `json:"has_runtime_session"`
	HasWebhookSecret  bool                          `json:"has_webhook_secret,omitempty"`
	UpdatedAt         string                        `json:"updated_at,omitempty"`
}

// ExtensionPluginConfigSecrets returns a copy of the user-edited static
// config_secrets tier for pluginID. Reads from memory after the store's lazy
// single load.
func (s *Store) ExtensionPluginConfigSecrets(pluginID string) (map[string]Secret, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	rawSecrets := s.doc.extensionPluginConfigSecrets(pluginID)
	out := make(map[string]Secret, len(rawSecrets))
	for k, v := range rawSecrets {
		out[k] = NewSecret(v)
	}
	return out, nil
}

// ExtensionPluginConfigSecretStatuses returns the sorted redacted display state
// of every configured config_secrets key for pluginID.
func (s *Store) ExtensionPluginConfigSecretStatuses(pluginID string) ([]ExtensionPluginSecretStatus, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	return buildExtensionPluginSecretStatuses(s.doc.extensionPluginConfigSecrets(pluginID)), nil
}

// ExtensionPluginAuthStatus returns the redacted 2-tier auth summary for
// pluginID without exposing any secret or session payload.
func (s *Store) ExtensionPluginAuthStatus(pluginID string) (ExtensionPluginAuthStatus, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return ExtensionPluginAuthStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return ExtensionPluginAuthStatus{}, err
	}
	pluginObj := s.doc.extensionPluginRaw(pluginID)
	secrets := decodeStringMap(pluginObj[extensionConfigSecretsKey])
	sessRaw, hasSess := pluginObj[extensionRuntimeSessionKey]
	if hasSess {
		sessMap := decodeAnyObject(sessRaw)
		hasSess = len(sessMap) > 0
	}
	var webhookSecret string
	if rawWebhook, ok := pluginObj[extensionWebhookSecretKey]; ok {
		_ = json.Unmarshal(rawWebhook, &webhookSecret)
	}
	var updatedAt string
	if rawUpdated, ok := pluginObj[extensionUpdatedAtKey]; ok {
		_ = json.Unmarshal(rawUpdated, &updatedAt)
	}
	return ExtensionPluginAuthStatus{
		PluginID:          pluginID,
		ConfigSecrets:     buildExtensionPluginSecretStatuses(secrets),
		HasRuntimeSession: hasSess,
		HasWebhookSecret:  strings.TrimSpace(webhookSecret) != "",
		UpdatedAt:         updatedAt,
	}, nil
}

// SetExtensionPluginConfigSecret writes one key in the user-edited tier-1
// config_secrets map for pluginID while keeping schema_version at 1 and
// preserving runtime_session, other plugins, source_tokens, providers, and
// unknown fields. Adapters must never call this method.
func (s *Store) SetExtensionPluginConfigSecret(pluginID, key string, value Secret) (bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return false, err
	}
	if err := validateExtensionConfigSecretKey(key); err != nil {
		return false, err
	}
	rawVal := value.Reveal()
	if err := validateExtensionConfigSecretValue(rawVal); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	cur := s.doc.extensionPluginConfigSecrets(pluginID)
	if existing, ok := cur[key]; ok && existing == rawVal {
		return false, nil
	}
	if _, exists := cur[key]; !exists && len(cur) >= maxExtensionPluginSecretKeys {
		return false, fmt.Errorf("extension plugin %q exceeds %d config_secrets keys", pluginID, maxExtensionPluginSecretKeys)
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	pluginObj := decodeRawObject(pluginsObj[pluginID])
	secretsObj := decodeRawObject(pluginObj[extensionConfigSecretsKey])

	encodedVal, err := json.Marshal(rawVal)
	if err != nil {
		return false, errors.New("encode extension config secret")
	}
	secretsObj[key] = encodedVal
	rawSecrets, err := json.Marshal(secretsObj)
	if err != nil {
		return false, errors.New("encode extension config secrets")
	}
	pluginObj[extensionConfigSecretsKey] = rawSecrets
	rawUpdated, err := json.Marshal(s.now().UTC().Format(time.RFC3339))
	if err != nil {
		return false, err
	}
	pluginObj[extensionUpdatedAtKey] = rawUpdated
	if err := storeExtensionPluginObject(&next, extObj, pluginsObj, pluginID, pluginObj); err != nil {
		return false, err
	}
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveExtensionPluginConfigSecret removes one key from config_secrets for
// pluginID while leaving runtime_session and all other members intact.
func (s *Store) RemoveExtensionPluginConfigSecret(pluginID, key string) (bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return false, err
	}
	if err := validateExtensionConfigSecretKey(key); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	pluginObj := decodeRawObject(pluginsObj[pluginID])
	secretsObj := decodeRawObject(pluginObj[extensionConfigSecretsKey])
	if _, ok := secretsObj[key]; !ok {
		return false, nil
	}
	delete(secretsObj, key)
	if len(secretsObj) == 0 {
		delete(pluginObj, extensionConfigSecretsKey)
	} else {
		rawSecrets, err := json.Marshal(secretsObj)
		if err != nil {
			return false, errors.New("encode extension config secrets")
		}
		pluginObj[extensionConfigSecretsKey] = rawSecrets
	}
	if err := finalizeExtensionPluginMutation(&next, extObj, pluginsObj, pluginID, pluginObj, s.now()); err != nil {
		return false, err
	}
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// ExtensionPluginRuntimeSession returns a fresh copy of the adapter-managed
// tier-2 runtime_session object for pluginID (empty non-nil map when absent).
// JSON numbers are decoded as json.Number so 64-bit integers never lose precision.
func (s *Store) ExtensionPluginRuntimeSession(pluginID string) (map[string]any, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	pluginObj := s.doc.extensionPluginRaw(pluginID)
	return decodeAnyObject(pluginObj[extensionRuntimeSessionKey]), nil
}

// ExtensionPluginRuntimeSessionRaw returns the canonical JSON object bytes for
// pluginID's runtime_session (or "{}" when absent), preserving exact JSON
// number tokens (such as 64-bit integer IDs).
func (s *Store) ExtensionPluginRuntimeSessionRaw(pluginID string) (json.RawMessage, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	pluginObj := s.doc.extensionPluginRaw(pluginID)
	raw, ok := pluginObj[extensionRuntimeSessionKey]
	if !ok || len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage("{}"), nil
	}
	canonical, err := canonicalizeRuntimeSessionRaw(raw)
	if err != nil {
		return json.RawMessage("{}"), nil
	}
	return canonical, nil
}

// SaveExtensionPluginRuntimeSession writes the adapter-managed tier-2
// runtime_session object for pluginID (auth/session_save). It never modifies
// config_secrets, other plugins, source_tokens, providers, or unknown fields,
// and skips writing when the canonical JSON object is unchanged.
func (s *Store) SaveExtensionPluginRuntimeSession(pluginID string, session map[string]any) (bool, error) {
	if session == nil {
		return false, InvalidKeyError("runtime_session must be a JSON object")
	}
	raw, err := marshalRuntimeSession(session)
	if err != nil {
		return false, err
	}
	return s.SaveExtensionPluginRuntimeSessionRaw(pluginID, raw)
}

// SaveExtensionPluginRuntimeSessionRaw writes a raw JSON object into pluginID's
// tier-2 runtime_session slot while preserving exact JSON number precision
// (e.g., 64-bit integers). Validation errors return InvalidKeyError.
func (s *Store) SaveExtensionPluginRuntimeSessionRaw(pluginID string, raw json.RawMessage) (bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return false, err
	}
	encodedSession, err := canonicalizeRuntimeSessionRaw(raw)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	curPluginObj := s.doc.extensionPluginRaw(pluginID)
	if existingRaw, ok := curPluginObj[extensionRuntimeSessionKey]; ok {
		if existingCanonical, err := canonicalizeRuntimeSessionRaw(existingRaw); err == nil && bytes.Equal(existingCanonical, encodedSession) {
			return false, nil
		}
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	pluginObj := decodeRawObject(pluginsObj[pluginID])
	pluginObj[extensionRuntimeSessionKey] = encodedSession
	rawUpdated, err := json.Marshal(s.now().UTC().Format(time.RFC3339))
	if err != nil {
		return false, err
	}
	pluginObj[extensionUpdatedAtKey] = rawUpdated
	if err := storeExtensionPluginObject(&next, extObj, pluginsObj, pluginID, pluginObj); err != nil {
		return false, err
	}
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// ClearExtensionPluginRuntimeSession removes the adapter-managed tier-2
// runtime_session slot for pluginID (auth/session_clear) without touching
// config_secrets or any other field.
func (s *Store) ClearExtensionPluginRuntimeSession(pluginID string) (bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	pluginObj := decodeRawObject(pluginsObj[pluginID])
	if _, ok := pluginObj[extensionRuntimeSessionKey]; !ok {
		return false, nil
	}
	delete(pluginObj, extensionRuntimeSessionKey)
	if err := finalizeExtensionPluginMutation(&next, extObj, pluginsObj, pluginID, pluginObj, s.now()); err != nil {
		return false, err
	}
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// ExtensionPluginWebhookSecret returns the stored per-plugin webhook secret if
// present (reads from memory after the store's lazy load).
func (s *Store) ExtensionPluginWebhookSecret(pluginID string) (Secret, bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return Secret{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return Secret{}, false, err
	}
	raw := s.doc.extensionPluginWebhookSecret(pluginID)
	if raw == "" {
		return Secret{}, false, nil
	}
	return NewSecret(raw), true, nil
}

// EnsureExtensionPluginWebhookSecret returns pluginID's existing webhook secret
// or mints and persists a new 256-bit secret under extensions.plugins.<id>.
// The bool reports whether a new secret was minted.
func (s *Store) EnsureExtensionPluginWebhookSecret(pluginID string) (Secret, bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return Secret{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return Secret{}, false, err
	}
	if cur := s.doc.extensionPluginWebhookSecret(pluginID); cur != "" {
		return NewSecret(cur), false, nil
	}
	if err := s.prepareWriteLocked(); err != nil {
		return Secret{}, false, err
	}
	if cur := s.doc.extensionPluginWebhookSecret(pluginID); cur != "" {
		return NewSecret(cur), false, nil
	}
	minted, err := mintWebhookSecret()
	if err != nil {
		return Secret{}, false, err
	}
	if err := s.writeExtensionWebhookSecretLocked(pluginID, minted); err != nil {
		return Secret{}, false, err
	}
	return NewSecret(minted), true, nil
}

// RotateExtensionPluginWebhookSecret mints and persists a fresh 256-bit webhook
// secret for pluginID, immediately invalidating any previous secret.
func (s *Store) RotateExtensionPluginWebhookSecret(pluginID string) (Secret, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return Secret{}, err
	}
	minted, err := mintWebhookSecret()
	if err != nil {
		return Secret{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return Secret{}, err
	}
	if err := s.writeExtensionWebhookSecretLocked(pluginID, minted); err != nil {
		return Secret{}, err
	}
	return NewSecret(minted), nil
}

// VerifyExtensionPluginWebhookSecret compares candidate against pluginID's
// stored webhook secret in constant time.
func (s *Store) VerifyExtensionPluginWebhookSecret(pluginID, candidate string) (bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return false, err
	}
	if candidate == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return false, err
	}
	stored := s.doc.extensionPluginWebhookSecret(pluginID)
	if stored == "" {
		return false, nil
	}
	return subtle.ConstantTimeCompare([]byte(stored), []byte(candidate)) == 1, nil
}

func (s *Store) writeExtensionWebhookSecretLocked(pluginID, secret string) error {
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	pluginObj := decodeRawObject(pluginsObj[pluginID])
	encoded, err := json.Marshal(secret)
	if err != nil {
		return errors.New("encode extension webhook secret")
	}
	pluginObj[extensionWebhookSecretKey] = encoded
	rawUpdated, err := json.Marshal(s.now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	pluginObj[extensionUpdatedAtKey] = rawUpdated
	if err := storeExtensionPluginObject(&next, extObj, pluginsObj, pluginID, pluginObj); err != nil {
		return err
	}
	return s.writeLocked(next)
}

func mintWebhookSecret() (string, error) {
	var buf [extensionWebhookSecretBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("mint extension webhook secret: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

func (d document) extensionPluginWebhookSecret(pluginID string) string {
	pluginObj := d.extensionPluginRaw(pluginID)
	raw, ok := pluginObj[extensionWebhookSecretKey]
	if !ok || len(raw) == 0 {
		return ""
	}
	var out string
	if json.Unmarshal(raw, &out) != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// RemoveExtensionPlugin removes all stored credential entries for pluginID
// (used on extension uninstall) while preserving other plugins, source_tokens,
// providers, and unknown members.
func (s *Store) RemoveExtensionPlugin(pluginID string) (bool, error) {
	if err := validateExtensionPluginID(pluginID); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	if _, ok := pluginsObj[pluginID]; !ok {
		return false, nil
	}
	delete(pluginsObj, pluginID)
	if err := persistExtensionPluginsMap(&next, extObj, pluginsObj); err != nil {
		return false, err
	}
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

func (d document) extensionPluginRaw(pluginID string) map[string]json.RawMessage {
	extObj := decodeRawObject(d.extra[extensionsMemberKey])
	pluginsObj := decodeRawObject(extObj[extensionPluginsKey])
	return decodeRawObject(pluginsObj[pluginID])
}

func (d document) extensionPluginConfigSecrets(pluginID string) map[string]string {
	pluginObj := d.extensionPluginRaw(pluginID)
	return decodeStringMap(pluginObj[extensionConfigSecretsKey])
}

func decodeStringMap(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	if len(raw) == 0 {
		return out
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return out
	}
	return m
}

func decodeAnyObject(raw json.RawMessage) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil || m == nil {
		return out
	}
	return m
}

func canonicalizeRuntimeSessionRaw(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, InvalidKeyError("runtime_session must be a JSON object")
	}
	if len(trimmed) > maxExtensionRuntimeSessionBytes {
		return nil, InvalidKeyError(fmt.Sprintf("runtime_session exceeds %d bytes", maxExtensionRuntimeSessionBytes))
	}
	if !utf8.Valid(trimmed) {
		return nil, InvalidKeyError("runtime_session must be valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, InvalidKeyError("runtime_session must be a valid JSON object")
	}
	// Reject trailing garbage after the JSON object.
	var trailing any
	if dec.Decode(&trailing) == nil {
		return nil, InvalidKeyError("runtime_session must be a single JSON object")
	}
	canonical, err := json.Marshal(obj)
	if err != nil {
		return nil, InvalidKeyError("runtime_session is not JSON-serializable")
	}
	if len(canonical) > maxExtensionRuntimeSessionBytes {
		return nil, InvalidKeyError(fmt.Sprintf("runtime_session exceeds %d bytes", maxExtensionRuntimeSessionBytes))
	}
	return json.RawMessage(canonical), nil
}

func storeExtensionPluginObject(
	next *document,
	extObj map[string]json.RawMessage,
	pluginsObj map[string]json.RawMessage,
	pluginID string,
	pluginObj map[string]json.RawMessage,
) error {
	rawPlugin, err := json.Marshal(pluginObj)
	if err != nil {
		return errors.New("encode extension plugin credentials")
	}
	pluginsObj[pluginID] = rawPlugin
	return persistExtensionPluginsMap(next, extObj, pluginsObj)
}

func finalizeExtensionPluginMutation(
	next *document,
	extObj map[string]json.RawMessage,
	pluginsObj map[string]json.RawMessage,
	pluginID string,
	pluginObj map[string]json.RawMessage,
	now time.Time,
) error {
	if pluginObjectEmpty(pluginObj) {
		delete(pluginsObj, pluginID)
		return persistExtensionPluginsMap(next, extObj, pluginsObj)
	}
	rawUpdated, err := json.Marshal(now.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	pluginObj[extensionUpdatedAtKey] = rawUpdated
	return storeExtensionPluginObject(next, extObj, pluginsObj, pluginID, pluginObj)
}

func pluginObjectEmpty(pluginObj map[string]json.RawMessage) bool {
	for k := range pluginObj {
		if k != extensionUpdatedAtKey {
			return false
		}
	}
	return true
}

func persistExtensionPluginsMap(
	next *document,
	extObj map[string]json.RawMessage,
	pluginsObj map[string]json.RawMessage,
) error {
	if len(pluginsObj) == 0 {
		delete(extObj, extensionPluginsKey)
	} else {
		rawPlugins, err := json.Marshal(pluginsObj)
		if err != nil {
			return errors.New("encode extension plugins credentials")
		}
		extObj[extensionPluginsKey] = rawPlugins
	}
	if len(extObj) == 0 {
		delete(next.extra, extensionsMemberKey)
	} else {
		rawExt, err := json.Marshal(extObj)
		if err != nil {
			return errors.New("encode extensions credentials")
		}
		next.extra[extensionsMemberKey] = rawExt
	}
	return nil
}

func buildExtensionPluginSecretStatuses(secrets map[string]string) []ExtensionPluginSecretStatus {
	keys := make([]string, 0, len(secrets))
	for k, v := range secrets {
		if v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]ExtensionPluginSecretStatus, 0, len(keys))
	for _, k := range keys {
		out = append(out, ExtensionPluginSecretStatus{
			Key:        k,
			Configured: true,
			Masked:     maskExtensionSecret(secrets[k]),
		})
	}
	return out
}

func maskExtensionSecret(val string) string {
	// Never reveal suffix bytes of multiline secrets (e.g. PEM footers or cookies).
	if strings.ContainsAny(val, "\r\n") || len(val) < 16 {
		return "****"
	}
	tail := val[len(val)-4:]
	for i := 0; i < len(tail); i++ {
		if tail[i] < 0x21 || tail[i] > 0x7e {
			return "****"
		}
	}
	return "****" + tail
}

func validateExtensionPluginID(id string) error {
	if !extensionPluginIDRe.MatchString(id) {
		return errors.New("invalid extension plugin id")
	}
	return nil
}

func validateExtensionConfigSecretKey(key string) error {
	if !extensionConfigSecretKeyRe.MatchString(key) {
		return errors.New("invalid extension config secret key")
	}
	return nil
}

func validateExtensionConfigSecretValue(val string) error {
	if val == "" {
		return InvalidKeyError("the extension config secret is empty")
	}
	if len(val) > maxExtensionConfigSecretBytes {
		return InvalidKeyError(fmt.Sprintf("the extension config secret exceeds %d bytes", maxExtensionConfigSecretBytes))
	}
	if !utf8.ValidString(val) || strings.ContainsRune(val, 0) {
		return InvalidKeyError("the extension config secret must be valid UTF-8 without NUL bytes")
	}
	return nil
}

func marshalRuntimeSession(session map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(session)
	if err != nil {
		return nil, InvalidKeyError("runtime_session is not JSON-serializable")
	}
	if len(raw) > maxExtensionRuntimeSessionBytes {
		return nil, InvalidKeyError(fmt.Sprintf("runtime_session exceeds %d bytes", maxExtensionRuntimeSessionBytes))
	}
	if !utf8.Valid(raw) {
		return nil, InvalidKeyError("runtime_session must be valid UTF-8")
	}
	return json.RawMessage(raw), nil
}
