package wsdashboard

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapabilityLargeHTMLSplice(t *testing.T) {
	for _, ending := range []string{"</BoDy></HTML>", "</HTML>", ""} {
		t.Run(ending, func(t *testing.T) {
			prefix := "<!doctype html><html><body>" + strings.Repeat("x", 5<<19)
			input := prefix + ending
			path := filepath.Join(t.TempDir(), "large.html")
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			expected := prefix + previewLineageBridgeScript() + previewZoomBridgeScript + ending
			for _, route := range []string{"cap", "ocap"} {
				for _, partial := range []bool{false, true} {
					req := httptest.NewRequest(http.MethodGet, "/s/test/fs/"+route+"/token/large.html?ws_preview=1", nil)
					start := len(prefix) - 3
					end := len(prefix) + len(previewLineageBridgeScript()) + 10
					if partial {
						req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
					}
					rec := httptest.NewRecorder()
					if _, err := f.Seek(0, io.SeekStart); err != nil {
						t.Fatal(err)
					}
					(&Daemon{}).serveCapabilityFile(rec, req, f, "large.html", info, "http://localhost/s/test/fs/"+route+"/token/", false)
					want, status := expected, http.StatusOK
					if partial {
						want, status = expected[start:end+1], http.StatusPartialContent
					}
					if rec.Code != status || rec.Body.String() != want || rec.Header().Get("Content-Length") != fmt.Sprint(len(want)) {
						t.Fatalf("%s partial=%v status=%d length=%s", route, partial, rec.Code, rec.Header().Get("Content-Length"))
					}
				}
			}
			reader, err := spliceLargePreviewHTML(f, info.Size())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := reader.Seek(-int64(len(ending)+5), io.SeekEnd); err != nil {
				t.Fatal(err)
			}
			if _, err := reader.Seek(2, io.SeekCurrent); err != nil {
				t.Fatal(err)
			}
			tail, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(tail, []byte(expected[len(expected)-len(ending)-3:])) {
				t.Fatal("seek tail mismatch")
			}
		})
	}
}

func TestCapabilityLargeHTMLBinarySniff(t *testing.T) {
	for _, offset := range []int{0, (5 << 19) - 1} {
		data := bytes.Repeat([]byte("x"), 5<<19)
		data[offset] = 0
		reader, err := spliceLargePreviewHTML(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatal("binary content changed")
		}
	}
}
