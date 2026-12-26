//go:build browser

package wsdashboard

import (
	"os"
	"path/filepath"
	"testing"
)

// Requires an installed Playwright module and browser. Every send is fulfilled
// by the browser fixture.
func TestComposerEnterNewlineBrowser(t *testing.T) {
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	runPageBrowser(t, "testdata/composer-enter.browser.cjs", func(f *pageFixture) {
		// The `!` shell mode exists only on a hosted lead's composer.
		reg, err := ReadRegistration(f.dir, "livesession")
		if err != nil {
			t.Fatal(err)
		}
		reg.Hosted = true
		if err = WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		f.d.Index().Refresh()
		waitFor(t, "the hosted registration", func() bool {
			s, ok := f.d.Index().Session("livesession")
			return ok && s.Hosted
		})
	})
}
