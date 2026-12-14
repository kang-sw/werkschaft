package wsrationale

import (
	"fmt"
	"reflect"
	"testing"
)

func TestTicketBodyPathsHygiene(t *testing.T) {
	cases := []struct {
		name  string
		token string
		want  []string
	}{
		// Rejects
		{name: "version_prerelease", token: "lib/pkg@v1.0-beta.1/index.js"},
		{name: "version_range", token: "pkg@^2/index.js"},
		{name: "npm_scoped_version_pixiv", token: "@pixiv/three-vrm@3.6.0"},
		{name: "npm_scoped_version", token: "@scope/pkg@1.5.2"},
		{name: "pkg_version_segment", token: "pkg@1.2.3/index.js"},
		{name: "shell_command", token: "node scripts/foo.mjs"},
		{name: "quoted_shell_command", token: `"node scripts/foo.mjs"`},
		{name: "flag_assignment", token: "--out=a/b.js"},
		{name: "url", token: "https://x.io/a/b.js"},
		{name: "placeholder_root", token: "<id>/file.json"},
		{name: "placeholder_leaf", token: ".werkschaft/mcp/<id>.json"},
		{name: "numeric_extension", token: "track/0.56"},
		{name: "glob_star", token: "a/*.go"},
		{name: "home_tilde", token: "~/x/y.md"},
		{name: "metachar_semicolon", token: "a/b;c.go"},
		{name: "metachar_pipe", token: "a/b|c.go"},
		{name: "metachar_amp", token: "a/b&c.go"},
		{name: "metachar_single_quote", token: "a/'b'.go"},
		{name: "metachar_question", token: "a/b?.go"},
		{name: "metachar_braces", token: "a/{b}.go"},

		// Keeps
		{name: "retina_asset", token: "assets/icon@2x.png", want: []string{"assets/icon@2x.png"}},
		{name: "embedded_at", token: "src/user@host.go", want: []string{"src/user@host.go"}},
		{name: "plain_repo_path", token: "internal/a/b.go", want: []string{"internal/a/b.go"}},
		{name: "line_anchor_stripped", token: "docs/x.md#L10-L20", want: []string{"docs/x.md"}},
		{name: "framework_bracket_route", token: "app/[id]/page.tsx", want: []string{"app/[id]/page.tsx"}},
		{name: "framework_group_route", token: "app/(marketing)/layout.tsx", want: []string{"app/(marketing)/layout.tsx"}},
		{name: "framework_slot_route", token: "app/@modal/page.tsx", want: []string{"app/@modal/page.tsx"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf("See `%s` for details.\n", tc.token)
			got := ticketBodyPaths(body)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ticketBodyPaths(%q) = %v, want %v", tc.token, got, tc.want)
			}
		})
	}
}

func TestHighFanoutCommitDoesNotPolluteStemCommitPaths(t *testing.T) {
	for _, tc := range []struct {
		count   int
		donates bool
	}{{50, true}, {51, false}, {276, false}} {
		t.Run(fmt.Sprint(tc.count), func(t *testing.T) {
			root := initRepo(t)
			args := []string{"add", "--"}
			for i := 0; i < tc.count; i++ {
				path := fmt.Sprintf("bulk/file%03d.go", i)
				writeFile(t, root, path, "package bulk\n")
				args = append(args, path)
			}
			runGit(t, root, args...)
			runGit(t, root, "commit", "-m", "sync\n\n## AI Context\n- bulk sync touching 260111-feat-other\n")
			writeFile(t, root, "ai-docs/tickets/ready/260111-feat-other.md",
				"---\ntitle: other\n---\n\n## Decisions\n\n- ticket decision\n")

			res := query(t, root, Options{Paths: []string{"bulk/file000.go"}})
			texts := allRecordTexts(res)
			if !texts["bulk sync touching 260111-feat-other"] || texts["ticket decision"] != tc.donates {
				t.Fatalf("%d paths: direct commit missing or wrong ticket inheritance: %v", tc.count, texts)
			}
			for _, r := range pageRecords(res) {
				if r.Kind == "commit" && len(r.Paths) != tc.count {
					t.Fatalf("commit has %d paths, want %d", len(r.Paths), tc.count)
				}
			}
		})
	}
}
