package wsdashboard

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"golang.org/x/net/html"
)

const binRef = "0123456789abcdef-1.bin"

func binMessage(t *testing.T, f *pageFixture, body string, want int) string {
	t.Helper()
	code, raw := f.postMessage(t, body)
	if code != want {
		t.Fatalf("message returned %d, want %d: %s", code, want, raw)
	}
	return raw
}

func binHeld(t *testing.T, f *pageFixture, raw string, count int) wsinbox.Record {
	t.Helper()
	var echo struct {
		ID    string `json:"id"`
		Files *int   `json:"files"`
	}
	if err := json.Unmarshal([]byte(raw), &echo); err != nil || echo.ID == "" || echo.Files == nil || *echo.Files != count {
		t.Fatalf("expected id and files=%d: %s (%v)", count, raw, err)
	}
	held := f.held(t)
	if len(held) != 1 || held[0].ID() != echo.ID || len(held[0].Entry.Parts) != 1 {
		t.Fatalf("unexpected held records for %s: %d", echo.ID, len(held))
	}
	return held[0]
}

func TestBinFileUploadCancelResendSteer(t *testing.T) {
	f := startPageFixture(t)
	const payload = "\x00\xff\x80"
	const prose = "see [Image #7] [Text #7] [File #7]"
	body := fmt.Sprintf(`{"text":%q,"images":%s,"textFiles":[{"n":7,"data":"YQ=="}],"files":[{"n":7,"name":"x/y\\도<면>&\".zip","data":%q,"bytes":999,"path":"/fake"}]}`, prose, numberedImagesJSON(7), b64(payload))
	raw := binMessage(t, f, body, http.StatusOK)
	rec := binHeld(t, f, raw, 1)
	tagText := rec.Entry.Parts[0]
	got, _, texts, bins := wsinbox.StripAttachmentBlocksWhere(tagText, nil, nil)
	if got != prose || len(texts) != 1 || texts[0].Num != 7 || len(bins) != 1 || len(rec.Entry.Images) != 1 || !slices.Equal(rec.Entry.ImageNums, []int{7}) {
		t.Fatalf("mixed message: %+v", rec.Entry)
	}
	image := filepath.Base(rec.Entry.Images[0])
	id, ok := strings.CutSuffix(image, "-1.png")
	path := filepath.Join(f.attachDir(), id+"-3.bin")
	if !ok || filepath.Base(texts[0].Path) != id+"-2.txt" || bins[0] != (wsinbox.BinFile{Num: 7, Name: "도면.zip", Bytes: 3, Path: path}) || !strings.HasSuffix(tagText, "\n\n"+`<file id="#7" bytes="3" name="도면.zip" path="`+path+`"/>`) {
		t.Fatalf("incorrect metadata or paths: %+v", rec.Entry)
	}
	if runtime.GOOS != "windows" {
		for p, mode := range map[string]os.FileMode{f.attachDir(): 0o700, path: 0o600} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != mode {
				t.Errorf("%s permissions=%o, want %o", p, info.Mode().Perm(), mode)
			}
		}
	}
	code, _, raw := postJSON(t, f.base+"/s/livesession/cancel", f.base, fmt.Sprintf(`{"id":%q}`, rec.ID()))
	var cancel struct {
		Text   string
		Images []string
	}
	if err := json.Unmarshal([]byte(raw), &cancel); code != http.StatusOK || err != nil || cancel.Text != tagText || !slices.Equal(cancel.Images, []string{image}) || len(f.held(t)) != 0 {
		t.Fatalf("cancel=%d %s (%v)", code, raw, err)
	}
	restored, _, _, bins := wsinbox.StripAttachmentBlocksWhere(cancel.Text, nil, nil)
	if restored != prose || len(bins) != 1 {
		t.Fatalf("restore: %q %+v", restored, bins)
	}
	ref, ok := wsinbox.BinAttachmentName(f.attachDir(), bins[0].Path)
	if !ok {
		t.Fatalf("invalid restored path: %q", bins[0].Path)
	}
	// Resending after expiry must protect this reference during the same write's sweep.
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	const orphan = "aaaaaaaaaaaaaaaa-1.bin"
	stray := filepath.Join(f.attachDir(), orphan)
	writeFile(t, stray, "orphan")
	if err := os.Chtimes(stray, old, old); err != nil {
		t.Fatal(err)
	}
	body = fmt.Sprintf(`{"text":%q,"refs":[%q],"refNums":[7],"textFileRefs":[{"ref":%q,"n":7}],"fileRefs":[{"ref":%q,"n":7,"name":"../도면.zip","bytes":0,"path":"/fake"}],"files":[{"n":1,"data":""}]}`, restored+" [File #1]", image, filepath.Base(texts[0].Path), ref)
	resent := binHeld(t, f, binMessage(t, f, body, http.StatusOK), 2)
	_, _, _, again := wsinbox.StripAttachmentBlocksWhere(resent.Entry.Parts[0], nil, nil)
	if len(again) != 2 || again[0].Num != 1 || again[0].Name != "" || again[0].Bytes != 0 || again[1] != bins[0] {
		t.Fatalf("resend metadata: %+v", again)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != payload {
		t.Fatalf("binary contents %x: %v", data, err)
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Fatalf("expired orphan survived: %v", err)
	}
	code, _, raw = postJSON(t, f.base+"/s/livesession/steer", f.base, fmt.Sprintf(`{"id":%q}`, resent.ID()))
	after := f.held(t)
	if code != http.StatusOK || len(after) != 1 || !after[0].Entry.Steer || !slices.Equal(after[0].Entry.Parts, resent.Entry.Parts) {
		t.Fatalf("steer=%d %s, held=%+v", code, raw, after)
	}
}

