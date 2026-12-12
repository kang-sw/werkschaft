package wsdoc

import (
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"io/fs"
	"strings"
	"testing"
)

func TestReadBootstrapTemplates(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	skills, err := wsrsrc.PackageSkills("ws")
	if err != nil {
		t.Fatal(err)
	}
	for stem, file := range map[string]string{
		"lead-bootstrap-agents-template": "AGENTS.template.md",
		"lead-bootstrap-workflow":        "WORKFLOW.md",
	} {
		want, err := fs.ReadFile(skills, "lead-bootstrap/"+file)
		if err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"", ".md"} {
			got, err := ReadInfraForPackage(stem+suffix, "ws")
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s: content changed", stem+suffix)
			}
		}
		_, err = ReadInfraForPackage("unknown-bootstrap-template", "ws")
		if err == nil || !strings.Contains(err.Error(), stem) {
			t.Errorf("unknown-name diagnostic lacks %s: %v", stem, err)
		}
	}
}
