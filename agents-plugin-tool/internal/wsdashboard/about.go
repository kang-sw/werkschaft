package wsdashboard

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
)

// Third-party notices ship gzip-compressed in a dedicated embed (not
// dashboardFS) and are decompressed only by readAboutNotices, which only the
// notices handler calls: no startup or page-load decompression.
//
//go:embed assets/third-party-notices.md.gz
var thirdPartyNoticesGz []byte

// AboutResponse is the /api/about payload; field names are a UI contract.
type AboutResponse struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	License       string `json:"license"`
	RepositoryURL string `json:"repository_url"`
	NoticesURL    string `json:"notices_url"`
	NoticesBytes  uint32 `json:"notices_bytes"`
}

// gzipISize returns the RFC 1952 ISIZE trailer (uncompressed size mod 2^32)
// without decompressing; malformed input yields 0.
func gzipISize(gz []byte) uint32 {
	if len(gz) < 18 || gz[0] != 0x1f || gz[1] != 0x8b {
		return 0
	}
	return binary.LittleEndian.Uint32(gz[len(gz)-4:])
}

// readAboutNotices is the single decompression site for the notices text.
func readAboutNotices(gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func aboutMethodOK(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

func (d *Daemon) handleAbout(w http.ResponseWriter, r *http.Request) {
	if !aboutMethodOK(w, r) {
		return
	}
	body, err := json.Marshal(AboutResponse{
		Name: "Werkschaft", Version: d.endpoint.Version, License: "Apache-2.0",
		RepositoryURL: "https://github.com/" + releaseRepository,
		NoticesURL:    "/api/about/notices", NoticesBytes: gzipISize(thirdPartyNoticesGz),
	})
	if err != nil {
		http.Error(w, "about unavailable", http.StatusInternalServerError)
		return
	}
	body = append(body, '\n')
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (d *Daemon) handleAboutNotices(w http.ResponseWriter, r *http.Request) {
	if !aboutMethodOK(w, r) {
		return
	}
	var text []byte
	length := int(gzipISize(thirdPartyNoticesGz))
	if r.Method != http.MethodHead {
		var err error
		text, err = readAboutNotices(thirdPartyNoticesGz)
		if err != nil {
			http.Error(w, "notices unavailable", http.StatusInternalServerError)
			return
		}
		length = len(text)
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(length))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(text)
	}
}