func TestBinFilePairingAndGates(t *testing.T) {
	f := startPageFixture(t, lanMode)
	writeFile(t, filepath.Join(f.attachDir(), binRef), "abc")
	const upload = `"files":[{"n":1,"data":"AA=="}]`
	const ref = `"fileRefs":[{"n":1,"ref":"` + binRef + `"}]`
	const text = `"text":"[File #1]",`
	for _, tc := range []struct{ name, fields string }{
		{"missingUploadNumber", text + `"files":[{"data":"AA=="}]`},
		{"missingRefNumber", text + `"fileRefs":[{"ref":"` + binRef + `"}]`},
		{"zero", `"text":"[File #0]","files":[{"n":0,"data":""}]`},
		{"tooLarge", `"text":"[File #10000]","files":[{"n":10000,"data":""}]`},
		{"tooLargeRef", `"text":"[File #10000]","fileRefs":[{"n":10000,"ref":"` + binRef + `"}]`},
		{"duplicateUploads", text + `"files":[{"n":1,"data":""},{"n":1,"data":""}]`},
		{"duplicateRefs", text + `"fileRefs":[{"ref":"` + binRef + `","n":1},{"ref":"` + binRef + `","n":1}]`},
		{"duplicateAcrossArrays", text + upload + "," + ref},
		{"missingData", text + `"files":[{"n":1}]`},
		{"nullData", text + `"files":[{"n":1,"data":null}]`},
		{"invalidBase64", text + `"files":[{"n":1,"data":"__8="}]`},
		{"missingMarker", upload},
		{"wrongMarker", `"text":"[Image #1] [Text #1] [File #01] [File #11]",` + ref},
	} {
		t.Run(tc.name, func(t *testing.T) { binMessage(t, f, "{"+tc.fields+"}", http.StatusBadRequest) })
	}
	inline, err := wsinbox.TextRefBlock(2, "[File #1]")
	if err != nil {
		t.Fatal(err)
	}
	preview, err := wsinbox.TextFileBlock(2, "", filepath.Join(t.TempDir(), "preview"), []byte("[File #1]"))
	if err != nil {
		t.Fatal(err)
	}
	for _, opaque := range []string{inline, preview, `<file id="#2" bytes="1" name="[File #1]" path="/outside"/>`, `<file id="#2" bytes="1" path="/outside/[File #1]"/>`} {
		for _, field := range []string{upload, ref} {
			raw := binMessage(t, f, fmt.Sprintf(`{"text":%q,%s}`, "note "+opaque, field), http.StatusBadRequest)
			if !strings.Contains(raw, "marker") {
				t.Errorf("expected marker refusal for %q, got %q", opaque, raw)
			}
		}
	}
	_, lan := fsViewers(t, f)
	for _, field := range []string{upload, ref} {
		raw := binMessage(t, f, `{"command":"compact",`+field+"}", http.StatusBadRequest)
		if !strings.Contains(raw, "attachments") {
			t.Errorf("expected command attachment refusal: %q", raw)
		}
		rec := serve(f.d, lan, http.MethodPost, "/s/livesession/message", `{"text":"  /compact [File #1]",`+field+"}")
		if rec.Code != http.StatusForbidden {
			t.Errorf("LAN slash command: %d %s", rec.Code, rec.Body)
		}
	}
	if got := f.attachments(t); !slices.Equal(got, []string{binRef}) || len(f.held(t)) != 0 {
		t.Fatalf("refused messages created attachments or records: %v", got)
	}
}

