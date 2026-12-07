package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const companionPackLegacy2DSchema = "ws-companion/v1"

// errCompanionLegacy2DPack is returned when a pack.json declares the retired
// 2D schema (ws-companion/v1). Local scans silently skip such directories
// without deleting them (T1 degradation), while zip imports reject them.
var errCompanionLegacy2DPack = errors.New("legacy 2D companion packs (ws-companion/v1) are no longer supported; use a VRM pack (ws-companion-vrm/v1)")

var (
	companionPackID   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	companionRaster   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\.(webp|png)$`)
	companionMatchTag = regexp.MustCompile(`^[\x20-\x7e]{1,128}$`)
)

func validCompanionRaster(name string) bool {
	return companionRaster.MatchString(name) && !strings.Contains(name, "..")
}

// Read known fields by exact key, as the browser does. Keep extension
// fields in the original bytes instead of projecting a rewritten manifest.
type companionObject map[string]json.RawMessage

type companionManifest struct {
	ID        string
	Name      string
	Schema    string
	AutoMatch companionAutoMatch
	Persona   *CompanionPersona
	// StateMachine is the optional flat .js script filename of a VRM pack.
	StateMachine string
	Stickers     map[string]companionSticker
	Warnings     []string
}

// CompanionPersona is a pack's optional character voice. The agent director
// quotes it as data in its prompt; it never reaches a lead or worker prompt.
type CompanionPersona struct {
	Name         string `json:"name,omitempty"`
	Voice        string `json:"voice,omitempty"`
	QuipLanguage string `json:"quipLanguage,omitempty"`
	// VoiceByLang is an optional per-language voice overlay, keyed by
	// language tag, appended to Voice for the resolved reply language.
	VoiceByLang map[string]string `json:"voice_by_lang,omitempty"`
}

const (
	companionPersonaNameMax        = 40
	companionPersonaVoiceMax       = 2000
	companionVoiceByLangMaxEntries = 32
)

var companionLanguageTag = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8}){0,4}$`)

// companionPersonaField returns the validated persona, or nil when the field
// is absent, malformed, oversize, or carries control characters (the voice
// may hold line breaks and tabs). Lengths count Unicode code points.
func companionPersonaField(obj companionObject) *CompanionPersona {
	raw, ok := obj["persona"]
	if !ok {
		return nil
	}
	fields, err := parseCompanionObject(raw)
	if err != nil {
		return nil
	}
	var p CompanionPersona
	if fields.fields(map[string]any{"name": &p.Name, "voice": &p.Voice, "quipLanguage": &p.QuipLanguage}) != nil {
		return nil
	}
	p.Name, p.Voice, p.QuipLanguage = strings.TrimSpace(p.Name), strings.TrimSpace(p.Voice), strings.TrimSpace(p.QuipLanguage)
	if p.Name == "" && p.Voice == "" {
		return nil
	}
	if utf8.RuneCountInString(p.Name) > companionPersonaNameMax || utf8.RuneCountInString(p.Voice) > companionPersonaVoiceMax {
		return nil
	}
	if p.QuipLanguage != "" && !companionLanguageTag.MatchString(p.QuipLanguage) {
		return nil
	}
	for _, r := range p.Name {
		if unicode.IsControl(r) {
			return nil
		}
	}
	if !companionVoiceText(p.Voice) {
		return nil
	}
	p.VoiceByLang = companionVoiceByLangField(fields)
	return &p
}

// companionVoiceText reports whether a voice holds no control characters
// other than line breaks and tabs.
func companionVoiceText(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

// companionVoiceByLangField returns the persona's validated voice_by_lang
// overlays, or nil. It never fails the persona: a non-object value drops the
// field, and an entry with a bad language tag, an empty, oversize or
// non-string value, or control characters drops that entry alone. At most
// companionVoiceByLangMaxEntries entries are kept, in sorted tag order.
func companionVoiceByLangField(fields companionObject) map[string]string {
	raw, ok := fields["voice_by_lang"]
	if !ok {
		return nil
	}
	entries, err := parseCompanionObject(raw)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, tag := range sortedCompanionKeys(entries) {
		if len(out) >= companionVoiceByLangMaxEntries {
			break
		}
		if !companionLanguageTag.MatchString(tag) {
			continue
		}
		var voice string
		if json.Unmarshal(entries[tag], &voice) != nil {
			continue
		}
		voice = strings.TrimSpace(voice)
		if voice == "" || utf8.RuneCountInString(voice) > companionPersonaVoiceMax || !companionVoiceText(voice) {
			continue
		}
		out[tag] = voice
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type companionAutoMatch struct {
	Harnesses []string `json:"harnesses"`
	Models    []string `json:"models"`
}

func parseCompanionObject(raw []byte) (companionObject, error) {
	var obj companionObject
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("expected a JSON object")
	}
	return obj, nil
}

func (obj companionObject) field(key string, target any) error {
	raw, ok := obj[key]
	if !ok {
		return nil
	}
	if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, target) != nil {
		return fmt.Errorf("invalid %s", key)
	}
	return nil
}

func (obj companionObject) fields(targets map[string]any) error {
	for _, key := range sortedCompanionKeys(targets) {
		if err := obj.field(key, targets[key]); err != nil {
			return err
		}
	}
	return nil
}

func sortedCompanionKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func validateCompanionManifest(raw []byte, id string) (companionManifest, []string, error) {
	var m companionManifest
	if !utf8.Valid(raw) {
		return m, nil, fmt.Errorf("manifest must be UTF-8")
	}
	obj, err := parseCompanionObject(raw)
	if err != nil {
		return m, nil, err
	}
	var schema string
	if err := obj.field("schema", &schema); err != nil {
		return m, nil, err
	}
	if schema == companionPackLegacy2DSchema {
		return m, nil, errCompanionLegacy2DPack
	}
	return validateCompanionVRMManifest(obj, id)
}

func parseCompanionAutoMatch(auto companionObject, dst *companionAutoMatch) error {
	if err := auto.fields(map[string]any{"harnesses": &dst.Harnesses, "models": &dst.Models}); err != nil {
		return err
	}
	for _, tags := range [][]string{dst.Harnesses, dst.Models} {
		if len(tags) > 32 {
			return fmt.Errorf("autoMatch supports at most 32 tags per field")
		}
		for _, tag := range tags {
			if !companionMatchTag.MatchString(tag) || strings.TrimSpace(tag) == "" {
				return fmt.Errorf("autoMatch tags must contain 1 to 128 printable ASCII characters")
			}
		}
	}
	return nil
}
