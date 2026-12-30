package wsdashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Cue presets already fire automatically on mail and agent events.
var companionPopCuePresets = []string{"mail_sent", "mail_new", "agent_spawn", "agent_done"}
var companionPopAccentPresets = []string{"sparkle", "hearts", "sweat", "zzz", "steam", "confetti", "exclaim", "question", "music_notes", "anger_vein"}
var companionPopAnchors = []string{"head", "side", "laptop"}
var companionDirectorGazes = []string{"cursor", "caret", "scan", "up", "down", "composer-top", "whiteboard-ask", "hud-roster"}

const companionDirectorCatalogRunes = 6000

type companionDirectorSection struct {
	Name           string
	StartMs, EndMs int
}

type companionDirectorClip struct {
	Key, Mask   string
	DurationMs  int
	Loop        bool
	Sections    []companionDirectorSection
	Tags        []string
	Description string
}

type companionDirectorCatalog struct {
	PackID, Rev string
	Clips       []companionDirectorClip
	Legacy      *CompanionActionCatalog
	Stickers    []string
	Text        string
}

// One immutable active revision bounds retained catalog memory per daemon.
type companionDirectorCatalogCache struct {
	mu  sync.Mutex
	cur *companionDirectorCatalog
}

func (c *companionDirectorCatalog) clip(key string) (companionDirectorClip, bool) {
	if c != nil {
		for _, clip := range c.Clips {
			if clip.Key == key {
				return clip, true
			}
		}
	}
	return companionDirectorClip{}, false
}

func (c *companionDirectorCatalog) popAllowed(id string) bool {
	return slices.Contains(companionPopCuePresets, id) || slices.Contains(companionPopAccentPresets, id) ||
		(c != nil && slices.Contains(c.Stickers, id))
}

func (d *Daemon) companionDirectorCatalogFor(packRef string) *companionDirectorCatalog {
	snap := d.companionPacks.snapshot(d.companionOptions())
	resolvedID := snap.resolvePackID(strings.TrimSpace(packRef), "", "")
	pack := snap.byID[resolvedID]
	id, rev := "", ""
	if pack != nil {
		id, rev = pack.info.ID, pack.info.Rev
	}
	cache := &d.director.catalog
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.cur != nil && cache.cur.PackID == id && cache.cur.Rev == rev {
		return cache.cur
	}
	cache.cur = buildCompanionDirectorCatalog(pack)
	return cache.cur
}

func buildCompanionDirectorCatalog(pack *companionPack) *companionDirectorCatalog {
	c := &companionDirectorCatalog{Legacy: &CompanionActionCatalog{}}
	if pack != nil {
		c.PackID, c.Rev = pack.info.ID, pack.info.Rev
		// This is the normalized browser projection, already resident in memory.
		var manifest struct{ Stickers map[string]json.RawMessage }
		_ = json.Unmarshal(pack.effectiveManifest, &manifest)
		c.Stickers = sortedCompanionKeys(manifest.Stickers)
		if pack.catalog != nil && pack.info.Source == "local" && (pack.info.Origin == nil || pack.info.Origin.Kind == "local") {
			visible := func(e companionClipEntry) bool {
				return e.Expose && e.exposable && e.loaded && !companionClickOnlyGestures[e.Key] &&
					!companionSentinelKey(e.Key) && !strings.HasPrefix(e.Key, "std:")
			}
			for _, e := range pack.catalog.v2.actions {
				if !visible(e) {
					continue
				}
				clip, ok := pack.directorClips[e.Key]
				if !ok {
					clip = companionDirectorClipFromEntry(e, pack.clips[companionClipV2File(e.Key)])
				}
				c.Clips = append(c.Clips, clip)
			}
			for _, e := range pack.catalog.actions {
				if !visible(e) || pack.catalog.v2.owns(e.Key) {
					continue
				}
				c.Legacy.Actions = append(c.Legacy.Actions, CompanionAction{
					Key: e.Key, Description: e.Description, Expression: e.Expression, Prop: e.Prop, Loop: e.effectiveLoop(),
				})
			}
		}
	}
	c.Text = renderCompanionDirectorCatalog(c)
	return c
}

func companionDirectorMilliseconds(seconds float64) int { return int(math.Round(seconds * 1000)) }

