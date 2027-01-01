package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var companionShellSettingsKeepPrefixes = []string{
	// Inline page_format.go and framed frame_assets.go dashboard shells both
	// keep the Voice right-click menu's Settings label and the shared model
	// picker badges (thinking/unavailable) plus combobox labels.
	"js.settings.title",
	"js.settings.combo.",
	"js.settings.companion.agents.",
	"js.settings.key.dashboard.companion_work_tier.label",
	"js.settings.key.dashboard.companion_body_tier.label",
	"js.settings.key.dashboard.companion_stage_scene.",
	"js.settings.key.dashboard.companion_stage_scene_view.",
	"js.settings.key.dashboard.companion_window_mode.",
}

const (
	// CompanionLevelKey is the three-state companion activation (off |
	// messenger | avatar); CompanionEnabledKey and CompanionModeKey are its
	// deprecated aliases (companion_legacy.go).
	CompanionLevelKey             = "dashboard.companion_level"
	CompanionEnabledKey           = "dashboard.companion_enabled"
	CompanionDirectorKey          = "dashboard.companion_director"
	CompanionPackKey              = "dashboard.companion_pack"
	CompanionStageSceneTodKey     = "dashboard.companion_stage_scene_tod"
	CompanionStageSceneQualityKey = "dashboard.companion_stage_scene_quality"
	CompanionStageSceneKey        = "dashboard.companion_stage_scene"
	CompanionMessengerThemeKey    = "dashboard.companion_messenger_theme"
	CompanionWindowModeKey        = "dashboard.companion_window_mode"
	CompanionStageSceneViewKey    = "dashboard.companion_stage_scene_view"
	CompanionPresetKey            = "dashboard.companion_preset"
	CompanionOutfitKey            = "dashboard.companion_outfit"
	CompanionHairKey              = "dashboard.companion_hair"
	CompanionEyesKey              = "dashboard.companion_eyes"
	CompanionAttachmentsKey       = "dashboard.companion_attachments"
	CompanionPaletteKey           = "dashboard.companion_palette"
	CompanionAgentCooldownKey     = "dashboard.companion_agent_cooldown_seconds"
	CompanionAgentHourlyCapKey    = "dashboard.companion_agent_hourly_cap"
	CompanionSourcesKey           = "dashboard.companion_sources"
	CompanionSoulKey              = "dashboard.companion_soul"
	CompanionSoulDirKey           = "dashboard.companion_soul_dir"
	// CompanionBodyTierKey and CompanionWorkTierKey pick the agent tier for
	// the Lightweight (body) and Work companion sessions. The runtime reads
	// them at each launch from the global value only (the keys are
	// global-only), so they are not part of the shell-facing CompanionConfig.
	CompanionBodyTierKey = wsconfig.ItemCompanionBodyTier
	CompanionWorkTierKey = wsconfig.ItemCompanionWorkTier

	companionChangedPath  = "/config/companion-changed"
	companionConfigHeader = "X-WS-Global-Config"
)

// The dashboard.companion_level values.
const (
	// CompanionLevelOff runs no companion subsystem at all.
	CompanionLevelOff = "off"
	// CompanionLevelMessenger runs the Brain session and its Messenger without
	// the 3D avatar stage or the Puppeteer that animates it.
	CompanionLevelMessenger = "messenger"
	// CompanionLevelAvatar adds the VRM avatar stage and, once a pack is
	// selected, the Puppeteer.
	CompanionLevelAvatar = "avatar"
)

// CompanionLevelValid trims a stored level and reports whether it is one of
// the three values.
func CompanionLevelValid(raw string) (string, bool) {
	switch level := strings.TrimSpace(raw); level {
	case CompanionLevelOff, CompanionLevelMessenger, CompanionLevelAvatar:
		return level, true
	}
	return "", false
}

