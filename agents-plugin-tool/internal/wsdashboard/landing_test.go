package wsdashboard

import (
	"net/http"
	"strings"
	"testing"
)

// The index's main panel is the landing: both lockup variants inline (the
// light-ink one for dark, the dark-ink one for light), with no legacy guide
// markup or screenshots; the stylesheet shows one lockup per theme.
func TestIndexShowsTheLandingLogo(t *testing.T) {
	f := startPageFixture(t)
	code, page := get(t, f.base+"/?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /?frame=1 = %d", code)
	}
	main := page[strings.Index(page, `<main id="grid"`):]
	main = main[:strings.Index(main, "</main>")]
	for _, want := range []string{
		`<div class="dlanding">`, `<div class="dlogo" role="img" aria-label="Werkschaft">`,
		`<span class="dlogo-d"><svg`, `<span class="dlogo-l"><svg`,
	} {
		if !strings.Contains(main, want) {
			t.Errorf("the index's main panel lacks %q", want)
		}
	}
	for _, gone := range []string{`class="dguide"`, `id="guide"`, `data:image/`, `<li class="dstep"`} {
		if strings.Contains(main, gone) {
			t.Errorf("the index's main panel still contains deprecated %q", gone)
		}
	}
	// The variants differ in the wordmark's ink: light on dark, dark on light.
	dark := main[strings.Index(main, `<span class="dlogo-d">`):strings.Index(main, `<span class="dlogo-l">`)]
	light := main[strings.Index(main, `<span class="dlogo-l">`):]
	if !strings.Contains(dark, `<g transform="translate(400 142)" fill="none" stroke="#F2EBDD"`) {
		t.Error("the dark-theme lockup's wordmark is not light ink")
	}
	if !strings.Contains(light, `<g transform="translate(400 142)" fill="none" stroke="#1E2235"`) {
		t.Error("the light-theme lockup's wordmark is not dark ink")
	}

	// An old guide screenshot path is not served.
	if code, _ := get(t, f.base+"/s/guide-en-dark-open-000000000000.webp"); code == http.StatusOK {
		t.Error("a guide screenshot path is still served")
	}

	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	css := string(a.data.CSS)
	for _, want := range []string{
		`.dlogo-d { display: none; }`,
		`:root:not([data-theme="light"]) .dlogo-d { display: block; } :root:not([data-theme="light"]) .dlogo-l { display: none; }`,
		`:root[data-theme="dark"] .dlogo-d { display: block; }`,
		`:root[data-theme="dark"] .dlogo-l { display: none; }`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("the stylesheet lacks the theme rule %q", want)
		}
	}
}
