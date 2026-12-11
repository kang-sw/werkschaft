package wsdashboard

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapabilityLineageResponses(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		injected    bool
	}{
		{"page.html", "<html><body>hello</body></html>", true},
		{"page.htm", "<p>hello</p>", true},
		{"art.svg", "<svg xmlns=\"http://www.w3.org/2000/svg\"><g/></svg>", true},
		{"prefix.svg", "<s:svg xmlns:s=\"http://www.w3.org/2000/svg\"><s:g/></s:svg>", true},
		{"broken.svg", "<svg><g></svg>", false},
		{"other.svg", "<html></html>", false},
		{"empty.svg", "<svg/>", false},
		{"missing.svg", "<svg>", false},
		{"many.svg", "<svg></svg><svg></svg>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(file, []byte(tc.input), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/?ws_preview=1", nil)
			rec := httptest.NewRecorder()
			prefix := "http://localhost/s/test/fs/cap/token/"
			(&Daemon{}).serveCapabilityFile(rec, req, f, tc.name, info, prefix, false)
			body := rec.Body.Bytes()
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			csp := rec.Header().Get("Content-Security-Policy")
			if csp != fsCapabilityCSP(prefix) || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "connect-src 'none'") {
				t.Fatalf("CSP changed: %s", csp)
			}
			if !tc.injected {
				if string(body) != tc.input {
					t.Fatal("unsafe SVG changed")
				}
				return
			}
			if !bytes.Contains(body, []byte(previewLineageResponder)) {
				t.Fatal("missing responder")
			}
			if strings.HasSuffix(tc.name, ".svg") {
				d := xml.NewDecoder(bytes.NewReader(body))
				scripts := 0
				for {
					token, err := d.Token()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if el, ok := token.(xml.StartElement); ok && el.Name.Local == "script" {
						scripts++
						if el.Name.Space != "http://www.w3.org/2000/svg" {
							t.Fatal("wrong script namespace")
						}
					}
				}
				if scripts != 1 || !bytes.Contains(body, []byte("<![CDATA["+previewLineageResponder+"]]>")) {
					t.Fatal("missing CDATA script")
				}
			}
		})
	}
}

func TestLineageUnsafeScriptBody(t *testing.T) {
	input := []byte("<svg></svg>")
	if !bytes.Equal(injectPreviewSVGLineage(input, "bad ]]> body"), input) {
		t.Fatal("CDATA hazard changed SVG")
	}
}

func TestLineageResponderContract(t *testing.T) {
	for _, token := range []string{"wsPreviewLineage", "e.source !== window.parent", "Number.isSafeInteger(m.id)", "Number.isFinite(v)", "document.elementFromPoint", "chain.length < 12", "chain.unshift", "slice(0, 3)", "compact(v, 120)", "compact(el.textContent, 200)", "getAttribute(\"class\")", "catch (_)"} {
		if !strings.Contains(previewLineageResponder, token) {
			t.Errorf("missing %q", token)
		}
	}
	if strings.Contains(previewLineageResponder, ".className") {
		t.Fatal("SVG className object read")
	}
}
