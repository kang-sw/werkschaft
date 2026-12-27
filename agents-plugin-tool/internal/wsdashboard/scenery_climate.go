package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// The climate table and its notice keep their names across updates, unlike the
// content-hashed modules. Both stay outside dashboardFS: only these two /s/
// routes read them, so no page load carries or prepares their bytes.
const (
	sceneryClimateTableName  = "earth-climate-v1.bin"
	sceneryClimateNoticeName = "earth-climate-v1.txt"
)

//go:embed earth-climate-v1.bin.br
var sceneryClimateTable []byte

//go:embed earth-climate-v1.txt
var sceneryClimateNotice []byte

var (
	sceneryClimateTableTag  = sync.OnceValue(func() string { return sceneryClimateTag(sceneryClimateTable) })
	sceneryClimateNoticeTag = sync.OnceValue(func() string { return sceneryClimateTag(sceneryClimateNotice) })
)

func sceneryClimateTag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

// serveSceneryClimateTable sends the Brotli stream as stored. The daemon cannot
// decode it, so there is no identity form to negotiate; no-transform keeps an
// intermediary from coding it a second time.
func serveSceneryClimateTable(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Encoding", "br")
	h.Set("Link", "</s/"+sceneryClimateNoticeName+`>; rel="license"`)
	serveSceneryClimate(w, r, sceneryClimateTableTag(), sceneryClimateTable)
}

func serveSceneryClimateNotice(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	serveSceneryClimate(w, r, sceneryClimateNoticeTag(), sceneryClimateNotice)
}

// serveSceneryClimate makes the browser revalidate every use, so an updated
// daemon replaces the body while an unchanged one answers 304.
func serveSceneryClimate(w http.ResponseWriter, r *http.Request, tag string, body []byte) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-cache, no-transform")
	h.Set("ETag", tag)
	h.Set("X-Content-Type-Options", "nosniff")
	// ServeContent leaves the length of an encoded body unset, and a range of
	// the Brotli stream is of no use to a reader.
	h.Set("Content-Length", strconv.Itoa(len(body)))
	r.Header.Del("Range")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
