package wsdashboard

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestMessageRouteTextFilesUploadRefAndCount(t *testing.T) {
	f := startPageFixture(t)
	var logBody strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&logBody, "entry %02d payload\n", i)
	}
	bodyStr := logBody.String()

	// Mixed image + text file upload shares one upload id with k continuing after images.
	reqBody := fmt.Sprintf(
		`{"text":"check [Image #1] and [Text #1] and [Text #2]","images":[{"name":"p.png","data":%q,"n":1}],"textFiles":[{"name":"server.log","data":%q,"n":1},{"name":"","data":%q,"n":2}]}`,
		b64(pngBytes), b64(bodyStr), b64("pasted\r\nlines"),
	)
	code, raw := f.postMessage(t, reqBody)
	if code != http.StatusOK {
		t.Fatalf("postMessage = %d: %s", code, raw)
	}
	var ans struct {
		ID        string `json:"id"`
		Merged    bool   `json:"merged"`
		TextFiles int    `json:"textFiles"`
	}
	if err := json.Unmarshal([]byte(raw), &ans); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, raw)
	}
	if ans.ID == "" || ans.TextFiles != 2 {
		t.Fatalf("response = %+v, want textFiles=2", ans)
	}

	held := f.held(t)
	if len(held) != 1 {
		t.Fatalf("held = %d, want 1", len(held))
	}
	imgName, ok := wsinbox.AttachmentName(f.attachDir(), held[0].Entry.Images[0])
	if !ok {
		t.Fatalf("image path %q not valid", held[0].Entry.Images[0])
	}
	prose, _, files := wsinbox.StripTextBlocks(held[0].Entry.Parts[0])
	if prose != "check [Image #1] and [Text #1] and [Text #2]" {
		t.Fatalf("prose = %q", prose)
	}
	if len(files) != 2 {
		t.Fatalf("parsed textfiles = %+v, want 2", files)
	}
	uploadID := strings.SplitN(imgName, "-", 2)[0]
	txt1Name, ok1 := wsinbox.TextAttachmentName(f.attachDir(), files[0].Path)
	txt2Name, ok2 := wsinbox.TextAttachmentName(f.attachDir(), files[1].Path)
	if !ok1 || !ok2 {
		t.Fatalf("invalid textfile paths: %+v", files)
	}
	if txt1Name != uploadID+"-2.txt" || txt2Name != uploadID+"-3.txt" {
		t.Fatalf("textfile names = %q, %q; want %s-2.txt, %s-3.txt", txt1Name, txt2Name, uploadID, uploadID)
	}
	if files[0].Name != "server.log" || files[0].Bytes != len(bodyStr) || files[0].Lines != 50 || !strings.Contains(files[0].Preview, "[... 20 lines omitted ...]") {
		t.Fatalf("files[0] = %+v", files[0])
	}
	if files[1].Name != "" || files[1].Bytes != len("pasted\r\nlines") || files[1].Lines != 2 || files[1].Preview != "pasted\r\nlines" {
		t.Fatalf("files[1] = %+v", files[1])
	}

	// Cancel returns heldAnswer with <textfile> tags in text; re-send by textFileRefs works and echoes textFiles=2.
	cancelCode, _, cancelRaw := postJSON(t, f.base+"/s/livesession/cancel", f.base, fmt.Sprintf(`{"id":%q}`, ans.ID))
	if cancelCode != http.StatusOK {
		t.Fatalf("cancel = %d: %s", cancelCode, cancelRaw)
	}
	var cancelled map[string]any
	if err := json.Unmarshal([]byte(cancelRaw), &cancelled); err != nil {
		t.Fatal(err)
	}
	cancelText, _ := cancelled["text"].(string)
	_, _, cancelFiles := wsinbox.StripTextBlocks(cancelText)
	if len(cancelFiles) != 2 || cancelFiles[0].Path != files[0].Path {
		t.Fatalf("heldAnswer text missing <textfile>: %q", cancelText)
	}

	// Re-send referencing the already-written files.
	resendBody := fmt.Sprintf(
		`{"text":"re-send [Text #1] and [Text #2]","textFileRefs":[{"ref":%q,"name":"server.log","n":1},{"ref":%q,"n":2}]}`,
		txt1Name, txt2Name,
	)
	code2, raw2 := f.postMessage(t, resendBody)
	if code2 != http.StatusOK {
		t.Fatalf("resend = %d: %s", code2, raw2)
	}
	var ans2 struct {
		ID        string `json:"id"`
		TextFiles int    `json:"textFiles"`
	}
	if err := json.Unmarshal([]byte(raw2), &ans2); err != nil {
		t.Fatal(err)
	}
	if ans2.TextFiles != 2 {
		t.Fatalf("resend textFiles = %d, want 2", ans2.TextFiles)
	}
	// Steer preserves <textfile> tag.
	steerCode, _, steerRaw := postJSON(t, f.base+"/s/livesession/steer", f.base, fmt.Sprintf(`{"id":%q}`, ans2.ID))
	if steerCode != http.StatusOK {
		t.Fatalf("steer = %d: %s", steerCode, steerRaw)
	}
	heldAfter := f.held(t)
	if len(heldAfter) != 1 || !heldAfter[0].Entry.Steer {
		t.Fatalf("heldAfter = %+v", heldAfter)
	}
	_, _, steeredFiles := wsinbox.StripTextBlocks(heldAfter[0].Entry.Parts[0])
	if len(steeredFiles) != 2 || steeredFiles[0].Path != files[0].Path || steeredFiles[0].Name != "server.log" {
		t.Fatalf("steered files = %+v", steeredFiles)
	}
}

