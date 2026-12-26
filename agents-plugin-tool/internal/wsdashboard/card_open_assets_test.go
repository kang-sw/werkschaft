package wsdashboard

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// The handler loads before the dashboard script, whose first connect asks for
// it to opt in; an unbuilt checkout serves the page without it.
func TestCardOpenModuleShipsBeforeDashboard(t *testing.T) {
	wsdevassets.Revert()
	never := func(name string) ([]byte, error) {
		t.Fatalf("%s read as a static asset", name)
		return nil, nil
	}
	if _, err := readWithWordNav(never)(cardOpenModule); err != nil {
		t.Fatal(err)
	}
	if _, err := generatedAssetFrom(nil, cardOpenModule); errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + cardOpenModule)
	} else if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(assets.data.FilesScript), ").WsCardOpen = (") {
		t.Fatal("FilesScript lacks the card-open handler")
	}
}
