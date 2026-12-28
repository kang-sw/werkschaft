package wsdashboard

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdoc"
)

// TestCompanionPackAuthoringGuideIsSingleSource: the accessor infra.read uses,
// the embedded file, and the HTTP route all give the same bytes.
func TestCompanionPackAuthoringGuideIsSingleSource(t *testing.T) {
	guide, err := CompanionPackAuthoringGuide()
	if err != nil {
		t.Fatal(err)
	}
	if embedded := companionAuthoringDoc(t, "guide.md"); guide == "" || guide != embedded {
		t.Fatalf("accessor returns %d bytes, the embedded guide has %d", len(guide), len(embedded))
	}
	d := authFixture(t)
	d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: t.TempDir()}}
	w := companionTestRequest(d, authCookie(t, d), http.MethodGet, companionAuthoringGuideRoute, "")
	if w.Code != http.StatusOK || w.Body.String() != guide {
		t.Fatalf("GET %s: %d, %d bytes, want the accessor's %d", companionAuthoringGuideRoute, w.Code, w.Body.Len(), len(guide))
	}
}

// TestCompanionBrainPromptRoutesSelfKnowledge: the rules part of a real Brain
// prompt names readable guides, the lookup tools, and openable Settings pages,
// and never the stage tools the Brain is denied.
func TestCompanionBrainPromptRoutesSelfKnowledge(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	for _, lang := range []string{"", "Korean"} {
		prompt := BuildCompanionBrainSystemPrompt(CharacteristicSheet{Name: "Aria"}, lang, "user: hi")
		head, _, ok := splitCompanionBrainPromptHead(prompt)
		if !ok {
			t.Fatal("the prompt head does not verify")
		}
		// The user-authored sheet follows the rules and proves nothing.
		rules, _, ok := strings.Cut(head, "<<<CHARACTERISTIC_SHEET>>>")
		if !ok {
			t.Fatal("the prompt head has no sheet block")
		}

		for _, id := range []string{
			"ws/infra.read", "ws/doc", "ws/config.list", "ws/config.get", "ws/config.tune", "ws/agent.spawn_playbook", "daemon.ui",
			"wsflow-guide:small", "wsflow-guide-werkschaft-product", "wsflow-guide-companion-and-vrm", "companion-pack-authoring-guide",
		} {
			if !strings.Contains(rules, "`"+id+"`") {
				t.Errorf("lang %q: rules lack `%s`", lang, id)
			}
		}
		sections := AllowedUISettingsSections()
		for _, id := range []string{"companion_avatars", "companion", "companion_soul", "appearance", "scenery"} {
			if !strings.Contains(rules, "`"+id+"`") || !slices.Contains(sections, id) {
				t.Errorf("lang %q: Settings section %s is not named or cannot be opened", lang, id)
			}
		}
		for _, stem := range regexp.MustCompile("`(wsflow-guide-[a-z-]+)`").FindAllStringSubmatch(rules, -1) {
			if _, err := wsdoc.ReadInfraForPackage(stem[1], "wsflow"); err != nil {
				t.Errorf("the prompt names unreadable guide %s: %v", stem[1], err)
			}
		}
		for _, tool := range []string{"companion.face", "companion.motion", "companion.speak"} {
			if strings.Contains(rules, tool) {
				t.Errorf("lang %q: rules name denied tool %s", lang, tool)
			}
		}
		if leak := regexp.MustCompile(`ai-docs/|agents-plugin|\b\d{6}-(feat|bug|refactor|chore|research|epic)-`).FindString(rules); leak != "" {
			t.Errorf("lang %q: rules carry repository reference %q", lang, leak)
		}
	}
}