func IsCompanionConfigKey(key string) bool {
	switch key {
	case CompanionMessengerThemeKey, CompanionWindowModeKey, CompanionLevelKey, CompanionEnabledKey, CompanionModeKey, CompanionDirectorKey, CompanionPackKey, CompanionPresetKey, CompanionStageSceneKey, CompanionStageSceneViewKey, CompanionStageSceneTodKey, CompanionStageSceneQualityKey,
		CompanionOutfitKey, CompanionHairKey, CompanionEyesKey, CompanionAttachmentsKey, CompanionPaletteKey,
		CompanionAgentCooldownKey, CompanionAgentHourlyCapKey, CompanionSourcesKey,
		CompanionSoulKey, CompanionSoulDirKey:
		return true
	}
	return false
}

// IsDaemonGlobalConfigKey reports whether the daemon keeps key's global value
// in memory, so a writer must invalidate it (NotifyCompanionConfigChange or
// SendCompanionConfigChange) after committing a change: the companion keys
// and the runner's global keys. The wire route keeps its companion name.
func IsDaemonGlobalConfigKey(key string) bool {
	return IsWeatherConfigKey(key) || IsCompanionConfigKey(key) || isAgentGlobalConfigKey(key) || key == wsconfig.ItemWorkflowLang || key == wsconfig.ItemBootstrapAlarm
}

func isAgentGlobalConfigKey(key string) bool {
	return key == wsconfig.ItemAgentTierRouting || key == wsconfig.ItemAgentTierRoutingBadges || key == wsconfig.ItemAgentTierRoutingTierBadges || key == wsconfig.ItemAgentKeepAwakeDuringTurns || key == wsconfig.ItemWerkEndpoints || key == "exec.lock_profiles" || key == "exec.lock_profile_disk_guards" || key == "exec.lock_sync_excludes"
}

// AgentGlobalConfigHost is an agent host that keeps global configuration in
// memory. The daemon calls
// ReloadGlobalConfig once its endpoint is published, and after each matching
// invalidation; the host rereads its own global layer, serialized, so a read
// that finishes later never publishes an older value.
type AgentGlobalConfigHost interface {
	ReloadGlobalConfig()
}

// reloadAgentGlobalConfig asks the agent host, when it keeps any, to reread
// its global configuration.
func (d *Daemon) reloadAgentGlobalConfig() {
	d.tierBadges.invalidate()
	d.loadLockProfiles()
	if h, ok := d.agents.(AgentGlobalConfigHost); ok {
		h.ReloadGlobalConfig()
	}
}

// CompanionConfig is the global configuration shared by every dashboard shell.
// The pack field carries the selector so each shell can resolve auto itself.
type CompanionConfig struct {
	// Level is the dashboard.companion_level value (off | messenger | avatar).
	// Enabled stays on the wire for older pages and always equals
	// Level != "off".
	Level                string `json:"level"`
	Enabled              bool   `json:"enabled"`
	Director             string `json:"director"`
	Pack                 string `json:"pack"`
	Preset               string `json:"preset"`
	StageScene           string `json:"stageScene"`
	MessengerTheme       string `json:"messengerTheme"`
	WindowMode           string `json:"windowMode"`
	StageSceneView       string `json:"stageSceneView"`
	StageSceneTod        string `json:"stageSceneTod"`
	StageSceneQuality    string `json:"stageSceneQuality"`
	Outfit               string `json:"outfit"`
	Hair                 string `json:"hair"`
	Eyes                 string `json:"eyes"`
	Attachments          string `json:"attachments"`
	Palette              string `json:"palette"`
	AgentCooldownSeconds int    `json:"agentCooldownSeconds"`
	AgentHourlyCap       int    `json:"agentHourlyCap"`
	// Sources is the raw dashboard.companion_sources value. The JSON form adds
	// sourceEntries, the verdict of parseCompanionSources on it (MarshalJSON).
	Sources string `json:"sources"`
	// Soul selects the active Portable Soul ID (empty resolves to "default").
	Soul string `json:"soul"`
	// SoulDir optionally overrides the root directory storing Portable Souls
	// (empty defaults to ~/.ws/companion-soul).
	SoulDir string `json:"soulDir"`
	// Lang is the global workflow.lang value, held here so persona
	// resolution reads memory instead of the config file on every wake.
	Lang string `json:"lang,omitempty"`
}

