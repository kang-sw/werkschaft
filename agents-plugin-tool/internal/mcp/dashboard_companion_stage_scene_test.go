package mcp

import (
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestCompanionStageSceneCompatibility(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ product, defaultScene string }{
		{"ws", "off"},
		{"wsflow", "off"},
	} {
		t.Run(tc.product, func(t *testing.T) {
			catalog, err := DashboardConfigCatalog(tc.product)
			if err != nil {
				t.Fatal(err)
			}
			opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
			path, err := wsconfig.GlobalPath(opts)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, filepath.Dir(path), filepath.Base(path), `{"overrides":{"dashboard.companion_enabled":"true"}}`)
			assertScene := func(want string) {
				t.Helper()
				cfg, err := dashboardCompanionConfig(catalog, opts)
				if err != nil || cfg.StageScene != want {
					t.Fatalf("stage scene = %q, %v; want %q", cfg.StageScene, err, want)
				}
			}
			assertScene(tc.defaultScene)

			writer := wsconfig.NewResolver(opts, nil, nil, nil)
			global := wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}
			if err := writer.Set(wsdashboard.CompanionStageSceneKey, "invalid-scene", global); err != nil {
				t.Fatal(err)
			}
			assertScene(tc.defaultScene)
			if err := writer.Set(wsdashboard.CompanionStageSceneKey, "midwater", global); err != nil {
				t.Fatal(err)
			}

			// An older writer's unrelated update takes the same RMW path
			// and leaves the unknown override in the raw map.
			if err := writer.Set(DashboardPortKey, "31999", global); err != nil {
				t.Fatal(err)
			}
			assertScene("midwater")
		})
	}
}