func TestBinFileRejectTargetedTags(t *testing.T) {
	f := startPageFixture(t)
	real := filepath.Join(f.attachDir(), binRef)
	writeFile(t, real, "abc")
	for _, path := range []string{real, "/fake/sessions/livesession/inbox/attachments/" + binRef, `C:\fake\sessions\livesession\inbox\attachments\` + binRef} {
		tag := fmt.Sprintf(`<file id="#1" bytes="777" path="%s"/>`, path)
		for _, fields := range []string{"", `,"files":[{"n":1,"data":"YQ=="}]`} {
			binMessage(t, f, fmt.Sprintf(`{"text":%q%s}`, "[File #1]\n\n"+tag, fields), http.StatusBadRequest)
		}
	}
	// A quoted example inside text is not a top-level file attachment.
	nested := fmt.Sprintf(`<file id="#1" bytes="777" path="%s"/>`, real)
	example, err := wsinbox.TextRefBlock(1, nested)
	if err != nil {
		t.Fatal(err)
	}
	rec := binHeld(t, f, binMessage(t, f, fmt.Sprintf(`{"text":%q}`, "[Text #1]\n\n"+example), http.StatusOK), 0)
	if !strings.HasSuffix(rec.Entry.Parts[0], example) {
		t.Fatalf("nested example changed: %q", rec.Entry.Parts[0])
	}
}

func TestBinFileSharedSlotsAndRollback(t *testing.T) {
	f := startPageFixture(t)
	path := filepath.Join(f.attachDir(), binRef)
	writeFile(t, path, "saved")
	// Six images, one text and a ref fill the pool. Adding one upload crosses it.
	const fields = `"textFiles":[{"n":1,"data":"YQ=="}],"fileRefs":[{"ref":"` + binRef + `","n":1}]`
	const extra = `,"files":[{"n":2,"data":"AA=="}]`
	body := func(prose, uploads string) string {
		return fmt.Sprintf(`{"text":%q,"images":%s,%s%s}`, prose, numberedImagesJSON(1, 2, 3, 4, 5, 6), fields, uploads)
	}
	const markers = "[Image #1] [Image #2] [Image #3] [Image #4] [Image #5] [Image #6] [Text #1] [File #1]"
	binMessage(t, f, body(markers+" [File #2]", extra), http.StatusRequestEntityTooLarge)
	// Normalize runs after all three new file kinds have been written.
	nearCap := "[Image #1] [Text #1] [File #1] [File #2]"
	nearCap += strings.Repeat("x", (64<<10)-len(nearCap))
	raw := binMessage(t, f, fmt.Sprintf(`{"text":%q,"images":%s,%s%s}`, nearCap, numberedImagesJSON(1), fields, extra), http.StatusBadRequest)
	if !strings.Contains(raw, "text is longer") {
		t.Fatalf("expected Normalize refusal: %s", raw)
	}
	if names := f.attachments(t); !slices.Equal(names, []string{binRef}) || len(f.held(t)) != 0 {
		t.Fatalf("rollback left %v", names)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "saved" {
		t.Fatalf("rollback changed reference: %q, %v", data, err)
	}
	prose := markers + strings.Repeat("a", (64<<10)-2*4096-len(markers))
	binHeld(t, f, binMessage(t, f, body(prose, ""), http.StatusOK), 1)
	if names := f.attachments(t); len(names) != 8 {
		t.Fatalf("eight slots: %v", names)
	}
}

func TestBinFileTagRefusalRollback(t *testing.T) {
	// Exercise the serializer error *after* writing uploads. Windows rejects
	// quotes in directory names, so inject a bad number at the same send seam.
	dir := wsinbox.Dir(t.TempDir())
	n := 1
	if runtime.GOOS == "windows" {
		n = 0
	} else {
		dir = filepath.Join(dir, `bad"root`)
	}
	attachDir := wsinbox.AttachmentsDir(dir)
	writeFile(t, filepath.Join(attachDir, binRef), "saved")
	files := []messageFile{{n: n, binary: true, data: []byte("x"), size: 1}, {n: 2, ref: binRef, binary: true}}
	d := &Daemon{log: io.Discard}
	status, answer := d.sendMessage(dir, "livesession", messageRequest{Text: "[File #1] [File #2]"}, nil, files, true, time.Now())
	if status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(answer), "invalid message") {
		t.Fatalf("tag refusal: %d %v", status, answer)
	}
	if !slices.ContainsFunc(files, func(file messageFile) bool { return file.ref == "" && file.path != "" }) {
		t.Fatal("refusal did not reach the binary upload write")
	}
	entries, err := os.ReadDir(attachDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != binRef {
		t.Fatalf("tag refusal leaked an upload or removed the ref: %v %v", entries, err)
	}
}

