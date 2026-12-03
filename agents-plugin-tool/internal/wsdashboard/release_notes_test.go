package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestReleaseNotesAllLocalesParity(t *testing.T) {
	records, err := loadReleaseNotes()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) < 2 {
		t.Fatal("need at least two embedded releases")
	}
	semver := regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	forbidden := regexp.MustCompile(`(?i)/settings\?section=|TODO|TBD|FIXME|placeholder|not implemented|26[0-9]{4}-[a-z]`)
	seenVersions := map[string]bool{}
	for i, record := range records {
		if seenVersions[record.Version] {
			t.Errorf("duplicate release version %q", record.Version)
		}
		seenVersions[record.Version] = true
		if i > 0 && CompareVersions(records[i-1].Version, record.Version) <= 0 {
			t.Fatalf("releases not strictly descending: %s before %s", records[i-1].Version, record.Version)
		}
		if !semver.MatchString(record.Version) {
			t.Errorf("invalid version %q", record.Version)
		}
		if date, err := time.Parse("2006-01-02", record.Date); err != nil || date.Format("2006-01-02") != record.Date {
			t.Errorf("invalid date %q", record.Date)
		}
		if len(record.Locales) != len(wsi18n.Languages()) {
			t.Errorf("%s: locale count", record.Version)
		}
		en, ok := record.Locales[wsi18n.Default]
		if !ok || len(en.Items) == 0 {
			t.Fatal("missing English reference")
		}
		for _, lang := range wsi18n.Languages() {
			locale, ok := record.Locales[lang.Code]
			if !ok {
				t.Errorf("missing %s", lang.Code)
				continue
			}
			if strings.TrimSpace(locale.Subtitle) == "" || len(locale.Items) != len(en.Items) {
				t.Errorf("%s: invalid locale", lang.Code)
			}
			for j, item := range locale.Items {
				if item.Category != "new" && item.Category != "improved" && item.Category != "fixed" {
					t.Errorf("invalid category %q", item.Category)
				}
				if j < len(en.Items) && item.Category != en.Items[j].Category {
					t.Errorf("%s: category parity", lang.Code)
				}
				if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Body) == "" {
					t.Errorf("%s: empty copy", lang.Code)
				}
			}
			raw, _ := json.Marshal(locale)
			if forbidden.Match(raw) {
				t.Errorf("%s: copy hygiene", lang.Code)
			}
		}
		for lang := range record.Locales {
			if !wsi18n.Supported(lang) {
				t.Errorf("unknown locale %s", lang)
			}
		}
	}
	files, err := releaseNotesFS.ReadDir("release_notes")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		raw, err := releaseNotesFS.ReadFile("release_notes/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) >= 40960 || strings.Contains(string(raw), "\r") {
			t.Errorf("%s: size or line endings", file.Name())
		}
		var rec releaseNoteRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("%s: %v", file.Name(), err)
		}
		if file.Name() != rec.Version+".json" {
			t.Errorf("%s: filename must match version field %q", file.Name(), rec.Version)
		}
	}
}

func TestReleaseNotesLocaleFallback(t *testing.T) {
	en, err := releaseNotesPayload("en", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"zz", "", "tlh"} {
		got, err := releaseNotesPayload(lang, "")
		if err != nil || !reflect.DeepEqual(got, en) {
			t.Errorf("%q: fallback = %+v, %v", lang, got, err)
		}
	}
	// Returned items must not expose the immutable embedded store.
	en.Versions[0].Items[0].Title = "changed"
	fresh, err := releaseNotesPayload("en", "")
	if err != nil || fresh.Versions[0].Items[0].Title == "changed" {
		t.Fatal("payload aliases store")
	}
}

func TestReleaseNotesVersionSelection(t *testing.T) {
	records, err := loadReleaseNotes()
	if err != nil || len(records) < 2 {
		t.Fatalf("embedded records: %v (len=%d)", err, len(records))
	}
	newest := records[0].Version
	older := records[len(records)-1].Version
	for _, tc := range []struct {
		binary string
		want   string
	}{
		{newest, newest},
		{strings.TrimPrefix(newest, "v"), newest},
		{older, older},
		{strings.TrimPrefix(older, "v"), older},
		{"", newest},
		{"dev", newest},
		{"v99.0.0", newest},
		{"v0.0.1", newest},
	} {
		got, err := releaseNotesPayload("en", tc.binary)
		if err != nil || got.DefaultVersion != tc.want || got.BinaryVersion != tc.binary {
			t.Errorf("embedded %q: got default=%q binary=%q err=%v, want %q", tc.binary, got.DefaultVersion, got.BinaryVersion, err, tc.want)
		}
	}

	// Synthetic fixtures: adding a newer release (v0.55.1) and re-keying on tag collision.
	added := []releaseNoteRecord{{Version: "v0.54.1"}, {Version: "v0.55.1"}, {Version: "v0.55.0"}}
	sortReleaseNotes(added)
	if added[0].Version != "v0.55.1" || added[1].Version != "v0.55.0" || added[2].Version != "v0.54.1" {
		t.Fatalf("added sort order: %+v", added)
	}
	if got := selectDefaultVersion("0.55.1", added); got != "v0.55.1" {
		t.Errorf("added exact match = %q, want v0.55.1", got)
	}
	if got := selectDefaultVersion("0.55.0", added); got != "v0.55.0" {
		t.Errorf("added prior match = %q, want v0.55.0", got)
	}
	if got := selectDefaultVersion("dev", added); got != "v0.55.1" {
		t.Errorf("added unmatched fallback = %q, want v0.55.1", got)
	}

	rekeyed := []releaseNoteRecord{{Version: "v0.54.1"}, {Version: "v0.55.1"}}
	sortReleaseNotes(rekeyed)
	if rekeyed[0].Version != "v0.55.1" {
		t.Fatalf("rekeyed sort order: %+v", rekeyed)
	}
	if got := selectDefaultVersion("0.55.1", rekeyed); got != "v0.55.1" {
		t.Errorf("rekeyed exact match = %q, want v0.55.1", got)
	}
	if got := selectDefaultVersion("0.55.0", rekeyed); got != "v0.55.1" {
		t.Errorf("rekeyed unmatched fallback = %q, want v0.55.1", got)
	}
}

