package wscred

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	extensionsMemberKey         = "extensions"
	extensionSourceTokensKey    = "source_tokens"
	maxExtensionSourceURLBytes  = 2048
)

// ExtensionSourceTokenStatus is the redacted display state of one stored
// extension marketplace source token (PAT). It never carries the raw secret.
type ExtensionSourceTokenStatus struct {
	SourceURL  string `json:"source_url"`
	Configured bool   `json:"configured"`
	Masked     string `json:"masked,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type extensionSourceTokenEntry struct {
	Token     string `json:"token"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// ExtensionSourceToken returns the stored PAT for sourceURL, or (Secret{}, false, nil)
// when none is stored. Reads from memory after the store's lazy single load.
func (s *Store) ExtensionSourceToken(sourceURL string) (Secret, bool, error) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return Secret{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return Secret{}, false, err
	}
	tokens := s.doc.extensionSourceTokens()
	entry, ok := tokens[sourceURL]
	if !ok || entry.Token == "" {
		return Secret{}, false, nil
	}
	return NewSecret(entry.Token), true, nil
}

// ExtensionSourceTokenStatuses returns the display state of every configured
// extension marketplace source token, sorted by source URL.
func (s *Store) ExtensionSourceTokenStatuses() ([]ExtensionSourceTokenStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	tokens := s.doc.extensionSourceTokens()
	urls := make([]string, 0, len(tokens))
	for u := range tokens {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	out := make([]ExtensionSourceTokenStatus, 0, len(urls))
	for _, u := range urls {
		entry := tokens[u]
		if entry.Token == "" {
			continue
		}
		out = append(out, ExtensionSourceTokenStatus{
			SourceURL:  u,
			Configured: true,
			Masked:     maskExtensionToken(entry.Token),
			UpdatedAt:  entry.UpdatedAt,
		})
	}
	return out, nil
}

// SetExtensionSourceToken stores token under extensions.source_tokens.<sourceURL>
// while keeping schema_version at 1 and preserving every other member of the
// credential document. Returns changed=false without writing when the stored
// token already matches.
func (s *Store) SetExtensionSourceToken(sourceURL string, token Secret) (bool, error) {
	cleanURL, err := validateExtensionSourceURL(sourceURL)
	if err != nil {
		return false, err
	}
	cleanToken := trimKey(token.Reveal())
	if err := validateExtensionToken(cleanToken); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	cur := s.doc.extensionSourceTokens()
	if existing, ok := cur[cleanURL]; ok && existing.Token == cleanToken {
		return false, nil
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	tokensObj := decodeRawObject(extObj[extensionSourceTokensKey])
	merged, err := mergeEntry(tokensObj[cleanURL], extensionSourceTokenEntry{
		Token:     cleanToken,
		UpdatedAt: s.now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return false, err
	}
	tokensObj[cleanURL] = merged
	rawTokens, err := json.Marshal(tokensObj)
	if err != nil {
		return false, err
	}
	extObj[extensionSourceTokensKey] = rawTokens
	rawExt, err := json.Marshal(extObj)
	if err != nil {
		return false, err
	}
	next.extra[extensionsMemberKey] = rawExt
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveExtensionSourceToken removes the stored PAT for sourceURL while
// preserving every other entry under extensions and providers. Returns
// changed=false without writing when no token is stored for sourceURL.
func (s *Store) RemoveExtensionSourceToken(sourceURL string) (bool, error) {
	cleanURL := strings.TrimSpace(sourceURL)
	if cleanURL == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	next := s.doc.clone()
	extObj := decodeRawObject(next.extra[extensionsMemberKey])
	tokensObj := decodeRawObject(extObj[extensionSourceTokensKey])
	if _, ok := tokensObj[cleanURL]; !ok {
		return false, nil
	}
	delete(tokensObj, cleanURL)
	if len(tokensObj) == 0 {
		delete(extObj, extensionSourceTokensKey)
	} else {
		rawTokens, err := json.Marshal(tokensObj)
		if err != nil {
			return false, err
		}
		extObj[extensionSourceTokensKey] = rawTokens
	}
	if len(extObj) == 0 {
		delete(next.extra, extensionsMemberKey)
	} else {
		rawExt, err := json.Marshal(extObj)
		if err != nil {
			return false, err
		}
		next.extra[extensionsMemberKey] = rawExt
	}
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

func (d document) extensionSourceTokens() map[string]extensionSourceTokenEntry {
	out := map[string]extensionSourceTokenEntry{}
	extObj := decodeRawObject(d.extra[extensionsMemberKey])
	tokensObj := decodeRawObject(extObj[extensionSourceTokensKey])
	for sourceURL, raw := range tokensObj {
		var entry extensionSourceTokenEntry
		if json.Unmarshal(raw, &entry) == nil && entry.Token != "" {
			out[sourceURL] = entry
			continue
		}
		// Tolerate a plain string value for forward/hand-edited compatibility.
		var plain string
		if json.Unmarshal(raw, &plain) == nil && plain != "" {
			out[sourceURL] = extensionSourceTokenEntry{Token: plain}
		}
	}
	return out
}

func decodeRawObject(raw json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 {
		return map[string]json.RawMessage{}
	}
	var out map[string]json.RawMessage
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return map[string]json.RawMessage{}
	}
	return out
}

func validateExtensionSourceURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", errors.New("extension source URL is empty")
	}
	if len(u) > maxExtensionSourceURLBytes {
		return "", fmt.Errorf("extension source URL exceeds %d bytes", maxExtensionSourceURLBytes)
	}
	for _, r := range u {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", errors.New("extension source URL must not contain whitespace or control characters")
		}
	}
	return u, nil
}

func validateExtensionToken(token string) error {
	switch {
	case token == "":
		return InvalidKeyError("the extension source token is empty")
	case len(token) > maxKeyBytes:
		return InvalidKeyError(fmt.Sprintf("the extension source token is longer than %d bytes", maxKeyBytes))
	}
	for i := 0; i < len(token); i++ {
		if c := token[i]; c <= ' ' || c >= 0x7f {
			return InvalidKeyError("the extension source token holds whitespace, control, or non-ASCII characters")
		}
	}
	return nil
}

func maskExtensionToken(token string) string {
	const tail = 4
	if len(token) < 16 {
		return "****"
	}
	return "****" + token[len(token)-tail:]
}
