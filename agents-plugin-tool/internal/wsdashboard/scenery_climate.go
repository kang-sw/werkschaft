package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// The climate table and its notice keep their names across updates, unlike the
// content-hashed modules. Both stay outside dashboardFS: only these two /s/
// routes read them, so no page load carries or prepares their bytes.
const (
	sceneryClimateTableName  = "earth-climate-v1.bin"
	sceneryClimateNoticeName = "earth-climate-v1.txt"

	// The expanded table takes 1.7 MB.
	sceneryClimateExpandedMax = 4 << 20
)

//go:embed earth-climate-v1.bin.gz
var sceneryClimateTable []byte

//go:embed NOTICE-earth-climate-v1.txt
var sceneryClimateNotice []byte

var (
	sceneryClimateTableTag  = sync.OnceValue(func() string { return sceneryClimateTag(sceneryClimateTable) })
	sceneryClimateNoticeTag = sync.OnceValue(func() string { return sceneryClimateTag(sceneryClimateNotice) })
)

func sceneryClimateTag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

// serveSceneryClimateTable sends the stored gzip stream to a client that takes
// it and the expanded table to any other. Each form has its own ETag.
func serveSceneryClimateTable(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Link", "</s/"+sceneryClimateNoticeName+`>; rel="license"`)
	h.Set("Vary", "Accept-Encoding")
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		serveSceneryClimate(w, r, sceneryClimateTableTag(), func() ([]byte, error) { return sceneryClimateTable, nil })
		return
	}
	tag := strings.TrimSuffix(sceneryClimateTableTag(), `"`) + `-identity"`
	serveSceneryClimate(w, r, tag, func() ([]byte, error) { return expandSceneryClimate(sceneryClimateTable) })
}

func serveSceneryClimateNotice(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	serveSceneryClimate(w, r, sceneryClimateNoticeTag(), func() ([]byte, error) { return sceneryClimateNotice, nil })
}

// expandSceneryClimate runs for each request that needs it. Browsers take gzip,
// so the expanded table is not worth keeping in memory.
func expandSceneryClimate(packed []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(zr, sceneryClimateExpandedMax+1))
	if err != nil {
		return nil, err
	}
	if len(body) > sceneryClimateExpandedMax {
		return nil, errors.New("climate table expands past its limit")
	}
	return body, nil
}

// serveSceneryClimate makes the browser revalidate every use, so an updated
// daemon replaces the body while an unchanged one answers 304 without making it.
// It always sends the whole body, which a server may do when asked for a range.
// no-transform keeps an intermediary from changing the coding.
func serveSceneryClimate(w http.ResponseWriter, r *http.Request, tag string, content func() ([]byte, error)) {
	isCurrent := etagMatches(r.Header.Get("If-None-Match"), tag)
	var body []byte
	if !isCurrent {
		var err error
		if body, err = content(); err != nil {
			http.Error(w, "climate data unavailable", http.StatusInternalServerError)
			return
		}
	}
	h := w.Header()
	h.Set("Cache-Control", "private, no-cache, no-transform")
	h.Set("ETag", tag)
	h.Set("X-Content-Type-Options", "nosniff")
	if isCurrent {
		h.Del("Content-Type")
		h.Del("Content-Encoding")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
