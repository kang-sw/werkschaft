package wsremote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type webPushRoundTripper func(*http.Request) (*http.Response, error)

func (f webPushRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func webPushFixture(t *testing.T) (DevicePushRecord, *ecdh.PrivateKey, *ecdsa.PrivateKey) {
	t.Helper()
	ua, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vapid, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	jwk, err := json.Marshal(map[string]string{
		"kty": "EC", "crv": "P-256",
		"x": enc(vapid.X.FillBytes(make([]byte, 32))),
		"y": enc(vapid.Y.FillBytes(make([]byte, 32))),
		"d": enc(vapid.D.FillBytes(make([]byte, 32))),
	})
	if err != nil {
		t.Fatal(err)
	}
	return DevicePushRecord{
		Endpoint: "https://push.example/subscription-secret?token=private",
		P256DH:   enc(ua.PublicKey().Bytes()), Auth: enc([]byte("0123456789abcdef")),
		VAPIDPublicKey: enc(elliptic.Marshal(vapid.Curve, vapid.X, vapid.Y)), VAPIDPrivateKey: string(jwk),
	}, ua, vapid
}

// Independently implement the receiver's RFC 8291 section 3.4 HMAC equations,
// rather than sharing the sender's HKDF helper or ECDH implementation.
func decryptWebPush(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth string) []byte {
	t.Helper()
	if len(body) < 86+17 || body[20] != 65 || binary.BigEndian.Uint32(body[16:20]) != 4096 {
		t.Fatalf("invalid RFC 8188 header: %x", body)
	}
	if len(body[86:]) >= 4096 {
		t.Fatal("expected one short final record")
	}
	curve := elliptic.P256()
	x, y := elliptic.Unmarshal(curve, body[21:86])
	if x == nil {
		t.Fatal("invalid sender ECDH key")
	}
	x, _ = curve.ScalarMult(x, y, ua.Bytes())
	secret := x.FillBytes(make([]byte, 32))
	authBytes, err := base64.RawURLEncoding.DecodeString(auth)
	if err != nil {
		t.Fatal(err)
	}
	mac := func(key, data []byte) []byte {
		h := hmac.New(sha256.New, key)
		_, _ = h.Write(data)
		return h.Sum(nil)
	}
	keyInfo := append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...)
	keyInfo = append(keyInfo, body[21:86]...)
	ikm := mac(mac(authBytes, secret), append(keyInfo, 1))
	prk := mac(body[:16], ikm)
	cek := mac(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := mac(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, nonce, body[86:], nil)
	if err != nil {
		t.Fatalf("independent receiver could not authenticate ciphertext: %v", err)
	}
	i := len(plain) - 1
	for i >= 0 && plain[i] == 0 {
		i--
	}
	if i < 0 || plain[i] != 2 {
		t.Fatal("missing final-record delimiter")
	}
	return plain[:i]
}

// Verify JOSE's raw R||S signature with the standard library, independently of
// jwt/v5. Also insist that the Authorization key is the device's stored key.
func verifyWebPushJWT(t *testing.T, authorization, audience string, now time.Time, key *ecdsa.PrivateKey) {
	t.Helper()
	params := strings.Split(strings.TrimPrefix(authorization, "vapid "), ", k=")
	if !strings.HasPrefix(authorization, "vapid t=") || len(params) != 2 {
		t.Fatalf("invalid VAPID authorization: %q", authorization)
	}
	enc := base64.RawURLEncoding
	public, err := enc.DecodeString(params[1])
	if err != nil || !bytes.Equal(public, elliptic.Marshal(key.Curve, key.X, key.Y)) {
		t.Fatal("VAPID key differs from device key")
	}
	parts := strings.Split(strings.TrimPrefix(params[0], "t="), ".")
	if len(parts) != 3 {
		t.Fatal("invalid JWT serialization")
	}
	decode := func(s string) []byte {
		b, err := enc.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var header map[string]string
	if err := json.Unmarshal(decode(parts[0]), &header); err != nil || header["alg"] != "ES256" || header["typ"] != "JWT" {
		t.Fatalf("unexpected JWT header: %v (%v)", header, err)
	}
	var claims map[string]any
	if err := json.Unmarshal(decode(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if len(claims) != 2 || claims["aud"] != audience || claims["exp"] != float64(now.Add(12*time.Hour).Unix()) {
		t.Fatalf("unexpected claims: %v", claims)
	}
	sig := decode(parts[2])
	hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("invalid ES256 signature")
	}
}

func TestWebPushWire(t *testing.T) {
	push, ua, vapid := webPushFixture(t)
	now := time.Date(2026, 12, 2, 1, 2, 3, 0, time.UTC)
	type request struct {
		method, uri string
		header      http.Header
		body        []byte
		err         error
	}
	requests := make(chan request, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		requests <- request{r.Method, r.URL.RequestURI(), r.Header.Clone(), body, err}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	push.Endpoint = server.URL + "/subscription-secret?token=private"
	sender := WebPushSender{HTTPClient: server.Client(), Now: func() time.Time { return now }}
	var previous []byte
	for i := 0; i < 2; i++ {
		if expired, err := sender.Send(context.Background(), push, WebPushPayload{}); err != nil || expired {
			t.Fatalf("Send = %v, %v", expired, err)
		}
		r := <-requests // Send has completed this handler's request.
		if r.err != nil || r.method != "POST" || r.uri != "/subscription-secret?token=private" {
			t.Fatalf("unexpected request: %+v", r)
		}
		if r.header.Get("Content-Encoding") != "aes128gcm" || r.header.Get("Content-Type") != "application/octet-stream" || r.header.Get("TTL") != "60" {
			t.Fatalf("unexpected headers: %v", r.header)
		}
		verifyWebPushJWT(t, r.header.Get("Authorization"), server.URL, now, vapid)
		if got := string(decryptWebPush(t, r.body, ua, push.Auth)); got != `{"v":1,"kind":"remote_activity"}` {
			t.Fatalf("non-neutral payload: %s", got)
		}
		if i > 0 && (bytes.Equal(previous[:16], r.body[:16]) || bytes.Equal(previous[21:86], r.body[21:86])) {
			t.Fatal("salt or encryption key reused")
		}
		vapidBytes, _ := base64.RawURLEncoding.DecodeString(push.VAPIDPublicKey)
		if bytes.Equal(vapidBytes, r.body[21:86]) {
			t.Fatal("VAPID signing key reused for encryption")
		}
		previous = r.body
	}
}

func TestWebPushInvalidSubscription(t *testing.T) {
	base, _, _ := webPushFixture(t)
	changeJWK := func(field, value string) func(*DevicePushRecord) {
		return func(p *DevicePushRecord) {
			var jwk map[string]string
			if err := json.Unmarshal([]byte(p.VAPIDPrivateKey), &jwk); err != nil {
				t.Fatal(err)
			}
			jwk[field] = value
			b, err := json.Marshal(jwk)
			if err != nil {
				t.Fatal(err)
			}
			p.VAPIDPrivateKey = string(b)
		}
	}
	tests := map[string]func(*DevicePushRecord){
		"not JSON": func(p *DevicePushRecord) { p.VAPIDPrivateKey = "secret-invalid-json" },
		"key type": changeJWK("kty", "RSA"), "curve": changeJWK("crv", "P-384"),
		"missing x": changeJWK("x", ""), "missing y": changeJWK("y", ""), "missing d": changeJWK("d", ""),
		"bad encoding": changeJWK("x", "!"), "short scalar": changeJWK("d", "AA"),
		"zero scalar":                changeJWK("d", base64.RawURLEncoding.EncodeToString(make([]byte, 32))),
		"large scalar":               changeJWK("d", base64.RawURLEncoding.EncodeToString(elliptic.P256().Params().N.FillBytes(make([]byte, 32)))),
		"point off curve":            changeJWK("x", base64.RawURLEncoding.EncodeToString(make([]byte, 32))),
		"private public mismatch":    changeJWK("d", base64.RawURLEncoding.EncodeToString(big.NewInt(1).FillBytes(make([]byte, 32)))),
		"claimed public mismatch":    func(p *DevicePushRecord) { p.VAPIDPublicKey = p.P256DH },
		"claimed public malformed":   func(p *DevicePushRecord) { p.VAPIDPublicKey = "!" },
		"subscription key malformed": func(p *DevicePushRecord) { p.P256DH = "!" },
		"subscription key short":     func(p *DevicePushRecord) { p.P256DH = "AA" },
		"subscription point off curve": func(p *DevicePushRecord) {
			p.P256DH = base64.RawURLEncoding.EncodeToString(append([]byte{4}, make([]byte, 64)...))
		},
		"auth malformed": func(p *DevicePushRecord) { p.Auth = "!" },
		"auth short":     func(p *DevicePushRecord) { p.Auth = "AA" },
		"auth long":      func(p *DevicePushRecord) { p.Auth = base64.RawURLEncoding.EncodeToString(make([]byte, 17)) },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			push := base
			mutate(&push)
			sender := WebPushSender{HTTPClient: &http.Client{Transport: webPushRoundTripper(func(*http.Request) (*http.Response, error) {
				t.Error("invalid subscription reached network")
				return nil, errors.New("unexpected request")
			})}}
			if expired, err := sender.Send(context.Background(), push, WebPushPayload{}); err == nil || expired {
				t.Fatalf("Send = %v, %v", expired, err)
			} else if strings.Contains(err.Error(), "secret-invalid-json") {
				t.Fatal("private JWK leaked in error")
			}
		})
	}
}

func TestWebPushEndpoints(t *testing.T) {
	push, _, vapid := webPushFixture(t)
	now := time.Unix(1800000000, 0)
	valid := map[string]string{
		"https://Push.Example:443/path?secret=1": "https://push.example",
		"https://push.example:8443/path":         "https://push.example:8443",
		"http://127.0.0.1:8123/push":             "http://127.0.0.1:8123",
		"http://[::1]:8123/push":                 "http://[::1]:8123",
		"http://127.0.0.1:80/push":               "http://127.0.0.1",
		"https://[::1]:443/push":                 "https://[::1]",
	}
	for endpoint, audience := range valid {
		t.Run(endpoint, func(t *testing.T) {
			push := push
			push.Endpoint, push.VAPIDPublicKey = endpoint, "" // Optional public field may be absent.
			sender := WebPushSender{Now: func() time.Time { return now }, HTTPClient: &http.Client{Transport: webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
				verifyWebPushJWT(t, r.Header.Get("Authorization"), audience, now, vapid)
				return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
			})}}
			if expired, err := sender.Send(context.Background(), push, WebPushPayload{}); err != nil || expired {
				t.Fatalf("Send = %v, %v", expired, err)
			}
		})
	}
	for _, endpoint := range []string{"", "/push", "//push.example/push", "http://push.example/push", "http://localhost/push", "http://127.0.0.2/push", "http://[::ffff:127.0.0.1]/push", "http://[::2]/push", "ftp://127.0.0.1/push", "https://user:pass@push.example/push", "https://push.example/#fragment", "https://push.example/#", "https://", "https://push.example:bad/push", "https://push.example:0/push", "https://push.example:65536/push", "https://push.example:/push", "https://push.example/%zz"} {
		t.Run(endpoint, func(t *testing.T) {
			push := push
			push.Endpoint = endpoint
			sender := WebPushSender{HTTPClient: &http.Client{Transport: webPushRoundTripper(func(*http.Request) (*http.Response, error) {
				t.Error("invalid endpoint reached network")
				return nil, errors.New("unexpected request")
			})}}
			if expired, err := sender.Send(context.Background(), push, WebPushPayload{}); err == nil || expired {
				t.Fatalf("Send = %v, %v", expired, err)
			}
		})
	}
}

