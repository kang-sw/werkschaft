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
	root := initRepo(t)

	// Normal feature commit (<= 50 paths) donates its touched path to its ticket.
	commitFixture(t, root, "2026-01-01",
		map[string]string{"internal/feature/a.go": "package feature\n"},
		"feat\n\n## AI Context\n- implemented 260110-feat-normal\n")
	writeFile(t, root, "ai-docs/tickets/ready/260110-feat-normal.md",
		"---\ntitle: normal\n---\n\n## Decisions\n\n- normal ticket decision\n")

	// High-fanout commit (> 50 paths) mentioning an unrelated ticket stem must
	// not donate its paths to that ticket's records, while its own commit
	// record still carries its paths.
	bulkFiles := make(map[string]string, highFanoutPaths+1)
	for i := 0; i <= highFanoutPaths; i++ {
		bulkFiles[fmt.Sprintf("bulk/file%02d.go", i)] = "package bulk\n"
	}
	commitFixture(t, root, "2026-01-02", bulkFiles,
		"sync\n\n## AI Context\n- bulk sync touching 260111-feat-unrelated\n")
	writeFile(t, root, "ai-docs/tickets/ready/260111-feat-unrelated.md",
		"---\ntitle: unrelated\n---\n\n## Decisions\n\n- unrelated ticket decision\n")

	// Normal feature commit path still matches its ticket's records.
	normalRes := query(t, root, Options{Paths: []string{"internal/feature/a.go"}})
	normalTexts := allRecordTexts(normalRes)
	if !normalTexts["normal ticket decision"] {
		t.Fatalf("expected normal ticket decision to match via commit path, got %v", normalTexts)
	}

	// Bulk file path matches the high-fanout commit record itself, but NOT the
	// unrelated ticket's records.
	bulkRes := query(t, root, Options{Paths: []string{"bulk/file00.go"}})
	bulkTexts := allRecordTexts(bulkRes)
	if !bulkTexts["bulk sync touching 260111-feat-unrelated"] {
		t.Fatalf("expected high-fanout commit record to retain its own paths, got %v", bulkTexts)
	}
	if bulkTexts["unrelated ticket decision"] {
		t.Fatalf("high-fanout commit polluted unrelated ticket paths: %v", bulkTexts)
	}
}
