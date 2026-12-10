package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	companionClipsV2DirName = "clips-v2"
	companionClipV2Ext      = ".clip2.json"
	companionClipV2Field    = "clips_v2"
)

func companionClipV2File(key string) string {
	return companionClipsV2DirName + "/" + key + companionClipV2Ext
}

type companionClipV2Catalog struct {
	actions   []companionClipEntry
	sentinels map[string]companionClipEntry
	declared  map[string]bool
	// The namespace index includes unreferenced files, which may still
	// make the pack authored or reserve a key against a legacy write.
	files map[string]bool
	// Digests also cover bounded files read but rejected during validation.
	digests map[string][sha256.Size]byte
	deps    map[string][]string
}

func (cat companionClipV2Catalog) owns(key string) bool {
	return cat.declared[key] || cat.files[key+companionClipV2Ext]
}

func parseCompanionClipV2Entry(raw json.RawMessage, sentinel string) (companionClipEntry, error) {
	return parseCompanionClipV2EntryWarn(raw, sentinel, &companionClipWarnings{})
}

func parseCompanionClipV2EntryWarn(raw json.RawMessage, sentinel string, warn *companionClipWarnings) (companionClipEntry, error) {
	var entry companionClipEntry
	obj, err := parseCompanionObject(raw)
	if err != nil {
		return entry, err
	}
	for _, key := range []string{"kind", "file"} {
		if _, has := obj[key]; has {
			return entry, fmt.Errorf("%s is derived from the v2 clip key", key)
		}
	}
	var loop bool
	var duration float64
	entry.Key = sentinel
	err = obj.fields(map[string]any{
		"key": &entry.Key, "description": &entry.Description, "expression": &entry.Expression,
		"prop": &entry.Prop, "expose": &entry.Expose, "loop": &loop, "duration_s": &duration,
	})
	if err != nil {
		return entry, err
	}
	if !validCompanionClipKey(entry.Key) || (sentinel != "" && sentinel != entry.Key) {
		return entry, errors.New("invalid key")
	}
	for _, id := range []string{"expression", "prop"} {
		if _, has := obj[id]; has && ((id == "expression" && !companionVrmKeyID.MatchString(entry.Expression)) ||
			(id == "prop" && !companionVrmKeyID.MatchString(entry.Prop))) {
			return entry, fmt.Errorf("invalid %s ID", id)
		}
	}
	if _, has := obj["loop"]; has {
		entry.Loop = &loop
	}
	if _, has := obj["duration_s"]; has {
		if duration < companionClipDurationMin || duration > float64(clipV2MaxTime) {
			return entry, fmt.Errorf("duration_s must be between %g and %g", companionClipDurationMin, float64(clipV2MaxTime))
		}
		entry.Duration = &duration
	}
	if sentinel == "" {
		entry.Tags = companionClipV2Tags(obj["tags"], entry.Key, warn)
	}
	entry.Kind = companionClipV2Schema
	entry.File = companionClipV2File(entry.Key)
	entry.exposable = companionDescriptionText(entry.Description) == nil
	return entry, nil
}

func parseCompanionClipV2Catalog(manifest companionObject, warn *companionClipWarnings) companionClipV2Catalog {
	var cat companionClipV2Catalog
	raw, ok := manifest[companionClipV2Field]
	if !ok {
		return cat
	}
	obj, err := parseCompanionObject(raw)
	if err != nil {
		warn.add("clips_v2 must be an object; ignored")
		return cat
	}
	cat.declared = map[string]bool{}
	cat.sentinels = map[string]companionClipEntry{}
	if raw, ok := obj["sentinels"]; ok {
		sentinels, err := parseCompanionObject(raw)
		if err != nil {
			warn.add("clips_v2.sentinels must be an object; ignored")
		}
		for _, key := range sortedCompanionKeys(sentinels) {
			if !companionSentinelKey(key) {
				warn.add("clips_v2.sentinels.%s: not a sentinel key; dropped", key)
				continue
			}
			cat.declared[key] = true
			entry, err := parseCompanionClipV2Entry(sentinels[key], key)
			if err != nil {
				warn.add("clips_v2.sentinels.%s: %s; dropped", key, err)
				continue
			}
			cat.sentinels[key] = entry
		}
	}
	if raw, ok := obj["actions"]; ok {
		var actions []json.RawMessage
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &actions) != nil {
			warn.add("clips_v2.actions must be an array; ignored")
		}
		for i, item := range actions {
			fields, _ := parseCompanionObject(item)
			var key string
			_ = fields.field("key", &key)
			alreadyDeclared := cat.declared[key]
			if validCompanionClipKey(key) {
				cat.declared[key] = true
			}
			if i >= companionActionsMax {
				continue
			}
			entry, err := parseCompanionClipV2EntryWarn(item, "", warn)
			switch {
			case err != nil:
				warn.add("clips_v2.actions[%d]: %s; dropped", i, err)
			case companionReservedSentinelKey(entry.Key):
				warn.add("clips_v2.actions.%s: sentinel keys belong in sentinels; dropped", entry.Key)
			case alreadyDeclared:
				warn.add("clips_v2.actions.%s: duplicate key; dropped", entry.Key)
			default:
				if entry.Expose && !entry.exposable {
					warn.add("clips_v2.actions.%s: description has unsupported characters; not shown to the agent", entry.Key)
				}
				cat.actions = append(cat.actions, entry)
			}
		}
		if len(actions) > companionActionsMax {
			warn.add("clips_v2.actions: entries past %d dropped", companionActionsMax)
		}
	}
	return cat
}

func companionClipV2Loop(data []byte) bool {
	var fields struct{ Loop json.RawMessage }
	_ = json.Unmarshal(data, &fields)
	loop := strings.TrimSpace(string(fields.Loop))
	return loop == "true" || strings.HasPrefix(loop, "[")
}

var companionClipTagID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,23}$`)

// Tags are cosmetic metadata: malformed tags never disable an action.
// Sentinel tags are intentionally ignored.
func companionClipV2Tags(raw json.RawMessage, key string, warn *companionClipWarnings) []string {
	if raw == nil {
		return nil
	}
	var items []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &items) != nil {
		warn.add("clips_v2.actions.%s: tags must be an array; dropped", key)
		return nil
	}
	var tags []string
	seen := map[string]bool{}
	for i, item := range items {
		var tag string
		if json.Unmarshal(item, &tag) != nil || !companionClipTagID.MatchString(tag) {
			warn.add("clips_v2.actions.%s: tag %q invalid; dropped", key, string(item))
		} else if seen[tag] {
			warn.add("clips_v2.actions.%s: duplicate tag %q; dropped", key, tag)
		} else if i >= 8 {
			warn.add("clips_v2.actions.%s: tag %q past 8; dropped", key, tag)
		} else {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	return tags
}
