package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestWhiteboardExplorerShippedPrompt(t *testing.T) {
	t.Parallel()

	resources := os.DirFS(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	pb, err := wsrsrc.LoadFS(resources, "whiteboard-explore", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pb.Meta.TierRole != "whiteboard-explore" || pb.Meta.TierParent != "explore:*" || pb.Meta.Tier != "small" || pb.Meta.Role != "leaf" {
		t.Fatalf("metadata = %+v", pb.Meta)
	}
	s := newTestServerWithHarness(t, "claude")
	body, _, err := printPlaybook(s, resources, "whiteboard-explore", nil, isolatedPlaybookConfigOptions(t), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "{{.") {
		t.Fatal("unrendered template")
	}
	last := -1
	for _, heading := range []string{"## Summary", "## Recommended whiteboard.query commands", "## Gaps / Unread images"} {
		// The output contract lists the headings; earlier references are allowed.
		pos := strings.LastIndex(body, heading)
		if pos <= last {
			t.Fatalf("missing or unordered heading %q", heading)
		}
		last = pos
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", "whiteboard-explore", "whiteboard-explore.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	identifier := regexp.MustCompile("`([a-z][a-z_]*)`")
	for _, section := range []struct{ tool, start, end string }{
		{"whiteboard.query", "## Query grammar", "## Referenced file reads"},
		{"whiteboard.read_referenced", "- **Arguments & paging:**", "- **Images & truncation:**"},
	} {
		_, part, ok := strings.Cut(text, section.start)
		if !ok {
			t.Fatal(section.start)
		}
		part, _, ok = strings.Cut(part, section.end)
		if !ok {
			t.Fatal(section.end)
		}
		schema := toolInputSchema(section.tool)
		props := schema["properties"].(map[string]any)
		// Bare enum literals in prose (such as the default open status) are values.
		// Boolean literals and the prose default status are values, not arguments.
		values := map[string]bool{"true": true, "false": true, "open": true}
		var visit func(any)
		visit = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				for k, child := range x {
					if k == "enum" {
						if a, ok := child.([]any); ok {
							for _, e := range a {
								if s, ok := e.(string); ok {
									values[s] = true
								}
							}
						}
					}
					visit(child)
				}
			case []any:
				for _, child := range x {
					visit(child)
				}
			}
		}
		visit(schema)
		matches := identifier.FindAllStringSubmatch(part, -1)
		if len(matches) == 0 {
			t.Fatal("no grammar arguments found")
		}
		for _, match := range matches {
			if _, ok := props[match[1]]; !ok && !values[match[1]] {
				t.Errorf("%s grammar names unknown argument %s", section.tool, match[1])
			}
		}
	}
}