func TestWebPushResponseStatus(t *testing.T) {
	push, _, _ := webPushFixture(t)
	for _, status := range []int{200, 201, 202, 204, 301, 307, 400, 401, 403, 404, 410, 429, 500, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			sender := WebPushSender{HTTPClient: &http.Client{Transport: webPushRoundTripper(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private provider response")), Header: make(http.Header)}, nil
			})}}
			expired, err := sender.Send(context.Background(), push, WebPushPayload{})
			wantExpired := status == 404 || status == 410
			wantError := !wantExpired && (status < 200 || status >= 300)
			if expired != wantExpired || (err != nil) != wantError {
				t.Fatalf("Send = %v, %v", expired, err)
			}
			if err != nil && strings.Contains(err.Error(), "private provider response") {
				t.Fatal("provider body leaked")
			}
		})
	}
}

func TestWebPushRejectsRedirect(t *testing.T) {
	push, _, _ := webPushFixture(t)
	var redirected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			redirected.Add(1)
		}
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	push.Endpoint = server.URL + "/subscription"
	var policyCalls int
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { policyCalls++; return nil }
	sender := WebPushSender{HTTPClient: client}
	if expired, err := sender.Send(context.Background(), push, WebPushPayload{}); err == nil || expired || redirected.Load() != 0 || policyCalls != 0 {
		t.Fatalf("redirect followed: expired=%v err=%v requests=%d policy=%d", expired, err, redirected.Load(), policyCalls)
	}
	_ = client.CheckRedirect(nil, nil)
	if policyCalls != 1 {
		t.Fatal("caller's redirect policy mutated")
	}
}

