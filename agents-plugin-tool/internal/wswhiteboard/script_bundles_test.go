package wswhiteboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScriptBundlesExposeServingParts(t *testing.T) {
	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"form", "answers", "doc-frame", "viewer"} {
		parts, ok := bundles[name]
		if !ok || len(parts) == 0 {
			t.Errorf("bundle %q is missing or empty", name)
		}
	}
	root := manifestModuleRoot(t)
	for name, parts := range bundles {
		for i, part := range parts {
			if part.Body == "" {
				t.Errorf("bundle %q part %d is empty", name, i)
			}
			if part.File == "" {
				continue
			}
			if strings.HasSuffix(part.File, ".mjs") {
				t.Errorf("bundle %q includes generated module %q", name, part.File)
			}
			if !strings.HasPrefix(part.File, "internal/wswhiteboard/assets/") && !strings.HasPrefix(part.File, "internal/wsdashboard/assets/") {
				t.Errorf("bundle %q has non-module path %q", name, part.File)
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, part.File))
			if err != nil {
				t.Errorf("bundle %q part %q is not an authored source: %v", name, part.File, err)
			} else if string(raw) != part.Body {
				t.Errorf("bundle %q part %q body differs from authored source", name, part.File)
			}
		}
	}
}

func TestAnswersBundleMatchesPageAssetsAndAttributesPopupFragments(t *testing.T) {
	bundles, err := ScriptBundles()
	if err != nil {
		t.Fatal(err)
	}
	parts, ok := bundles["answers"]
	if !ok {
		t.Fatal(`ScriptBundles()["answers"] is missing`)
	}
	wantCount := 1 + 1 + len(boardPopupComposerFiles) + 1 + len(topicReplyBarFiles)
	if len(parts) != wantCount {
		t.Fatalf("answers bundle has %d parts, want %d", len(parts), wantCount)
	}
	checkPart := func(idx int, wantFile string, wantBody string) {
		t.Helper()
		got := parts[idx]
		if got.File != wantFile {
			t.Errorf("part[%d].File = %q, want %q", idx, got.File, wantFile)
		}
		if got.Body != wantBody {
			t.Errorf("part[%d].Body differs from expected (%d vs %d bytes)", idx, len(got.Body), len(wantBody))
		}
	}
	answersRaw, err := embeddedAsset("answers.js")
	if err != nil {
		t.Fatal(err)
	}
	checkPart(0, "internal/wswhiteboard/assets/answers.js", string(answersRaw))
	checkPart(1, "", "\n;\n")
	for i, name := range boardPopupComposerFiles {
		raw, err := embeddedAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		checkPart(2+i, "internal/wswhiteboard/assets/"+name, string(raw))
	}
	sepIdx := 2 + len(boardPopupComposerFiles)
	checkPart(sepIdx, "", "\n;\n")
	for i, name := range topicReplyBarFiles {
		raw, err := embeddedAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		checkPart(sepIdx+1+i, "internal/wswhiteboard/assets/"+name, string(raw))
	}

	var assembled strings.Builder
	for _, part := range parts {
		assembled.WriteString(part.Body)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assembled.String() != string(assets.AnswersScript) {
		t.Fatalf("assembled answers bundle (%d bytes) differs from PageAssets().AnswersScript (%d bytes)", assembled.Len(), len(assets.AnswersScript))
	}
}

func TestTopicReplyBarIncludesAllEmbeddedFragmentsAndAssemblesByteIdentically(t *testing.T) {
	assertCompleteFragmentAssembly(t, "assets/topic-reply-bar-*.js", "topic-reply-bar.js", topicReplyBarFiles)
}

func manifestModuleRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("go.mod not found")
		}
		root = parent
	}
}