func TestMessageRouteTextFileRefusalsAndCleanup(t *testing.T) {
	f := startPageFixture(t)

	// Over 10 MiB -> 413.
	over10MiB := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("a"), maxImageBytes+1))
	if code, _ := f.postMessage(t, fmt.Sprintf(`{"text":"[Text #1]","textFiles":[{"name":"huge.txt","data":%q,"n":1}]}`, over10MiB)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over 10 MiB = %d, want 413", code)
	}

	// Invalid base64 -> 400.
	if code, _ := f.postMessage(t, `{"text":"[Text #1]","textFiles":[{"name":"bad.txt","data":"!!!not-base64!!!","n":1}]}`); code != http.StatusBadRequest {
		t.Fatalf("invalid base64 = %d, want 400", code)
	}

	// Invalid UTF-8 -> 415.
	invalidUTF8 := base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe, 0xfd})
	if code, _ := f.postMessage(t, fmt.Sprintf(`{"text":"[Text #1]","textFiles":[{"name":"bin.dat","data":%q,"n":1}]}`, invalidUTF8)); code != http.StatusUnsupportedMediaType {
		t.Fatalf("invalid UTF-8 = %d, want 415", code)
	}

	// Shared count over 8 with images -> 413.
	if code, _ := f.postMessage(t, fmt.Sprintf(
		`{"text":"[Image #1] [Text #1] [Text #2]","images":%s,"textFiles":[{"name":"a.txt","data":%q,"n":1},{"name":"b.txt","data":%q,"n":2}]}`,
		numberedImagesJSON(1, 2, 3, 4, 5, 6, 7), b64("a"), b64("b"),
	)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("7 images + 2 textFiles = %d, want 413", code)
	}

	// Unpaired n (no [Text #2] marker in prose) -> 400.
	if code, _ := f.postMessage(t, fmt.Sprintf(`{"text":"hello [Text #1]","textFiles":[{"name":"a.txt","data":%q,"n":2}]}`, b64("abc"))); code != http.StatusBadRequest {
		t.Fatalf("unpaired n = %d, want 400", code)
	}

	// Marker hidden inside opaque <textref> does not satisfy pairing -> 400.
	innerMarkerRef, err := wsinbox.TextRefBlock(1, "fake [Text #2] inside textref")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := f.postMessage(t, fmt.Sprintf(`{"text":%q,"textFiles":[{"name":"a.txt","data":%q,"n":2}]}`, "[Text #1]\n\n"+innerMarkerRef, b64("abc"))); code != http.StatusBadRequest {
		t.Fatalf("marker only inside textref = %d, want 400", code)
	}

	// Missing textFileRef -> 400.
	if code, _ := f.postMessage(t, `{"text":"[Text #1]","textFileRefs":[{"ref":"0123456789abcdef-1.txt","n":1}]}`); code != http.StatusBadRequest {
		t.Fatalf("missing ref = %d, want 400", code)
	}

	// A .txt attachment file must be refused as an image ref -> 400.
	if err := os.MkdirAll(f.attachDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	txtRefName := "abcdef0123456789-1.txt"
	if err := os.WriteFile(filepath.Join(f.attachDir(), txtRefName), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.postMessage(t, fmt.Sprintf(`{"text":"[Image #1]","refs":[%q],"refNums":[1]}`, txtRefName)); code != http.StatusBadRequest {
		t.Fatalf(".txt as image ref = %d, want 400", code)
	}

	// Refusal from Normalize (text cap exceeded) must delete newly written text files.
	beforeFiles := f.attachments(t)
	nearCapProse := "[Text #1] " + strings.Repeat("x", (64<<10)-50)
	if code, _ := f.postMessage(t, fmt.Sprintf(`{"text":%q,"textFiles":[{"name":"big.txt","data":%q,"n":1}]}`, nearCapProse, b64(strings.Repeat("line\n", 100)))); code != http.StatusBadRequest {
		t.Fatalf("over text cap = %d, want 400", code)
	}
	afterFiles := f.attachments(t)
	if len(afterFiles) != len(beforeFiles) {
		t.Fatalf("refused send leaked files: before=%v after=%v", beforeFiles, afterFiles)
	}
}

func TestMessageRouteReserveBudgetBoundary(t *testing.T) {
	f := startPageFixture(t)
	// Generate a large payload whose preview fills its full cap.
	var big strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&big, "row-%03d-%s\n", i, strings.Repeat("z", 120))
	}
	payload := b64(big.String())
	const maxText = 64 << 10
	const nBlocks = 2

	// Prose sized so prose + 2 * 4096 == 64 KiB MUST be accepted (separators included in reserve).
	markers := "[Text #1] [Text #2] "
	atReserveProse := markers + strings.Repeat("a", maxText-nBlocks*wsinbox.TextFileBlockReserve-len(markers))
	if code, raw := f.postMessage(t, fmt.Sprintf(
		`{"text":%q,"textFiles":[{"name":"a.log","data":%q,"n":1},{"name":"b.log","data":%q,"n":2}]}`,
		atReserveProse, payload, payload,
	)); code != http.StatusOK {
		t.Fatalf("prose + 2*4096 at exact cap failed: %d %s", code, raw)
	}
	// Just under cap (prose + 2*4096 == 64 KiB - 1) also accepted.
	underProse := markers + strings.Repeat("a", maxText-nBlocks*wsinbox.TextFileBlockReserve-len(markers)-1)
	if code, raw := f.postMessage(t, fmt.Sprintf(
		`{"text":%q,"textFiles":[{"name":"a.log","data":%q,"n":1},{"name":"b.log","data":%q,"n":2}]}`,
		underProse, payload, payload,
	)); code != http.StatusOK {
		t.Fatalf("prose + 2*4096 just under cap failed: %d %s", code, raw)
	}
	// Just over Normalize's cap (prose so big that prose + "\n\n" + blk1 + "\n\n" + blk2 > 64 KiB) refused.
	held := f.held(t)
	actualBlocksBytes := len(held[0].Entry.Parts[0]) - len(atReserveProse)
	overProse := markers + strings.Repeat("a", maxText-actualBlocksBytes-len(markers)+1)
	if code, _ := f.postMessage(t, fmt.Sprintf(
		`{"text":%q,"textFiles":[{"name":"a.log","data":%q,"n":1},{"name":"b.log","data":%q,"n":2}]}`,
		overProse, payload, payload,
	)); code != http.StatusBadRequest {
		t.Fatalf("just over cap = %d, want 400", code)
	}
}

