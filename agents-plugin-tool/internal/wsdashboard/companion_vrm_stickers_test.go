package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"testing"
)

func stickerTestPNG(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, side, 1))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func stickerTestPack(t *testing.T, extra string, assets map[string][]byte) *companionPack {
	t.Helper()
	raw := companionTestVRMManifest("sticker", "model.vrm", extra)
	files := map[string][]byte{"pack.json": raw, "model.vrm": syntheticVRM1GLB()}
	for name, data := range assets {
		files[name] = data
	}
	pack, where, err := loadCompanionPack("sticker", "local", companionCacheCap, func(name string, limit int) ([]byte, error) {
		data, ok := files[name]
		if !ok {
			return nil, fmt.Errorf("missing")
		}
		if len(data) > limit {
			return nil, errCompanionFileLimit
		}
		return data, nil
	})
	if err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	return pack
}

func TestCompanionStickerValidation(t *testing.T) {
	for _, tc := range []struct{ name, entry string }{
		{"key", `"Bad":{"file":"icon.png"}`},
		{"extension", `"good":{"file":"icon.jpg"}`},
		{"nested", `"good":{"file":"nested/icon.png"}`},
		{"size-low", `"good":{"file":"icon.png","size_m":0}`},
		{"size-high", `"good":{"file":"icon.png","size_m":0.51}`},
		{"size-type", `"good":{"file":"icon.png","size_m":"big"}`},
		{"pivot-shape", `"good":{"file":"icon.png","pivot":[0]}`},
		{"pivot-range", `"good":{"file":"icon.png","pivot":[0,1.1]}`},
		{"pivot-low", `"good":{"file":"icon.png","pivot":[-1,0]}`},
		{"layer", `"good":{"file":"icon.png","layer":"bad"}`},
		{"null", `"good":null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pack := stickerTestPack(t, `,"stickers":{`+tc.entry+`}`, nil)
			var obj struct{ Stickers map[string]companionSticker }
			if err := json.Unmarshal(pack.effectiveManifest, &obj); err != nil {
				t.Fatal(err)
			}
			if len(obj.Stickers) != 0 || len(pack.info.ClipWarnings) == 0 {
				t.Fatalf("not dropped: %s %+v", pack.effectiveManifest, pack.info.ClipWarnings)
			}
		})
	}
	for _, side := range []int{1024, 1025} {
		pack := stickerTestPack(t, `,"stickers":{"good":{"file":"icon.png","future":true}}`, map[string][]byte{"icon.png": stickerTestPNG(t, side)})
		var obj struct{ Stickers map[string]companionSticker }
		_ = json.Unmarshal(pack.effectiveManifest, &obj)
		if side == 1024 {
			s, ok := obj.Stickers["good"]
			if !ok || s.SizeM != .08 || s.Layer != "scene" || len(s.Pivot) != 2 || s.Pivot[0] != .5 || s.Pivot[1] != .5 {
				t.Fatalf("%s", pack.effectiveManifest)
			}
			if len(pack.assets["icon.png"]) == 0 {
				t.Fatal("asset missing")
			}
		} else if len(obj.Stickers) != 0 || len(pack.info.ClipWarnings) == 0 {
			t.Fatal("oversize retained")
		}
	}
	for _, assets := range []map[string][]byte{nil, {"icon.png": make([]byte, companionAssetCap+1)}} {
		pack := stickerTestPack(t, `,"stickers":{"good":{"file":"icon.png"}}`, assets)
		if len(pack.assets["icon.png"]) != 0 || len(pack.info.ClipWarnings) == 0 {
			t.Fatal("bad file retained")
		}
	}
	entries := map[string]any{}
	for i := 0; i < 33; i++ {
		entries[fmt.Sprintf("s%02d", i)] = map[string]string{"file": "icon.png"}
	}
	raw, _ := json.Marshal(entries)
	pack := stickerTestPack(t, `,"stickers":`+string(raw), map[string][]byte{"icon.png": stickerTestPNG(t, 1)})
	var obj struct{ Stickers map[string]companionSticker }
	_ = json.Unmarshal(pack.effectiveManifest, &obj)
	if len(obj.Stickers) != 32 || len(pack.info.ClipWarnings) == 0 {
		t.Fatal("entry cap")
	}
	old := stickerTestPack(t, "", nil)
	if !bytes.Equal(old.manifest, old.effectiveManifest) && bytes.Contains(old.effectiveManifest, []byte("stickers")) {
		t.Fatal("old pack changed")
	}
}

func TestCompanionStickerNotifications(t *testing.T) {
	for _, value := range []string{"true", "false", `"no"`, "null"} {
		pack := stickerTestPack(t, `,"notifications":{"auto_cues":`+value+`}`, nil)
		var obj struct{ Notifications map[string]json.RawMessage }
		_ = json.Unmarshal(pack.effectiveManifest, &obj)
		got, ok := obj.Notifications["auto_cues"]
		if value == "true" || value == "false" {
			if !ok || string(got) != value {
				t.Fatalf("%s", pack.effectiveManifest)
			}
		} else if ok || len(pack.info.ClipWarnings) == 0 {
			t.Fatal("invalid auto_cues retained")
		}
	}
}

func TestCompanionStickerExportAndStudioPreservation(t *testing.T) {
	pack := stickerTestPack(t, `,"stickers":{ "good": { "file":"icon.png", "future":1 } },"notifications":{ "auto_cues":false, "future":2 }`, map[string][]byte{"icon.png": stickerTestPNG(t, 2)})
	before, _ := parseCompanionObject(pack.manifest)
	ordered, err := companionManifestObject(pack)
	if err != nil {
		t.Fatal(err)
	}
	ordered.values["name"] = json.RawMessage(`"Renamed"`)
	rewritten := companionEncodeManifest(ordered)
	after, _ := parseCompanionObject(rewritten)
	for _, key := range []string{"stickers", "notifications"} {
		if !bytes.Equal(before[key], after[key]) {
			t.Fatalf("%s was changed by Studio rewrite", key)
		}
	}
	pack.manifest = rewritten
	if check := checkCompanionExport(pack); !check.Ready {
		t.Fatalf("export check: %+v", check)
	}
	body, err := companionExportZIP(pack)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := companionPreparedExport(t, body, "sticker", companionCacheCap)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(imported.manifest, pack.manifest) || !bytes.Equal(imported.assets["icon.png"], pack.assets["icon.png"]) {
		t.Fatal("ZIP round trip changed manifest or sticker")
	}
}

func TestCompanionStickerZIPDroppedRasters(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		side           int
		extra          bool
	}{
		{"metadata", `,"size_m":0`, 1, false},
		{"dimensions", "", 1025, false},
		{"undeclared", `,"size_m":0`, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []companionZipEntry{
				{name: "pack.json", data: companionTestVRMManifest("sticker", "model.vrm", `,"stickers":{"bad":{"file":"bad.png"`+tc.metadata+`},"good":{"file":"good.png"}}`)},
				{name: "model.vrm", data: syntheticVRM1GLB()},
				{name: "bad.png", data: stickerTestPNG(t, tc.side)},
				{name: "good.png", data: stickerTestPNG(t, 1)},
			}
			if tc.extra {
				entries = append(entries, companionZipEntry{name: "extra.png", data: stickerTestPNG(t, 1)})
			}
			for i := range entries {
				entries[i].name = "sticker/" + entries[i].name
			}
			entries = append(entries, companionZipEntry{name: "marketplace.json", data: []byte(`{"schema":"ws-companion-marketplace/v1","name":"Test","packs":[{"id":"sticker","name":"Sticker","version":"1","path":"sticker"}]}`)})
			pack, err := companionPreparedExport(t, companionTestZip(t, entries...), "sticker", companionCacheCap)
			if tc.extra {
				if err == nil {
					t.Fatal("undeclared raster accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var obj struct{ Stickers map[string]companionSticker }
			if err := json.Unmarshal(pack.effectiveManifest, &obj); err != nil {
				t.Fatal(err)
			}
			if _, ok := obj.Stickers["bad"]; ok {
				t.Fatal("bad sticker retained")
			}
			if len(obj.Stickers) != 1 || len(pack.info.ClipWarnings) == 0 || len(pack.assets["bad.png"]) != 0 || len(pack.assets["good.png"]) == 0 || len(pack.assets["model.vrm"]) == 0 {
				t.Fatalf("incorrect import: %+v", pack.info)
			}
		})
	}
}
