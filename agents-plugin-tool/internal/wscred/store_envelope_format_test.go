package wscred

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssecret"
)

func writeRawCredFile(t *testing.T, s *Store, raw string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path(), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A malformed v2 file fails with the reset guidance, never quotes content,
// and is left untouched.
func TestEnvelopeFormatMalformedFilesCarryRecoveryGuidance(t *testing.T) {
	const secret = "plain-secret-fixture"
	cases := map[string]string{
		"bad envelope type":    `{"schema_version":2,"envelope":"` + secret + `"}`,
		"bad base64":           `{"schema_version":2,"envelope":{"alg":"A256GCM","key_id":"k","nonce":"!!","ciphertext":"!!"}}`,
		"missing envelope":     `{"schema_version":2,"x":"` + secret + `"}`,
		"providers and seal":   `{"schema_version":2,"providers":{"openrouter":{"kind":"api_key","api_key":"` + secret + `"}},"envelope":{"alg":"A256GCM"}}`,
		"sealed under reduced": `{"schema_version":1,"envelope":{"alg":"A256GCM","key_id":"k","nonce":"AAAA","ciphertext":"AAAA"}}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			writeRawCredFile(t, s, raw)
			_, err := openrouter(s)
			if err == nil || !errors.Is(err, wssecret.ErrAuthFailed) {
				t.Fatalf("err = %v, want ErrAuthFailed", err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatal("error quoted file content")
			}
			if !strings.Contains(strings.ToLower(err.Error()), "reset") {
				t.Fatalf("no reset guidance: %v", err)
			}
			if _, err := s.Apply(Change{Op: OpSet, Provider: ProviderOpenRouter, APIKey: NewSecret(fixtureKey)}); err == nil {
				t.Fatal("write over a malformed sealed file succeeded")
			}
			if mustRead(t, s.Path()) != raw {
				t.Fatal("malformed file was rewritten")
			}
		})
	}
}

// A sealed inner document of the wrong shape is a recovery error too.
func TestEnvelopeFormatBadInnerShapeCarriesRecoveryGuidance(t *testing.T) {
	s := testStore(t)
	if err := os.MkdirAll(filepath.Dir(s.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	setKey(t, s, fixtureKey)
	writeSealed(t, s.Path(), `[1,2]`)
	s = NewStore(s.Path())
	_, err := openrouter(s)
	if err == nil || !errors.Is(err, wssecret.ErrAuthFailed) {
		t.Fatalf("err = %v, want ErrAuthFailed", err)
	}
}

// Members beside the envelope never stay in the clear after a write: they
// move under the seal, losing nothing.
func TestEnvelopeFormatSiblingMembersAreSealedOnWrite(t *testing.T) {
	const token = "sibling-token-fixture"
	s := testStore(t)
	if err := os.MkdirAll(filepath.Dir(s.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	setKey(t, s, fixtureKey2)
	writeSealed(t, s.Path(), `{"schema_version":1,"providers":{}}`)
	s = NewStore(s.Path())
	raw := mustRead(t, s.Path())
	raw = strings.Replace(raw, `"schema_version"`, `"extensions":{"tok":"`+token+`"},"schema_version"`, 1)
	writeRawCredFile(t, s, raw)
	setKey(t, s, fixtureKey)
	assertNotInTheClear(t, s.Path(), token, fixtureKey)
	doc := readDoc(t, s.Path())
	ext, _ := doc["extensions"].(map[string]any)
	if ext["tok"] != token {
		t.Fatalf("sibling member lost: %v", doc)
	}
}

// A sibling that collides with a sealed member is rejected, not merged.
func TestEnvelopeFormatConflictingSiblingIsRejected(t *testing.T) {
	s := testStore(t)
	if err := os.MkdirAll(filepath.Dir(s.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	setKey(t, s, fixtureKey)
	writeSealed(t, s.Path(), `{"schema_version":1,"extensions":{"a":1},"providers":{}}`)
	s = NewStore(s.Path())
	raw := strings.Replace(mustRead(t, s.Path()), `"schema_version"`, `"extensions":{"b":2},"schema_version"`, 1)
	writeRawCredFile(t, s, raw)
	if _, err := openrouter(s); err == nil || !errors.Is(err, wssecret.ErrAuthFailed) {
		t.Fatalf("err = %v, want ErrAuthFailed", err)
	}
}

// A legacy file whose unrelated "envelope" member is not a sealed envelope
// keeps it as an ordinary extra.
func TestEnvelopeFormatLegacyEnvelopeMemberIsKept(t *testing.T) {
	s := testStore(t)
	writeRawCredFile(t, s, `{"schema_version":1,"envelope":{"note":"mine"},"providers":{}}`)
	setKey(t, s, fixtureKey)
	doc := readDoc(t, s.Path())
	env, _ := doc["envelope"].(map[string]any)
	if env["note"] != "mine" {
		t.Fatalf("legacy envelope member lost: %v", doc)
	}
}