// EffectiveLevel is Level, or for a config that carries no valid level (one
// built before the level existed) the binary Enabled read as before: on is the
// full companion (avatar), off is off. The pages fall back the same way.
func (c CompanionConfig) EffectiveLevel() string {
	if level, valid := CompanionLevelValid(c.Level); valid {
		return level
	}
	if c.Enabled {
		return CompanionLevelAvatar
	}
	return CompanionLevelOff
}

// MessengerActive reports whether the Brain session and its Messenger run:
// the messenger and avatar levels.
func (c CompanionConfig) MessengerActive() bool {
	return c.EffectiveLevel() != CompanionLevelOff
}

// AvatarActive reports whether the 3D avatar stage runs: the avatar level with
// a VRM pack selected. Every Puppeteer path (the director, the Brain
// observers, lead nudges) gates on it, so the messenger level and an avatar
// level without a pack spend no Puppeteer tokens.
func (c CompanionConfig) AvatarActive() bool {
	return c.EffectiveLevel() == CompanionLevelAvatar && strings.TrimSpace(c.Pack) != ""
}

// MarshalJSON adds sourceEntries: each entry of Sources as the source routes
// judge it. The modal shows these verdicts rather than its own, so an entry
// the routes would refuse never looks usable. It is computed here, not
// stored, so CompanionConfig stays comparable.
func (c CompanionConfig) MarshalJSON() ([]byte, error) {
	type plain CompanionConfig
	return json.Marshal(struct {
		plain
		SourceEntries []companionSourceEntry `json:"sourceEntries"`
	}{plain(c), parseCompanionSources(c.Sources)})
}

type companionConfigSnapshot struct {
	config CompanionConfig
	wake   chan struct{}
}

type companionState struct {
	reloadMu sync.Mutex
	snapshot atomic.Pointer[companionConfigSnapshot]
}

func (s *companionState) current() companionConfigSnapshot {
	if snapshot := s.snapshot.Load(); snapshot != nil {
		return *snapshot
	}
	return companionConfigSnapshot{config: CompanionConfig{Level: CompanionLevelOff, Director: "rules", Pack: "", Preset: "werkschaft-d1", StageScene: "off", WindowMode: "bottom", MessengerTheme: "default", StageSceneTod: "auto", StageSceneQuality: "balanced", AgentCooldownSeconds: 30, AgentHourlyCap: 20}}
}

// CompanionConfig returns the current global companion configuration from RAM.
func (d *Daemon) CompanionConfig() CompanionConfig {
	return d.companion.current().config
}

