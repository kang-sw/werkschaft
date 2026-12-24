package wscred

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssecret"
)

// credentialsAAD is the v2 envelope's additional data, spelled out so a
// change of the on-disk contract fails here rather than following the
// package constant.
const credentialsAAD = "werkschaft/credentials.json/v2"

// Every secret the legacy fixture holds; none may appear in a sealed file or
// in an error.
const (
	legacyVoiceKey     = "sk-or-v1-voice-fixture-0003"
	legacyGroqKey      = "gsk_fixture-groq-key-0004"
	legacyLocalKey     = "local-endpoint-fixture-key-0005"
	legacyIDToken      = "id-token-fixture-0006"
	legacyAccessToken  = "access-token-fixture-0007"
	legacyRefreshToken = "refresh-token-fixture-0008"
	legacySourceToken  = "ghp_fixture-source-token-0009"
	legacyConfigSecret = "config-secret-fixture-0010"
	legacyCookie       = "runtime-cookie-fixture-0011"
	legacyExtraSecret  = "extra-secret-fixture-0012"
	legacySourceURL    = "https://git.example.invalid/org/market"
	legacyClientID     = "client-fixture-1"
)

var legacyWebhookSecret = strings.Repeat("ab12", 16)

func legacySecrets() []string {
	return []string{fixtureKey, legacyVoiceKey, legacyGroqKey, legacyLocalKey, legacyIDToken,
		legacyAccessToken, legacyRefreshToken, legacySourceToken, legacyConfigSecret,
		legacyCookie, legacyExtraSecret, legacyWebhookSecret}
}

// legacyFixture is a plaintext credential file holding every kind of secret
// a v1 writer stores, plus unknown members. versionMember is the raw
// schema_version member ("" omits it: an unversioned file).
func legacyFixture(versionMember string) string {
	head := "{\n"
	if versionMember != "" {
		head += `  "schema_version": ` + versionMember + ",\n"
	}
	return head + `  "providers": {
    "openrouter": {"kind": "api_key", "api_key": "` + fixtureKey + `", "updated_at": "2026-11-30T00:00:00Z", "label": "work"},
    "openrouter_voice": {"kind": "api_key", "api_key": "` + legacyVoiceKey + `"},
    "groq": {"kind": "api_key", "api_key": "` + legacyGroqKey + `"},
    "werk-local:0123abcd": {"kind": "api_key", "api_key": "` + legacyLocalKey + `"},
    "openai": {"kind": "siwc", "host_id": "host-fixture", "active": "` + legacyClientID + `", "accounts": {
      "` + legacyClientID + `": {"client_id": "` + legacyClientID + `", "issuer": "https://auth.example.invalid", "subject": "sub-fixture",
        "email": "user@example.invalid", "id_token": "` + legacyIDToken + `", "access_token": "` + legacyAccessToken + `",
        "refresh_token": "` + legacyRefreshToken + `", "scopes": ["openid", "chatgpt.tokens.use.direct"],
        "expires_at": "2026-12-31T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"}}},
    "future_provider": {"kind": "future_kind", "opaque": 7}
  },
  "extensions": {
    "source_tokens": {"` + legacySourceURL + `": {"token": "` + legacySourceToken + `", "updated_at": "2026-12-01T00:00:00Z"}},
    "plugins": {
      "example-chat": {"webhook_secret": "` + legacyWebhookSecret + `", "runtime_session": {"cookie": "` + legacyCookie + `"}},
      "other-plugin": {"config_secrets": {"token": "` + legacyConfigSecret + `"}, "future_plugin_field": [1, 2]}
    },
    "future_ext_member": {"keep": true}
  },
  "future_top_level": {"note": "` + legacyExtraSecret + `"}
}
`
}

// legacyVersions are the plaintext schema tags a v1-era file may carry.
var legacyVersions = []struct{ name, member string }{
	{"v1", "1"},
	{"v0", "0"},
	{"unversioned", ""},
}

