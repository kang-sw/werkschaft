package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestGuideSurfacesFollowManifest(t *testing.T) {
	t.Parallel()

	root := buildTestRsrcTree(t, map[string]string{
		"guide-render/guide-render.md":                 "---\nkind: render\n---\n{{.GuideIndex}}",
		"lead-workflow-manual/lead-workflow-manual.md": "---\nkind: print\n---\n{{.GuideTopics}}",
	})
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(s.Close)
	s.observeHarness("test", "claude")
	opts := isolatedPlaybookConfigOptions(t)
	worktree := initGitRepo(t)
	for _, stems := range [][]string{{"alpha"}, {"alpha", "beta"}, {"beta"}, {}} {
		for _, stem := range []string{"alpha", "beta"} {
			path := filepath.Join(root, stem+".md")
			found := false
			for _, want := range stems {
				if stem == want {
					found = true
				}
			}
			if found {
				writeTestFile(t, root, stem+".md", "---\nguide_summary: Help\n---\nUse config.list.\n")
			} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		manifest, err := wsrsrc.GenerateManifest(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := wsrsrc.WriteManifest(root, manifest); err != nil {
			t.Fatal(err)
		}
		path, _, err := renderPlaybook(s, os.DirFS(root), worktree, "guide-render", nil, opts, "", "", "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body, _, err := printPlaybook(s, os.DirFS(root), "lead-workflow-manual", nil, opts, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, surface := range []string{string(data), body} {
			if strings.Contains(surface, "{{.") {
				t.Fatalf("unresolved: %q", surface)
			}
			for _, stem := range []string{"alpha", "beta"} {
				want := false
				for _, present := range stems {
					if present == stem {
						want = true
					}
				}
				if strings.Contains(surface, stem) != want {
					t.Fatalf("stems %v: %q", stems, surface)
				}
			}
		}
	}
}

func TestShippedGuideDocumentsLoadWithoutVars(t *testing.T) {
	t.Parallel()

	root := os.DirFS(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	topics, err := wsrsrc.GuideTopics(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range topics {
		t.Run(topic.Stem, func(t *testing.T) {
			// ReadInfraForPackage uses exactly this substitution-free loading seam.
			pb, err := wsrsrc.LoadFS(root, topic.Stem, "", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(pb.Body, "{{.") || strings.Contains(pb.Body, "guide_summary:") {
				t.Fatalf("unresolved guide: %q", pb.Body)
			}
		})
	}
}