// refreshCompanion reads the persisted global layer after a write or at daemon
// startup. Locking the reload keeps simultaneous notifications from publishing
// an earlier read after a newer one. Shells read the published snapshot in RAM.
func (d *Daemon) refreshCompanion() error {
	defer d.refreshInsightsLLMTiers() // configuration I/O stays off options requests
	s := &d.companion
	s.reloadMu.Lock()
	hadPrev := s.snapshot.Load() != nil
	previous := s.current()
	if previous.wake == nil {
		previous.wake = make(chan struct{})
		s.snapshot.Store(&previous)
	}
	if d.config == nil || d.config.LoadCompanion == nil {
		s.reloadMu.Unlock()
		return nil
	}
	config, err := d.config.LoadCompanion()
	if err != nil {
		s.reloadMu.Unlock()
		return err
	}
	levelOff := hadPrev && previous.config.MessengerActive() && !config.MessengerActive()
	remoteChanged := previous.config.MessengerActive() != config.MessengerActive()
	personaChanged := false
	if config != previous.config {
		s.snapshot.Store(&companionConfigSnapshot{config: config, wake: make(chan struct{})})
		close(previous.wake)
		if config.Soul != previous.config.Soul || config.SoulDir != previous.config.SoulDir {
			d.companionMemMu.Lock()
			mem := d.companionMem
			d.companionMemMu.Unlock()
			if mem != nil {
				mem.Soul().Invalidate()
			}
		}
		if !d.directorActive() {
			d.director.clearBrainPending()
		}
		if hadPrev && (config.Pack != previous.config.Pack || config.Soul != previous.config.Soul || config.SoulDir != previous.config.SoulDir || config.Lang != previous.config.Lang) {
			personaChanged = true
		}
	}
	s.reloadMu.Unlock()
	if remoteChanged {
		d.notifyRemoteDirectory()
	}
	if levelOff {
		d.notifyCompanionLevelOff()
	}
	if personaChanged && config.MessengerActive() {
		d.notifyCompanionPersonaChanged()
	}
	return nil
}

// SetCompanionLevelOff installs a non-blocking hook for disabling Messenger.
// Nil removes it. Hooks run after the config reload lock is released.
func (d *Daemon) SetCompanionLevelOff(fn func()) {
	if d == nil {
		return
	}
	if fn == nil {
		d.companionLevelOffHook.Store(nil)
		return
	}
	d.companionLevelOffHook.Store(&fn)
}

func (d *Daemon) notifyCompanionLevelOff() {
	if fn := d.companionLevelOffHook.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}

// CompanionConfigHost accepts a hosted MCP server's notification in process.
type CompanionConfigHost interface {
	NotifyCompanionConfigChange(stateDir, globalPath string) bool
}

func (d *Daemon) NotifyCompanionConfigChange(stateDir, globalPath string) bool {
	if stateDir == "" || d.dir == "" || filepath.Clean(stateDir) != filepath.Clean(d.dir) {
		return false
	}
	select {
	case <-d.stop:
		return false
	default:
	}
	if err := d.refreshMatchingCompanion(companionConfigID(globalPath)); err != nil {
		fmt.Fprintf(d.log, "dashboard: refresh companion settings: %v\n", err)
	}
	return true
}

func companionConfigID(path string) string {
	if path == "" {
		return ""
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256([]byte(absolute))
	return hex.EncodeToString(digest[:])
}

func (d *Daemon) refreshMatchingCompanion(configID string) error {
	if configID == "" || d.config == nil {
		return nil
	}
	path, err := wsconfig.GlobalPath(d.config.Options)
	if err != nil {
		return err
	}
	if configID != companionConfigID(path) {
		return nil
	}
	// The notification names no key: every in-memory global value rereads.
	weatherErr := d.refreshWeather()
	d.loadBootstrapAlarm()
	d.reloadAgentGlobalConfig()
	return errors.Join(weatherErr, d.refreshCompanion())
}

func (d *Daemon) handleCompanionConfigChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) || !d.machineAuth(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := d.refreshMatchingCompanion(r.Header.Get(companionConfigHeader)); err != nil {
		http.Error(w, "configuration unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendCompanionConfigChange invalidates the daemon's in-memory configuration
// after a separate MCP process commits a write. The daemon reads its own file.
func SendCompanionConfigChange(ctx context.Context, client *http.Client, ep Endpoint, globalPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL(ep, companionChangedPath), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	req.Header.Set(companionConfigHeader, companionConfigID(globalPath))
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("companion configuration notification: status %d", resp.StatusCode)
	}
	return nil
}

func (c CompanionConfig) EffectiveMessengerTheme() string {
	switch c.MessengerTheme {
	case "butter", "skyline", "channel", "mint", "forest":
		return c.MessengerTheme
	default:
		return "default"
	}
}
