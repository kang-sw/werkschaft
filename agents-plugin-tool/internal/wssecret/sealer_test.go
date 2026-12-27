package wssecret

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/hkdf"
)

// typedKinds are the mutually exclusive failure sentinels a single operation
// reports; ErrIdentityUnavailable is a cause and may accompany one of them.
var typedKinds = []error{ErrAbsent, ErrKeyMismatch, ErrAuthFailed, ErrKeyringUnreadable, ErrMintRefused}

// mustKind asserts err satisfies want and no other typed kind.
func mustKind(t *testing.T, label string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: err = %v, want %v", label, err, want)
	}
	for _, kind := range typedKinds {
		if kind != want && errors.Is(err, kind) {
			t.Fatalf("%s: err = %v also matches %v", label, err, kind)
		}
	}
}

// leakedForm returns the first form of a secret that text carries: raw, hex,
// or base64, whole or as its leading or trailing 8-byte window; "" if none.
// Secrets shorter than 4 bytes are ignored.
func leakedForm(text string, secrets ...[]byte) string {
	for _, s := range secrets {
		if len(s) < 4 {
			continue
		}
		forms := []string{string(s)}
		for _, w := range [][]byte{s, s[:min(8, len(s))], s[len(s)-min(8, len(s)):]} {
			forms = append(forms, hex.EncodeToString(w), strings.ToUpper(hex.EncodeToString(w)),
				base64.StdEncoding.EncodeToString(w), base64.RawStdEncoding.EncodeToString(w), base64.RawURLEncoding.EncodeToString(w))
		}
		for _, f := range forms {
			if strings.Contains(text, f) {
				return f
			}
		}
	}
	return ""
}

// assertSafeDiag fails when err is nil or its text carries a secret.
func assertSafeDiag(t *testing.T, label string, err error, secrets ...[]byte) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: nil error", label)
	}
	if f := leakedForm(err.Error(), secrets...); f != "" {
		t.Fatalf("%s: diagnostic %q quotes secret material %q", label, err, f)
	}
}

// mintedKeyring mints a fresh keyring under p in its own fixture directory.
func mintedKeyring(t *testing.T, p Protector) (*Keyring, string) {
	t.Helper()
	authDir, _ := fixtureDirs(t)
	k, err := OpenWithProtector(authDir, p)
	if !errors.Is(err, ErrAbsent) {
		t.Fatalf("OpenWithProtector = %v, want ErrAbsent", err)
	}
	if err := k.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return k, authDir
}

func mustSealer(t *testing.T, k *Keyring, purpose string) *Sealer {
	t.Helper()
	s, err := k.Sealer(purpose)
	if err != nil {
		t.Fatalf("Sealer(%q): %v", purpose, err)
	}
	return s
}

// specSubkey derives a purpose subkey from the wire contract, independently
// of the package's deriveKey.
func specSubkey(t *testing.T, dek []byte, purpose string) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, dek, nil, []byte("werkschaft/wssecret/v1/"+purpose)), key); err != nil {
		t.Fatal(err)
	}
	return key
}

