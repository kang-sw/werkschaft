package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

type warningStudioHost struct {
	fakeStudioHost
	warnings []string
}

func (f *warningStudioHost) CompanionStudioUnpack(replyID, ref, key, sentinel string, overwrite bool) (wsdashboard.CompanionStudioUnpackResult, error) {
	result, err := f.fakeStudioHost.CompanionStudioUnpack(replyID, ref, key, sentinel, overwrite)
	result.Warnings = slices.Clone(f.warnings)
	return result, err
}

func (f *warningStudioHost) CompanionStudioInspect(replyID string) (wsdashboard.CompanionStudioInspect, error) {
	result, err := f.fakeStudioHost.CompanionStudioInspect(replyID)
	result.Warnings = slices.Clone(f.warnings)
	return result, err
}

// The dashboard tests exercise real validation, unpack/sync, and exact stored
// bytes. This boundary test verifies both MCP response formats retain those
// host warnings, including through the explicit text formatters.
func TestStudioClipWarningsResponses(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	key := mintCompanionTestKey(t, NewServer(root, "test"), root, CompanionRoleRigStudio)
	host := &warningStudioHost{warnings: []string{
		"unknown header field \"future_header\"; ignored",
		"steps[0]: unknown opcode \"future_move\"; step ignored",
		"steps[1]: unknown option \"future_option\" for bone; ignored",
	}}
	s := hostedStudioServer(t, root, key, wsagent.BackendCodex, host)
	for _, tool := range []string{"studio.unpack", "studio.inspect"} {
		for _, format := range []string{"", "json"} {
			t.Run(tool+"/"+format, func(t *testing.T) {
				args := map[string]any{"format": format}
				if tool == "studio.unpack" {
					args["ref"], args["target_key"] = "std:motion/nod", "mine"
				}
				text, failed := rigStudioCallTool(t, s, tool, args)
				if failed {
					t.Fatal(text)
				}
				if format == "json" {
					var result struct{ Warnings []string }
					if err := json.Unmarshal([]byte(text), &result); err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(result.Warnings, host.warnings) {
						t.Fatalf("warnings = %q", result.Warnings)
					}
				} else {
					if !strings.Contains(text, "\nwarnings: "+strings.Join(host.warnings, "; ")) {
						t.Fatalf("missing warnings: %s", text)
					}
				}
			})
		}
	}
	host.warnings = nil
	for _, tool := range []string{"studio.unpack", "studio.inspect"} {
		args := map[string]any{"format": "json"}
		if tool == "studio.unpack" {
			args["ref"] = "std:motion/nod"
		}
		text, failed := rigStudioCallTool(t, s, tool, args)
		if failed || strings.Contains(text, "\"warnings\"") {
			t.Fatalf("empty warnings should be omitted: %v %s", failed, text)
		}
	}
}
