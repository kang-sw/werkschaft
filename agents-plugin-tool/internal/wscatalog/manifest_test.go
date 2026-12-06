package wscatalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeBundleFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", full, err)
	}
	return full
}

func makeBundleDir(t *testing.T, root, rel string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(full, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", full, err)
	}
	return full
}

func mustSymlink(t *testing.T, target, linkPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", linkPath, err)
	}
	if err := os.Symlink(target, linkPath); err != nil {
		t.Skipf("symlinks unavailable in this environment: %v", err)
	}
}

func TestParseManifestCompositeAndCustomPaths(t *testing.T) {
	bundle := t.TempDir()
	writeBundleFile(t, bundle, "skills/alpha/SKILL.md", "# Alpha\n")
	writeBundleFile(t, bundle, "custom/nested/beta/SKILL.md", "# Beta\n")
	writeBundleFile(t, bundle, "agents/reviewer.md", "# Reviewer\n")
	writeBundleFile(t, bundle, "prompts/thing.md", "# Custom agent prompt\n")
	writeBundleFile(t, bundle, "mcp/srv.json", `{"transport":"http","url":"https://example.com/mcp"}`)
	writeBundleFile(t, bundle, "servers/db.json", `{"transport":"http","url":"https://example.com/db"}`)
	makeBundleDir(t, bundle, "avatars/pet")
	makeBundleDir(t, bundle, "shaders/midwater")
	makeBundleDir(t, bundle, "extensions/ext1")

	raw := []byte(`{
		"schema": "ws-package/v1",
		"id": "my-bundle_01",
		"version": "1.2.3-rc.1",
		"name": "My Bundle",
		"description": "Line one\n\tindented line two",
		"homepage": "https://example.com/my-bundle",
		"tier": "asset",
		"effective_tier": "asset",
		"provenance": "bundled",
		"unknown_extra": {"nested": [1, 2, 3]},
		"contributions": {
			"skills": ["skills/alpha", "custom/nested/beta"],
			"agents": ["agents/reviewer.md", "prompts/thing.md"],
			"mcp": ["mcp/srv.json", "servers/db.json"],
			"avatars": ["avatars/pet"],
			"shaders": ["shaders/midwater"],
			"extensions": ["extensions/ext1"]
		}
	}`)

	m, err := ParseManifest(raw, bundle)
	if err != nil {
		t.Fatalf("ParseManifest returned unexpected error: %v", err)
	}
	if m.Schema != "ws-package/v1" || m.ID != "my-bundle_01" || m.Version != "1.2.3-rc.1" {
		t.Fatalf("unexpected metadata: %+v", m)
	}
	if m.Name != "My Bundle" || m.Homepage != "https://example.com/my-bundle" {
		t.Fatalf("unexpected optional metadata: %+v", m)
	}
	if got := m.EffectiveTier(); got != Executable {
		t.Fatalf("EffectiveTier() = %q, want %q (must ignore author-supplied tier)", got, Executable)
	}
	if len(m.Contributions[Agents]) != 2 || m.Contributions[Agents][1] != "prompts/thing.md" {
		t.Fatalf("unexpected agents contributions: %v", m.Contributions[Agents])
	}

	// JSON tags match ticket field names.
	encoded, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("json.Marshal(Manifest): %v", err)
	}
	var roundTrip map[string]any
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	for _, key := range []string{"schema", "id", "version", "name", "description", "homepage", "contributions"} {
		if _, ok := roundTrip[key]; !ok {
			t.Fatalf("marshaled manifest missing JSON field %q: %s", key, string(encoded))
		}
	}
	for _, forbidden := range []string{"tier", "effective_tier", "provenance"} {
		if _, ok := roundTrip[forbidden]; ok {
			t.Fatalf("marshaled manifest unexpectedly emitted %q: %s", forbidden, string(encoded))
		}
	}
}