func specGCM(t *testing.T, key []byte) cipher.AEAD {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

// The binary form is version | key_id | nonce | ciphertext||tag under the
// HKDF purpose subkey, and every seal draws a fresh nonce.
func TestSealerBinaryLayoutMatchesSpec(t *testing.T) {
	k, _ := mintedKeyring(t, smokeProtector())
	s := mustSealer(t, k, PurposeCredentials)
	if s.Purpose() != PurposeCredentials || s.KeyID() != k.KeyID() {
		t.Fatalf("sealer purpose %q key %q, keyring key %q", s.Purpose(), s.KeyID(), k.KeyID())
	}
	plain, aad := []byte("layout-plaintext-secret"), []byte("store/row/7")
	sealed, err := s.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) != 1+8+12+len(plain)+16 || sealed[0] != 0x02 || hex.EncodeToString(sealed[1:9]) != k.KeyID() {
		t.Fatalf("sealed layout: len %d version %#x key %x", len(sealed), sealed[0], sealed[1:9])
	}
	aead := specGCM(t, specSubkey(t, k.loaded().dek, PurposeCredentials))
	if got, err := aead.Open(nil, sealed[9:21], sealed[21:], aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("spec decrypt = %q, %v", got, err)
	}
	again, err := s.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(again[9:21], sealed[9:21]) || bytes.Equal(again, sealed) {
		t.Fatal("two seals reused a nonce")
	}
	for _, tc := range []struct{ plain, aad []byte }{{nil, nil}, {[]byte{}, []byte("a")}, {bytes.Repeat([]byte{0}, 4096), nil}} {
		out, err := s.Seal(tc.plain, tc.aad)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.Open(out, tc.aad)
		if err != nil || !bytes.Equal(got, tc.plain) || len(out) != sealedHeaderSize+len(tc.plain)+tagSize {
			t.Fatalf("round trip len %d = %d bytes, %v", len(tc.plain), len(got), err)
		}
	}
}

// Each malformed, truncated, or tampered binary value fails with its typed
// error, names the keyring, and quotes no secret bytes.
func TestSealerBinaryTamperTypedErrors(t *testing.T) {
	k, _ := mintedKeyring(t, smokeProtector())
	s := mustSealer(t, k, PurposeCredentials)
	plain, aad := []byte("tamper-plaintext-secret"), []byte("aad/1")
	sealed, err := s.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	flip := func(i int) []byte {
		out := append([]byte(nil), sealed...)
		out[i] ^= 0x01
		return out
	}
	cases := []struct {
		name   string
		sealed []byte
		aad    []byte
		want   error
		reason string
	}{
		{"nil", nil, aad, ErrAuthFailed, "empty"},
		{"empty", []byte{}, aad, ErrAuthFailed, "empty"},
		{"version", append([]byte{0x01}, sealed[1:]...), aad, ErrAuthFailed, "unsupported sealed value format"},
		{"version only", sealed[:1], aad, ErrAuthFailed, "truncated"},
		{"header only", sealed[:sealedHeaderSize], aad, ErrAuthFailed, "truncated"},
		{"short tag", sealed[:sealedHeaderSize+tagSize-1], aad, ErrAuthFailed, "truncated"},
		{"cut tag", sealed[:len(sealed)-1], aad, ErrAuthFailed, "tampered"},
		{"appended", append(append([]byte(nil), sealed...), 0), aad, ErrAuthFailed, "tampered"},
		{"key id bit", flip(1), aad, ErrKeyMismatch, "different keyring"},
		{"nonce bit", flip(1 + keyIDSize), aad, ErrAuthFailed, "tampered"},
		{"ciphertext bit", flip(sealedHeaderSize), aad, ErrAuthFailed, "tampered"},
		{"tag bit", flip(len(sealed) - 1), aad, ErrAuthFailed, "tampered"},
		{"aad mismatch", sealed, []byte("aad/2"), ErrAuthFailed, "tampered"},
		{"aad dropped", sealed, nil, ErrAuthFailed, "tampered"},
	}
	for _, tc := range cases {
		got, err := s.Open(tc.sealed, tc.aad)
		if got != nil {
			t.Fatalf("%s: returned plaintext %q", tc.name, got)
		}
		mustKind(t, tc.name, err, tc.want)
		if msg := err.Error(); !strings.Contains(msg, k.Path()) || !strings.Contains(msg, tc.reason) {
			t.Fatalf("%s: diagnostic %q lacks keyring path or %q", tc.name, msg, tc.reason)
		}
		assertSafeDiag(t, tc.name, err, plain, sealed[sealedHeaderSize:], sealed[1+keyIDSize:sealedHeaderSize], k.loaded().dek)
	}
	if got, err := s.Open(sealed, aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("intact value after failures = %q, %v", got, err)
	}
}