// assertLegacyServed checks every fixture secret through the store's public
// readers, each answered from the loaded document.
func assertLegacyServed(t *testing.T, s *Store) {
	t.Helper()
	if cred, err := openrouter(s); err != nil || cred.Secret.Reveal() != fixtureKey {
		t.Fatalf("openrouter credential = %v", err)
	}
	statuses, err := s.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	configured := map[ProviderID]bool{}
	for _, st := range statuses {
		configured[st.Provider] = st.Configured
	}
	for _, id := range []ProviderID{ProviderOpenRouter, ProviderOpenRouterVoice, ProviderGroq, ProviderOpenAI} {
		if !configured[id] {
			t.Fatalf("provider %s is not configured after load", id)
		}
	}
	if got := s.ActiveOpenAIAccount(); got != legacyClientID {
		t.Fatalf("active OpenAI account = %q", got)
	}
	if tok, ok, err := s.ExtensionSourceToken(legacySourceURL); err != nil || !ok || tok.Reveal() != legacySourceToken {
		t.Fatalf("source token = %v, %v", ok, err)
	}
	secrets, err := s.ExtensionPluginConfigSecrets("other-plugin")
	if err != nil || secrets["token"].Reveal() != legacyConfigSecret {
		t.Fatalf("plugin config secrets: %v", err)
	}
	if hook, ok, err := s.ExtensionPluginWebhookSecret("example-chat"); err != nil || !ok || hook.Reveal() != legacyWebhookSecret {
		t.Fatalf("webhook secret = %v, %v", ok, err)
	}
	session, err := s.ExtensionPluginRuntimeSessionRaw("example-chat")
	if err != nil || !strings.Contains(string(session), legacyCookie) {
		t.Fatalf("runtime session: %v", err)
	}
}

// fileTree records every file under root: size, modification time, and a
// content digest, so any write, rename, or new file shows as a difference.
func fileTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[rel] = "dir"
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = fmt.Sprintf("%d|%d|%x", info.Size(), info.ModTime().UnixNano(), sha256.Sum256(raw))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertTreeUnchanged(t *testing.T, root string, before map[string]string, what string) {
	t.Helper()
	if after := fileTree(t, root); !maps.Equal(before, after) {
		t.Fatalf("%s changed the files:\nbefore %v\nafter  %v", what, before, after)
	}
}

func daemonDirOf(s *Store) string { return filepath.Dir(filepath.Dir(s.Path())) }

func keyringPathOf(s *Store) string {
	return filepath.Join(filepath.Dir(s.Path()), wssecret.KeyringName)
}

func assertNoKeyring(t *testing.T, s *Store) {
	t.Helper()
	if _, err := os.Lstat(keyringPathOf(s)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a keyring exists: %v", err)
	}
}