func TestBinFileDownloadSecurity(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	const content = "<html>download only</html>\x00\xff"
	path := filepath.Join(f.attachDir(), binRef)
	writeFile(t, path, content)
	url := "/s/livesession/attachment/" + binRef
	for _, v := range []viewer{local, lan} {
		rec := serve(f.d, v, http.MethodGet, url, "")
		if rec.Code != http.StatusOK || rec.Body.String() != content {
			t.Fatalf("%s download: %d %q", v.name, rec.Code, rec.Body.String())
		}
		for key, want := range map[string]string{
			"Content-Type": "application/octet-stream", "Content-Disposition": "attachment",
			"X-Content-Type-Options": "nosniff", "Content-Security-Policy": "default-src 'none'; sandbox",
			"Referrer-Policy": "no-referrer", "Cache-Control": "no-cache",
		} {
			if got := rec.Header().Get(key); got != want {
				t.Errorf("%s %s=%q, want %q", v.name, key, got, want)
			}
		}
	}
	lan.cookie = ""
	if rec := serve(f.d, lan, http.MethodGet, url, ""); !refusedByGuard(rec) || strings.Contains(rec.Body.String(), content) {
		t.Fatalf("unauthenticated LAN download: %d", rec.Code)
	}
	const other = "0000000000000000-1.bin"
	writeFile(t, filepath.Join(wsinbox.AttachmentsDir(f.inbox("boardsession")), other), content)
	const directory = "0123456789abcdef-2.bin"
	if err := os.Mkdir(filepath.Join(f.attachDir(), directory), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"bad.bin", "0123456789abcdef-0.bin", "0123456789abcdef-01.bin", binRef + ".html"} {
		writeFile(t, filepath.Join(f.attachDir(), bad), content)
	}
	refused := []string{"bad.bin", "0123456789abcdef-0.bin", "0123456789abcdef-01.bin", binRef + ".html", other, directory, "0000000000000001-1.bin"}
	const link = "0123456789abcdef-3.bin"
	if err := os.Symlink(path, filepath.Join(f.attachDir(), link)); err == nil {
		refused = append(refused, link)
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	} else {
		t.Logf("symlink creation unavailable: %v", err)
	}
	for _, name := range refused {
		if rec := serve(f.d, local, http.MethodGet, "/s/livesession/attachment/"+name, ""); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), content) {
			t.Errorf("download %q returned %d", name, rec.Code)
		}
	}
	for _, url := range []string{"/s/boardsession/attachment/" + binRef, "/s/nosuchsession/attachment/" + binRef, "/s/livesession/attachment/..%2Fattachments%2F" + binRef} {
		if rec := serve(f.d, local, http.MethodGet, url, ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", url, rec.Code)
		}
	}
	for _, bad := range append(refused, path, "../attachments/"+binRef, `..\attachments\`+binRef, "0123456789abcdef-1.png", "0123456789abcdef-1.txt") {
		binMessage(t, f, fmt.Sprintf(`{"text":"[File #1]","fileRefs":[{"ref":%q,"n":1}]}`, bad), http.StatusBadRequest)
	}
	binMessage(t, f, `{"text":"[Text #1]","textFileRefs":[{"ref":"`+binRef+`","n":1}]}`, http.StatusBadRequest)
	binMessage(t, f, `{"text":"[Image #1]","refs":["`+binRef+`"],"refNums":[1]}`, http.StatusBadRequest)
	if err := os.Truncate(path, (10<<20)+1); err != nil {
		t.Fatal(err)
	}
	binMessage(t, f, `{"text":"[File #1]","fileRefs":[{"ref":"`+binRef+`","n":1}]}`, http.StatusRequestEntityTooLarge)
}

// Stream zero bytes encoded as standard base64. Reuse a single chunk so
// eight full uploads need no client-side 107 MiB string or decoded copy.
func binUploadBody(count, size int) io.Reader {
	var markers []string
	for n := 1; n <= count; n++ {
		markers = append(markers, fmt.Sprintf("[File #%d]", n))
	}
	parts := []io.Reader{strings.NewReader(`{"text":"` + strings.Join(markers, " ") + `","files":[`)}
	chunk := strings.Repeat("A", 64<<10)
	for n := 1; n <= count; n++ {
		if n > 1 {
			parts = append(parts, strings.NewReader(","))
		}
		parts = append(parts, strings.NewReader(fmt.Sprintf(`{"n":%d,"name":"file.bin","data":"`, n)))
		for left := size / 3 * 4; left > 0; left -= len(chunk) {
			parts = append(parts, strings.NewReader(chunk[:min(left, len(chunk))]))
		}
		tail := base64.StdEncoding.EncodeToString(make([]byte, size%3))
		parts = append(parts, strings.NewReader(tail+`"}`))
	}
	return io.MultiReader(append(parts, strings.NewReader("]}"))...)
}

func postBinBody(t *testing.T, f *pageFixture, body io.Reader, want int) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, f.base+"/s/livesession/message", body)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", f.base)
	addLocalhostTestCookie(t, f.d, req)
	rec := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("message returned %d, want %d: %s", rec.Code, want, rec.Body)
	}
	return rec.Body.String()
}

