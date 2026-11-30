package wsdashboard

import (
	"context"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The three-tier activation (dashboard.companion_level) is mirrored onto the
// keys 0.51.0-0.54 read and write (companion_enabled, companion_mode), so an
// older binary reads a matching on/off state and its own toggles are honoured.

func TestCompanionLevelMirror(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     string
		removed bool
		before  map[string]string
		want    map[string]string
	}{
		{"level off writes both legacy keys off", CompanionLevelKey, false,
			map[string]string{CompanionLevelKey: "off"},
			map[string]string{CompanionLevelKey: "off", CompanionEnabledKey: "false", CompanionModeKey: "off"}},
		{"level messenger writes enabled and visual", CompanionLevelKey, false,
			map[string]string{CompanionLevelKey: "messenger"},
			map[string]string{CompanionLevelKey: "messenger", CompanionEnabledKey: "true", CompanionModeKey: "visual"}},
		{"level avatar keeps a legacy full", CompanionLevelKey, false,
			map[string]string{CompanionLevelKey: "avatar", CompanionModeKey: "full", CompanionEnabledKey: "true"},
			map[string]string{CompanionLevelKey: "avatar", CompanionEnabledKey: "true", CompanionModeKey: "full"}},
		{"an invalid level is left alone", CompanionLevelKey, false,
			map[string]string{CompanionLevelKey: "loud", CompanionEnabledKey: "true"},
			map[string]string{CompanionLevelKey: "loud", CompanionEnabledKey: "true"}},
		{"legacy enabled false turns the level off", CompanionEnabledKey, false,
			map[string]string{CompanionEnabledKey: "false", CompanionLevelKey: "avatar", CompanionPackKey: "auto"},
			map[string]string{CompanionEnabledKey: "false", CompanionModeKey: "off", CompanionLevelKey: "off", CompanionPackKey: "auto"}},
		{"legacy enabled true keeps a stored messenger", CompanionEnabledKey, false,
			map[string]string{CompanionEnabledKey: "true", CompanionLevelKey: "messenger", CompanionPackKey: "auto"},
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionLevelKey: "messenger", CompanionPackKey: "auto"}},
		{"legacy enabled true over off picks avatar with a pack", CompanionEnabledKey, false,
			map[string]string{CompanionEnabledKey: "true", CompanionLevelKey: "off", CompanionPackKey: "auto"},
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionLevelKey: "avatar", CompanionPackKey: "auto"}},
		{"legacy enabled true without a level or pack picks messenger", CompanionEnabledKey, false,
			map[string]string{CompanionEnabledKey: "true"},
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionLevelKey: "messenger"}},
		{"legacy mode off turns the level off", CompanionModeKey, false,
			map[string]string{CompanionModeKey: "off", CompanionLevelKey: "messenger", CompanionEnabledKey: "true"},
			map[string]string{CompanionModeKey: "off", CompanionEnabledKey: "false", CompanionLevelKey: "off"}},
		{"legacy mode full keeps a stored avatar", CompanionModeKey, false,
			map[string]string{CompanionModeKey: "full", CompanionLevelKey: "avatar"},
			map[string]string{CompanionModeKey: "full", CompanionEnabledKey: "true", CompanionLevelKey: "avatar"}},
		{"an unparsable legacy enabled is left alone", CompanionEnabledKey, false,
			map[string]string{CompanionEnabledKey: "maybe", CompanionLevelKey: "avatar"},
			map[string]string{CompanionEnabledKey: "maybe", CompanionLevelKey: "avatar"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overrides := maps.Clone(tc.before)
			mirrorCompanionOverrides(tc.key, overrides, tc.removed)
			if !maps.Equal(overrides, tc.want) {
				t.Fatalf("mirror(%s) = %v, want %v", tc.key, overrides, tc.want)
			}
		})
	}
	// A reset of any of the three keys removes all three and keeps the rest.
	for _, key := range []string{CompanionLevelKey, CompanionEnabledKey, CompanionModeKey} {
		overrides := map[string]string{CompanionLevelKey: "avatar", CompanionEnabledKey: "true", CompanionModeKey: "full", CompanionPackKey: "auto"}
		delete(overrides, key)
		mirrorCompanionOverrides(key, overrides, true)
		if want := map[string]string{CompanionPackKey: "auto"}; !maps.Equal(overrides, want) {
			t.Errorf("reset of %s left %v, want %v", key, overrides, want)
		}
	}
}

