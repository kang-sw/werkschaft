package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
)

type companionSticker struct {
	File  string    `json:"file"`
	SizeM float64   `json:"size_m"`
	Pivot []float64 `json:"pivot"`
	Layer string    `json:"layer"`
}

// Declared names include rejected cosmetics so ZIP can discard their bytes.
func declaredCompanionStickerFiles(raw []byte) map[string]bool {
	result := map[string]bool{}
	obj, _ := parseCompanionObject(raw)
	entries, _ := parseCompanionObject(obj["stickers"])
	for _, raw := range entries {
		entry, err := parseCompanionObject(raw)
		if err != nil {
			continue
		}
		var file string
		if json.Unmarshal(entry["file"], &file) == nil && validCompanionRaster(file) {
			result[file] = true
		}
	}
	return result
}

func parseCompanionStickers(obj companionObject) (map[string]companionSticker, []string) {
	result := map[string]companionSticker{}
	var warnings []string
	raw, present := obj["stickers"]
	if !present {
		return result, warnings
	}
	entries, err := parseCompanionObject(raw)
	if err != nil {
		return result, []string{"stickers: expected object; dropped"}
	}
	for index, key := range sortedCompanionKeys(entries) {
		drop := func() {
			warnings = append(warnings, fmt.Sprintf("stickers.%.64s: invalid or over-cap entry; dropped", key))
		}
		if index >= 32 || !companionVrmKeyID.MatchString(key) {
			drop()
			continue
		}
		entry, err := parseCompanionObject(entries[key])
		if err != nil {
			drop()
			continue
		}
		sticker := companionSticker{SizeM: 0.08, Pivot: []float64{0.5, 0.5}, Layer: "scene"}
		bad := false
		for field, target := range map[string]any{"file": &sticker.File, "size_m": &sticker.SizeM, "pivot": &sticker.Pivot, "layer": &sticker.Layer} {
			if value, ok := entry[field]; ok {
				if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || (field == "pivot" && bytes.Contains(value, []byte("null"))) || json.Unmarshal(value, target) != nil {
					bad = true
				}
			}
		}
		if bad || !validCompanionRaster(sticker.File) || sticker.SizeM < .01 || sticker.SizeM > .5 ||
			len(sticker.Pivot) != 2 || sticker.Pivot[0] < 0 || sticker.Pivot[0] > 1 || sticker.Pivot[1] < 0 || sticker.Pivot[1] > 1 ||
			(sticker.Layer != "scene" && sticker.Layer != "overlay") {
			drop()
			continue
		}
		result[key] = sticker
	}
	return result, warnings
}

func parseCompanionNotifications(obj companionObject) (companionObject, []string) {
	raw, ok := obj["notifications"]
	if !ok {
		return nil, nil
	}
	entry, err := parseCompanionObject(raw)
	if err != nil {
		return companionObject{}, []string{"notifications: expected object; ignored"}
	}
	if raw, ok := entry["auto_cues"]; ok {
		var value bool
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
			delete(entry, "auto_cues")
			return entry, []string{"notifications.auto_cues: expected boolean; ignored"}
		}
	}
	return entry, nil
}

func checkCompanionStickerRaster(name string, data []byte) error {
	if len(data) > companionAssetCap {
		return fmt.Errorf("raster exceeds byte cap")
	}
	var width, height int
	if bytes.HasSuffix([]byte(name), []byte(".png")) {
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return err
		}
		width, height = config.Width, config.Height
	} else {
		var err error
		width, height, err = companionWebPSize(data)
		if err != nil {
			return err
		}
	}
	if width < 1 || height < 1 || width > 1024 || height > 1024 {
		return fmt.Errorf("sticker dimensions must be 1..1024 pixels")
	}
	return nil
}

// Only the browser projection is normalized. Physical bytes remain authoritative
// for Studio drift detection, lossless writes, revision hashing and export.
func normalizeCompanionCosmetics(pack *companionPack) {
	obj, err := parseCompanionObject(pack.effectiveManifest)
	if err != nil {
		return
	}
	changed := false
	// Clip reloads rebuild their warning list. Restore cosmetic diagnostics from
	// the physical declaration without accumulating duplicates across rebuilds.
	_, warnings := parseCompanionStickers(obj)
	_, notificationWarnings := parseCompanionNotifications(obj)
	warnings = append(warnings, notificationWarnings...)
	seen := map[string]bool{}
	for _, warning := range pack.info.ClipWarnings {
		seen[warning] = true
	}
	addWarning := func(warning string) {
		if !seen[warning] {
			pack.info.ClipWarnings = append(pack.info.ClipWarnings, warning)
			seen[warning] = true
		}
	}
	for _, warning := range warnings {
		addWarning(warning)
	}
	if _, ok := obj["stickers"]; ok {
		stickers, _ := parseCompanionStickers(obj)
		for key, sticker := range stickers {
			data, ok := pack.assets[sticker.File]
			valid := ok
			if pack.fileMeta != nil {
				valid = valid && pack.fileMeta[sticker.File].stickerValid
			} else {
				valid = valid && checkCompanionStickerRaster(sticker.File, data) == nil
			}
			if !valid {
				delete(stickers, key)
				addWarning(fmt.Sprintf("stickers.%.64s: missing or invalid raster; dropped", key))
			}
		}
		obj["stickers"], _ = json.Marshal(stickers)
		changed = true
	}
	if notifications, _ := parseCompanionNotifications(obj); notifications != nil {
		obj["notifications"], _ = json.Marshal(notifications)
		changed = true
	}
	if changed {
		pack.effectiveManifest, _ = json.Marshal(obj)
	}
}
