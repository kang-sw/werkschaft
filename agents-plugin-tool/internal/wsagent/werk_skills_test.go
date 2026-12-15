package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWerkLeadSkillIsolationSurvivesReopen(t *testing.T) {
	for _, isolation := range []string{"default", "isolated"} {
		t.Run(isolation, func(t *testing.T) {
			codex, claude := t.TempDir(), t.TempDir()
			writeWerkSkill(t, filepath.Join(codex, "skills", ".system", "bundled"), "bundled", "release fixture bundled", "body")
			codexPlugin := filepath.Join(codex, "plugins", "cache", "market", "codex-extra", "1.0.0")
			writeWerkSkillFixture(t, filepath.Join(codex, "config.toml"), "[plugins.\"codex-extra@market\"]\nenabled = true\n")
			writeWerkSkillFixture(t, filepath.Join(codexPlugin, ".codex-plugin", "plugin.json"), `{"name":"codex-extra"}`)
			writeWerkSkill(t, filepath.Join(codexPlugin, "skills", "deploy"), "deploy", "release fixture codex", "body")
			claudePlugin := filepath.Join(claude, "plugins", "cache", "market", "claude-extra", "1.0.0")
			writeWerkSkillFixture(t, filepath.Join(claude, "settings.json"), `{"enabledPlugins":{"claude-extra@market":true}}`)
			writeWerkSkillFixture(t, filepath.Join(claude, "plugins", "installed_plugins.json"),
				fmt.Sprintf(`{"version":2,"plugins":{"claude-extra@market":[{"scope":"user","installPath":%q}]}}`, claudePlugin))
			writeWerkSkillFixture(t, filepath.Join(claudePlugin, ".claude-plugin", "plugin.json"), `{"name":"claude-extra"}`)
			writeWerkSkill(t, filepath.Join(claudePlugin, "skills", "deploy"), "deploy", "release fixture claude", "body")

			model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
				werkMessage("first"), werkMessage("second"),
			}}
			h, fleet, _ := werkHarness(t, model)
			// This test explicitly exercises the package environment override.
			h.opts.environ = nil
			h.runner.opts.environ = nil
			previousEnviron := environ
			t.Cleanup(func() { environ = previousEnviron })
			environ = func() []string {
				return []string{"HOME=" + codex, "USERPROFILE=" + codex, "CODEX_HOME=" + codex, "CLAUDE_CONFIG_DIR=" + claude}
			}
			writeWerkSkill(t, filepath.Join(h.root, ".agents", "skills", "local"), "local", "release fixture local", "body")
			st := h.lead(BackendWerk, LeadOptions{Model: "vendor/some-model", PluginIsolation: isolation})
			h.send(st.ID, "first")
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if res, err := h.runner.Wait(ctx, st.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "first" {
				t.Fatalf("first request wait = %+v, err=%v", res, err)
			}
			if _, err := h.runner.CloseConversation(st.ID); err != nil {
				t.Fatal(err)
			}
			h.runner.Close()
			fleet.start(h)
			if reopened, err := h.runner.Reopen(st.ID); err != nil || reopened.PluginIsolation != isolation {
				t.Fatalf("reopen = %+v, %v", reopened, err)
			}
			h.send(st.ID, "second")
			wstestutil.Wait(t, "second request reached the model", func() (bool, string) {
				n := model.requestCount()
				return n == 2, fmt.Sprintf("requests=%d", n)
			})
			model.mu.Lock()
			defer model.mu.Unlock()
			for i, req := range model.reqs {
				if !strings.Contains(req.Instructions, "release fixture bundled") {
					t.Errorf("request %d omitted the bundled skill", i+1)
				}
				for _, name := range []string{"codex", "claude", "local"} {
					if found := strings.Contains(req.Instructions, "release fixture "+name); found != (isolation == "default") {
						t.Errorf("request %d in %s: %s skill present = %v", i+1, isolation, name, found)
					}
				}
			}
		})
	}
}