func TestCompanionLevelReconcile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored map[string]string
		want   map[string]string
	}{
		{"a fresh install injects nothing", map[string]string{},
			map[string]string{}},
		{"an unrelated key injects nothing", map[string]string{CompanionPackKey: "auto"},
			map[string]string{CompanionPackKey: "auto"}},
		{"a stored level alone stands", map[string]string{CompanionLevelKey: "messenger"},
			map[string]string{CompanionLevelKey: "messenger"}},
		{"v0.54 upgrade: disabled is off", map[string]string{CompanionEnabledKey: "false", CompanionModeKey: "off"},
			map[string]string{CompanionEnabledKey: "false", CompanionModeKey: "off", CompanionLevelKey: "off"}},
		{"v0.54 upgrade: enabled with a pack is avatar",
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionPackKey: "auto"},
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionPackKey: "auto", CompanionLevelKey: "avatar"}},
		{"v0.54 upgrade: enabled without a pack is messenger",
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual"},
			map[string]string{CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionLevelKey: "messenger"}},
		{"v0.51 upgrade: a lone mode decides", map[string]string{CompanionModeKey: "full", CompanionPackKey: "auto"},
			map[string]string{CompanionModeKey: "full", CompanionEnabledKey: "true", CompanionPackKey: "auto", CompanionLevelKey: "avatar"}},
		{"an old binary turned the companion off under messenger",
			map[string]string{CompanionLevelKey: "messenger", CompanionEnabledKey: "false", CompanionModeKey: "off"},
			map[string]string{CompanionLevelKey: "off", CompanionEnabledKey: "false", CompanionModeKey: "off"}},
		{"a 0.51 binary turned the companion off under avatar",
			map[string]string{CompanionLevelKey: "avatar", CompanionEnabledKey: "true", CompanionModeKey: "off", CompanionPackKey: "auto"},
			map[string]string{CompanionLevelKey: "off", CompanionEnabledKey: "false", CompanionModeKey: "off", CompanionPackKey: "auto"}},
		{"an old binary turned the companion on under off, with a pack",
			map[string]string{CompanionLevelKey: "off", CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionPackKey: "auto"},
			map[string]string{CompanionLevelKey: "avatar", CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionPackKey: "auto"}},
		{"an old binary turned the companion on under off, without a pack",
			map[string]string{CompanionLevelKey: "off", CompanionEnabledKey: "true", CompanionModeKey: "visual"},
			map[string]string{CompanionLevelKey: "messenger", CompanionEnabledKey: "true", CompanionModeKey: "visual"}},
		{"an old binary kept enabled under messenger: the level stands",
			map[string]string{CompanionLevelKey: "messenger", CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionPackKey: "auto"},
			map[string]string{CompanionLevelKey: "messenger", CompanionEnabledKey: "true", CompanionModeKey: "visual", CompanionPackKey: "auto"}},
		{"an old binary kept enabled under avatar without a pack: the level stands",
			map[string]string{CompanionLevelKey: "avatar", CompanionEnabledKey: "true", CompanionModeKey: "full"},
			map[string]string{CompanionLevelKey: "avatar", CompanionEnabledKey: "true", CompanionModeKey: "full"}},
		{"an invalid stored level is re-inferred",
			map[string]string{CompanionLevelKey: "loud", CompanionEnabledKey: "true"},
			map[string]string{CompanionLevelKey: "messenger", CompanionEnabledKey: "true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overrides := maps.Clone(tc.stored)
			reconcileCompanionOverrides(overrides)
			if !maps.Equal(overrides, tc.want) {
				t.Fatalf("reconcile(%v) = %v, want %v", tc.stored, overrides, tc.want)
			}
		})
	}
}

