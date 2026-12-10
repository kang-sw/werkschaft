package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

func postBinaryBridgeReply(t *testing.T, f *pageFixture, reqID, nonce, tabID string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, f.base+DaemonBridgeReplyPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Origin", f.base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-WS-Request-ID", reqID)
	req.Header.Set("X-WS-Nonce", nonce)
	if tabID != "" {
		req.Header.Set("X-WS-Tab-ID", tabID)
	}
	req.AddCookie(localhostTestCookie(t, f.d))
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestDaemonScreenshotTierANativeCaptureAndPayloadCap(t *testing.T) {
	t.Setenv(DaemonScreenshotPlaywrightModuleEnv, "")
	f := startPageFixture(t)
	s := f.d.daemonBridge.newStream("tab-native", true, true)
	defer s.close()
	s.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-native","visible":true,"focused":true,"last_focused_at":1000,"active_route":"/s/sess1","capabilities":{"confirm_banner":true,"native_capture":true}}`)

	wantPNG := makeTestPNG(t, 64, 48)
	const sessionID = "sesstiera"

	// 1. Happy path: Tier A native PNG arrives over POST /api/daemon/bridge-reply,
	// written under SessionDir(d.dir, sessionID)/screenshots with parsed dimensions
	// and never inlined in the JSON response.
	type shotOut struct {
		resp DaemonScreenshotResponse
		err  error
	}
	done := make(chan shotOut, 1)
	go func() {
		resp, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{
			TabID:     "tab-native",
			SessionID: sessionID,
		})
		done <- shotOut{resp: resp, err: err}
	}()

	var push bridgePushEvent
	select {
	case push = <-s.pushCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for screenshot.capture bridge request")
	}
	if push.Event != DaemonBridgeRequestEvent {
		t.Fatalf("event = %q, want %q", push.Event, DaemonBridgeRequestEvent)
	}
	var reqMsg struct {
		RequestID string `json:"request_id"`
		Nonce     string `json:"nonce"`
		TabID     string `json:"tab_id"`
		Op        string `json:"op"`
	}
	if err := json.Unmarshal(push.Data, &reqMsg); err != nil {
		t.Fatal(err)
	}
	if reqMsg.Op != "screenshot.capture" || reqMsg.TabID != "tab-native" {
		t.Fatalf("unexpected bridge push: %+v", reqMsg)
	}

	// Bad nonce and foreign tab are rejected without consuming the pending request.
	badNonce := postBinaryBridgeReply(t, f, reqMsg.RequestID, "wrong-nonce", "tab-native", wantPNG)
	_ = badNonce.Body.Close()
	if badNonce.StatusCode != http.StatusForbidden {
		t.Fatalf("bad nonce status = %d, want 403", badNonce.StatusCode)
	}
	foreignTab := postBinaryBridgeReply(t, f, reqMsg.RequestID, reqMsg.Nonce, "other-tab", wantPNG)
	_ = foreignTab.Body.Close()
	if foreignTab.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign tab status = %d, want 403", foreignTab.StatusCode)
	}

	// Valid binary PNG reply settles Tier A.
	okRes := postBinaryBridgeReply(t, f, reqMsg.RequestID, reqMsg.Nonce, "tab-native", wantPNG)
	_ = okRes.Body.Close()
	if okRes.StatusCode != http.StatusOK {
		t.Fatalf("valid binary reply status = %d, want 200", okRes.StatusCode)
	}

	// Replay with same nonce is rejected as stale.
	replay := postBinaryBridgeReply(t, f, reqMsg.RequestID, reqMsg.Nonce, "tab-native", wantPNG)
	_ = replay.Body.Close()
	if replay.StatusCode != http.StatusConflict {
		t.Fatalf("replay status = %d, want 409", replay.StatusCode)
	}

	out := <-done
	if out.err != nil {
		t.Fatalf("DaemonScreenshot Tier A error: %v", out.err)
	}
	if out.resp.Mode != "native" || !out.resp.Live || out.resp.TabID != "tab-native" || out.resp.Width != 64 || out.resp.Height != 48 || out.resp.Bytes != len(wantPNG) {
		t.Fatalf("unexpected Tier A response: %+v", out.resp)
	}
	wantDir := filepath.Join(SessionDir(f.d.dir, sessionID), "screenshots")
	if filepath.Dir(out.resp.Path) != wantDir {
		t.Fatalf("PNG path %q not under per-session cache dir %q", out.resp.Path, wantDir)
	}
	diskBytes, err := os.ReadFile(out.resp.Path)
	if err != nil {
		t.Fatalf("read written PNG: %v", err)
	}
	if !bytes.Equal(diskBytes, wantPNG) {
		t.Fatalf("disk PNG mismatch (%d vs %d bytes)", len(diskBytes), len(wantPNG))
	}
	rawJSON, _ := json.Marshal(out.resp)
	if strings.Contains(string(rawJSON), "iVBORw0KGgo") {
		t.Fatalf("response unexpectedly inlined base64 PNG: %s", rawJSON)
	}

	// 2. Oversized (> 8 MiB) binary PNG reply returns 413 and settles with payload_too_large.
	doneBig := make(chan shotOut, 1)
	go func() {
		resp, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{
			TabID:     "tab-native",
			SessionID: sessionID,
		})
		doneBig <- shotOut{resp: resp, err: err}
	}()
	select {
	case push = <-s.pushCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for second screenshot.capture")
	}
	if err := json.Unmarshal(push.Data, &reqMsg); err != nil {
		t.Fatal(err)
	}
	oversized := make([]byte, daemonScreenshotMaxBytes+1)
	copy(oversized, wantPNG)
	bigRes := postBinaryBridgeReply(t, f, reqMsg.RequestID, reqMsg.Nonce, "tab-native", oversized)
	_ = bigRes.Body.Close()
	if bigRes.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", bigRes.StatusCode)
	}
	outBig := <-doneBig
	dce, ok := IsDaemonControlError(outBig.err)
	if !ok || dce.Code != "payload_too_large" {
		t.Fatalf("oversized error = %v, want payload_too_large", outBig.err)
	}
}
