package wsruntimeupdate

import (
	"encoding/base64"
	"strings"
	"testing"
)

// Offline vector from tauri-plugin-updater 2.14.1 (payload "test"), the same
// vector the shell's Node verifier is tested against: Go must accept exactly
// what Node accepts.
const (
	tauriKeyText = "untrusted comment: minisign public key: A49EF4746FA6E6D7\n" +
		"RWTX5qZvdPSepDGWg2bz8n6ArQnBMwgQK1geVosorcbLzcunD+KJ+cYe"
	tauriSigText = "untrusted comment: signature from tauri secret key\n" +
		"RUTX5qZvdPSepPF2zsjvP/L/TQtBLRnWRvaq+4omK1UEugtQp/USrGiI1v762sDy3id3aor7bRC9ETyeot6lMHHrWoZ5hjUM1Qc=\n" +
		"trusted comment: timestamp:1791649051\tfile:payload\tversion:2.0.0\n" +
		"DDq2CLOEl5cQmC2eJRHlnZPVViOZsu1CjpPKQoei4A/XBfkDqGO0B+QMrcrHgEQ5qV3mne75tdFWhJpqUXh9AA=="
)

func tauriKey(t *testing.T) PublicKey {
	t.Helper()
	key, err := ParsePublicKey(b64([]byte(tauriKeyText)))
	if err != nil {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	return key
}

func wantErr(t *testing.T, err error, fragment string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), fragment) {
		t.Fatalf("error = %v, want containing %q", err, fragment)
	}
}

// replaceLine swaps one base64 line of a minisign text through edit.
func replacePacket(t *testing.T, text string, line int, edit func([]byte) []byte) string {
	t.Helper()
	lines := strings.Split(text, "\n")
	packet, err := base64.StdEncoding.DecodeString(lines[line])
	if err != nil {
		t.Fatal(err)
	}
	lines[line] = b64(edit(packet))
	return strings.Join(lines, "\n")
}

func TestVerifyTauriVector(t *testing.T) {
	key := tauriKey(t)
	sig := b64([]byte(tauriSigText))
	if err := key.Verify(sig, []byte("test"), "2.0.0"); err != nil {
		t.Fatalf("Verify(tauri vector) = %v", err)
	}
	// CRLF text and a trailing newline in the signature file are accepted, as in Node.
	if err := key.Verify(b64([]byte(strings.ReplaceAll(tauriSigText, "\n", "\r\n")+"\r\n")), []byte("test"), "2.0.0"); err != nil {
		t.Fatalf("Verify(CRLF) = %v", err)
	}
	if err := key.Verify(sig+"\n", []byte("test"), "2.0.0"); err != nil {
		t.Fatalf("Verify(trailing newline in file) = %v", err)
	}
	wantErr(t, key.Verify(sig, []byte("tampered"), "2.0.0"), "could not verify")
	wantErr(t, key.Verify(sig, []byte("test"), "2.0.1"), "does not bind")
	edited := b64([]byte(strings.Replace(tauriSigText, "version:2.0.0", "version:2.0.1", 1)))
	wantErr(t, key.Verify(edited, []byte("test"), "2.0.1"), "could not verify")
}

func TestVerifyRejectsMalformedOrForeign(t *testing.T) {
	key := tauriKey(t)
	payload := []byte("test")
	legacy := replacePacket(t, tauriSigText, 1, func(p []byte) []byte { p[1] = 'd'; return p })
	wantErr(t, key.Verify(b64([]byte(legacy)), payload, "2.0.0"), "invalid version-bound")

	otherID := replacePacket(t, tauriKeyText, 1, func(p []byte) []byte { p[2] ^= 0xff; return p })
	other, err := ParsePublicKey(b64([]byte(otherID)))
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, other.Verify(b64([]byte(tauriSigText)), payload, "2.0.0"), "mismatched key")

	sig := b64([]byte(tauriSigText))
	for name, bad := range map[string]string{
		"empty":         "",
		"no padding":    strings.TrimRight(sig, "="),
		"url alphabet":  sig[:4] + "-" + sig[5:],
		"embedded LF":   sig[:8] + "\n" + sig[8:],
		"non-canonical": noncanonical(sig),
	} {
		if bad == sig {
			t.Fatalf("%s: mutation produced the original signature", name)
		}
		wantErr(t, key.Verify(bad, payload, "2.0.0"), "base64")
	}
	threeLines := strings.Join(strings.Split(tauriSigText, "\n")[:3], "\n")
	wantErr(t, key.Verify(b64([]byte(threeLines)), payload, "2.0.0"), "base64")

	for name, text := range map[string]string{
		"three lines":    tauriKeyText + "\nextra",
		"no comment":     strings.Replace(tauriKeyText, "untrusted comment: ", "comment: ", 1),
		"ED packet type": replacePacket(t, tauriKeyText, 1, func(p []byte) []byte { p[1] = 'D'; return p }),
		"short packet":   replacePacket(t, tauriKeyText, 1, func(p []byte) []byte { return p[:41] }),
	} {
		if _, err := ParsePublicKey(b64([]byte(text))); err == nil {
			t.Errorf("ParsePublicKey(%s) accepted a malformed key", name)
		}
	}
	if _, err := ParsePublicKey("!!!"); err == nil {
		t.Error("ParsePublicKey accepted invalid base64")
	}
}

// noncanonical flips unused trailing bits so decoding works but re-encoding differs.
func noncanonical(sig string) string {
	trimmed := strings.TrimRight(sig, "=")
	pad := len(sig) - len(trimmed)
	if pad == 0 {
		return sig + "="
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	last := strings.IndexByte(alphabet, trimmed[len(trimmed)-1])
	return trimmed[:len(trimmed)-1] + string(alphabet[last^1]) + sig[len(trimmed):]
}

func TestVersionBindingNeedsExactlyOneField(t *testing.T) {
	s := newTestSigner(t)
	key, err := ParsePublicKey(s.pubkey())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"version":"1.2.3"}`)
	if err := key.Verify(s.sign(payload, "1.2.3"), payload, "1.2.3"); err != nil {
		t.Fatalf("Verify(test signer) = %v", err)
	}
	wantErr(t, key.Verify(s.signComment(payload, "version:1.2.3\tversion:1.2.3"), payload, "1.2.3"), "does not bind")
	wantErr(t, key.Verify(s.signComment(payload, "timestamp:1"), payload, "1.2.3"), "does not bind")
	wantErr(t, key.Verify(s.signComment(payload, "version:1.2.3 "), payload, "1.2.3"), "does not bind")
}
