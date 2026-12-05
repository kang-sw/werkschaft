package wsremote

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

const DefaultPWAOrigin = "https://kang-sw.github.io/werkschaft/remote/"

func ValidatePWAOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(raw, "?#") || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Host == "" || u.Hostname() == "" {
		return "", errors.New("wsremote: invalid PWA origin")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "https":
	case "http":
		addr, err := netip.ParseAddr(u.Hostname())
		if err != nil || !addr.IsLoopback() {
			return "", errors.New("wsremote: plaintext PWA origin requires a literal loopback address")
		}
	default:
		return "", errors.New("wsremote: unsupported PWA origin scheme")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/"
	u.RawPath = ""
	return u.String(), nil
}

const bridgePWASchema = `
CREATE TABLE IF NOT EXISTS bridge_pwa_config (
 singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
 pwa_origin TEXT NOT NULL DEFAULT '');
`

func (s *BridgeStore) PWAOrigin() string {
	origin := s.PWAOriginOverride()
	if origin == "" {
		return DefaultPWAOrigin
	}
	return origin
}
func (s *BridgeStore) PWAOriginOverride() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pwaOrigin
}
func (s *BridgeStore) SetPWAOrigin(raw string) error {
	origin, err := ValidatePWAOrigin(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if origin == s.pwaOrigin {
		return nil
	}
	if err = s.delta(func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), "INSERT INTO bridge_pwa_config(singleton,pwa_origin) VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET pwa_origin=excluded.pwa_origin", origin)
		return err
	}); err != nil {
		return err
	}
	s.pwaOrigin = origin
	return nil
}

func FormatPWAPairURL(pwaOrigin, pairURI string) (string, error) {
	origin, err := ValidatePWAOrigin(pwaOrigin)
	if err != nil {
		return "", err
	}
	if origin == "" {
		origin = DefaultPWAOrigin
	}
	pairURI = strings.TrimSpace(pairURI)
	if !strings.HasPrefix(pairURI, "ws-pair://") {
		return "", errors.New("wsremote: invalid raw pair URI")
	}
	if _, err = ParsePairURI(pairURI); err != nil {
		return "", err
	}
	return origin + "#pair=" + base64.RawURLEncoding.EncodeToString([]byte(pairURI)), nil
}

func unwrapPWAPairURL(raw string) (string, error) {
	invalid := errors.New("wsremote: invalid PWA pair URL")
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(u.Fragment, "pair=") {
		return "", invalid
	}
	payload := strings.TrimPrefix(u.Fragment, "pair=")
	if payload == "" || strings.ContainsAny(payload, "=& \t\r\n") {
		return "", invalid
	}
	// Check the wire fragment too, so percent escapes cannot hide invalid payloads.
	if u.RawFragment != "" {
		return "", invalid
	}
	u.Fragment, u.RawFragment = "", ""
	if origin, err := ValidatePWAOrigin(u.String()); err != nil || origin == "" {
		return "", invalid
	}
	decoded, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || !strings.HasPrefix(string(decoded), "ws-pair://") {
		return "", invalid
	}
	return string(decoded), nil
}
