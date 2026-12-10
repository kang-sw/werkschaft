package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func transferTuneFixture() *Daemon {
	d := &Daemon{}
	d.endpoint.Token = "secret"
	profiles := []string{"builder", "other"}
	d.lockProfiles.Store(&profiles)
	return d
}

func TestLockTransferTuneGuards(t *testing.T) {
	valid := `{"profile":"builder","direction":"upload"}`
	for _, tc := range []struct {
		name, method, token, peer, origin, body, code string
		status                                        int
	}{
		{name: "method", method: "GET", status: 405, code: "method_not_allowed"},
		{name: "missing bearer", status: 401, code: "unauthorized"},
		{name: "wrong bearer", token: "wrong", status: 401, code: "unauthorized"},
		{name: "non-loopback", token: "secret", peer: "192.0.2.1:12", status: 403, code: "forbidden"},
		{name: "origin", token: "secret", origin: "http://127.0.0.1", status: 403, code: "forbidden"},
		{name: "malformed", token: "secret", body: "{", status: 400, code: "bad_json"},
		{name: "extra value", token: "secret", body: valid + " {}", status: 400, code: "bad_json"},
		{name: "extra garbage", token: "secret", body: valid + " x", status: 400, code: "bad_json"},
		{name: "unknown field", token: "secret", body: `{"profile":"builder","direction":"upload","extra":1}`, status: 400, code: "bad_json"},
		{name: "oversized body", token: "secret", body: `{"profile":"` + strings.Repeat("x", 4096) + `","direction":"upload"}`, status: 400, code: "bad_json"},
		{name: "oversized whitespace", token: "secret", body: valid + strings.Repeat(" ", 4096), status: 400, code: "bad_json"},
		{name: "direction", token: "secret", body: `{"profile":"builder","direction":"sideways"}`, status: 400, code: "bad_direction"},
		{name: "missing direction", token: "secret", body: `{"profile":"builder"}`, status: 400, code: "bad_direction"},
		{name: "unknown profile", token: "secret", body: `{"profile":"stray","direction":"upload"}`, status: 404, code: "unknown_profile"},
		{name: "local profile", token: "secret", body: `{"profile":"local","direction":"upload"}`, status: 404, code: "unknown_profile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := transferTuneFixture()
			method, peer, body := tc.method, tc.peer, tc.body
			if method == "" {
				method = http.MethodPost
			}
			if peer == "" {
				peer = "127.0.0.1:12"
			}
			if body == "" {
				body = valid
			}
			r := httptest.NewRequest(method, "http://127.0.0.1"+LockTransferTunePath, strings.NewReader(body))
			r.RemoteAddr = peer
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			d.handleLockTransferTune(w, r)
			var answer struct{ Code string }
			if w.Code != tc.status || json.Unmarshal(w.Body.Bytes(), &answer) != nil || answer.Code != tc.code {
				t.Fatalf("got %d %s, want %d %s", w.Code, w.Body.String(), tc.status, tc.code)
			}
			if d.lockTransferTune.controller != nil {
				t.Fatal("refused request allocated controller")
			}
		})
	}
}

func transferTuneEndpoint(t *testing.T, server *httptest.Server) Endpoint {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return Endpoint{Port: port, Token: "secret"}
}