// Another keyring's value is ErrKeyMismatch naming both key ids; a value
// relabelled with this keyring's id still fails authentication.
func TestSealerForeignKeyringMismatch(t *testing.T) {
	a, _ := mintedKeyring(t, smokeProtector())
	b, _ := mintedKeyring(t, smokeProtector())
	if a.KeyID() == b.KeyID() {
		t.Fatal("two mints share a key id")
	}
	sa, sb := mustSealer(t, a, PurposeCredentials), mustSealer(t, b, PurposeCredentials)
	plain, aad := []byte("foreign-plaintext"), []byte("aad")
	sealed, err := sa.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	env, err := sa.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	_, binErr := sb.Open(sealed, aad)
	_, envErr := sb.OpenEnvelope(env, aad)
	for label, err := range map[string]error{"binary": binErr, "envelope": envErr} {
		mustKind(t, label, err, ErrKeyMismatch)
		if msg := err.Error(); !strings.Contains(msg, a.KeyID()) || !strings.Contains(msg, "this keyring is "+b.KeyID()) {
			t.Fatalf("%s: diagnostic %q does not name both key ids", label, msg)
		}
		assertSafeDiag(t, label, err, plain, sealed[sealedHeaderSize:], env.Ciphertext, a.loaded().dek, b.loaded().dek)
	}
	forged := append([]byte(nil), sealed...)
	copy(forged[1:], b.loaded().keyID[:])
	_, err = sb.Open(forged, aad)
	mustKind(t, "relabelled binary", err, ErrAuthFailed)
	env.KeyID = b.KeyID()
	_, err = sb.OpenEnvelope(env, aad)
	mustKind(t, "relabelled envelope", err, ErrAuthFailed)
}

// The JSON envelope has exactly alg, key_id, nonce, and ciphertext (base64),
// decrypts under the spec subkey, and shares the binary form's AEAD.
func TestEnvelopeJSONShapeMatchesSpec(t *testing.T) {
	k, _ := mintedKeyring(t, smokeProtector())
	s := mustSealer(t, k, PurposeCredentials)
	plain, aad := []byte(`{"providers":{"x":"envelope-secret"}}`), []byte("credentials.json")
	env, err := s.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("envelope-secret")) {
		t.Fatalf("envelope JSON carries plaintext: %s", raw)
	}
	var members map[string]any
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(members))
	for key := range members {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if want := []string{"alg", "ciphertext", "key_id", "nonce"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("envelope members = %q, want %q", keys, want)
	}
	nonce, nerr := base64.StdEncoding.DecodeString(members["nonce"].(string))
	ct, cerr := base64.StdEncoding.DecodeString(members["ciphertext"].(string))
	if members["alg"] != "A256GCM" || members["key_id"] != k.KeyID() || nerr != nil || cerr != nil || len(nonce) != 12 || len(ct) != len(plain)+16 {
		t.Fatalf("envelope members = %v (nonce %d bytes, ciphertext %d bytes)", members, len(nonce), len(ct))
	}
	aead := specGCM(t, specSubkey(t, k.loaded().dek, PurposeCredentials))
	if got, err := aead.Open(nil, nonce, ct, aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("spec decrypt = %q, %v", got, err)
	}
	other, err := s.SealEnvelope(plain, aad)
	if err != nil || bytes.Equal(other.Nonce, env.Nonce) {
		t.Fatalf("second envelope reused a nonce (%v)", err)
	}
	sealed, err := s.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	fromBinary := Envelope{Alg: EnvelopeAlg, KeyID: k.KeyID(), Nonce: sealed[9:21], Ciphertext: sealed[21:]}
	if got, err := s.OpenEnvelope(fromBinary, aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("binary value as envelope = %q, %v", got, err)
	}
}