func TestAttachmentRouteServesTextWithRangeAndSecurityHeaders(t *testing.T) {
	f := startPageFixture(t)
	if err := os.MkdirAll(f.attachDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	name := "0123456789abcdef-1.txt"
	content := strings.Repeat("0123456789abcdef", 8192) // 128 KiB
	if err := os.WriteFile(filepath.Join(f.attachDir(), name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Full GET.
	client := &http.Client{Timeout: 10 * time.Second, Transport: localhostTestHTTPTransport()}
	resp, err := client.Get(f.base + AttachmentSrc("livesession", name))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(got) != content {
		t.Fatalf("GET = %d (%d bytes), want 200 (%d bytes)", resp.StatusCode, len(got), len(content))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/plain; charset=utf-8", ct)
	}
	if nosniff := resp.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", nosniff)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); csp != "default-src 'none'; sandbox" {
		t.Fatalf("Content-Security-Policy = %q, want default-src 'none'; sandbox", csp)
	}
	if ref := resp.Header.Get("Referrer-Policy"); ref != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", ref)
	}

	// Range GET (first 64 KiB).
	req, err := http.NewRequest(http.MethodGet, f.base+AttachmentSrc("livesession", name), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-65535")
	rresp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rgot, _ := io.ReadAll(rresp.Body)
	rresp.Body.Close()
	if rresp.StatusCode != http.StatusPartialContent || len(rgot) != 65536 || string(rgot) != content[:65536] {
		t.Fatalf("Range GET = %d (%d bytes), want 206 (65536 bytes)", rresp.StatusCode, len(rgot))
	}
	if cr := rresp.Header.Get("Content-Range"); cr != fmt.Sprintf("bytes 0-65535/%d", len(content)) {
		t.Fatalf("Content-Range = %q", cr)
	}

	// Invalid names -> 404.
	for _, bad := range []string{"bad.txt", "0123456789abcdef-1.html", "0123456789abcdef-0.txt", "../secret.txt"} {
		bresp, err := client.Get(f.base + AttachmentSrc("livesession", bad))
		if err != nil {
			t.Fatal(err)
		}
		bresp.Body.Close()
		if bresp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET invalid %q = %d, want 404", bad, bresp.StatusCode)
		}
	}
}