func TestLockTransferTuneState(t *testing.T) {
	d := transferTuneFixture()
	// Use full routing to pin registration and machine-bearer access exemption.
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	ep := transferTuneEndpoint(t, server)
	body := LockTransferTuneBody{Profile: "builder", Direction: wslockremote.DirectionUpload}
	send := func(want wslockremote.CompressionTier) {
		t.Helper()
		got, err := SendLockTransferTune(context.Background(), server.Client(), ep, body)
		if err != nil || got != int(want) {
			t.Fatalf("tier=%d err=%v want=%d", got, err, want)
		}
	}
	send(wslockremote.TierFastest)
	body.Sample = &LockTransferSample{TransferStats: wslockremote.TransferStats{
		WireBytes: wslockremote.QualifyingWireBytes, RawBytes: 2 * wslockremote.QualifyingWireBytes,
		WireIONs: int64(time.Second), StreamNs: int64(time.Second),
	}, Compressed: true}
	send(wslockremote.TierDefault)
	send(wslockremote.TierBetter)
	body.Sample = nil
	send(wslockremote.TierBetter) // A later request sees the same daemon state.
	body.Direction = wslockremote.DirectionDownload
	send(wslockremote.TierFastest)
	body.Profile = "other"
	body.Direction = wslockremote.DirectionUpload
	send(wslockremote.TierFastest)
	d.lockProfiles.Store(nil)
	if _, err := SendLockTransferTune(context.Background(), server.Client(), ep, body); !errors.Is(err, ErrLockTransferTuneUnsupported) {
		t.Fatalf("unconfigured profile: %v", err)
	}
}

func TestLockTransferTuneMachinePolicy(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockTransferTunePath, nil)
	r.RemoteAddr = "127.0.0.1:12"
	if !accessExempt(r) {
		t.Fatal("machine route requires browser credentials")
	}
	for _, path := range []string{LockTransferTunePath, LockTransferTunePath + "/child", strings.ToUpper(LockTransferTunePath) + "/child"} {
		if !isDaemonCurlForbiddenPath(path) {
			t.Fatalf("self curl permits %s", path)
		}
	}
	d := transferTuneFixture()
	if _, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "POST", Path: LockTransferTunePath}); err == nil {
		t.Fatal("self curl accepted machine route")
	}
}

func TestSendLockTransferTune(t *testing.T) {
	for _, tc := range []struct {
		name              string
		status            int
		raw               string
		want              int
		fail, unsupported bool
	}{
		{name: "success", status: 200, raw: `{"tier":2}`, want: 2},
		{name: "off", status: 200, raw: `{"tier":0}`},
		{name: "old daemon", status: 404, fail: true, unsupported: true},
		{name: "server error", status: 503, fail: true},
		{name: "no content", status: 204, fail: true},
		{name: "missing tier", status: 200, raw: "{}", fail: true},
		{name: "invalid tier", status: 200, raw: `{"tier":4}`, fail: true},
		{name: "extra value", status: 200, raw: `{"tier":1} {}`, fail: true},
		{name: "malformed", status: 200, raw: "{", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != LockTransferTunePath || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("request: %s %s %v", r.Method, r.URL.Path, r.Header)
				}
				var body LockTransferTuneBody
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Profile != "builder" || body.Direction != "upload" {
					t.Errorf("body=%+v err=%v", body, err)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.raw))
			}))
			defer server.Close()
			got, err := SendLockTransferTune(context.Background(), server.Client(), transferTuneEndpoint(t, server), LockTransferTuneBody{Profile: "builder", Direction: "upload"})
			if (err != nil) != tc.fail || got != tc.want || errors.Is(err, ErrLockTransferTuneUnsupported) != tc.unsupported {
				t.Fatalf("tier=%d err=%v", got, err)
			}
		})
	}
}

func TestLockTransferTuneConcurrent(t *testing.T) {
	d := transferTuneFixture()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockTransferTunePath, strings.NewReader(`{"profile":"builder","direction":"upload","sample":{"wire_bytes":262144,"raw_bytes":524288,"wire_io_ns":1000000000,"stream_ns":1000000000,"compressed":true}}`))
			r.RemoteAddr = "127.0.0.1:12"
			r.Header.Set("Authorization", "Bearer secret")
			w := httptest.NewRecorder()
			d.handleLockTransferTune(w, r)
			if w.Code != 200 {
				t.Errorf("response: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if tier := d.lockTransferTune.get().Tier("builder", "upload"); tier != wslockremote.TierBetter {
		t.Fatal(tier)
	}
}