// Every writer goes through wsconfig.Resolver, so the mirror lands the level
// and both legacy keys in one locked file rewrite.
func TestCompanionLevelResolverWrites(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	global := wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}
	stored := func() map[string]string {
		t.Helper()
		overrides, err := wsconfig.GlobalOverrides(opts)
		if err != nil {
			t.Fatal(err)
		}
		return overrides
	}
	for _, tc := range []struct {
		level, enabled, mode string
	}{{"messenger", "true", "visual"}, {"avatar", "true", "visual"}, {"off", "false", "off"}} {
		if err := resolver.Set(CompanionLevelKey, tc.level, global); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{CompanionLevelKey: tc.level, CompanionEnabledKey: tc.enabled, CompanionModeKey: tc.mode}
		if got := stored(); !maps.Equal(got, want) {
			t.Fatalf("level=%s stored %v, want %v", tc.level, got, want)
		}
	}
	// An invalid level is refused by the declared enum check of the resolver's
	// caller; here the resolver alone is exercised, so only valid writes run.

	// An unchanged write does not replace the file.
	before, err := os.Stat(globalFile(t, opts))
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(CompanionLevelKey, "off", global); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(globalFile(t, opts)); err != nil || !os.SameFile(before, after) {
		t.Fatalf("an unchanged level write replaced the file: %v", err)
	}

	// A reset of any one of the three keys removes all three.
	for _, key := range []string{CompanionLevelKey, CompanionEnabledKey, CompanionModeKey} {
		if err := resolver.Set(CompanionLevelKey, "avatar", global); err != nil {
			t.Fatal(err)
		}
		if err := resolver.Unset(key, global); err != nil {
			t.Fatal(err)
		}
		if got := stored(); len(got) != 0 {
			t.Fatalf("reset of %s left %v", key, got)
		}
	}

	// A legacy write picks the level from the stored pack.
	if err := resolver.Set(CompanionPackKey, "auto", global); err != nil {
		t.Fatal(err)
	}
	if got := stored(); len(got) != 1 {
		t.Fatalf("a pack write alone injected %v", got)
	}
	if err := resolver.Set(CompanionEnabledKey, "true", global); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got[CompanionLevelKey] != CompanionLevelAvatar || got[CompanionModeKey] != "visual" {
		t.Fatalf("legacy enable with a pack stored %v, want avatar", got)
	}
}

func TestCompanionConfigLevelHelpers(t *testing.T) {
	for _, tc := range []struct {
		cfg                        CompanionConfig
		level                      string
		messenger, avatar, puppets bool
	}{
		{CompanionConfig{Level: "off", Director: "agent", Pack: "auto"}, "off", false, false, false},
		{CompanionConfig{Level: "messenger", Enabled: true, Director: "agent", Pack: "auto"}, "messenger", true, false, false},
		{CompanionConfig{Level: "avatar", Enabled: true, Director: "agent", Pack: ""}, "avatar", true, false, false},
		{CompanionConfig{Level: "avatar", Enabled: true, Director: "rules", Pack: "auto"}, "avatar", true, true, false},
		{CompanionConfig{Level: "avatar", Enabled: true, Director: "agent", Pack: "auto"}, "avatar", true, true, true},
		// A config built without a level reads its binary Enabled as before.
		{CompanionConfig{Enabled: true, Director: "agent", Pack: "default"}, "avatar", true, true, true},
		{CompanionConfig{Director: "agent", Pack: "default"}, "off", false, false, false},
	} {
		if got := tc.cfg.EffectiveLevel(); got != tc.level {
			t.Errorf("%+v: EffectiveLevel = %q, want %q", tc.cfg, got, tc.level)
		}
		if got := tc.cfg.MessengerActive(); got != tc.messenger {
			t.Errorf("%+v: MessengerActive = %v, want %v", tc.cfg, got, tc.messenger)
		}
		if got := tc.cfg.AvatarActive(); got != tc.avatar {
			t.Errorf("%+v: AvatarActive = %v, want %v", tc.cfg, got, tc.avatar)
		}
		d := &Daemon{}
		d.director.pool = fakeCompanionPool{}
		setCompanionConfig(d, tc.cfg)
		if got := d.directorActive(); got != tc.puppets {
			t.Errorf("%+v: directorActive = %v, want %v", tc.cfg, got, tc.puppets)
		}
	}
	// Without a pool nothing is active.
	d := &Daemon{}
	setCompanionConfig(d, CompanionConfig{Level: "avatar", Director: "agent", Pack: "auto"})
	if d.directorActive() {
		t.Error("directorActive without a pool")
	}
}

