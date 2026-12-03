package wsdashboard

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

//go:embed release_notes/*.json
var releaseNotesFS embed.FS

type ReleaseNoteItem struct {
	Category string `json:"category"`
	Title    string `json:"title"`
	Body     string `json:"body"`
}
type ReleaseNoteLocale struct {
	Subtitle string            `json:"subtitle"`
	Items    []ReleaseNoteItem `json:"items"`
}
type ReleaseNoteEntry struct {
	Version  string            `json:"version"`
	Date     string            `json:"date"`
	Subtitle string            `json:"subtitle"`
	Items    []ReleaseNoteItem `json:"items"`
}
type ReleaseNotesResponse struct {
	Lang           string             `json:"lang"`
	BinaryVersion  string             `json:"binary_version"`
	DefaultVersion string             `json:"default_version"`
	Versions       []ReleaseNoteEntry `json:"versions"`
}
type releaseNoteRecord struct {
	Version string                       `json:"version"`
	Date    string                       `json:"date"`
	Locales map[string]ReleaseNoteLocale `json:"locales"`
}

var releaseNotesOnce sync.Once
var releaseNotesRecords []releaseNoteRecord
var releaseNotesError error

// loadReleaseNotes reads only embedded bytes; the resulting records stay private.
func loadReleaseNotes() ([]releaseNoteRecord, error) {
	releaseNotesOnce.Do(func() {
		files, err := releaseNotesFS.ReadDir("release_notes")
		if err != nil {
			releaseNotesError = err
			return
		}
		for _, file := range files {
			raw, err := releaseNotesFS.ReadFile("release_notes/" + file.Name())
			if err != nil {
				releaseNotesError = err
				return
			}
			var record releaseNoteRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				releaseNotesError = fmt.Errorf("release notes %s: %w", file.Name(), err)
				return
			}
			releaseNotesRecords = append(releaseNotesRecords, record)
		}
		sortReleaseNotes(releaseNotesRecords)
	})
	return releaseNotesRecords, releaseNotesError
}

func sortReleaseNotes(records []releaseNoteRecord) {
	sort.Slice(records, func(i, j int) bool {
		a, b := records[i].Version, records[j].Version
		if cmp := CompareVersions(a, b); cmp != 0 {
			return cmp > 0
		}
		return a > b
	})
}

func selectDefaultVersion(binaryVersion string, records []releaseNoteRecord) string {
	for _, record := range records {
		if strings.TrimPrefix(binaryVersion, "v") == strings.TrimPrefix(record.Version, "v") {
			return record.Version
		}
	}
	if len(records) == 0 {
		return ""
	}
	return records[0].Version
}

func releaseNotesPayload(lang, binaryVersion string) (ReleaseNotesResponse, error) {
	records, err := loadReleaseNotes()
	if err != nil {
		return ReleaseNotesResponse{}, err
	}
	// Use one language throughout the response if any release lacks the requested locale.
	for _, record := range records {
		if _, ok := record.Locales[lang]; !ok {
			lang = wsi18n.Default
			break
		}
	}
	payload := ReleaseNotesResponse{Lang: lang, BinaryVersion: binaryVersion,
		DefaultVersion: selectDefaultVersion(binaryVersion, records),
		Versions:       make([]ReleaseNoteEntry, 0, len(records))}
	for _, record := range records {
		locale := record.Locales[lang]
		payload.Versions = append(payload.Versions, ReleaseNoteEntry{
			Version: record.Version, Date: record.Date, Subtitle: locale.Subtitle,
			Items: append([]ReleaseNoteItem(nil), locale.Items...)})
	}
	return payload, nil
}

func (d *Daemon) handleReleaseNotes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	lang, _ := requestLang(r)
	if q := r.URL.Query().Get("lang"); q != "" {
		lang = wsi18n.Resolve(q, "")
	}
	payload, err := releaseNotesPayload(lang, d.endpoint.Version)
	if err != nil {
		http.Error(w, "release notes unavailable", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}