func TestWerkDiscoverSkillsRootsAndCollisions(t *testing.T) {
	t.Parallel()
	spec, home, codex, claude := werkSkillFixture(t)
	spec.Cwd = filepath.Join(spec.Root, "app")
	writeWerkSkillFixture(t, filepath.Join(spec.Root, ".git"), "gitdir: fixture")
	writeWerkSkill(t, filepath.Join(spec.Cwd, ".agents", "skills", "choice"), "choice", "nearest description", "nearest body\n")
	writeWerkSkill(t, filepath.Join(spec.Cwd, ".claude", "skills", "choice"), "choice", "Claude description", "Claude body\n")
	writeWerkSkill(t, filepath.Join(spec.Root, ".agents", "skills", "choice"), "choice", "root description", "root body\n")
	writeWerkSkill(t, filepath.Join(spec.Root, ".agents", "skills", "root-only"), "root-only", "root description", "root-only body\n")
	writeWerkSkill(t, filepath.Join(home, ".agents", "skills", "user"), "personal", "personal description", "personal body\n")
	writeWerkSkill(t, filepath.Join(codex, "skills", "legacy"), "legacy", "legacy description", "legacy body\n")
	writeWerkSkill(t, filepath.Join(codex, "skills", ".system", "bundled"), "bundled", "system description", "bundled body\n")
	writeWerkSkill(t, filepath.Join(claude, "skills", "private"), "claude-user", "user description", "claude-user body\n")
	writeWerkSkillFixture(t, filepath.Join(spec.Root, ".claude", "skills", "claude-project", "SKILL.md"),
		"\ufeff---\r\ndescription: >-\r\n  A folded\r\n  description.\r\n---\r\nclaude-project body\r\n")
	writeWerkSkillFixture(t, filepath.Join(claude, "skills", "user-only", "SKILL.md"),
		"---\nname: user-only\ndescription: Explicit user invocation only.\ndisable-model-invocation: true\n---\nbody\n")
	writeWerkSkill(t, filepath.Join(filepath.Dir(spec.Root), ".agents", "skills", "unrelated"), "unrelated", "unrelated description", "unrelated body\n")
	writeWerkSkill(t, filepath.Join(spec.Cwd, ".codex", "skills", "unsupported"), "unsupported", "unsupported description", "unsupported body\n")

	skills := discoverWerkSkills(spec)
	var names []string
	for _, skill := range skills {
		names = append(names, skill.Name)
	}
	want := []string{"bundled", "choice", "claude-project", "claude-user", "legacy", "personal", "root-only"}
	if !slices.Equal(names, want) {
		t.Fatalf("indexed %v, want %v", names, want)
	}
	byName := werkSkillsByName(skills)
	if skill := byName["choice"]; skill.Description != "nearest description" {
		t.Errorf("collision selected %q", skill.Description)
	}
	assertWerkSkillBody(t, byName["choice"], "nearest body\n")
	if skill := byName["claude-project"]; skill.Description != "A folded description." {
		t.Errorf("folded description = %q", skill.Description)
	}
	assertWerkSkillBody(t, byName["claude-project"], "claude-project body\r\n")
}