func TestWebPushTransportErrorsAndCancellation(t *testing.T) {
	push, _, _ := webPushFixture(t)
	sender := WebPushSender{HTTPClient: &http.Client{Transport: webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New(r.URL.String())
	})}}
	if expired, err := sender.Send(context.Background(), push, WebPushPayload{}); err == nil || expired || strings.Contains(err.Error(), "subscription-secret") || strings.Contains(err.Error(), "private") {
		t.Fatalf("transport error not redacted: expired=%v err=%v", expired, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sender.HTTPClient.Transport = webPushRoundTripper(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	if expired, err := sender.Send(ctx, push, WebPushPayload{}); expired || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v, %v", expired, err)
	}
}

func TestWebPushDefaultClientRejectsLoopback(t *testing.T) {
	push, _, _ := webPushFixture(t)
	for _, endpoint := range []string{"http://127.0.0.1:8123/push", "http://[::1]:8123/push", "https://127.0.0.1/push", "https://localhost/push", "https://[::1]/push"} {
		t.Run(endpoint, func(t *testing.T) {
			push.Endpoint = endpoint
			if _, err := (&WebPushSender{}).Send(context.Background(), push, WebPushPayload{}); err == nil || !strings.Contains(err.Error(), "requires HTTPS") {
				t.Fatalf("default client accepted loopback: %v", err)
			}
			if err := validateBridgePush(push, nil); err == nil {
				t.Fatal("bridge accepted loopback with default client")
			}
			if err := validateBridgePush(push, &http.Client{}); err != nil {
				t.Fatalf("injected test client rejected loopback: %v", err)
			}
		})
	}
}