// Each invalid or tampered envelope fails with its typed error and quotes no
// secret bytes.
func TestEnvelopeTamperTypedErrors(t *testing.T) {
	k, _ := mintedKeyring(t, smokeProtector())
	s := mustSealer(t, k, PurposeCredentials)
	plain, aad := []byte("envelope-tamper-secret"), []byte("aad")
	env, err := s.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(fn func(*Envelope)) Envelope {
		out := env
		out.Nonce = append([]byte(nil), env.Nonce...)
		out.Ciphertext = append([]byte(nil), env.Ciphertext...)
		fn(&out)
		return out
	}
	foreign := strings.Repeat("0", 16)
	if foreign == k.KeyID() {
		foreign = strings.Repeat("1", 16)
	}
	cases := []struct {
		name   string
		env    Envelope
		aad    []byte
		want   error
		reason string
	}{
		{"zero", Envelope{}, aad, ErrAuthFailed, "unsupported envelope algorithm"},
		{"alg", edit(func(e *Envelope) { e.Alg = "A128GCM" }), aad, ErrAuthFailed, "unsupported envelope algorithm"},
		{"alg case", edit(func(e *Envelope) { e.Alg = "a256gcm" }), aad, ErrAuthFailed, "unsupported envelope algorithm"},
		{"key id empty", edit(func(e *Envelope) { e.KeyID = "" }), aad, ErrAuthFailed, "key_id is malformed"},
		{"key id upper", edit(func(e *Envelope) { e.KeyID = "A" + k.KeyID()[1:] }), aad, ErrAuthFailed, "key_id is malformed"},
		{"key id short", edit(func(e *Envelope) { e.KeyID = k.KeyID()[:15] }), aad, ErrAuthFailed, "key_id is malformed"},
		{"key id non-hex", edit(func(e *Envelope) { e.KeyID = "zz" + k.KeyID()[2:] }), aad, ErrAuthFailed, "key_id is malformed"},
		{"key id foreign", edit(func(e *Envelope) { e.KeyID = foreign }), aad, ErrKeyMismatch, "different keyring"},
		{"nonce missing", edit(func(e *Envelope) { e.Nonce = nil }), aad, ErrAuthFailed, "nonce has the wrong length"},
		{"nonce short", edit(func(e *Envelope) { e.Nonce = e.Nonce[:11] }), aad, ErrAuthFailed, "nonce has the wrong length"},
		{"nonce long", edit(func(e *Envelope) { e.Nonce = append(e.Nonce, 0) }), aad, ErrAuthFailed, "nonce has the wrong length"},
		{"ciphertext missing", edit(func(e *Envelope) { e.Ciphertext = nil }), aad, ErrAuthFailed, "truncated"},
		{"ciphertext short", edit(func(e *Envelope) { e.Ciphertext = e.Ciphertext[:tagSize-1] }), aad, ErrAuthFailed, "truncated"},
		{"nonce bit", edit(func(e *Envelope) { e.Nonce[0] ^= 1 }), aad, ErrAuthFailed, "tampered"},
		{"ciphertext bit", edit(func(e *Envelope) { e.Ciphertext[0] ^= 1 }), aad, ErrAuthFailed, "tampered"},
		{"tag bit", edit(func(e *Envelope) { e.Ciphertext[len(e.Ciphertext)-1] ^= 1 }), aad, ErrAuthFailed, "tampered"},
		{"tag only", edit(func(e *Envelope) { e.Ciphertext = e.Ciphertext[len(e.Ciphertext)-tagSize:] }), aad, ErrAuthFailed, "tampered"},
		{"aad mismatch", env, []byte("other"), ErrAuthFailed, "tampered"},
	}
	for _, tc := range cases {
		got, err := s.OpenEnvelope(tc.env, tc.aad)
		if got != nil {
			t.Fatalf("%s: returned plaintext %q", tc.name, got)
		}
		mustKind(t, tc.name, err, tc.want)
		if !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), k.Path()) {
			t.Fatalf("%s: diagnostic %q lacks keyring path or %q", tc.name, err, tc.reason)
		}
		assertSafeDiag(t, tc.name, err, plain, env.Ciphertext, env.Nonce, k.loaded().dek)
	}
	if got, err := s.OpenEnvelope(env, aad); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("intact envelope after failures = %q, %v", got, err)
	}
}