func readRawReleaseNoteRecords(t *testing.T) []releaseNoteRecord {
	t.Helper()
	files, err := releaseNotesFS.ReadDir("release_notes")
	if err != nil {
		t.Fatal(err)
	}
	var records []releaseNoteRecord
	for _, file := range files {
		raw, err := releaseNotesFS.ReadFile("release_notes/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		var rec releaseNoteRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("%s: %v", file.Name(), err)
		}
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if cmp := CompareVersions(records[i].Version, records[j].Version); cmp != 0 {
			return cmp > 0
		}
		return records[i].Version > records[j].Version
	})
	return records
}

func expectedReleaseNotesFromFixtures(t *testing.T, records []releaseNoteRecord, lang, binaryVersion string) ReleaseNotesResponse {
	t.Helper()
	defaultVer := ""
	if len(records) > 0 {
		defaultVer = records[0].Version
	}
	for _, rec := range records {
		if strings.TrimPrefix(binaryVersion, "v") == strings.TrimPrefix(rec.Version, "v") {
			defaultVer = rec.Version
			break
		}
	}
	resolvedLang := lang
	for _, rec := range records {
		if _, ok := rec.Locales[resolvedLang]; !ok {
			resolvedLang = wsi18n.Default
			break
		}
	}
	want := ReleaseNotesResponse{
		Lang:           resolvedLang,
		BinaryVersion:  binaryVersion,
		DefaultVersion: defaultVer,
		Versions:       make([]ReleaseNoteEntry, 0, len(records)),
	}
	for _, rec := range records {
		loc, ok := rec.Locales[resolvedLang]
		if !ok {
			t.Fatalf("fixture %s missing locale %q", rec.Version, resolvedLang)
		}
		want.Versions = append(want.Versions, ReleaseNoteEntry{
			Version:  rec.Version,
			Date:     rec.Date,
			Subtitle: loc.Subtitle,
			Items:    append([]ReleaseNoteItem(nil), loc.Items...),
		})
	}
	return want
}

func TestReleaseNotesHTTPHandler(t *testing.T) {
	records := readRawReleaseNoteRecords(t)
	if len(records) < 2 {
		t.Fatalf("embedded records: len=%d", len(records))
	}
	dir := t.TempDir()
	d := &Daemon{dir: dir}
	d.endpoint.Version = strings.TrimPrefix(records[len(records)-1].Version, "v")
	cookie, err := d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]string {
		t.Helper()
		result := map[string]string{}
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				result[path] = string(raw) + info.ModTime().String()
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := snapshot()
	handler := d.Handler()
	for _, tc := range []struct {
		method, query, cookie, accept, lang string
		status                              int
	}{
		{"GET", "", "ko", "", "ko", 200},
		{"GET", "", "", "ja-JP,ja;q=0.9", "ja", 200},
		{"GET", "?lang=fr", "ko", "", "fr", 200},
		{"GET", "?lang=xx-unknown", "ko", "ja", "en", 200},
		{"HEAD", "", "", "", "", 200},
		{"POST", "", "", "", "", 405},
	} {
		t.Run(tc.method+tc.lang, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://localhost/api/release-notes"+tc.query, nil)
			req.RemoteAddr = "127.0.0.1:12345"
			req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cookie})
			req.AddCookie(&http.Cookie{Name: wsi18n.CookieName, Value: tc.cookie})
			req.Header.Set("Accept-Language", tc.accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("missing no-store")
			}
			if tc.method == "POST" && rec.Header().Get("Allow") != "GET, HEAD" {
				t.Error("missing Allow")
			}
			if tc.lang != "" {
				var got ReleaseNotesResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				want := expectedReleaseNotesFromFixtures(t, records, tc.lang, d.endpoint.Version)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("unexpected payload:\ngot:  %+v\nwant: %+v", got, want)
				}
				if tc.lang != wsi18n.Default {
					enLoc := records[0].Locales[wsi18n.Default]
					if got.Versions[0].Subtitle == enLoc.Subtitle || got.Versions[0].Items[0].Title == enLoc.Items[0].Title {
						t.Errorf("locale %q fell back to English copy", tc.lang)
					}
				}
			}
		})
	}
	for _, lang := range wsi18n.Languages() {
		t.Run("GET_"+lang.Code, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://localhost/api/release-notes?lang="+lang.Code, nil)
			req.RemoteAddr = "127.0.0.1:12345"
			req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cookie})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var got ReleaseNotesResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			want := expectedReleaseNotesFromFixtures(t, records, lang.Code, d.endpoint.Version)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s payload mismatch:\ngot:  %+v\nwant: %+v", lang.Code, got, want)
			}
			if lang.Code != wsi18n.Default {
				for i, ver := range got.Versions {
					enLoc := records[i].Locales[wsi18n.Default]
					if ver.Subtitle == enLoc.Subtitle || ver.Items[0].Title == enLoc.Items[0].Title || ver.Items[0].Body == enLoc.Items[0].Body {
						t.Errorf("%s (%s) matched English fallback copy", lang.Code, ver.Version)
					}
				}
			}
		})
	}
	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("serving mutated filesystem")
	}
}
