package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

//go:embed assets/companion-rig-studio.tmpl
var companionRigStudioTmplFS embed.FS

const companionRigStudioRoute = "/companion/studio"

// companionRigStudioScriptFiles lists the scripts inlined (with per-response
// nonce) into the standalone /companion/studio page. Studio-only files live
// exclusively here and are never added to companionScriptFiles or dashboard.tmpl.
var companionRigStudioScriptFiles = []string{
	"dashboard-desktop-caps.js",
	"dashboard-voice-native-duck.js",
	"dashboard-voice-native.js",
	"hold-confirm.js",
	// The built-in scenario table: the Event Simulator's built-in engine and
	// the catalog the state-machine sandbox validates intents against.
	"dashboard-companion-builtins.js",
	"dashboard-companion-packs.js",
	"dashboard-companion-scenarios.js",
	"dashboard-companion-vrm-fx.js",
	"dashboard-companion-vrm-studio-framing.js",
	"dashboard-companion-vrm-studio.js",
	"dashboard-companion-vrm-props-paint.js",
	"dashboard-companion-vrm-props-stickers.js",
	"dashboard-companion-vrm-props-models.js",
	"dashboard-companion-vrm-props-math.js",
	"dashboard-companion-vrm-props.js",
	"dashboard-companion-vrm-badge.js",
	"dashboard-companion-vrm-variants.js",
	"dashboard-companion-vrm-pose-beats.js",
	"dashboard-companion-vrm-pose.js",
	"dashboard-companion-vrm-ik.js",
	"dashboard-companion-vrm-clip.js",
	"dashboard-companion-clip-v2.js",
	"dashboard-companion-vrm-clip-solvers.js",
	"dashboard-companion-vrm-clip-rig-replay.js",
	"dashboard-companion-vrm-clip-rig.js",
	"dashboard-companion-vrm-spawn-atlas.js",
	"dashboard-companion-vrm-spawn.js",
	"dashboard-companion-vrm-phone-tap.js",
	"dashboard-companion-rig-studio-pip.js",
	"dashboard-companion-vrm-motion.js",
	"dashboard-companion-vrm-actuators.js",
	"dashboard-companion-vrm-expr.js",
	"dashboard-companion-rig-studio-preview.js",
	"dashboard-companion-rig-studio-stage-gizmos-input.js",
	"dashboard-companion-rig-studio-stage-gizmos.js",
	"dashboard-companion-rig-studio-stage-quad.js",
	"dashboard-companion-rig-studio-stage-playback.js",
	"dashboard-companion-rig-studio-stage.js",
	"dashboard-companion-rig-studio-model.js",
	"dashboard-companion-rig-studio-history.js",
	"dashboard-companion-rig-studio-timeline.js",
	"dashboard-companion-rig-studio-sentinel.js",
	"dashboard-companion-rig-studio-pack.js",
	"dashboard-companion-rig-studio.js",
}

type companionRigStudioBoot struct {
	Agents       bool     `json:"agents"`
	InitialTab   string   `json:"initialTab,omitempty"`
	ActivePackID string   `json:"activePackId,omitempty"`
	PackID       string   `json:"packId"`
	AuthorURL    string   `json:"authorURL"`
	StdRefs      []string `json:"stdRefs"`
	RuntimeURL   string   `json:"runtimeUrl"`
	Lang         string   `json:"lang"`
	Theme        string   `json:"theme"`
	Version      string   `json:"version"`
}

type companionRigStudioPageData struct {
	Lang                   string
	Theme                  string
	Nonce                  string
	Title                  string
	TitlebarLogo           template.HTML
	CSS                    template.CSS
	BootJSON               template.JS
	I18nJS                 template.JS
	StudioJS               template.JS
	ViewerSprite           template.HTML
	PreviewRegionModuleURL string
}

func readCompanionRigStudioAsset(name string) ([]byte, error) {
	return readCompanionRigStudioAssetFor(wsdevassets.Current(), name)
}
func readCompanionRigStudioAssetFor(snap *wsdevassets.Snapshot, name string) ([]byte, error) {
	if root := snap.Root; root != nil {
		return root.ReadFile(devAssetDir + "/" + name)
	}
	if name == "companion-rig-studio.tmpl" {
		return companionRigStudioTmplFS.ReadFile("assets/" + name)
	}
	return embeddedDashboardAsset(name)
}

