package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestGlobalDockingDataCompatibility(t *testing.T) {
	if globalPanelsSchemaVersion != 1 {
		t.Fatalf("schema version = %d, want 1", globalPanelsSchemaVersion)
	}
	for _, backend := range []string{"sqlite", "fallback"} {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct{ kind, data string }{
				{"tracker", `{"store_id":"store-a","extras":{"selection":["one",null,{"active":true}],"zoom":1.25}}`},
				{"ext-chat", `{"drawer_id":"chat-a","extras":{"draft":{"text":"hello","attachments":[]},"unread":false}}`},
				{"ext-mail", `{"drawer_id":"mail-a","extras":{"filters":["inbox",{"labels":["custom"]}],"cursor":null}}`},
				{"custom-widget", `{"target_id":"custom-a","extras":{"nested":{"unknown":[1,true,null,"value"]}}}`},
			} {
				t.Run(tc.kind, func(t *testing.T) {
					ctx := context.Background()
					dir := t.TempDir()
					var store *wsmeta.Store
					open := func() {
						t.Helper()
						var err error
						store, err = wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
						if err != nil {
							t.Fatal(err)
						}
					}
					t.Cleanup(func() {
						if store != nil {
							if err := store.Close(); err != nil {
								t.Error(err)
							}
						}
					})
					d := &Daemon{dir: dir}
					if backend == "sqlite" {
						open()
						if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
							t.Fatal(err)
						}
						d.meta = store
						snap, err := store.Load(ctx)
						if err != nil {
							t.Fatal(err)
						}
						d.loadGlobalPanelsFromMeta(snap)
					} else {
						d.loadGlobalPanelsFallback()
					}
					assertData := func(stage string, panel GlobalPanel, title string) {
						t.Helper()
						var want, got any
						if err := json.Unmarshal([]byte(tc.data), &want); err != nil {
							t.Fatal(err)
						}
						if err := json.Unmarshal(panel.Data, &got); err != nil {
							t.Fatal(err)
						}
						if panel.ID != "gp-compat" || panel.Kind != tc.kind || panel.Title != title || !reflect.DeepEqual(got, want) {
							t.Fatalf("%s: panel = %+v, data = %s; want kind %s, title %q, data %s", stage, panel, panel.Data, tc.kind, title, tc.data)
						}
					}
					title := "Original"
					panel, _, err := d.addGlobalPanel(ctx, globalPanelsPostReq{ID: "gp-compat", Kind: tc.kind, Title: &title, Data: json.RawMessage(tc.data)})
					if err != nil {
						t.Fatal(err)
					}
					assertData("add", panel, title)
					title = "Renamed"
					panel, _, err = d.updateGlobalPanel(ctx, globalPanelsPostReq{ID: panel.ID, Title: &title})
					if err != nil {
						t.Fatal(err)
					}
					assertData("metadata-only update", panel, title)
					reload := func(stage string) {
						t.Helper()
						fresh := &Daemon{dir: dir, meta: store}
						if store != nil {
							snap, err := store.Load(ctx)
							if err != nil {
								t.Fatal(err)
							}
							if len(snap.GlobalPanels) != 1 {
								t.Fatalf("%s: rows = %d", stage, len(snap.GlobalPanels))
							}
							var saved GlobalPanel
							if err := json.Unmarshal(snap.GlobalPanels[0].Body, &saved); err != nil {
								t.Fatal(err)
							}
							assertData(stage+" persisted body", saved, title)
							fresh.loadGlobalPanelsFromMeta(snap)
						} else {
							raw, err := os.ReadFile(globalPanelsFile(dir))
							if err != nil {
								t.Fatal(err)
							}
							var saved struct {
								Version int           `json:"schema_version"`
								Panels  []GlobalPanel `json:"panels"`
							}
							if err := json.Unmarshal(raw, &saved); err != nil {
								t.Fatal(err)
							}
							if saved.Version != 1 || len(saved.Panels) != 1 {
								t.Fatalf("%s: fallback = %s", stage, raw)
							}
							assertData(stage+" persisted body", saved.Panels[0], title)
							fresh.loadGlobalPanelsFallback()
						}
						if fresh.globalPanels.schemaVersion != 1 || fresh.globalPanels.readOnly() {
							t.Fatalf("%s: schema must remain writable v1", stage)
						}
						panels := fresh.globalPanels.snapshot().Panels
						if len(panels) != 1 {
							t.Fatalf("%s: panels = %d", stage, len(panels))
						}
						assertData(stage, panels[0], title)
					}
					reload("reload")
					if store != nil {
						if err := store.Close(); err != nil {
							t.Fatal(err)
						}
						store = nil
						open()
					}
					reload("reopen")
				})
			}
		})
	}
}