func TestWerkDiscoverSkillsPluginRootsByRole(t *testing.T) {
	t.Parallel()
	spec, _, codex, claude := werkSkillFixture(t)
	profilePlugin := filepath.Join(spec.Root, "profile-plugin")
	spec.Profile.Plugins = []string{"profile-plugin"}
	writeWerkSkillFixture(t, filepath.Join(profilePlugin, ".claude-plugin", "plugin.json"), `{"name":"profile-plugin", "skills":["./custom", "./../outside", "sub/../skills"]}`)
	writeWerkSkill(t, filepath.Join(profilePlugin, "skills", "default"), "default", "profile skill", "profile body\n")
	writeWerkSkill(t, filepath.Join(profilePlugin, "custom"), "custom", "custom skill", "custom body\n")
	writeWerkSkill(t, filepath.Join(spec.Root, "outside", "private"), "private", "other skill", "outside body\n")

	writeWerkSkillFixture(t, filepath.Join(codex, "config.toml"), `example = """
[plugins."ghost@market"]
enabled = true
"""
[plugins."codex-tools@market"] # active plugin
enabled = true
[plugins."disabled@market"]
enabled = false
[plugins."ws@market"]
enabled = true
[plugins."../outside@market"]
enabled = true
[[skills.config]]
name = "irrelevant"
enabled = false
[skills.bundled]
enabled = false
`)
	writeWerkSkill(t, filepath.Join(codex, "skills", ".system", "bundled"), "bundled", "bundled description", "bundled body\n")
	for _, plugin := range []struct{ name, version string }{
		{"codex-tools", "1.0.9"}, {"codex-tools", "1.0.10"}, {"codex-tools", "1.0.10-preview"},
		{"disabled", "1.0.0"}, {"ghost", "1.0.0"}, {"ws", "1.0.0"},
	} {
		root := filepath.Join(codex, "plugins", "cache", "market", plugin.name, plugin.version)
		writeWerkSkillFixture(t, filepath.Join(root, ".codex-plugin", "plugin.json"), fmt.Sprintf(`{"name":%q,"skills":"./custom"}`, plugin.name))
		writeWerkSkill(t, filepath.Join(root, "custom", "deploy"), "deploy", "deploy description", plugin.version)
	}
	settings := `{"enabledPlugins":{"claude-tools@market":true,"ws@market":true,"wsflow@market":true,"inactive@market":true}}`
	writeWerkSkillFixture(t, filepath.Join(claude, "settings.json"), settings)
	writeWerkSkillFixture(t, filepath.Join(spec.Root, ".claude", "settings.local.json"), `{"enabledPlugins":{"inactive@market":false}}`)
	registry := map[string][]map[string]string{}
	for _, name := range []string{"claude-tools", "inactive", "ws", "wsflow"} {
		root := filepath.Join(claude, "plugins", "cache", "market", name, "1.0.0")
		registry[name+"@market"] = []map[string]string{{"installPath": root, "scope": "user"}}
		writeWerkSkillFixture(t, filepath.Join(root, ".claude-plugin", "plugin.json"), fmt.Sprintf(`{"name":%q}`, name))
		writeWerkSkill(t, filepath.Join(root, "skills", "deploy"), "deploy", "deploy description", name)
	}
	registry["claude-tools@market"] = append([]map[string]string{{"scope": "project", "projectPath": filepath.Dir(spec.Root), "installPath": profilePlugin}}, registry["claude-tools@market"]...)
	data, err := json.Marshal(map[string]any{"version": 2, "plugins": registry})
	if err != nil {
		t.Fatal(err)
	}
	writeWerkSkillFixture(t, filepath.Join(claude, "plugins", "installed_plugins.json"), string(data))

	worker := werkSkillsByName(discoverWerkSkills(spec))
	if got, want := slices.Sorted(maps.Keys(worker)), []string{"codex-tools:deploy", "profile-plugin:custom", "profile-plugin:default", "ws:deploy"}; !slices.Equal(got, want) {
		t.Errorf("worker skills = %v, want %v", got, want)
	}
	assertWerkSkillBody(t, worker["codex-tools:deploy"], "1.0.10")
	assertWerkSkillBody(t, worker["profile-plugin:custom"], "custom body\n")

	spec.Lead = &LeadSpec{}
	lead := werkSkillsByName(discoverWerkSkills(spec))
	if got, want := slices.Sorted(maps.Keys(lead)), []string{"claude-tools:deploy", "codex-tools:deploy"}; !slices.Equal(got, want) {
		t.Errorf("lead skills = %v, want %v", got, want)
	}
	assertWerkSkillBody(t, lead["claude-tools:deploy"], "claude-tools")

	t.Run("nested working directory", func(t *testing.T) {
		spec.Cwd = filepath.Join(spec.Root, "app")
		if err := os.Mkdir(spec.Cwd, 0o700); err != nil {
			t.Fatal(err)
		}
		writeWerkSkillFixture(t, filepath.Join(claude, "settings.json"), `{"enabledPlugins":{"inactive@market":true}}`)
		writeWerkSkillFixture(t, filepath.Join(spec.Root, ".claude", "settings.json"),
			`{"enabledPlugins":{"claude-tools@market":true,"inactive@market":false}}`)
		if err := os.Remove(filepath.Join(spec.Root, ".claude", "settings.local.json")); err != nil {
			t.Fatal(err)
		}
		got := werkSkillsByName(discoverWerkSkills(spec))
		want := []string{"claude-tools:deploy", "codex-tools:deploy"}
		if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, want) {
			t.Fatalf("lead skills below project root = %v, want %v", names, want)
		}
		writeWerkSkillFixture(t, filepath.Join(spec.Root, ".claude", "settings.local.json"),
			`{"enabledPlugins":{"claude-tools@market":false}}`)
		got = werkSkillsByName(discoverWerkSkills(spec))
		if _, ok := got["claude-tools:deploy"]; ok {
			t.Fatal("project-local plugin disable was ignored")
		}
	})
}