// Purposes derive distinct subkeys from one master key: a value sealed for
// one store fails authentication under another despite the same key id.
func TestSealerPurposeSubkeysSeparate(t *testing.T) {
	k, _ := mintedKeyring(t, smokeProtector())
	cred, bridge := mustSealer(t, k, PurposeCredentials), mustSealer(t, k, PurposeBridge)
	if cred.KeyID() != bridge.KeyID() {
		t.Fatal("purposes on one keyring report different key ids")
	}
	plain, aad := []byte("purpose-secret"), []byte("aad")
	sealed, err := cred.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	_, err = bridge.Open(sealed, aad)
	mustKind(t, "binary across purposes", err, ErrAuthFailed)
	env, err := bridge.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	_, err = cred.OpenEnvelope(env, aad)
	mustKind(t, "envelope across purposes", err, ErrAuthFailed)

	dek := k.loaded().dek
	seen := map[string]string{hex.EncodeToString(dek): "master key"}
	for purpose := range purposes {
		got, err := deriveKey(dek, nil, subkeyInfoBase+purpose)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, specSubkey(t, dek, purpose)) {
			t.Fatalf("subkey for %q does not follow the spec info string", purpose)
		}
		if prev, dup := seen[hex.EncodeToString(got)]; dup {
			t.Fatalf("subkey for %q equals %s", purpose, prev)
		}
		seen[hex.EncodeToString(got)] = purpose
	}
}

// The HTTP auth purpose seals with its own AEAD subkey: it round-trips under
// the spec subkey and neither direction opens across the credentials purpose.
func TestPurposeHTTPAuthSealsUnderItsOwnSubkey(t *testing.T) {
	if kind, ok := purposes[PurposeHTTPAuth]; !ok || kind != kindAEAD || PurposeHTTPAuth != "http-auth" {
		t.Fatalf("purpose %q kind = %v, %v", PurposeHTTPAuth, kind, ok)
	}
	k, _ := mintedKeyring(t, smokeProtector())
	httpAuth, cred := mustSealer(t, k, PurposeHTTPAuth), mustSealer(t, k, PurposeCredentials)
	plain, aad := []byte("http-auth-document"), []byte("werkschaft/http-auth.json/v1")
	env, err := httpAuth.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	got, err := specGCM(t, specSubkey(t, k.loaded().dek, PurposeHTTPAuth)).Open(nil, env.Nonce, env.Ciphertext, aad)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("spec open = %q, %v", got, err)
	}
	_, err = cred.OpenEnvelope(env, aad)
	mustKind(t, "credentials opens http-auth", err, ErrAuthFailed)
	credEnv, err := cred.SealEnvelope(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	_, err = httpAuth.OpenEnvelope(credEnv, aad)
	mustKind(t, "http-auth opens credentials", err, ErrAuthFailed)
}