func companionRigStudioCSP(nonce string) string {
	return "default-src 'none'; " +
		"script-src 'nonce-" + nonce + "' 'self'; " +
		"style-src 'nonce-" + nonce + "'; " +
		"connect-src 'self' blob: data:; " +
		"frame-src 'self'; " +
		"img-src 'self' blob: data:; " +
		"base-uri 'none'; " +
		"form-action 'none'; " +
		frameAncestorsNone
}

func renderCompanionRigStudioPage(boot companionRigStudioBoot) (string, string, error) {
	return renderCompanionRigStudioPageFor(wsdevassets.Current(), boot)
}

// companionRigStudioSources holds the studio's source reads and their
// concatenations: everything snapshot-bound and request-independent. The
// template is parsed per request (its translation funcs bind the language)
// and the page carries a per-request nonce, so only these immutable strings
// are cached.
type companionRigStudioSources struct {
	tmpl string
	// css joins the studio stylesheets with newlines.
	css string
	// scripts joins companionRigStudioScriptFiles with "\n;\n".
	scripts string
}

// liveRigStudioSources shares one read of the studio sources per live source
// revision (registered in devassets.go), so a held tree serves its last-good
// sources or a hold error.
var liveRigStudioSources wsdevassets.Cache[companionRigStudioSources]

func companionRigStudioSourcesFor(snap *wsdevassets.Snapshot) (companionRigStudioSources, error) {
	if snap.Root == nil {
		return readCompanionRigStudioSources(snap)
	}
	return liveRigStudioSources.Load(snap, func() (companionRigStudioSources, error) {
		return readCompanionRigStudioSources(snap)
	}, liveBuildReporter(snap))
}

func readCompanionRigStudioSources(snap *wsdevassets.Snapshot) (companionRigStudioSources, error) {
	tmplBytes, err := readCompanionRigStudioAssetFor(snap, "companion-rig-studio.tmpl")
	if err != nil {
		return companionRigStudioSources{}, fmt.Errorf("read studio template: %w", err)
	}
	var css strings.Builder
	// The clean-v2 shell layer (topbar, viewport toolbar, popover layer)
	// follows the studio and author sheets so it wins over both.
	for i, sheet := range []struct{ name, label string }{
		{"dashboard-companion-rig-studio.css", "studio css"},
		{"dashboard-companion-rig-studio-author.css", "studio author css"},
		{"dashboard-companion-rig-studio-layout.css", "studio layout css"},
		{"dashboard-companion-rig-studio-markup.css", "studio markup css"},
		{"dashboard-titlebar.css", "studio titlebar css"},
		{"dashboard-hold-confirm.css", "studio hold css"},
	} {
		raw, err := readCompanionRigStudioAssetFor(snap, sheet.name)
		if err != nil {
			return companionRigStudioSources{}, fmt.Errorf("read %s: %w", sheet.label, err)
		}
		if i > 0 {
			css.WriteByte('\n')
		}
		css.Write(raw)
	}
	var js strings.Builder
	for i, name := range companionRigStudioScriptFiles {
		raw, err := readCompanionRigStudioAssetFor(snap, name)
		if err != nil {
			return companionRigStudioSources{}, fmt.Errorf("read studio script %s: %w", name, err)
		}
		if i > 0 {
			js.WriteString("\n;\n")
		}
		js.Write(raw)
	}
	return companionRigStudioSources{tmpl: string(tmplBytes), css: css.String(), scripts: js.String()}, nil
}

