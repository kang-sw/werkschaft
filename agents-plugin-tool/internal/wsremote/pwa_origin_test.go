package wsremote

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRemotePWAOriginValidation(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", "  ": "", " https://example.com ": "https://example.com/",
		"HTTPS://example.com/remote":     "https://example.com/remote/",
		"HTTP://127.0.0.1":               "http://127.0.0.1/",
		"https://example.com/remote///":  "https://example.com/remote/",
		"http://127.0.0.1:8080/app":      "http://127.0.0.1:8080/app/",
		"http://127.0.0.2:8080/app":      "http://127.0.0.2:8080/app/",
		"http://127.255.255.254/app":     "http://127.255.255.254/app/",
		"http://[::1]:8080":              "http://[::1]:8080/",
		"http://[::ffff:127.0.0.2]:8080": "http://[::ffff:127.0.0.2]:8080/",
	} {
		got, err := ValidatePWAOrigin(raw)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
	for _, raw := range []string{"https://example.com?", "https://example.com/#", "http://127.0.0.1?", "http://localhost", "http://127.1", "http://127.01.0.1", "http://0177.0.0.1", "http://[::ffff:192.168.1.1]:8080", "http://[::2]:8080", "http://example.com", "http://192.168.1.1", "ftp://example.com", "ws://127.0.0.1", "https://user@example.com", "https://example.com?q=x", "https://example.com/#x", "https:opaque", "/relative", "https://"} {
		if _, err := ValidatePWAOrigin(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestPairingPWARoundTrip(t *testing.T) {
	v := readE2EVectors(t)
	p := PairURI{"https://relay.example", v.HostID, vectorBytes(t, v.HostPublicKey), v.Pairing["pairing_code"], "PC"}
	uri, err := FormatPairURI(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"", "https://example.com/remote///", "http://127.0.0.1:8080", "http://127.0.0.2:8080", "http://[::1]:8080"} {
		wrapped, err := FormatPWAPairURL(origin, " "+uri+" ")
		if err != nil {
			t.Fatal(err)
		}
		for _, input := range []string{uri, " " + wrapped + " "} {
			got, err := ParsePairURI(input)
			if err != nil || !reflect.DeepEqual(got, p) {
				t.Fatalf("round trip: %v", err)
			}
		}
		payload := strings.Split(wrapped, "#pair=")[1]
		for _, bad := range []string{wrapped + "=", wrapped + "&x=y", "https://example.com/#pair=", "https://example.com/#pair=!", "http://localhost/#pair=" + payload, "http://example.com/#pair=" + payload, "https://u@example.com/#pair=" + payload, "https://example.com/?q=x#pair=" + payload, "https://example.com/#pair=" + base64.RawURLEncoding.EncodeToString([]byte(wrapped)), "https://example.com/#pair=" + payload + "%0A"} {
			if _, err := ParsePairURI(bad); err == nil {
				t.Errorf("accepted malformed wrapper")
			}
		}
		if _, err := FormatPWAPairURL(origin, wrapped); err == nil {
			t.Fatal("accepted wrapped input as raw URI")
		}
	}
}

func TestBridgeStorePWAOriginPersistenceAndDowngrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	open := func() *BridgeStore {
		s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if s.PWAOrigin() != DefaultPWAOrigin || s.PWAOriginOverride() != "" {
		t.Fatal("default")
	}
	for _, raw := range []string{"https://example.com/custom", "https://other.example", ""} {
		if err := s.SetPWAOrigin(raw); err != nil {
			t.Fatal(err)
		}
		want := s.PWAOriginOverride()
		before := s.Counters()
		if err := s.SetPWAOrigin(raw); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 10; i++ {
			_ = s.PWAOrigin()
			_ = s.PWAOriginOverride()
		}
		if s.Counters() != before {
			t.Fatal("unchanged write or memory read touched SQL")
		}
		var version int
		if err := s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != bridgeSchemaVersion {
			t.Fatal("schema version", version, err)
		}
		// A positional six-column serve writer replaces only its own row.
		c := s.ServeConfig()
		if c.HostToken != "" || c.PendingHostToken != "" {
			t.Fatal("fixture expects a local-only serve row without tokens")
		}
		if _, err := s.conn.ExecContext(context.Background(), "INSERT OR REPLACE INTO bridge_serve VALUES(1,?,?,?,?,?)", c.TransportKind, c.RelayURL, c.HostID, "", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = open()
		if s.PWAOriginOverride() != want {
			t.Fatal("override lost across old writer/reopen")
		}
		effective := want
		if effective == "" {
			effective = DefaultPWAOrigin
		}
		if s.PWAOrigin() != effective {
			t.Fatal("effective origin")
		}
	}
	defer s.Close()
	before := s.PWAOrigin()
	if err := s.SetPWAOrigin("http://localhost"); err == nil || s.PWAOrigin() != before {
		t.Fatal("invalid update")
	}
}

func TestPairingPWAQRPayload(t *testing.T) {
	f := newPairingFixture(t, testBridgeStore(t), nil)
	for _, origin := range []string{"", "https://example.com/custom"} {
		if err := f.store.SetPWAOrigin(origin); err != nil {
			t.Fatal(err)
		}
		result, err := f.manager.Create(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want, err := FormatPWAPairURL(f.store.PWAOrigin(), result.PairURI)
		if err != nil {
			t.Fatal(err)
		}
		svg, err := RenderQRSVG(want)
		if err != nil {
			t.Fatal(err)
		}
		if result.PWAPairURL != want || result.QRSVG != svg || result.PWAOrigin != f.store.PWAOrigin() {
			t.Fatal("QR must encode PWA URL")
		}
		if !strings.HasPrefix(result.PairURI, "ws-pair://v1?") {
			t.Fatal("legacy URI changed")
		}
	}
}

func TestRemotePWAOriginKeepsTransport(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	f.bridge.mu.RLock()
	remote, pairing, relay := f.bridge.remote, f.bridge.pairing, f.bridge.relay
	f.bridge.mu.RUnlock()
	for _, raw := range []string{"https://example.com/app", ""} {
		view, err := f.bridge.UpdatePWAOrigin(context.Background(), raw)
		if err != nil {
			t.Fatal(err)
		}
		f.bridge.mu.RLock()
		same := remote == f.bridge.remote && pairing == f.bridge.pairing && relay == f.bridge.relay
		f.bridge.mu.RUnlock()
		if !same || view.ConnectionState != ConnConnected {
			t.Fatal("PWA update disrupted transport")
		}
	}
}