func companionDirectorClipFromEntry(e companionClipEntry, data []byte) companionDirectorClip {
	c := companionDirectorClip{Key: e.Key, Mask: "touched", Loop: e.effectiveLoop(), Tags: slices.Clone(e.Tags), Description: e.Description}
	if e.Duration != nil {
		c.DurationMs = companionDirectorMilliseconds(*e.Duration)
	}
	var doc struct {
		Mask  json.RawMessage
		Dur   *float64
		Loop  json.RawMessage
		Steps [][]json.RawMessage
	}
	if json.Unmarshal(data, &doc) != nil {
		return c
	}
	if len(doc.Mask) > 0 {
		var mask string
		if json.Unmarshal(doc.Mask, &mask) == nil && mask != "" {
			c.Mask = mask
		} else if doc.Mask[0] == '[' {
			c.Mask = "custom"
		}
	}
	end := 0
	if doc.Dur != nil {
		c.DurationMs = companionDirectorMilliseconds(*doc.Dur)
	}
	var loop []float64
	if json.Unmarshal(doc.Loop, &loop) == nil && len(loop) == 2 {
		end = companionDirectorMilliseconds(loop[1])
	}
	type mark struct {
		name string
		tick int
	}
	var marks []mark
	cursor := 0
	for _, step := range doc.Steps {
		if len(step) == 0 {
			continue
		}
		var op string
		if json.Unmarshal(step[0], &op) != nil {
			continue
		}
		if op == "at" && len(step) > 1 {
			var at float64
			if json.Unmarshal(step[1], &at) == nil {
				cursor = companionDirectorMilliseconds(at)
			}
			continue
		}
		if op == "mark" && len(step) > 1 {
			var name string
			if json.Unmarshal(step[1], &name) == nil {
				marks = append(marks, mark{name, cursor})
			}
		}
		var options struct{ Dur float64 }
		_ = json.Unmarshal(step[len(step)-1], &options)
		end = max(end, cursor+companionDirectorMilliseconds(options.Dur))
	}
	// Match the compiler's root duration and the mixer's next strictly later
	// mark rule. Even names excluded from the vocabulary bound section spans.
	if doc.Dur != nil {
		end = companionDirectorMilliseconds(*doc.Dur)
	}
	seen := map[string]bool{}
	for _, m := range marks {
		if seen[m.name] || !companionTimingID.MatchString(m.name) || len(m.name) > 64 {
			continue
		}
		seen[m.name] = true
		next := end
		for _, other := range marks {
			if other.tick > m.tick && other.tick < next {
				next = other.tick
			}
		}
		c.Sections = append(c.Sections, companionDirectorSection{m.name, m.tick, next})
	}
	return c
}

func companionDirectorClipLine(c companionDirectorClip, descriptions bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s [%s", companionQuote(c.Key), companionQuote(c.Mask))
	if c.DurationMs > 0 {
		b.WriteString(" " + strconv.FormatFloat(float64(c.DurationMs)/1000, 'f', -1, 64) + "s")
	}
	if c.Loop {
		b.WriteString(" loop")
	}
	b.WriteString("]")
	if len(c.Sections) > 0 {
		names := make([]string, len(c.Sections))
		for i, s := range c.Sections {
			names[i] = companionQuote(s.Name)
		}
		b.WriteString(" §" + strings.Join(names, ","))
	}
	if len(c.Tags) > 0 {
		b.WriteString(" #" + companionQuote(strings.Join(c.Tags, ",")))
	}
	if desc := companionCut(companionQuote(c.Description), 60); descriptions && desc != "" {
		b.WriteString(" — " + desc)
	}
	return b.String() + "\n"
}

// Truncation runs only when building the cached pack revision.
func renderCompanionDirectorCatalog(c *companionDirectorCatalog) string {
	var pops strings.Builder
	if len(c.Stickers) > 0 {
		pops.WriteString("Pack pops: " + companionQuote(strings.Join(c.Stickers, ", ")) + "\n")
	}
	pops.WriteString("Cue pops: " + strings.Join(companionPopCuePresets, ", ") + ". These already fire automatically on mail and agent events; do not repeat them for those events.\n")
	pops.WriteString("Accent pops: " + strings.Join(companionPopAccentPresets, ", ") + "\n")
	pops.WriteString("Pop anchors: " + strings.Join(companionPopAnchors, ", ") + "\n")
	clips, legacy := make([]string, len(c.Clips)), []string{}
	render := func(descriptions bool) {
		for i, clip := range c.Clips {
			clips[i] = companionDirectorClipLine(clip, descriptions)
		}
		legacy = nil
		if c.Legacy != nil {
			for _, e := range c.Legacy.Actions {
				line := "- " + companionQuote(e.Key)
				if desc := companionCut(companionQuote(e.Description), 80); descriptions && desc != "" {
					line += ": " + desc
				}
				legacy = append(legacy, line+"\n")
			}
		}
	}
	block := func(lines []string, keep int) string {
		text := strings.Join(lines[:keep], "")
		if keep < len(lines) {
			text += fmt.Sprintf("(+%d more)\n", len(lines)-keep)
		}
		return text
	}
	render(true)
	nc, nl := len(clips), len(legacy)
	text := func() string {
		out := "Clips:\n" + block(clips, nc)
		if len(legacy) > 0 {
			out += "Legacy gestures:\n" + block(legacy, nl)
		}
		return out + pops.String()
	}
	if utf8.RuneCountInString(text()) > companionDirectorCatalogRunes {
		render(false)
	}
	for nc > 0 && utf8.RuneCountInString(text()) > companionDirectorCatalogRunes {
		nc--
	}
	for nl > 0 && utf8.RuneCountInString(text()) > companionDirectorCatalogRunes {
		nl--
	}
	return text()
}
