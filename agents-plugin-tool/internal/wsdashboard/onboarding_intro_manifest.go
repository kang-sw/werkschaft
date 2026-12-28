// onboarding_intro_manifest.go validates the public Intro manifest
// (site/media.json, schemaVersion 1) and rewrites it for the dashboard.
package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

const (
	introSchemaVersion = 1
	// introReleaseBase is the fixed origin of every media.src; an upstream
	// absolute media URL is never used.
	introReleaseBase = "https://github.com/kang-sw/werkschaft/releases/download/"
	// introDropLogLimit bounds the log lines one manifest can cause.
	introDropLogLimit = 8
)

type introManifest struct {
	SchemaVersion int          `json:"schemaVersion"`
	FallbackURL   string       `json:"fallbackUrl,omitempty"`
	Videos        []introVideo `json:"videos"`
}

type introVideo struct {
	ID         string                  `json:"id"`
	Title      map[string]string       `json:"title"`
	Summary    map[string]string       `json:"summary"`
	DefaultDub string                  `json:"defaultDub"`
	Variants   map[string]introVariant `json:"variants"`
}

type introVariant struct {
	DurationSec float64        `json:"durationSec"`
	Poster      string         `json:"poster"`
	Media       introMedia     `json:"media"`
	Captions    []introCaption `json:"captions"`
}

type introMedia struct {
	ReleaseTag string `json:"releaseTag"`
	File       string `json:"file"`
	Type       string `json:"type"`
	Src        string `json:"src"`
}

type introCaption struct {
	Srclang string `json:"srclang"`
	Label   string `json:"label"`
	Src     string `json:"src"`
}

var introNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// introSafeName is the shared rule for release tags and file names: one path
// component of 1-128 ASCII characters without a double dot.
func introSafeName(s string) bool {
	return introNamePattern.MatchString(s) && !strings.Contains(s, "..")
}

// introObject reads a JSON object by its exact member names; decoding into a
// struct would also accept names that differ in case.
type introObject map[string]json.RawMessage

func parseIntroObject(raw json.RawMessage) (introObject, bool) {
	var o introObject
	err := json.Unmarshal(raw, &o)
	return o, err == nil && o != nil
}

func (o introObject) str(name string) string {
	var s string
	if json.Unmarshal(o[name], &s) != nil {
		return ""
	}
	return s
}

func (o introObject) number(name string) float64 {
	var n float64
	if json.Unmarshal(o[name], &n) != nil {
		return 0
	}
	return n
}

func (o introObject) array(name string) ([]json.RawMessage, bool) {
	var a []json.RawMessage
	err := json.Unmarshal(o[name], &a)
	return a, err == nil && a != nil
}

// localeMap requires an object of strings with a nonblank "en". Other blank
// entries are left out, so the reader falls back to "en" for them.
func (o introObject) localeMap(name string) (map[string]string, bool) {
	var m map[string]string
	if json.Unmarshal(o[name], &m) != nil || introBlank(m["en"]) {
		return nil, false
	}
	for locale, text := range m {
		if introBlank(text) {
			delete(m, locale)
		}
	}
	return m, true
}

func introBlank(s string) bool { return strings.TrimSpace(s) == "" }

// introDrops logs discarded entries, up to introDropLogLimit lines and a total.
type introDrops struct {
	log   io.Writer
	count int
}

func (d *introDrops) add(where, reason string) {
	d.count++
	if d.count <= introDropLogLimit {
		fmt.Fprintf(d.log, "dashboard: onboarding intro manifest: dropped %s: %s\n", where, reason)
	}
}

func (d *introDrops) finish() {
	if d.count > introDropLogLimit {
		fmt.Fprintf(d.log, "dashboard: onboarding intro manifest: dropped %d entries in total\n", d.count)
	}
}

