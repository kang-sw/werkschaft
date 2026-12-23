package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

// settingsKeyLiteral matches a client string key written as a literal in a
// script.
var settingsKeyLiteral = regexp.MustCompile(`["'](js\.[a-z0-9_]+(?:\.[a-z0-9_-]+)+)["']`)

// settingsSharedI18nKeys are the client strings outside the js.settings.*
// namespace that the Settings page's own scripts name. The page loads only its
// js.settings.* subset (the frame table is not loaded there), so a key it shows
// from another namespace (the companion agents card reuses a lead modal
// notice) would render as the raw key unless the page's table carries it. The
// set is read from the scripts themselves, so a card that shows another
// namespace's string needs no second list; a literal that is no table key
// (an id, a dotted data value) adds nothing.
func settingsSharedI18nKeys(scripts ...string) []string {
	seen := map[string]bool{}
	var keys []string
	for _, script := range scripts {
		for _, m := range settingsKeyLiteral.FindAllStringSubmatch(script, -1) {
			key := m[1]
			if !strings.HasPrefix(key, "js.settings.") && !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// tierRoutingComboboxCSS supplies the combobox styles needed when the lazy
// tier-routing editor mounts outside /settings (for example in the Home
// tutorial hub's Chapter 4).
const tierRoutingComboboxCSS = `
.tr-card .scb{position:relative;display:flex;align-items:center;width:100%;min-width:0}
.tr-card .scb .scb-inp{padding-right:24px}
.tr-card .scb-btn{position:absolute;top:2px;right:2px;bottom:2px;width:22px;padding:0;border:0;border-radius:5px;background:transparent;color:var(--wb-muted-fg);display:inline-flex;align-items:center;justify-content:center;cursor:pointer;transition:background .1s,color .1s}
.tr-card .scb-btn:hover:not(:disabled){background:var(--wb-wash);color:var(--wb-fg)}
.tr-card .scb-btn[aria-expanded="true"]:not(:disabled){background:color-mix(in srgb,var(--wb-primary) 13%,transparent);color:var(--wb-primary)}
.tr-card .scb-btn:disabled{opacity:.45;cursor:not-allowed}
.tr-card .scb-chev{font-size:10px;line-height:1;transition:transform .1s}
.tr-card .scb-btn[aria-expanded="true"] .scb-chev{transform:rotate(180deg)}
.scb-pop{position:fixed;z-index:4000;margin:0;padding:4px;list-style:none;box-sizing:border-box;overflow-y:auto;border-radius:8px;border:1px solid var(--wb-line);background:var(--wb-card);color:var(--wb-fg);box-shadow:var(--wb-shadow-hi);font-family:var(--wb-mono);font-size:12px}
.scb-pop[hidden]{display:none}
.scb-opt{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:5px 8px;border-radius:5px;cursor:pointer;min-width:0}
.scb-opt:hover,.scb-opt.is-active{background:var(--wb-muted)}
.scb-opt.is-active{box-shadow:inset 2px 0 0 var(--wb-primary)}
.scb-opt[aria-selected="true"] .scb-opt-id{color:var(--wb-primary);font-weight:700}
.scb-opt.is-unavail .scb-opt-id{color:var(--wb-muted-fg)}
.scb-opt-id{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.scb-opt-tag{flex:none;font-family:var(--wb-sans);font-size:10px;font-weight:700;line-height:15px;padding:0 5px;border-radius:999px;background:color-mix(in srgb,var(--wb-primary) 13%,var(--wb-card));color:var(--wb-primary);white-space:nowrap}
.scb-opt-tag.muted{background:var(--wb-wash);color:var(--wb-muted-fg)}
`

var tierRoutingI18nPrefixes = []string{
	"js.settings.tier_routing.",
	"js.settings.key.agent.tier_routing.",
	"js.settings.error.",
	"js.settings.scope.",
}

// tierRoutingI18nExactKeys extracts every client i18n key literal referenced
// by the tier-routing scripts plus the shared save/reset action labels.
func tierRoutingI18nExactKeys(script string) map[string]bool {
	keys := map[string]bool{
		"js.settings.save":  true,
		"js.settings.reset": true,
	}
	for _, m := range settingsKeyLiteral.FindAllStringSubmatch(script, -1) {
		keys[m[1]] = true
	}
	return keys
}

// tierRoutingI18nMergeScript returns an immutable JS asset that merges the
// tier-routing string subset into window.wsI18n.t without clobbering existing
// page strings.
func tierRoutingI18nMergeScript(lang string, exact map[string]bool) string {
	table := map[string]string{}
	for k, v := range wsi18n.ClientTable(lang) {
		if exact[k] {
			table[k] = v
			continue
		}
		for _, prefix := range tierRoutingI18nPrefixes {
			if strings.HasPrefix(k, prefix) {
				table[k] = v
				break
			}
		}
	}
	raw, _ := json.Marshal(table)
	return "(function(){var w=window.wsI18n=window.wsI18n||{lang:" + strconv.Quote(lang) + ",t:{}};w.t=Object.assign(w.t||{}," + string(raw) + ");})();"
}

// buildFrameFiles keeps the frame's immutable resources beside the existing
// main script. These URLs deliberately retain the session page's access gate;
// unlike sandboxed topic documents, the session frame has the host's cookie.
// Shell, index and non-frame renderers continue to use the original fields.
func (a *dashboardAssets) buildFrameFiles() {
	// The frame build is one-shot: it captures inspection spans over the
	// retained frame body and then drops every build-only parts slice, so a
	// later call would have nothing to rebuild from. A repeat call keeps the
	// already-built files, source-map bytes, and spans unchanged.
	if a.frameSpans != nil {
		return
	}
	a.files = map[string]dashboardFile{}
	add := func(body, ext string) string {
		hash := sha256.Sum256([]byte(body))
		name := "dashboard-" + hex.EncodeToString(hash[:12]) + "." + ext
		ctype := "text/javascript; charset=utf-8"
		if ext == "css" {
			ctype = "text/css; charset=utf-8"
		}
		a.files[name] = dashboardFile{body: body, ctype: ctype}
		return name
	}
	d := &a.data
	d.ScriptFile = add(string(d.Script), "js")
	d.RecoveryDumpFile = add(a.recoveryDumpScript, "js")
	d.FrameWhiteboardFile = add(string(d.WhiteboardCSS), "css")
	d.FrameCSSFile = add(string(d.CSS)+"\n"+string(d.TrackerCSS), "css")
	d.FrameXtermFile = add(string(d.XtermCSS), "css")
	// Preserve the former classic scripts' source order and existing wrappers.
	// The explicit separator also protects a trailing line comment/ASI site.
	wbBlock := frameWhiteboardBlock(a)
	groups := frameScriptGroups(a, wbBlock)
	frameParts := make([]scriptPart, 0, 64)
	for i, grp := range groups {
		if i > 0 {
			frameParts = append(frameParts, scriptPart{content: "\n;\n"})
		}
		frameParts = append(frameParts, grp...)
	}
	frameBytes, frameRanges, _, _ := assembleScriptParts(frameParts)
	// Capture compact inspection spans over the retained frame body before
	// the parts slices are dropped at the end of this build. frameRanges
	// above (UTF-16 source-map aliases) are untouched.
	a.frameSpans = captureFrameSpans(frameParts)
	d.FrameScriptFile = add(string(frameBytes), "js")
	d.FrameTermFile = add(string(d.TerminalScript), "js")
	d.FrameWebFile = add(string(d.WebScript), "js")
	d.FrameSelectFile = add(string(d.SelectAllScript), "js")
	d.FrameCaptureFile = add(string(d.CaptureScript), "js")
	var sm scriptSourceMapData
	if len(d.ScriptSourceMap) > 0 {
		_ = json.Unmarshal([]byte(d.ScriptSourceMap), &sm)
	}
	sm.ScriptFile = d.ScriptFile
	sm.FrameScriptFile = d.FrameScriptFile
	sm.TermFile = d.FrameTermFile
	sm.WebFile = d.FrameWebFile
	sm.SelectFile = d.FrameSelectFile
	sm.FrameFiles = frameRanges
	sm.ResourceFiles = map[string][]scriptFileRange{}
	for name, parts := range map[string][]scriptPart{
		d.FrameTermFile:   {{file: "terminal.js", content: string(d.TerminalScript)}},
		d.FrameWebFile:    a.webParts,
		d.FrameSelectFile: {{file: "select-all.js", content: string(d.SelectAllScript)}},
	} {
		_, ranges, _, _ := assembleScriptParts(parts)
		sm.ResourceFiles[name] = ranges
	}
	identityJSON, _ := json.Marshal(sm)
	sm.MapID = scriptHash(identityJSON)[:24]
	if smJSON, err := json.Marshal(sm); err == nil {
		d.ScriptSourceMap = template.JS(smJSON)
		d.FrameSourceMapFile = add("window.wsSourceMap="+string(smJSON)+";window.__wsJankMap=window.wsSourceMap;", "js")
	}
	d.SettingsCSSFile = add(string(d.SettingsCSS), "css")
	d.SettingsScriptFile = add(string(d.ShellScript)+"\n;\nwindow.WsSettingsCatalog = "+string(d.SettingsCatalog)+";\n"+string(d.SettingsScript), "js")
	d.TierRoutingCSSFile = add(a.tierRoutingCSS+"\n"+tierRoutingComboboxCSS, "css")
	d.TierRoutingScriptFile = add(a.tierRoutingScript, "js")
	d.FrameI18nFiles = map[string]string{}
	d.SettingsI18nFiles = map[string]string{}
	d.TierRoutingI18nFiles = map[string]string{}
	shared := settingsSharedI18nKeys(string(d.ShellScript), string(d.SettingsScript))
	// The Computer Use panel loads as a separate ES module, and workflow.mode
	// title/summary/badge keys arrive dynamically in /api/config/snapshot's
	// modes[] metadata, so neither namespace appears as literals in
	// SettingsScript's shared-key scan.
	for key := range wsi18n.ClientTable(wsi18n.Default) {
		if strings.HasPrefix(key, "js.computer_use.") || strings.HasPrefix(key, "js.workflow.mode.") {
			shared = append(shared, key)
		}
	}
	sort.Strings(shared)
	trExact := tierRoutingI18nExactKeys(a.tierRoutingScript)
	for _, lang := range wsi18n.Languages() {
		d.FrameI18nFiles[lang.Code] = add(string(wsi18n.ScriptExceptKeeping(lang.Code, []string{"js.settings."}, companionShellSettingsKeepPrefixes)), "js")
		d.SettingsI18nFiles[lang.Code] = add(string(wsi18n.SubsetScriptKeys(lang.Code, "js.settings.", shared...)), "js")
		d.TierRoutingI18nFiles[lang.Code] = add(tierRoutingI18nMergeScript(lang.Code, trExact), "js")
	}
	// Every build-only parts slice has been consumed (frame assembly above
	// and the FrameWebFile source-map ranges). Drop them all so only the
	// retained served bodies, source-map metadata, and compact frame spans
	// stay resident.
	a.wbFormParts = nil
	a.wbViewerParts = nil
	a.trackerParts = nil
	a.mentionParts = nil
	a.usageParts = nil
	a.overviewParts = nil
	a.cardsParts = nil
	a.filesParts = nil
	a.webParts = nil
}

func frameWhiteboardBlock(a *dashboardAssets) []scriptPart {
	d := &a.data
	mermaid, _ := json.Marshal(d.MermaidFile)
	katex, _ := json.Marshal(d.KaTeXFile)
	parts := make([]scriptPart, 0, 7+len(a.wbFormParts))
	parts = append(parts, scriptPart{content: "window.wbForm = function () {\n"})
	for _, part := range a.wbFormParts {
		part.wb = true
		parts = append(parts, part)
	}
	parts = append(parts,
		scriptPart{content: "};\nwindow.wbMermaid = function () {\n"},
		scriptPart{file: "mermaid-init.js", content: string(d.MermaidInit)},
		scriptPart{content: "};\nwindow.wbMermaidFile = " + string(mermaid) + ";\nwindow.wbMath = function () {\n"},
		scriptPart{file: "math-init.js", content: string(d.MathInit)},
		scriptPart{content: "};\nwindow.wbKatexFile = " + string(katex) + ";"},
	)
	return parts
}

func frameScriptGroups(a *dashboardAssets, wbBlock []scriptPart) [][]scriptPart {
	d := &a.data
	viewerParts := make([]scriptPart, len(a.wbViewerParts))
	for i, part := range a.wbViewerParts {
		part.wb = true
		viewerParts[i] = part
	}
	return [][]scriptPart{
		{{file: "confirm.js", content: string(d.ConfirmScript)}},
		{{file: "answers.js", content: string(d.AnswersScript)}},
		wbBlock,
		viewerParts,
		{{file: "toast.js", content: string(d.ToastScript)}},
		{{file: "hold-confirm.js", content: string(d.HoldConfirmScript)}},
		a.trackerParts,
		a.mentionParts,
		{{file: "rail.js", content: string(d.RailScript)}},
		{{file: "memo.js", content: string(d.MemoScript)}},
		a.usageParts,
		{{file: "shell.js", content: string(d.ShellScript)}},
		a.cardsParts,
		a.overviewParts,
		{{file: "preview.js", content: string(d.PreviewScript)}},
		{{file: "panelcard.js", content: string(d.PanelScript)}},
		a.filesParts,
	}
}
