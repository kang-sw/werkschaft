package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfspipe"
)

// Both routes enter callTool. In particular the inner route uses the real
// preflight, identity injection, dispatcher and response formatter.
func fsPipeIntegrationCall(t *testing.T, f *fsReadConfinementFixture, inner bool, args map[string]any) response {
	t.Helper()
	if inner {
		return f.do(t, f.siblingKey, "return ws.fs_pipe("+catalogLiteral(args)+");")
	}
	return f.call(t, "fs.pipe", args)
}

func fsPipeIntegrationValue(t *testing.T, resp response, inner bool) wsfspipe.Result {
	t.Helper()
	if !inner {
		return fsPipeAdapterValue(t, resp)
	}
	return fsPipeAdapterValue(t, toolJSONResponse(json.RawMessage("1"), fsPipeIntegrationReturn(t, resp), nil))
}

func fsPipeIntegrationReturn(t *testing.T, resp response) map[string]any {
	t.Helper()
	if responseIsError(resp) {
		t.Fatalf("unexpected inner refusal: %s", doResponseText(resp))
	}
	payload, _ := fsReadConfinementBlocks(t, resp)
	if len(payload) != 1 {
		t.Fatalf("inner value blocks: %+v", payload)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(fsReadConfinementReturn(payload[0].Text)), &value); err != nil {
		t.Fatalf("inner value JSON: %v; %s", err, payload[0].Text)
	}
	return value
}

func newFSPipeIntegrationFixture(t *testing.T) *fsReadConfinementFixture {
	t.Helper()
	f := newFSReadConfinementFixture(t)
	setFSPipeSurfaceEnabled(t, f.s, f.key, "true")
	return f
}

func TestFSPipeMatrixDefaultAndLeadCeiling(t *testing.T) {
	for _, codeMode := range []bool{false, true} {
		for _, allowed := range []string{"", "do,doc,fs.read"} {
			t.Run(fmt.Sprintf("code=%v/restricted=%v", codeMode, allowed != ""), func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				rec, _ := f.reader.RecordByReplyID(f.s.conversation)
				rec.Lead, rec.Parent = true, nil
				f.reader.Set(rec)
				f.s.env = newProcEnv(append(f.s.environ(), envAllowedTools+"="+allowed))
				if codeMode {
					enableCatalogMode(t, f.s, f.key)
				} else {
					ordinaryToolInventory(t, f.s)
				}
				entry, found := f.s.lookupSession(f.key)
				defaultList := catalogSnapshot(t, f.s.filteredTools())
				defaultCatalog, defaultHash, defaultSurface := f.s.codeModeCatalog(f.key, entry, found)
				for _, inner := range []bool{false, true} {
					resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": "true"})
					if !responseIsError(resp) {
						t.Fatal("absent opt-in admitted execution")
					}
				}
				for _, enabled := range []bool{false, true, false} {
					setFSPipeSurfaceEnabled(t, f.s, f.key, fmt.Sprint(enabled))
					want := enabled && allowed == ""
					alias := f.s.connectionDescriptor().aliases.advertised(wsagent.FSPipeTool)
					if codeModeListedNames(t, f.s)[alias] != want {
						t.Fatal("lead projection widened the launch ceiling or ignored the gate")
					}
					if !enabled {
						catalog, hash, surface := f.s.codeModeCatalog(f.key, entry, found)
						if defaultList != catalogSnapshot(t, f.s.filteredTools()) || defaultCatalog != catalog || defaultHash != hash || defaultSurface != surface {
							t.Fatal("absent default and explicit false have different projections")
						}
					}
					var results []wsfspipe.Result
					for _, inner := range []bool{false, true} {
						resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": "printf lead; false"})
						if responseIsError(resp) == want {
							t.Fatalf("lead ceiling live=%v inner=%v: %s", enabled, inner, doResponseText(resp))
						}
						if want {
							results = append(results, fsPipeIntegrationValue(t, resp, inner))
						}
					}
					if want && (!reflect.DeepEqual(results[0], results[1]) || results[0].Stdout != "lead" || results[0].ExitCode == 0) {
						t.Fatalf("direct/inner fixed runtime value parity: %+v", results)
					}
				}
			})
		}
	}
}