func TestWerkDiscoverSkillsLoadsLazilyWithLimits(t *testing.T) {
	t.Parallel()
	spec, _, _, _ := werkSkillFixture(t)
	root := filepath.Join(spec.Root, ".agents", "skills")
	path := writeWerkSkill(t, filepath.Join(root, "lazy"), "lazy", "a lazy skill", strings.Repeat("x", werkSkillBodyLimit+1))
	writeWerkSkill(t, filepath.Join(root, "malformed"), "malformed", strings.Repeat("d", werkSkillFrontmatterLimit), "small body")
	writeWerkSkill(t, filepath.Join(root, "bad-name"), "../escape", "bad name", "small body")
	byName := werkSkillsByName(discoverWerkSkills(spec))
	if got := slices.Sorted(maps.Keys(byName)); !slices.Equal(got, []string{"lazy"}) {
		t.Fatalf("lazy index = %v", got)
	}
	lazy := byName["lazy"]
	if body, err := lazy.Load(); err == nil || body != "" {
		t.Fatal("load accepted an oversized body")
	}
	limitBody := strings.Repeat("x", werk.ToolOutputBytes)
	writeWerkSkill(t, filepath.Dir(path), "lazy", "a lazy skill", limitBody)
	assertWerkSkillBody(t, lazy, limitBody)
	body := "  preserve indentation\n"
	writeWerkSkill(t, filepath.Dir(path), "lazy", "a lazy skill", body)
	assertWerkSkillBody(t, lazy, body)

	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	writeWerkSkill(t, filepath.Dir(path), "lazy", "a replacement", "replacement content\n")
	if body, err := lazy.Load(); err == nil || body != "" {
		t.Fatal("load accepted a replacement file")
	}
}

func TestWerkDiscoverSkillsRejectsSymlinks(t *testing.T) {
	t.Parallel()
	spec, _, codex, _ := werkSkillFixture(t)
	root := filepath.Join(spec.Root, ".agents", "skills")
	outside := t.TempDir()
	outsidePath := writeWerkSkill(t, outside, "outside", "external skill", "must stay outside")
	path := writeWerkSkill(t, filepath.Join(root, "indexed"), "indexed", "an indexed skill", "original body")
	linkWerkSkillFixture(t, outside, filepath.Join(root, "linked-directory"))
	linkWerkSkillFixture(t, outsidePath, filepath.Join(root, "linked-file", "SKILL.md"))
	linkWerkSkillFixture(t, outside, filepath.Join(codex, "skills"))
	byName := werkSkillsByName(discoverWerkSkills(spec))
	if got := slices.Sorted(maps.Keys(byName)); !slices.Equal(got, []string{"indexed"}) {
		t.Fatalf("indexed symlink fixture = %v", got)
	}
	if err := os.Rename(filepath.Dir(path), filepath.Join(root, ".moved")); err != nil {
		t.Fatal(err)
	}
	linkWerkSkillFixture(t, outside, filepath.Dir(path))
	if body, err := byName["indexed"].Load(); err == nil || body != "" {
		t.Fatal("load accepted a symlink substituted for its parent directory")
	}
}

func werkSkillFixture(t *testing.T) (StartSpec, string, string, string) {
	t.Helper()
	base := t.TempDir()
	root, home := filepath.Join(base, "project"), filepath.Join(base, "home")
	codex, claude := filepath.Join(home, "codex-settings"), filepath.Join(home, "claude-settings")
	for _, dir := range []string{root, codex, claude} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return StartSpec{Root: root, Env: []string{"HOME=" + home, "USERPROFILE=" + home, "CODEX_HOME=" + codex, "CLAUDE_CONFIG_DIR=" + claude}}, home, codex, claude
}

func writeWerkSkill(t *testing.T, dir, name, description, body string) string {
	t.Helper()
	path := filepath.Join(dir, "SKILL.md")
	writeWerkSkillFixture(t, path, fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n%s", name, description, body))
	return path
}

func writeWerkSkillFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func linkWerkSkillFixture(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("creating a symlink: %v", err)
	}
}

func werkSkillsByName(skills []werk.Skill) map[string]werk.Skill {
	byName := make(map[string]werk.Skill, len(skills))
	for _, skill := range skills {
		byName[skill.Name] = skill
	}
	return byName
}

func assertWerkSkillBody(t *testing.T, skill werk.Skill, want string) {
	t.Helper()
	if skill.Load == nil {
		t.Fatal("missing indexed skill")
	}
	body, err := skill.Load()
	if err != nil || body != want {
		t.Errorf("load %q = %q, %v, want %q", skill.Name, body, err, want)
	}
}
