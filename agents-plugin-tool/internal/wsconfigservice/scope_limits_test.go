package wsconfigservice

import (
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// A rule's NoSession/NoRepo limits show the scope as unsupported, refuse
// writes there, and keep a value stored there out of the effective value.
func TestAllowedScopesLimitsReportScopeUnsupported(t *testing.T) {
	const key = "limited.key"
	for _, limits := range []struct{ noSession, noRepo bool }{{false, true}, {true, true}, {false, false}} {
		catalog, err := NewCatalog([]Rule{{Key: key, Type: "string", Default: "floor", NoSession: limits.noSession, NoRepo: limits.noRepo}})
		if err != nil {
			t.Fatal(err)
		}
		for _, scope := range []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeGlobal} {
			refused := (scope == wsconfig.ScopeSession && limits.noSession) || (scope == wsconfig.ScopeRepo && limits.noRepo)
			values := map[string]string{key: "stored"}
			layers := Layers{SessionAvailable: true, Files: map[wsconfig.Scope]wsconfig.Config{}}
			if scope == wsconfig.ScopeSession {
				layers.Session = SessionLayer{Effective: values, Own: values}
			} else {
				layers.Files[scope] = wsconfig.Config{Overrides: values}
			}

			entry := catalog.Entry(key, nil, scope, layers)
			wantReason, wantValue, wantSource, wantStatus := "", "stored", scope, "evaluated"
			if refused {
				wantReason, wantValue, wantSource, wantStatus = "scope_unsupported", "floor", wsconfig.ScopeBuiltin, "not_applicable"
			}
			if entry.DisabledReason != wantReason || entry.Editable == refused || entry.Value != wantValue || entry.SourceScope != wantSource {
				t.Errorf("%+v %s entry = %+v", limits, scope, entry)
			}
			for _, layer := range entry.Layers {
				if layer.Scope == scope && layer.Status != wantStatus {
					t.Errorf("%+v %s layer status = %q, want %q", limits, scope, layer.Status, wantStatus)
				}
			}
			for _, op := range []Operation{{Key: key, Action: "set", Value: "next"}, {Key: key, Action: "reset"}} {
				_, err := catalog.Validate(scope, op)
				if refused != errors.Is(err, ErrScope) || (!refused && err != nil) {
					t.Errorf("%+v %s %s = %v", limits, scope, op.Action, err)
				}
			}
		}
	}
}