// The messenger level (and an avatar level without a pack) keeps the Brain
// handoff SSE but runs no Brain watch: no Puppeteer trigger, mood event, idle
// timer, or model call.
func TestCompanionMessengerLevelRunsNoPuppeteer(t *testing.T) {
	for _, cfg := range []CompanionConfig{
		{Level: CompanionLevelMessenger, Enabled: true, Director: "agent", Pack: "default", AgentCooldownSeconds: 10, AgentHourlyCap: 30},
		{Level: CompanionLevelAvatar, Enabled: true, Director: "agent", Pack: "", AgentCooldownSeconds: 10, AgentHourlyCap: 30},
	} {
		t.Run(cfg.Level+"/"+cfg.Pack, func(t *testing.T) {
			calls := make(chan CompanionEphemeralRequest, 4)
			d := authFixture(t)
			d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
			d.director.pool = fakeCompanionPool{exec: func(_ context.Context, req CompanionEphemeralRequest) (string, error) {
				calls <- req
				return `{"quip":"ok","ttl_ms":2000}`, nil
			}}
			d.director.coalesceWindow = 10 * time.Millisecond
			d.director.idleAfter = 10 * time.Millisecond
			setCompanionConfig(d, cfg)
			d.SetCompanionPuppeteerTier(func() (CompanionPuppeteerTier, error) {
				return CompanionPuppeteerTier{Harness: "agy", Model: "agy-small"}, nil
			})

			seq0, _ := d.companionBrainStates.current()
			d.SetCompanionBrainReplyID("brainsess")
			defer d.SetCompanionBrainReplyID("")
			_, payloads, _ := d.companionBrainStates.since(seq0)
			if len(payloads) != 1 {
				t.Fatalf("handoff events = %d, want 1", len(payloads))
			}

			working := &wslive.Snapshot{Lead: wslive.Lead{TurnStartedAt: 1}, Agents: []wslive.Agent{{ID: "a1", Status: wslive.StatusRunning}}}
			d.directorObserveBrainSnapshot("brainsess", &wslive.Snapshot{}, true)
			d.directorObserveBrainSnapshot("brainsess", working, true)
			d.directorObserveBrainRing("brainsess")
			d.directorBrainIdle("brainsess")

			d.director.mu.Lock()
			w := d.director.brainWatch
			pending := d.director.brainPending != nil
			d.director.mu.Unlock()
			if w.seeded || w.idle != nil || pending {
				t.Fatalf("Brain watch ran: seeded=%v idle=%v pending=%v", w.seeded, w.idle != nil, pending)
			}
			if _, after, _ := d.companionBrainStates.since(seq0); len(after) != 1 {
				t.Fatalf("brain-state events = %d, want only the handoff", len(after))
			}
			select {
			case req := <-calls:
				t.Fatalf("Puppeteer called on %s: %s", cfg.Level, req.Prompt)
			case <-time.After(60 * time.Millisecond):
			}
		})
	}
}

// The Brain head never depends on the level, so a messenger <-> avatar switch
// keeps the launch prompt (and its fingerprint) identical: no handoff.
func TestCompanionBrainPromptIgnoresLevel(t *testing.T) {
	d := authFixture(t)
	d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	setCompanionConfig(d, CompanionConfig{Level: CompanionLevelMessenger, Enabled: true, Pack: "auto"})
	messenger, _ := d.CompanionBrainLaunchPrompt("Korean", "")
	setCompanionConfig(d, CompanionConfig{Level: CompanionLevelAvatar, Enabled: true, Pack: "auto"})
	avatar, _ := d.CompanionBrainLaunchPrompt("Korean", "")
	if messenger != avatar {
		t.Fatalf("launch prompt changed across levels:\n%s\n---\n%s", messenger, avatar)
	}
	fp1, ok1 := CompanionBrainPromptFingerprint(messenger)
	fp2, ok2 := CompanionBrainPromptFingerprint(avatar)
	if !ok1 || !ok2 || fp1 != fp2 {
		t.Fatalf("fingerprints %q/%v vs %q/%v", fp1, ok1, fp2, ok2)
	}
	if want := "When enabled, a separate lightweight Puppeteer can override those reactions and add dialogue"; !strings.Contains(messenger, want) {
		t.Fatalf("head lacks the tier-neutral Puppeteer sentence %q", want)
	}
}