// openLiteral opens the sealed file at path with the literal contract AAD
// and returns the plaintext document as generic JSON.
func openLiteral(t *testing.T, path string) map[string]any {
	t.Helper()
	var top struct {
		Envelope wssecret.Envelope `json:"envelope"`
	}
	if err := json.Unmarshal([]byte(mustRead(t, path)), &top); err != nil {
		t.Fatal(err)
	}
	plain, err := testSealer(t, path).OpenEnvelope(top.Envelope, []byte(credentialsAAD))
	if err != nil {
		t.Fatalf("open with the literal AAD: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(plain, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// wantSealedDoc is the plaintext a seal of raw must hold: every member as it
// was, under the legacy inner schema tag.
func wantSealedDoc(t *testing.T, raw string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	doc["schema_version"] = float64(1)
	return doc
}

// openRouterCounters reads both OpenRouter counters under the store lock.
func openRouterCounters(s *Store) [2]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return [2]uint64{s.OpenRouterKeyGeneration(), s.openRouterGeneration}
}

// writeBridgeHeader writes a SQLite main-file header naming userVersion as
// the sibling remote-bridge.sqlite in daemonDir.
func writeBridgeHeader(t *testing.T, daemonDir string, userVersion uint32) string {
	t.Helper()
	hdr := make([]byte, 100)
	copy(hdr, "SQLite format 3\x00")
	binary.BigEndian.PutUint32(hdr[60:], userVersion)
	path := filepath.Join(daemonDir, "remote-bridge.sqlite")
	if err := os.WriteFile(path, hdr, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// assertRecoveryError checks a fail-closed error: the expected kind, the
// reset guidance, and no secret or sealed bytes quoted.
func assertRecoveryError(t *testing.T, err error, kind error, quoted ...string) {
	t.Helper()
	if err == nil || !errors.Is(err, kind) {
		t.Fatalf("err = %v, want %v", err, kind)
	}
	if !strings.Contains(err.Error(), "reset-keyring") {
		t.Fatalf("error lacks the reset guidance: %v", err)
	}
	for i, q := range quoted {
		if q != "" && strings.Contains(err.Error(), q) {
			t.Fatalf("error quotes protected value #%d", i)
		}
	}
}

// A plaintext file is served from memory by every reader without any write,
// generation recovery, or keyring mint, even beside stray staged names of a
// keyring mint and a credential replacement in flight.
func TestEnvelopeLegacyReadsWriteNothingAndMintNoKeyring(t *testing.T) {
	for _, v := range legacyVersions {
		t.Run(v.name, func(t *testing.T) {
			s := testStore(t)
			writeRawCredFile(t, s, legacyFixture(v.member))
			authDir := filepath.Dir(s.Path())
			scratch, err := wssecret.OpenWithProtector(t.TempDir(), testKeyringProtector)
			if err == nil || !errors.Is(err, wssecret.ErrAbsent) {
				t.Fatalf("scratch keyring = %v", err)
			}
			if err := scratch.Ensure(); err != nil {
				t.Fatal(err)
			}
			stagedKeyring := filepath.Join(authDir, wssecret.KeyringName+".staged-00112233aabbccdd")
			if err := os.WriteFile(stagedKeyring, []byte(mustRead(t, scratch.Path())), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, stagedCred := GenerationPaths(s.Path())
			if err := os.WriteFile(stagedCred, []byte(`{"schema_version":1,"providers":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			before := fileTree(t, daemonDirOf(s))

			reader := NewStore(s.Path())
			assertLegacyServed(t, reader)
			assertLegacyServed(t, reader)
			if c := openRouterCounters(reader); c != [2]uint64{} {
				t.Fatalf("a read moved the OpenRouter counters: %v", c)
			}
			assertTreeUnchanged(t, daemonDirOf(s), before, "plain reads")
			assertNoKeyring(t, s)
		})
	}
}

// The owner's first SealLegacy, or its first Apply (even one that leaves the
// key as it is), rewrites a plaintext file of any legacy tag as the sealed v2
// file once: every member survives a fresh open, nothing stays in the clear,
// the plaintext generation is scrubbed, and neither OpenRouter counter moves.
func TestSealLegacyAndFirstApplyMigrateEveryMemberOnce(t *testing.T) {
	triggers := []struct {
		name string
		run  func(t *testing.T, s *Store)
	}{
		{"SealLegacy", func(t *testing.T, s *Store) {
			if err := s.SealLegacy(); err != nil {
				t.Fatalf("SealLegacy: %v", err)
			}
		}},
		{"ApplyUnchangedKey", func(t *testing.T, s *Store) {
			res, err := s.Apply(Change{Op: OpSet, Provider: ProviderOpenRouter, APIKey: NewSecret(fixtureKey)})
			if err != nil || res.Changed {
				t.Fatalf("Apply(same key) = %+v, %v; want unchanged", res, err)
			}
		}},
	}
	for _, v := range legacyVersions {
		for _, trig := range triggers {
			t.Run(v.name+"/"+trig.name, func(t *testing.T) {
				s := testStore(t)
				raw := legacyFixture(v.member)
				writeRawCredFile(t, s, raw)
				assertLegacyServed(t, s)
				alias := linkCredentialFixture(t, s.Path())
				before := openRouterCounters(s)

				trig.run(t, s)

				if after := openRouterCounters(s); after != before {
					t.Fatalf("migration moved the OpenRouter counters: %v -> %v", before, after)
				}
				assertNotInTheClear(t, s.Path(), legacySecrets()...)
				if got := openLiteral(t, s.Path()); !reflect.DeepEqual(got, wantSealedDoc(t, raw)) {
					t.Fatalf("sealed document differs from the legacy file:\n got %v\nwant %v", got, wantSealedDoc(t, raw))
				}
				if got := mustRead(t, alias); got != "" {
					t.Fatal("the plaintext generation keeps bytes after the seal")
				}
				assertOnlyCurrentCredential(t, s.Path())
				assertLegacyServed(t, s)

				// Sealed already: neither this owner nor a fresh one writes again.
				sealed := fileTree(t, daemonDirOf(s))
				if err := s.SealLegacy(); err != nil {
					t.Fatalf("second SealLegacy: %v", err)
				}
				fresh := NewStore(s.Path())
				if err := fresh.SealLegacy(); err != nil {
					t.Fatalf("SealLegacy on the sealed file: %v", err)
				}
				assertTreeUnchanged(t, daemonDirOf(s), sealed, "SealLegacy on a sealed file")

				// A fresh open round-trips every member from the sealed file.
				assertLegacyServed(t, NewStore(s.Path()))
				assertTreeUnchanged(t, daemonDirOf(s), sealed, "reads of a sealed file")

				// The counters stay live: a real key change moves both once.
				setKey(t, s, fixtureKey2)
				if after := openRouterCounters(s); after != [2]uint64{before[0] + 1, before[1] + 1} {
					t.Fatalf("key change counters = %v, want %v + 1", after, before)
				}
			})
		}
	}
}

// The v2 file is exactly {schema_version: 2, envelope}, indented by two
// spaces with a trailing newline; the envelope names the keyring's id, and it
// is bound to the literal AAD in both directions.
func TestEnvelopeFileShapeIsBoundToTheLiteralAAD(t *testing.T) {
	s := testStore(t)
	setKey(t, s, fixtureKey)
	raw := mustRead(t, s.Path())
	if !strings.HasPrefix(raw, "{\n  \"") || !strings.HasSuffix(raw, "}\n") {
		t.Fatal("sealed file lost its two-space indent or trailing newline")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &top); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(top)); !slices.Equal(got, []string{"envelope", "schema_version"}) || string(top["schema_version"]) != "2" {
		t.Fatalf("top-level members = %v, schema_version %s", got, top["schema_version"])
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal(top["envelope"], &env); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(env)); !slices.Equal(got, []string{"alg", "ciphertext", "key_id", "nonce"}) {
		t.Fatalf("envelope members = %v", got)
	}
	sealer := testSealer(t, s.Path())
	if string(env["alg"]) != `"A256GCM"` || string(env["key_id"]) != `"`+sealer.KeyID()+`"` || len(sealer.KeyID()) != 16 {
		t.Fatalf("envelope alg %s key_id %s, keyring %s", env["alg"], env["key_id"], sealer.KeyID())
	}
	if doc := openLiteral(t, s.Path()); doc["schema_version"] != float64(1) {
		t.Fatalf("sealed plaintext schema_version = %v, want 1", doc["schema_version"])
	}

	// Another writer sealing under the literal AAD is read back.
	plain := `{"schema_version":1,"providers":{"openrouter":{"kind":"api_key","api_key":"` + fixtureKey2 + `"}}}`
	writeSealedWithAAD(t, s.Path(), plain, credentialsAAD)
	if cred, err := openrouter(NewStore(s.Path())); err != nil || cred.Secret.Reveal() != fixtureKey2 {
		t.Fatalf("literal-AAD file: %v", err)
	}
	// The same document under any other AAD fails authentication untouched.
	for _, aad := range []string{"werkschaft/credentials.json/v1", "werkschaft/remote-bridge/v2", ""} {
		writeSealedWithAAD(t, s.Path(), plain, aad)
		before := fileTree(t, daemonDirOf(s))
		other := NewStore(s.Path())
		_, err := openrouter(other)
		assertRecoveryError(t, err, wssecret.ErrAuthFailed, fixtureKey2)
		if _, err := other.Apply(Change{Op: OpSet, Provider: ProviderOpenRouter, APIKey: NewSecret(fixtureKey)}); err == nil {
			t.Fatalf("AAD %q: a write over the unopenable file succeeded", aad)
		}
		assertTreeUnchanged(t, daemonDirOf(s), before, "AAD "+aad)
	}
}

func writeSealedWithAAD(t *testing.T, path, plain, aad string) {
	t.Helper()
	env, err := testSealer(t, path).SealEnvelope([]byte(plain), []byte(aad))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"schema_version": 2, "envelope": env})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// otherIdentityKeyring returns the bytes of a keyring minted under another
// machine identity, which this host's protector cannot unwrap.
func otherIdentityKeyring(t *testing.T) []byte {
	t.Helper()
	p := wssecret.MachineProtector(wssecret.ProtectorMachineID, func() string { return "fedcba9876543210fedcba9876543210" })
	k, _ := wssecret.OpenWithProtector(t.TempDir(), p)
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(k.Path())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Sealed data that cannot be opened (tampered, foreign keyring, keyring
// missing, unreadable, or corrupt) fails closed on every reader and owner
// path: the typed error with the reset guidance, nothing quoted, no file
// written, renamed, or minted.
func TestEnvelopeUnopenableDataFailsClosedWithoutMutation(t *testing.T) {
	cases := []struct {
		name    string
		kind    error
		setup   func(t *testing.T, s *Store)
		mention func(t *testing.T, s *Store) string
	}{
		{name: "tampered ciphertext", kind: wssecret.ErrAuthFailed, setup: func(t *testing.T, s *Store) {
			var top struct {
				Envelope wssecret.Envelope `json:"envelope"`
			}
			if err := json.Unmarshal([]byte(mustRead(t, s.Path())), &top); err != nil {
				t.Fatal(err)
			}
			top.Envelope.Ciphertext[len(top.Envelope.Ciphertext)/2] ^= 0x01
			raw, _ := json.Marshal(map[string]any{"schema_version": 2, "envelope": top.Envelope})
			writeRawCredFile(t, s, string(raw))
		}},
		{name: "foreign keyring", kind: wssecret.ErrKeyMismatch, setup: func(t *testing.T, s *Store) {
			other := testStore(t)
			setKey(t, other, fixtureKey2)
			writeRawCredFile(t, s, mustRead(t, other.Path()))
		}, mention: func(t *testing.T, s *Store) string {
			var top struct {
				Envelope wssecret.Envelope `json:"envelope"`
			}
			_ = json.Unmarshal([]byte(mustRead(t, s.Path())), &top)
			return top.Envelope.KeyID
		}},
		{name: "keyring missing", kind: wssecret.ErrAbsent, setup: func(t *testing.T, s *Store) {
			if err := os.Remove(keyringPathOf(s)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "keyring of another machine", kind: wssecret.ErrKeyringUnreadable, setup: func(t *testing.T, s *Store) {
			if err := os.WriteFile(keyringPathOf(s), otherIdentityKeyring(t), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "keyring corrupt", kind: wssecret.ErrKeyringUnreadable, setup: func(t *testing.T, s *Store) {
			if err := os.WriteFile(keyringPathOf(s), []byte(`{"schema_version":1,"key_id":`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			setKey(t, s, fixtureKey)
			tc.setup(t, s)
			var top struct {
				Envelope wssecret.Envelope `json:"envelope"`
			}
			if err := json.Unmarshal([]byte(mustRead(t, s.Path())), &top); err != nil {
				t.Fatal(err)
			}
			b64, _ := json.Marshal(top.Envelope.Ciphertext)
			quoted := []string{fixtureKey, fixtureKey2, strings.Trim(string(b64), `"`)[:16]}
			before := fileTree(t, daemonDirOf(s))

			fresh := NewStore(s.Path())
			_, err := openrouter(fresh)
			assertRecoveryError(t, err, tc.kind, quoted...)
			if tc.mention != nil && !strings.Contains(err.Error(), tc.mention(t, s)) {
				t.Fatalf("error does not name the foreign key_id: %v", err)
			}
			_, err = fresh.Status()
			assertRecoveryError(t, err, tc.kind, quoted...)
			_, err = fresh.Apply(Change{Op: OpSet, Provider: ProviderOpenRouter, APIKey: NewSecret(fixtureKey2)})
			assertRecoveryError(t, err, tc.kind, quoted...)
			_, err = fresh.SetExtensionSourceToken(legacySourceURL, NewSecret(legacySourceToken))
			assertRecoveryError(t, err, tc.kind, quoted...)
			assertRecoveryError(t, fresh.SealLegacy(), tc.kind, quoted...)
			assertRecoveryError(t, NewStore(s.Path()).SealLegacy(), tc.kind, quoted...)
			assertTreeUnchanged(t, daemonDirOf(s), before, "failed opens")
		})
	}
}

// When sealing is impossible (the keyring cannot be read, or a sibling store
// is sealed so no keyring may be minted), the plaintext file stays untouched
// and fully readable, the owner's seal and writes fail with the recovery
// guidance, and once the cause is gone the same owner seals it.
func TestSealLegacyFailureLeavesTheLegacyFileUsable(t *testing.T) {
	cases := []struct {
		name  string
		kind  error
		names string
		block func(t *testing.T, s *Store)
		clear func(t *testing.T, s *Store)
	}{
		{name: "keyring of another machine", kind: wssecret.ErrKeyringUnreadable, names: wssecret.KeyringName,
			block: func(t *testing.T, s *Store) {
				if err := os.WriteFile(keyringPathOf(s), otherIdentityKeyring(t), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			clear: func(t *testing.T, s *Store) {
				if err := os.Remove(keyringPathOf(s)); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "sealed sibling bridge", kind: wssecret.ErrMintRefused, names: "remote-bridge.sqlite",
			block: func(t *testing.T, s *Store) { writeBridgeHeader(t, daemonDirOf(s), 2) },
			clear: func(t *testing.T, s *Store) {
				bridge := filepath.Join(daemonDirOf(s), "remote-bridge.sqlite")
				if err := os.Rename(bridge, bridge+".aside"); err != nil {
					t.Fatal(err)
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			raw := legacyFixture("1")
			writeRawCredFile(t, s, raw)
			tc.block(t, s)
			before := fileTree(t, daemonDirOf(s))
			quoted := legacySecrets()

			err := s.SealLegacy()
			assertRecoveryError(t, err, tc.kind, quoted...)
			if !strings.Contains(err.Error(), tc.names) {
				t.Fatalf("error does not name %s: %v", tc.names, err)
			}
			_, err = s.Apply(Change{Op: OpSet, Provider: ProviderOpenRouter, APIKey: NewSecret(fixtureKey2)})
			assertRecoveryError(t, err, tc.kind, quoted...)
			_, err = s.SetExtensionSourceToken(legacySourceURL, NewSecret(fixtureKey2))
			assertRecoveryError(t, err, tc.kind, quoted...)
			assertTreeUnchanged(t, daemonDirOf(s), before, "a failed seal")
			if mustRead(t, s.Path()) != raw {
				t.Fatal("the legacy file was rewritten")
			}
			assertLegacyServed(t, s)
			assertLegacyServed(t, NewStore(s.Path()))
			if c := openRouterCounters(s); c != [2]uint64{} {
				t.Fatalf("a failed seal moved the OpenRouter counters: %v", c)
			}

			tc.clear(t, s)
			if err := s.SealLegacy(); err != nil {
				t.Fatalf("SealLegacy after the cause cleared: %v", err)
			}
			assertNotInTheClear(t, s.Path(), legacySecrets()...)
			if got := openLiteral(t, s.Path()); !reflect.DeepEqual(got, wantSealedDoc(t, raw)) {
				t.Fatal("the late seal lost members")
			}
			assertLegacyServed(t, NewStore(s.Path()))
		})
	}
}

// A sibling bridge still at user_version 1 (or an empty file) does not block
// the credential seal.
func TestSealLegacyIgnoresAnUnsealedSiblingBridge(t *testing.T) {
	for _, version := range []uint32{0, 1} {
		t.Run(fmt.Sprint("user_version ", version), func(t *testing.T) {
			s := testStore(t)
			writeRawCredFile(t, s, legacyFixture("1"))
			writeBridgeHeader(t, daemonDirOf(s), version)
			if err := s.SealLegacy(); err != nil {
				t.Fatalf("SealLegacy beside an unsealed bridge: %v", err)
			}
			assertNotInTheClear(t, s.Path(), legacySecrets()...)
		})
	}
}

// A salt-only keyring surfaces its reduced-protection warning on every
// provider status, before and after the seal; a machine-identity keyring and
// a store with no keyring carry none.
func TestEnvelopeSaltOnlyKeyringStatusWarns(t *testing.T) {
	t.Cleanup(wssecret.SetWarningWriter(io.Discard))

	plainStore := testStore(t)
	writeRawCredFile(t, plainStore, legacyFixture("1"))
	assertProtectionWarning(t, plainStore, "")

	machine := testStore(t)
	setKey(t, machine, fixtureKey)
	assertProtectionWarning(t, NewStore(machine.Path()), "")

	s := testStore(t)
	writeRawCredFile(t, s, legacyFixture("1"))
	k, _ := wssecret.OpenWithProtector(filepath.Dir(s.Path()), wssecret.SaltOnlyProtector())
	if err := k.Ensure(); err != nil || !k.Degraded() {
		t.Fatalf("salt-only keyring = %v, degraded %v", err, k.Degraded())
	}
	assertProtectionWarning(t, NewStore(s.Path()), keyringPathOf(s))
	if err := s.SealLegacy(); err != nil {
		t.Fatalf("SealLegacy under a salt-only keyring: %v", err)
	}
	reopened := NewStore(s.Path())
	assertLegacyServed(t, reopened)
	assertProtectionWarning(t, reopened, keyringPathOf(s))
	statuses, _ := reopened.Status()
	raw, err := json.Marshal(statuses[0])
	if err != nil || !bytes.Contains(raw, []byte(`"protection_warning":`)) {
		t.Fatalf("status JSON lacks protection_warning: %s, %v", raw, err)
	}
	for _, secret := range legacySecrets() {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("status JSON carries a secret")
		}
	}
}

// assertProtectionWarning: every status carries a salt-only warning naming
// keyringPath, or none when keyringPath is "".
func assertProtectionWarning(t *testing.T, s *Store, keyringPath string) {
	t.Helper()
	statuses, err := s.Status()
	if err != nil || len(statuses) == 0 {
		t.Fatalf("Status = %d, %v", len(statuses), err)
	}
	for _, st := range statuses {
		if keyringPath == "" {
			if st.ProtectionWarning != "" {
				t.Fatalf("%s warns without a salt-only keyring: %q", st.Provider, st.ProtectionWarning)
			}
			continue
		}
		if !strings.Contains(st.ProtectionWarning, wssecret.ProtectorSaltOnly) || !strings.Contains(st.ProtectionWarning, keyringPath) {
			t.Fatalf("%s warning = %q", st.Provider, st.ProtectionWarning)
		}
	}
}

// The keyring's reset list holds the keyring beside the default credential
// path and exactly its GenerationPaths, and the mint refusal probes each of
// those generations.
func TestEnvelopeKeyringResetPathsCoverEveryCredentialGeneration(t *testing.T) {
	path, err := DefaultPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authDir := filepath.Dir(path)
	daemonDir := filepath.Dir(authDir)
	committed, retiring, staged := GenerationPaths(path)
	got := wssecret.ResetPaths(authDir)
	want := []string{filepath.Join(authDir, wssecret.KeyringName), committed, retiring, staged}
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Fatalf("ResetPaths = %q, want the prefix %q", got, want)
	}
	for _, p := range got {
		if rel, err := filepath.Rel(daemonDir, p); err != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("reset path %q is outside the daemon directory", p)
		}
	}
	if !slices.Contains(got, filepath.Join(daemonDir, "remote-bridge.sqlite")) {
		t.Fatalf("ResetPaths = %q, lacks the bridge store", got)
	}

	for i, gen := range []string{FileName, filepath.Base(retiring), filepath.Base(staged)} {
		t.Run(gen, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), daemonDirName, dirName)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			genPath := filepath.Join(dir, gen)
			if err := os.WriteFile(genPath, []byte(`{"schema_version":2,"envelope":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			k, _ := wssecret.OpenWithProtector(dir, testKeyringProtector)
			err := k.Ensure()
			if !errors.Is(err, wssecret.ErrMintRefused) || !strings.Contains(err.Error(), genPath) {
				t.Fatalf("generation #%d: Ensure = %v, want a refusal naming %s", i, err, genPath)
			}
			if _, err := os.Lstat(filepath.Join(dir, wssecret.KeyringName)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a refused mint left a keyring: %v", err)
			}
		})
	}
}