func renderCompanionRigStudioPageFor(snap *wsdevassets.Snapshot, boot companionRigStudioBoot) (string, string, error) {
	lang, theme := boot.Lang, boot.Theme
	if !wsi18n.Supported(lang) {
		lang = wsi18n.Default
	}
	var nonceRaw [16]byte
	if _, err := rand.Read(nonceRaw[:]); err != nil {
		return "", "", err
	}
	nonce := hex.EncodeToString(nonceRaw[:])

	sources, err := companionRigStudioSourcesFor(snap)
	if err != nil {
		return "", "", err
	}
	viewerAssets, err := wswhiteboard.ImageViewerAssets()
	if err != nil {
		return "", "", err
	}
	cssText := sources.css + "\n" + string(viewerAssets.CSS)
	jsText := string(viewerAssets.ViewerScript) + "\n;\n" + sources.scripts

	runtimeName, _ := CompanionRigStudioAsset()
	authorName, _, authorErr := companionRigStudioAuthorAssetFor(snap)
	if authorErr != nil {
		return "", "", authorErr
	}
	authorURL := ""
	if authorName != "" {
		authorURL = "/s/" + authorName
	}
	previewRegionName, _, err := previewRegionAssetFor(snap)
	if err != nil {
		return "", "", err
	}
	previewRegionURL := ""
	if previewRegionName != "" {
		previewRegionURL = "/s/" + previewRegionName
	}
	boot.AuthorURL = authorURL
	boot.StdRefs = companionRigStudioStdRefs()
	boot.RuntimeURL = "/s/" + runtimeName
	boot.Lang = lang
	bootBytes, err := json.Marshal(boot)
	if err != nil {
		return "", "", fmt.Errorf("marshal studio boot: %w", err)
	}

	funcs := template.FuncMap{
		"t": func(key string, args ...any) string {
			return wsi18n.T(lang, key, args...)
		},
	}
	tmpl, err := template.New("companion-rig-studio").Funcs(funcs).Parse(sources.tmpl)
	if err != nil {
		return "", "", fmt.Errorf("parse studio template: %w", err)
	}

	logo, _ := dashboardFS.ReadFile("assets/brand/werkschaft-light.svg")
	data := companionRigStudioPageData{
		ViewerSprite:           viewerAssets.Sprite,
		PreviewRegionModuleURL: previewRegionURL,
		TitlebarLogo:           desktopTitlebarLogo(string(logo)),
		Lang:                   lang,
		Theme:                  theme,
		Nonce:                  nonce,
		Title:                  wsi18n.T(lang, "js.companion.rig_studio.page_title"),
		CSS:                    template.CSS(cssText),
		BootJSON:               template.JS(bootBytes),
		I18nJS:                 wsi18n.SubsetScriptKeys(lang, "js.companion.rig_studio.", "js.toast.copied", "js.interrupt.hold.reject"),
		StudioJS:               template.JS(jsText),
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("render studio template: %w", err)
	}
	return buf.String(), nonce, nil
}

// handleCompanionRigStudio serves the standalone top-level Control-Rig & Pack
// Clip Studio page (/companion/studio?pack=<id>). Gated on localBrowseViewer
// (non-local viewer -> 404) behind accessGuard, with a per-response nonce CSP
// and frame-ancestors 'none'. An unknown or non-authorable pack renders an
// in-page error state (HTTP 200), not a 404.
func (d *Daemon) handleCompanionRigStudio(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	if !localBrowseViewer(r) {
		http.NotFound(w, r)
		return
	}
	lang, _ := requestLang(r)
	theme := requestTheme(r)
	packID := strings.TrimSpace(r.URL.Query().Get("pack"))
	initialTab := r.URL.Query().Get("tab")
	switch initialTab {
	case "simulator":
		initialTab = "sm"
	case "timeline", "calibration", "sm":
	default:
		initialTab = ""
	}
	snapshot := d.companionPacks.snapshot(d.companionOptions())
	activePackID := snapshot.resolvePackID(d.companion.current().config.Pack, "", "")
	if pack := snapshot.byID[activePackID]; pack == nil || pack.info.Schema != companionPackVRMSchema {
		activePackID = ""
	}
	snap := wsdevassets.Current()
	html, nonce, err := renderCompanionRigStudioPageFor(snap, companionRigStudioBoot{
		Agents: d.agents != nil,
		Lang:   lang, Theme: theme, PackID: packID, Version: d.endpoint.Version,
		InitialTab: initialTab, ActivePackID: activePackID,
	})
	if err != nil {
		if writeLiveAssetError(w, r, snap, err, true) {
			return
		}
		fmt.Fprintf(d.log, "dashboard: render companion rig studio: %v\n", err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", companionRigStudioCSP(nonce))
	w.Header().Set("X-Frame-Options", "DENY")
	writeHTML(w, html)
}
