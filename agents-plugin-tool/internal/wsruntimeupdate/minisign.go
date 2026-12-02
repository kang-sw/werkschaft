package wsruntimeupdate

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// The key and signature encodings follow the updater signature format used by
// the desktop shell: each is the base64 of a minisign text file. Only
// minisign's prehashed mode ("ED": Ed25519 over BLAKE2b-512 of the payload) is
// accepted, and the trusted comment must bind exactly one version.

const (
	untrustedPrefix = "untrusted comment: "
	trustedPrefix   = "trusted comment: "
)

// PublicKey is a parsed minisign Ed25519 public key.
type PublicKey struct {
	ID  [8]byte
	Key ed25519.PublicKey
}

func decodeStrictBase64(value string) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) == 0 || base64.StdEncoding.EncodeToString(decoded) != value {
		return nil, errors.New("invalid base64 in runtime update signature or key")
	}
	return decoded, nil
}

// minisignLines decodes base64 text and splits it into lines the same way the
// shell's verifier does: trailing whitespace trimmed, LF or CRLF separators.
func minisignLines(encoded string) ([]string, error) {
	text, err := decodeStrictBase64(encoded)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRightFunc(string(text), unicode.IsSpace), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines, nil
}

func lineAt(lines []string, index int) string {
	if index < len(lines) {
		return lines[index]
	}
	return ""
}

// ParsePublicKey parses the base64 of a two-line minisign public key file.
func ParsePublicKey(encoded string) (PublicKey, error) {
	lines, err := minisignLines(strings.TrimSpace(encoded))
	if err != nil {
		return PublicKey{}, err
	}
	packet, err := decodeStrictBase64(lineAt(lines, 1))
	if err != nil {
		return PublicKey{}, err
	}
	if len(lines) != 2 || !strings.HasPrefix(lines[0], untrustedPrefix) ||
		len(packet) != 42 || string(packet[:2]) != "Ed" {
		return PublicKey{}, errors.New("invalid runtime update public key")
	}
	var key PublicKey
	copy(key.ID[:], packet[2:10])
	key.Key = ed25519.PublicKey(bytes.Clone(packet[10:]))
	return key, nil
}

// Verify checks a base64 minisign signature over payload and requires its
// trusted comment to carry exactly one "version:<version>" field.
func (k PublicKey) Verify(signature string, payload []byte, version string) error {
	comment, err := k.verifyPayload(signature, payload)
	if err != nil {
		return err
	}
	return requireVersionBinding(comment, version)
}

// verifyPayload checks both Ed25519 signatures and returns the now-trusted
// comment. Nothing in payload may be trusted before this succeeds.
func (k PublicKey) verifyPayload(signature string, payload []byte) (string, error) {
	lines, err := minisignLines(strings.TrimSpace(signature))
	if err != nil {
		return "", err
	}
	packet, err := decodeStrictBase64(lineAt(lines, 1))
	if err != nil {
		return "", err
	}
	global, err := decodeStrictBase64(lineAt(lines, 3))
	if err != nil {
		return "", err
	}
	if len(lines) != 4 || !strings.HasPrefix(lines[0], untrustedPrefix) || !strings.HasPrefix(lines[2], trustedPrefix) ||
		len(packet) != 74 || string(packet[:2]) != "ED" || len(global) != ed25519.SignatureSize ||
		!bytes.Equal(k.ID[:], packet[2:10]) {
		return "", errors.New("invalid version-bound runtime update signature or mismatched key")
	}
	if len(k.Key) != ed25519.PublicKeySize {
		return "", errors.New("invalid runtime update public key")
	}
	raw := packet[10:]
	comment := lines[2][len(trustedPrefix):]
	digest := blake2b512(payload)
	signed := append(bytes.Clone(raw), comment...)
	if !ed25519.Verify(k.Key, digest[:], raw) || !ed25519.Verify(k.Key, signed, global) {
		return "", errors.New("could not verify runtime update signature")
	}
	return comment, nil
}

func requireVersionBinding(comment, version string) error {
	var versions []string
	for _, field := range strings.Split(comment, "\t") {
		if strings.HasPrefix(field, "version:") {
			versions = append(versions, field)
		}
	}
	if len(versions) != 1 || versions[0] != "version:"+version {
		return fmt.Errorf("runtime update signature does not bind version %s", version)
	}
	return nil
}