func TestBinFileBodyLimit(t *testing.T) {
	f := startPageFixture(t)
	// Both uploads and references must bypass the smaller prose-only wire limit.
	padding := strings.Repeat(" ", inboxBodyLimit)
	binMessage(t, f, padding+`{"text":"hi"}`, http.StatusBadRequest)
	postBinBody(t, f, binUploadBody(1, (10<<20)+1), http.StatusRequestEntityTooLarge)
	if names := f.attachments(t); len(names) != 0 {
		t.Fatalf("oversize upload leaked files: %v", names)
	}
	raw := postBinBody(t, f, binUploadBody(1, 10<<20), http.StatusOK)
	rec := binHeld(t, f, raw, 1)
	_, _, _, bins := wsinbox.StripAttachmentBlocksWhere(rec.Entry.Parts[0], nil, nil)
	if len(bins) != 1 || bins[0].Bytes != 10<<20 {
		t.Fatalf("size at cap: %+v", bins)
	}
	binMessage(t, f, padding+fmt.Sprintf(`{"text":"[File #9999]","fileRefs":[{"n":9999,"ref":%q}]}`, filepath.Base(bins[0].Path)), http.StatusOK)
}

func TestBinFileFullCapacity(t *testing.T) {
	f := startPageFixture(t)
	const size = 10 << 20
	if messageBodyLimit < 8*base64.StdEncoding.EncodedLen(size)+inboxBodyLimit+webBodyAllowance {
		t.Fatal("missing base64, prose or web framing allowance")
	}
	raw := postBinBody(t, f, binUploadBody(8, size), http.StatusOK)
	rec := binHeld(t, f, raw, 8)
	_, _, _, bins := wsinbox.StripAttachmentBlocksWhere(rec.Entry.Parts[0], nil, nil)
	if len(bins) != 8 || len(f.attachments(t)) != 8 {
		t.Fatalf("full capacity: %+v", bins)
	}
	for i, b := range bins {
		info, err := os.Stat(b.Path)
		if err != nil || info.Size() != size || b.Num != i+1 || b.Bytes != size {
			t.Errorf("slot %d: %+v, stat=%v err=%v", i+1, b, info, err)
		}
	}
}

