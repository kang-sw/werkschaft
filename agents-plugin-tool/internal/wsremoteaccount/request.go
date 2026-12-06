package wsremoteaccount

import (
	"crypto/ed25519"
	"encoding/base64"
	"regexp"
	"strconv"
)

var noncePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// RequestHeaders are the four device authentication headers, without HTTP state.
type RequestHeaders struct {
	Device    string `json:"X-WS-Device"`
	Timestamp string `json:"X-WS-Timestamp"`
	Nonce     string `json:"X-WS-Nonce"`
	Signature string `json:"X-WS-Signature"`
}

// RequestCanonical emits the exact method and path/query as supplied; it never
// normalizes case, escapes or query ordering. Invalid inputs return nil.
func RequestCanonical(method, path, bodySHA256Hex string, ts int64, nonce string) []byte {
	if !stringsOK(method, path, nonce) || method == "" || path == "" || !hexSize(bodySHA256Hex, 64) || ts < 0 || uint64(ts) > maxInteger || !noncePattern.MatchString(nonce) {
		return nil
	}
	return encode(struct {
		Method     string `json:"method"`
		Path       string `json:"path"`
		BodySHA256 string `json:"body_sha256"`
		TS         int64  `json:"ts"`
		Nonce      string `json:"nonce"`
	}{method, path, bodySHA256Hex, ts, nonce})
}
func SignRequest(priv ed25519.PrivateKey, method, path, bodySHA256Hex string, ts int64, nonce string) (RequestHeaders, error) {
	b := RequestCanonical(method, path, bodySHA256Hex, ts, nonce)
	if b == nil || len(priv) != ed25519.PrivateKeySize {
		return RequestHeaders{}, refusal("unauthorized")
	}
	sig := ed25519.Sign(priv, append([]byte(RequestDomain), b...))
	return RequestHeaders{DeviceID(priv.Public().(ed25519.PublicKey)), strconv.FormatInt(ts, 10), nonce, base64.RawURLEncoding.EncodeToString(sig)}, nil
}

// VerifyRequest checks syntax, device/key binding and the request signature.
// Active membership, clock skew and nonce replay protection belong to the caller.
func VerifyRequest(pub ed25519.PublicKey, method, path, bodySHA256Hex string, h RequestHeaders) error {
	ts, ok := unsigned([]byte(h.Timestamp))
	if !ok {
		return refusal("unauthorized")
	}
	b := RequestCanonical(method, path, bodySHA256Hex, int64(ts), h.Nonce)
	sig, ok := decode64(h.Signature, ed25519.SignatureSize)
	if len(pub) != ed25519.PublicKeySize || h.Device != DeviceID(pub) || b == nil || !ok || !ed25519.Verify(pub, append([]byte(RequestDomain), b...), sig) {
		return refusal("unauthorized")
	}
	return nil
}