func TestManifestEffectiveTier(t *testing.T) {
	cases := []struct {
		name string
		m    Manifest
		want Tier
	}{
		{
			name: "empty defaults to asset",
			m:    Manifest{},
			want: Asset,
		},
		{
			name: "empty slices ignored",
			m:    Manifest{Contributions: map[Kind][]string{MCP: {}, Skills: {}}},
			want: Asset,
		},
		{
			name: "avatars and shaders stay asset",
			m:    Manifest{Contributions: map[Kind][]string{Avatars: {"avatars/a"}, Shaders: {"shaders/s"}}},
			want: Asset,
		},
		{
			name: "skills elevate asset to declarative",
			m:    Manifest{Contributions: map[Kind][]string{Avatars: {"avatars/a"}, Skills: {"skills/s"}, MCP: {}}},
			want: Declarative,
		},
		{
			name: "agents elevate asset to declarative",
			m:    Manifest{Contributions: map[Kind][]string{Shaders: {"shaders/s"}, Agents: {"agents/a.md"}}},
			want: Declarative,
		},
		{
			name: "mcp elevates to executable",
			m:    Manifest{Contributions: map[Kind][]string{Skills: {"skills/s"}, MCP: {"mcp/s.json"}}},
			want: Executable,
		},
		{
			name: "extensions elevate to executable",
			m:    Manifest{Contributions: map[Kind][]string{Avatars: {"avatars/a"}, Extensions: {"extensions/e"}}},
			want: Executable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.m.EffectiveTier(); got != tc.want {
				t.Fatalf("EffectiveTier() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseManifestValidationErrors(t *testing.T) {
	bundle := t.TempDir()
	writeBundleFile(t, bundle, "skills/s1/SKILL.md", "# S1\n")
	writeBundleFile(t, bundle, "agents/a1.md", "# A1\n")
	writeBundleFile(t, bundle, "mcp/m1.json", `{}`)
	makeBundleDir(t, bundle, "avatars/v1")

	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"invalid utf8", "\xff\xfe"},
		{"json null", "null"},
		{"json array", "[]"},
		{"trailing token", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0"} {}`},
		{"duplicate key", `{"schema":"ws-package/v1","id":"pkg","id":"pkg2","version":"1.0.0"}`},
		{"missing schema", `{"id":"pkg","version":"1.0.0"}`},
		{"wrong schema", `{"schema":"ws-package/v2","id":"pkg","version":"1.0.0"}`},
		{"missing id", `{"schema":"ws-package/v1","version":"1.0.0"}`},
		{"uppercase id", `{"schema":"ws-package/v1","id":"BadPkg","version":"1.0.0"}`},
		{"dot in id", `{"schema":"ws-package/v1","id":"bad.pkg","version":"1.0.0"}`},
		{"slash in id", `{"schema":"ws-package/v1","id":"bad/pkg","version":"1.0.0"}`},
		{"reserved device id", `{"schema":"ws-package/v1","id":"nul","version":"1.0.0"}`},
		{"missing version", `{"schema":"ws-package/v1","id":"pkg"}`},
		{"whitespace version", `{"schema":"ws-package/v1","id":"pkg","version":"   "}`},
		{"control char in name", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0","name":"bad\u0007"}`},
		{"javascript homepage", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0","homepage":"javascript:alert(1)"}`},
		{"homepage with creds", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0","homepage":"https://u:p@example.com"}`},
		{"unknown contribution kind", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0","contributions":{"plugins":["avatars/v1"]}}`},
		{"duplicate contribution path", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0","contributions":{"agents":["agents/a1.md","agents/a1.md"]}}`},
		{"missing contribution", `{"schema":"ws-package/v1","id":"pkg","version":"1.0.0","contributions":{"agents":["agents/missing.md"]}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(tc.raw), bundle); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestParseManifestShapeChecks(t *testing.T) {
	bundle := t.TempDir()
	writeBundleFile(t, bundle, "skills/dir-no-skill/README.md", "nope\n")
	writeBundleFile(t, bundle, "skills/as-file", "not a dir\n")
	makeBundleDir(t, bundle, "skills/skill-md-is-dir/SKILL.md")
	makeBundleDir(t, bundle, "agents/as-dir.md")
	writeBundleFile(t, bundle, "agents/wrong.txt", "nope\n")
	writeBundleFile(t, bundle, "agents/.md", "empty stem\n")
	makeBundleDir(t, bundle, "mcp/as-dir.json")
	writeBundleFile(t, bundle, "mcp/wrong.yaml", "nope\n")
	writeBundleFile(t, bundle, "mcp/.json", "{}")
	writeBundleFile(t, bundle, "avatars/file.vrm", "file\n")
	writeBundleFile(t, bundle, "shaders/file.glsl", "file\n")
	writeBundleFile(t, bundle, "extensions/file.py", "file\n")

	cases := []struct {
		name string
		kind Kind
		rel  string
	}{
		{"skill missing SKILL.md", Skills, "skills/dir-no-skill"},
		{"skill path is file", Skills, "skills/as-file"},
		{"skill SKILL.md is dir", Skills, "skills/skill-md-is-dir"},
		{"agent is dir", Agents, "agents/as-dir.md"},
		{"agent non-md", Agents, "agents/wrong.txt"},
		{"agent empty stem", Agents, "agents/.md"},
		{"mcp is dir", MCP, "mcp/as-dir.json"},
		{"mcp non-json", MCP, "mcp/wrong.yaml"},
		{"mcp empty stem", MCP, "mcp/.json"},
		{"avatar is file", Avatars, "avatars/file.vrm"},
		{"shader is file", Shaders, "shaders/file.glsl"},
		{"extension is file", Extensions, "extensions/file.py"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(Manifest{
				Schema:        "ws-package/v1",
				ID:            "shape-test",
				Version:       "1.0.0",
				Contributions: map[Kind][]string{tc.kind: {tc.rel}},
			})
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if _, err := ParseManifest(raw, bundle); err == nil {
				t.Fatalf("expected shape error for %s (%s: %s), got nil", tc.name, tc.kind, tc.rel)
			}
		})
	}
}

func TestContainedPathAndParseManifestRejectEscapes(t *testing.T) {
	base := t.TempDir()
	allowedScope := makeBundleDir(t, base, "scope")
	bundle := makeBundleDir(t, allowedScope, "bundle")
	outside := makeBundleDir(t, base, "outside")

	writeBundleFile(t, bundle, "agents/real.md", "# Real\n")
	writeBundleFile(t, bundle, "skills/real/SKILL.md", "# Skill\n")
	writeBundleFile(t, outside, "secret.md", "# Secret\n")
	writeBundleFile(t, outside, "ext-skill/SKILL.md", "# Outside skill\n")
	writeBundleFile(t, outside, "ext-mcp.json", `{}`)
	makeBundleDir(t, outside, "ext-avatar")

	// Lexical escapes
	lexicalBad := []string{
		"",
		"   ",
		".",
		"..",
		"../outside/secret.md",
		"agents/../../outside/secret.md",
		"./agents/real.md",
		"agents//real.md",
		"agents/real.md/",
		"/etc/passwd",
		`agents\real.md`,
		"C:agents/real.md",
		"C:/agents/real.md",
		".git/config",
		"agents/con.md",
		"agents/real.md.",
		"agents/real.md\x00",
	}
	for _, rel := range lexicalBad {
		if _, err := containedPath(bundle, rel); err == nil {
			t.Fatalf("containedPath(%q) succeeded, want lexical rejection", rel)
		}
	}

	// Symlink escapes inside bundle
	mustSymlink(t, filepath.Join(outside, "secret.md"), filepath.Join(bundle, "agents", "escape.md"))
	mustSymlink(t, filepath.Join(outside, "ext-skill"), filepath.Join(bundle, "skills", "escape-skill"))
	mustSymlink(t, filepath.Join(outside, "ext-mcp.json"), filepath.Join(bundle, "mcp", "escape.json"))
	mustSymlink(t, filepath.Join(outside, "ext-avatar"), filepath.Join(bundle, "avatars", "escape-avatar"))
	mustSymlink(t, filepath.Join(outside, "secret.md"), filepath.Join(bundle, "skills", "sneaky", "SKILL.md"))
	mustSymlink(t, "..", filepath.Join(bundle, "avatars", "to-bundle-root"))
	mustSymlink(t, string(filepath.Separator), filepath.Join(bundle, "avatars", "to-fs-root"))
	mustSymlink(t, filepath.Join(bundle, "agents", "does-not-exist.md"), filepath.Join(bundle, "agents", "dangling.md"))

	// Intermediate symlink escapes outside then bounces back inside bundle.
	mustSymlink(t, outside, filepath.Join(bundle, "bounce"))
	mustSymlink(t, filepath.Join(bundle, "agents"), filepath.Join(outside, "back"))

	symlinkCases := []struct {
		name string
		kind Kind
		rel  string
	}{
		{"child agent symlink escape", Agents, "agents/escape.md"},
		{"child skill symlink escape", Skills, "skills/escape-skill"},
		{"child mcp symlink escape", MCP, "mcp/escape.json"},
		{"child avatar symlink escape", Avatars, "avatars/escape-avatar"},
		{"skill SKILL.md symlink escape", Skills, "skills/sneaky"},
		{"symlink to bundle root", Avatars, "avatars/to-bundle-root"},
		{"symlink to filesystem root", Avatars, "avatars/to-fs-root"},
		{"dangling symlink", Agents, "agents/dangling.md"},
		{"bounce symlink outside then back", Agents, "bounce/back/real.md"},
	}

	for _, tc := range symlinkCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := containedPath(bundle, tc.rel); err == nil && tc.name != "skill SKILL.md symlink escape" {
				t.Fatalf("containedPath(%q) succeeded, want symlink rejection", tc.rel)
			}
			raw, err := json.Marshal(Manifest{
				Schema:        "ws-package/v1",
				ID:            "escape-test",
				Version:       "1.0.0",
				Contributions: map[Kind][]string{tc.kind: {tc.rel}},
			})
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if _, err := ParseManifest(raw, bundle); err == nil {
				t.Fatalf("ParseManifest accepted %s (%s)", tc.name, tc.rel)
			}
		})
	}

	// Root symlink escaping allowedScope must be rejected by containedPath.
	mustSymlink(t, outside, filepath.Join(allowedScope, "escaped-root"))
	if _, err := containedPath(allowedScope, "escaped-root"); err == nil {
		t.Fatalf("containedPath accepted root symlink escaping allowedScope")
	}

	// Internal symlink staying strictly inside bundle succeeds.
	mustSymlink(t, "real.md", filepath.Join(bundle, "agents", "alias.md"))
	got, err := containedPath(bundle, "agents/alias.md")
	if err != nil {
		t.Fatalf("internal symlink rejected: %v", err)
	}
	wantReal, err := filepath.EvalSymlinks(filepath.Join(bundle, "agents", "real.md"))
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	if got != wantReal {
		t.Fatalf("containedPath = %q, want %q", got, wantReal)
	}
	// Duplicate resolved target via internal alias must be rejected in ParseManifest.
	dupRaw, _ := json.Marshal(Manifest{
		Schema:        "ws-package/v1",
		ID:            "dup-alias",
		Version:       "1.0.0",
		Contributions: map[Kind][]string{Agents: {"agents/real.md", "agents/alias.md"}},
	})
	if _, err := ParseManifest(dupRaw, bundle); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate target error for alias, got: %v", err)
	}
}