// LookupMAC is HMAC-SHA256 under the lookup subkey: deterministic per keyring,
// distinct across keyrings and inputs, and the lookup purpose cannot seal.
func TestLookupMACKeyedPerKeyring(t *testing.T) {
	a, _ := mintedKeyring(t, smokeProtector())
	b, _ := mintedKeyring(t, smokeProtector())
	la, lb := mustSealer(t, a, PurposeBridgeLookup), mustSealer(t, b, PurposeBridgeLookup)
	code := []byte("pairing-code-123456")
	got := la.LookupMAC(code)
	mac := hmac.New(sha256.New, specSubkey(t, a.loaded().dek, PurposeBridgeLookup))
	mac.Write(code)
	if want := mac.Sum(nil); !bytes.Equal(got, want) || len(got) != 32 {
		t.Fatalf("LookupMAC = %x, want spec HMAC %x", got, want)
	}
	if !bytes.Equal(la.LookupMAC(code), got) {
		t.Fatal("LookupMAC is not deterministic")
	}
	if bytes.Equal(lb.LookupMAC(code), got) {
		t.Fatal("LookupMAC agrees across keyrings")
	}
	if bytes.Equal(la.LookupMAC([]byte("pairing-code-123457")), got) || bytes.Equal(la.LookupMAC(nil), got) {
		t.Fatal("LookupMAC collides across inputs")
	}
	credMAC := hmac.New(sha256.New, specSubkey(t, a.loaded().dek, PurposeCredentials))
	credMAC.Write(code)
	if bytes.Equal(credMAC.Sum(nil), got) {
		t.Fatal("lookup subkey equals the credentials subkey")
	}

	if _, err := la.Seal(code, nil); err == nil || !strings.Contains(err.Error(), "cannot seal") {
		t.Fatalf("lookup Seal = %v", err)
	}
	if _, err := la.Open(make([]byte, 64), nil); err == nil || errors.Is(err, ErrAuthFailed) {
		t.Fatalf("lookup Open = %v, want a non-auth refusal", err)
	}
	if _, err := la.SealEnvelope(code, nil); err == nil {
		t.Fatal("lookup SealEnvelope succeeded")
	}
	if _, err := la.OpenEnvelope(Envelope{}, nil); err == nil || errors.Is(err, ErrAuthFailed) {
		t.Fatalf("lookup OpenEnvelope = %v, want a non-auth refusal", err)
	}
	func() {
		defer func() {
			if r := recover(); r == nil || !strings.Contains(r.(string), PurposeCredentials) {
				t.Fatalf("LookupMAC on a sealing purpose recovered %v, want a panic naming it", r)
			}
		}()
		mustSealer(t, a, PurposeCredentials).LookupMAC(code)
	}()
}

// An unknown purpose is refused before the keyring is consulted.
func TestSealerUnknownPurposeRefused(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	k, _ := OpenWithProtector(authDir, smokeProtector())
	for _, purpose := range []string{"", "Credentials", "unknown"} {
		_, err := k.Sealer(purpose)
		if err == nil || errors.Is(err, ErrAbsent) || !strings.Contains(err.Error(), "unknown purpose") {
			t.Fatalf("Sealer(%q) on absent keyring = %v", purpose, err)
		}
	}
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Sealer("unknown"); err == nil || !strings.Contains(err.Error(), "unknown purpose") {
		t.Fatalf("Sealer(unknown) on loaded keyring = %v", err)
	}
}

// One handle serves one cached sealer per purpose to concurrent callers, and
// a sealer seals and opens concurrently.
func TestSealerConcurrentSharedCache(t *testing.T) {
	k, _ := mintedKeyring(t, smokeProtector())
	const workers = 16
	start := make(chan struct{})
	sealers := make([]*Sealer, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s, err := k.Sealer(PurposeBridge)
			if err != nil {
				errs[i] = err
				return
			}
			sealers[i] = s
			plain := []byte{byte(i), 'v'}
			aad := []byte{byte(i)}
			for range 32 {
				sealed, err := s.Seal(plain, aad)
				if err != nil {
					errs[i] = err
					return
				}
				got, err := s.Open(sealed, aad)
				if err != nil || !bytes.Equal(got, plain) {
					errs[i] = errors.Join(err, errors.New("round trip mismatch"))
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	for i := range workers {
		if errs[i] != nil || sealers[i] != sealers[0] {
			t.Fatalf("worker %d: err %v, sealer shared %v", i, errs[i], sealers[i] == sealers[0])
		}
	}
}