func TestBinFileSSR(t *testing.T) {
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	dir := wsinbox.AttachmentsDir(sessionInbox(t.TempDir(), "livesession"))
	const second = "0123456789abcdef-2.bin"
	named, err := wsinbox.BinFileBlock(7, `../도<면>&".zip`, filepath.Join(dir, binRef), 3)
	if err != nil {
		t.Fatal(err)
	}
	unnamed, err := wsinbox.BinFileBlock(9, "", filepath.Join(dir, second), 1536)
	if err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(filepath.Dir(dir), "elsewhere", binRef)
	rejected, err := wsinbox.BinFileBlock(8, "[Image #7] [File #7]", foreign, 10)
	if err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(named, `bytes="3"`, `bytes="03"`, 1)
	// The embedded tag has a session-local path. Only the outer text blocks
	// own its bytes, even when a real marker could hydrate in nearby prose.
	hidden := "[File #7]\n" + named
	inline, err := wsinbox.TextRefBlock(7, hidden)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := wsinbox.TextFileBlock(9, "", filepath.Join(dir, "0123456789abcdef-3.txt"), []byte(hidden))
	if err != nil {
		t.Fatal(err)
	}
	foreignPreview, err := wsinbox.TextFileBlock(10, "", foreign, []byte(hidden))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, input, literal string
		valid                bool
	}{
		{"mixed", strings.Join([]string{"see [File #7] [File #9] [File #8]", rejected, named, unnamed}, "\n\n"), rejected, true},
		{"nestedOnly", strings.Join([]string{"[Text #7] [Text #9] [File #7]", inline, preview}, "\n\n"), "[File #7]", false},
		{"nestedWithDownloads", strings.Join([]string{"[File #7] [File #9] [File #8]", inline, preview, foreignPreview, named, unnamed}, "\n\n"), foreignPreview, true},
		{"rejectedOnly", "[File #8]\n\n" + rejected, rejected, false},
		{"malformed", "[File #7]\n\n" + bad, bad, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			held := heldViews([]wsinbox.Record{{Name: "20261201T000000.000000001Z-aaaaaaaa.json", Entry: wsinbox.Entry{Parts: []string{test.input}}}}, dir, "livesession")
			if len(held) != 1 {
				t.Fatalf("held views: %d", len(held))
			}
			held[0].Lang = "en"
			delivered := ConvEntry{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: test.input}, Key: "u1"}
			delivered.Lang = "en"
			parseUserContent(&delivered, dir, "livesession")
			for _, view := range []struct {
				name string
				data any
			}{{"held", held[0]}, {"userentry", delivered}} {
				t.Run(view.name, func(t *testing.T) {
					var buf bytes.Buffer
					if err := assets.tmpl.ExecuteTemplate(&buf, view.name, view.data); err != nil {
						t.Fatal(err)
					}
					raw := buf.String()
					doc := parseHTMLDoc(t, raw)
					if findHTMLNode(doc, func(n *html.Node) bool { return n.Type == html.TextNode && strings.Contains(n.Data, test.literal) }) == nil || findByClass(doc, "imgtag") != nil {
						t.Fatalf("literal tag changed: %s", raw)
					}
					if !test.valid {
						if strings.Contains(raw, "data-binfile-") || strings.Contains(raw, `href="/s/livesession/attachment/`+binRef+`"`) {
							t.Fatalf("invalid tag hydrated: %s", raw)
						}
						return
					}
					if strings.Count(raw, "data-binfile-src=") != 4 || (test.name == "mixed" && strings.Contains(raw, dir)) || !strings.Contains(raw, "[File #8]") {
						t.Fatalf("unexpected hydration: %s", raw)
					}
					checkBinAnchors(t, doc, 7, 3, binRef, "도면.zip", "도면.zip", "3 B")
					checkBinAnchors(t, doc, 9, 1536, second, "", "File #9", "1.5 KiB")
				})
			}
		})
	}
	if prose, _, _, bins := stripMessageAttachments(named, dir, "../invalid"); prose != named || len(bins) != 0 {
		t.Fatalf("invalid session hydrated: %+v", bins)
	}
}

func checkBinAnchors(t *testing.T, doc *html.Node, n, size int, base, name, label, formatted string) {
	t.Helper()
	num := strconv.Itoa(n)
	src := "/s/livesession/attachment/" + base
	for _, class := range []string{"txttag", "textref-thumb"} {
		a := findHTMLNode(doc, func(node *html.Node) bool {
			id, _ := htmlAttr(node, "data-binfile-n")
			return node.Type == html.ElementNode && node.Data == "a" && id == num && hasClass(node, class)
		})
		if a == nil {
			t.Fatalf("missing %s download anchor for #%d", class, n)
		}
		for key, want := range map[string]string{"data-binfile-src": src, "data-binfile-n": num, "data-binfile-bytes": strconv.Itoa(size), "href": src, "download": name, "title": label + " · " + formatted} {
			if got, ok := htmlAttr(a, key); !ok || got != want {
				t.Errorf("%s #%d %s=%q present=%v, want %q", class, n, key, got, ok, want)
			}
		}
		hasText := func(text string) bool {
			return findHTMLNode(a, func(node *html.Node) bool { return node.Type == html.TextNode && node.Data == text }) != nil
		}
		if class == "txttag" {
			if !hasText("File #" + num) {
				t.Errorf("missing inline label for #%d", n)
			}
		} else if !hasClass(a, "is-file") || !hasText(label) || !hasText(formatted) {
			t.Errorf("missing file thumbnail class, label or size for #%d", n)
		}
	}
}