// rewriteIntroManifest returns the manifest the dashboard reads: known fields
// only, posters and captions pointing at the asset route, and media.src
// computed from the release descriptor. An invalid root fails; an invalid
// caption, variant or video is dropped alone; no playable video fails.
func rewriteIntroManifest(raw []byte, log io.Writer) ([]byte, error) {
	if !json.Valid(raw) {
		return nil, errors.New("invalid manifest JSON")
	}
	root, ok := parseIntroObject(raw)
	if !ok {
		return nil, errors.New("invalid manifest root")
	}
	if root.number("schemaVersion") != introSchemaVersion {
		return nil, errors.New("unsupported manifest schema")
	}
	videos, ok := root.array("videos")
	if !ok {
		return nil, errors.New("invalid manifest videos")
	}
	drops := &introDrops{log: log}
	defer drops.finish()
	out := introManifest{SchemaVersion: introSchemaVersion, Videos: []introVideo{}}
	if _, present := root["fallbackUrl"]; present {
		if fallback := root.str("fallbackUrl"); introFallbackAllowed(fallback) {
			out.FallbackURL = fallback
		} else {
			drops.add("fallbackUrl", "not a plain HTTPS URL")
		}
	}
	for i, item := range videos {
		where := fmt.Sprintf("videos[%d]", i)
		video, reason := parseIntroVideo(item, where, drops)
		if reason != "" {
			drops.add(where, reason)
			continue
		}
		out.Videos = append(out.Videos, video)
	}
	if len(out.Videos) == 0 {
		return nil, errors.New("no playable video in manifest")
	}
	return json.Marshal(out)
}

func introFallbackAllowed(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

// The parsers below return a fixed reason when the entry is invalid.

func parseIntroVideo(raw json.RawMessage, where string, drops *introDrops) (introVideo, string) {
	o, ok := parseIntroObject(raw)
	if !ok {
		return introVideo{}, "not an object"
	}
	video := introVideo{ID: o.str("id"), DefaultDub: o.str("defaultDub"), Variants: map[string]introVariant{}}
	if introBlank(video.ID) {
		return introVideo{}, "missing id"
	}
	if video.Title, ok = o.localeMap("title"); !ok {
		return introVideo{}, "invalid title"
	}
	if video.Summary, ok = o.localeMap("summary"); !ok {
		return introVideo{}, "invalid summary"
	}
	variants, ok := parseIntroObject(o["variants"])
	if !ok {
		return introVideo{}, "invalid variants"
	}
	for dub, item := range variants {
		// The dub is upstream text: quoted and cut for the log.
		at := fmt.Sprintf("%s.variants[%.40q]", where, dub)
		if introBlank(dub) {
			drops.add(at, "missing dub")
			continue
		}
		variant, reason := parseIntroVariant(item, at, drops)
		if reason != "" {
			drops.add(at, reason)
			continue
		}
		video.Variants[dub] = variant
	}
	if _, ok := video.Variants[video.DefaultDub]; !ok {
		return introVideo{}, "defaultDub names no valid variant"
	}
	return video, ""
}

func parseIntroVariant(raw json.RawMessage, where string, drops *introDrops) (introVariant, string) {
	o, ok := parseIntroObject(raw)
	if !ok {
		return introVariant{}, "not an object"
	}
	variant := introVariant{DurationSec: o.number("durationSec"), Captions: []introCaption{}}
	if variant.DurationSec <= 0 {
		return introVariant{}, "invalid durationSec"
	}
	poster, ok := introPosterResource(o.str("poster"))
	if !ok {
		return introVariant{}, "invalid poster"
	}
	variant.Poster = introAssetURL(poster)
	if variant.Media, ok = parseIntroMedia(o["media"]); !ok {
		return introVariant{}, "invalid media"
	}
	captions, ok := o.array("captions")
	if !ok {
		return introVariant{}, "invalid captions"
	}
	for i, item := range captions {
		caption, ok := parseIntroCaption(item)
		if !ok {
			drops.add(fmt.Sprintf("%s.captions[%d]", where, i), "invalid caption")
			continue
		}
		variant.Captions = append(variant.Captions, caption)
	}
	return variant, ""
}

func parseIntroMedia(raw json.RawMessage) (introMedia, bool) {
	o, ok := parseIntroObject(raw)
	if !ok {
		return introMedia{}, false
	}
	media := introMedia{ReleaseTag: o.str("releaseTag"), File: o.str("file"), Type: o.str("type")}
	if !introSafeName(media.ReleaseTag) || !introSafeName(media.File) ||
		!strings.HasSuffix(media.File, ".mp4") || media.Type != "video/mp4" {
		return introMedia{}, false
	}
	media.Src = introReleaseBase + media.ReleaseTag + "/" + media.File
	return media, true
}

func parseIntroCaption(raw json.RawMessage) (introCaption, bool) {
	o, ok := parseIntroObject(raw)
	if !ok {
		return introCaption{}, false
	}
	src, ok := introCaptionResource(o.str("src"))
	caption := introCaption{Srclang: o.str("srclang"), Label: o.str("label"), Src: introAssetURL(src)}
	return caption, ok && !introBlank(caption.Srclang) && !introBlank(caption.Label)
}

func introAssetURL(res introResource) string {
	return introAssetRoute + "?path=" + url.QueryEscape(res.path)
}
