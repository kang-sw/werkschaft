package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdo"
)

func preparePreflightState(s *Server, key string) *doCallState {
	entry, found := s.lookupSession(key)
	return &doCallState{callerKey: key, caller: entry, callerFound: found}
}

// Exercise source-ordered literal validation with the production caller gate.
// after changes storage between sites without a production hook or concurrent VM.
func preparePreflightResponses(t *testing.T, s *Server, state *doCallState, code string, after func(int)) []response {
	t.Helper()
	descriptor := s.connectionDescriptor()
	_, underscore := doStaticPaths(descriptor)
	var checks []response
	_, diagnostics, err := wsdo.Validate(code, func(site wsdo.ToolCallSite) []wsdo.Diagnostic {
		canonical := doPathCanonical(descriptor.aliases, underscore, site.Path)
		args := doArguments(canonical, site.LiteralProps, state.callerKey)
		check := s.preDispatchCheckForCaller(context.Background(), doRequest(json.RawMessage("1"), canonical, args, nil), nil, state)
		checks = append(checks, check)
		if after != nil {
			after(len(checks))
		}
		if responseIsError(check) {
			return []wsdo.Diagnostic{{Message: doResponseText(check)}}
		}
		return nil
	}, s.doLimits)
	if err != nil && len(diagnostics) == 0 || len(checks) == 0 {
		t.Fatalf("literal validation did not check sites: %v %+v", err, diagnostics)
	}
	return checks
}

func prepareRuntimeResponse(s *Server, state *doCallState, key string) response {
	return s.callToolInternal(context.Background(), doRequest(json.RawMessage("2"), "todo.list", map[string]any{"session_key": key}, nil),
		dispatchOptions{doInner: true, doCall: state})
}

func setPrepareGateUnlocks(t *testing.T, store *sessionStore, key string, tools ...string) {
	t.Helper()
	if _, err := store.updatePrepareLedger(key, func(l *PrepareLedger) error {
		l.EnforceConfirmed, l.UnlockedTools = true, tools
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareGatePreflightReuseAndIsolation(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	other, err := r.s.sessions.mint(r.s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	setPrepareGateUnlocks(t, r.s.sessions, r.key, "todo.list", "todo.add")
	setPrepareGateUnlocks(t, r.s.sessions, other)
	state := preparePreflightState(r.s, r.key)
	// A separate store represents resets/revokes made by another connection.
	writer := newSessionStore()
	writer.cacheHome = r.s.sessions.cacheHome
	code := fmt.Sprintf(`ws.todo.list({}); ws.todo.add({key:"x",title:"x"}); ws.todo.list({session_key:%q});`, other)
	checks := preparePreflightResponses(t, r.s, state, code, func(site int) {
		if site == 1 {
			if _, _, err := writer.resetPrepareLedger(r.key, "between-sites", true); err != nil {
				t.Fatal(err)
			}
		}
	})
	if len(checks) != 3 || responseIsError(checks[0]) || responseIsError(checks[1]) {
		t.Fatalf("same identity did not reuse its first U: %+v", checks)
	}
	requirePrepareRefusal(t, checks[2], "prepare_locked: todo.list")
	// A second pass and runtime both see the cross-store reset. Runtime gets
	// the original invocation state to catch accidental reuse of static U.
	next := preparePreflightResponses(t, r.s, preparePreflightState(r.s, r.key), `ws.todo.list({});`, nil)
	requirePrepareRefusal(t, next[0], "prepare_locked: todo.list")
	requirePrepareRefusal(t, prepareRuntimeResponse(r.s, state, r.key), "prepare_locked: todo.list")
	// Runtime also sees an in-script unlock of a key cached as locked.
	setPrepareGateUnlocks(t, writer, other, "todo.list")
	if resp := prepareRuntimeResponse(r.s, state, other); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	// A new ws/do invocation cannot inherit the prior invocation's U either.
	requirePrepareRefusal(t, runDo(t, r.s, r.key, `ws.todo.list({});`), "prepare_locked: todo.list")
}

func TestPrepareGatePreflightCorruption(t *testing.T) {
	for _, initiallyCorrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("initially-corrupt=%t", initiallyCorrupt), func(t *testing.T) {
			r := prepareGateRig(t, PrepareModeEnforce, true)
			writer := newSessionStore()
			writer.cacheHome = r.s.sessions.cacheHome
			corrupt := func() {
				sessionTestExec(t, writer, r.key, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, []byte("{bad"), r.key)
			}
			setPrepareGateUnlocks(t, r.s.sessions, r.key, "todo.list")
			if initiallyCorrupt {
				corrupt()
			}
			state := preparePreflightState(r.s, r.key)
			checks := preparePreflightResponses(t, r.s, state, `ws.todo.list({}); ws.todo.list({});`, func(site int) {
				if site == 1 {
					if initiallyCorrupt {
						if _, _, err := writer.resetPrepareLedger(r.key, "repair", true); err != nil {
							t.Fatal(err)
						}
						setPrepareGateUnlocks(t, writer, r.key, "todo.list")
					} else {
						corrupt()
					}
				}
			})
			if len(checks) != 2 {
				t.Fatalf("checked %d sites", len(checks))
			}
			for _, check := range checks {
				if initiallyCorrupt {
					requirePrepareRefusal(t, check, "prepare_ledger_unavailable:")
				} else if responseIsError(check) {
					t.Fatal(doResponseText(check))
				}
			}
			next := preparePreflightResponses(t, r.s, preparePreflightState(r.s, r.key), `ws.todo.list({});`, nil)
			for _, resp := range []response{next[0], prepareRuntimeResponse(r.s, state, r.key), runDo(t, r.s, r.key, `ws.todo.list({});`)} {
				if initiallyCorrupt {
					if responseIsError(resp) {
						t.Fatal(doResponseText(resp))
					}
				} else {
					requirePrepareRefusal(t, resp, "prepare_ledger_unavailable:")
				}
			}
		})
	}
}

func TestPrepareGatePreflightLiveEligibility(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	setPrepareGateUnlocks(t, r.s.sessions, r.key, "todo.list")
	state := preparePreflightState(r.s, r.key)
	entry, found := r.s.lookupSession(r.key)
	opts := dispatchOptions{preflight: true, doInner: true, doCall: state}
	if refusal, _ := r.s.prepareGate("todo.list", nil, r.key, entry, found, opts); refusal != "" {
		t.Fatal(refusal)
	}
	r.s.env = newProcEnv(append(r.s.environ(), envAllowedTools+"=do,prepare,fs.read,git.status"))
	if refusal, _ := r.s.prepareGate("todo.list", nil, r.key, entry, found, opts); !strings.Contains(refusal, "prepare_ineligible:") {
		t.Fatalf("cached U bypassed live E: %s", refusal)
	}
}

func TestPrepareGatePreflightUnreadableStorage(t *testing.T) {
	r := prepareGateRig(t, PrepareModeEnforce, true)
	dirs, err := r.s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot, err := canonicalSessionDirsRoot(dirs)
	if err != nil {
		t.Fatal(err)
	}
	r.s.sessions.records = boundLineageRecords(t, cacheRoot)
	setPrepareGateUnlocks(t, r.s.sessions, r.key, "todo.list")
	state := preparePreflightState(r.s, r.key)
	checks := preparePreflightResponses(t, r.s, state, `ws.todo.list({}); ws.todo.list({});`, func(site int) {
		if site == 1 {
			if err := r.s.sessions.withPrepareLedgerDB(r.key, func(db *sessionDB) error { return db.db.Close() }); err != nil {
				t.Fatal(err)
			}
		}
	})
	if len(checks) != 2 || responseIsError(checks[0]) || responseIsError(checks[1]) {
		t.Fatalf("preflight did not reuse first read: %+v", checks)
	}
	requirePrepareRefusal(t, prepareRuntimeResponse(r.s, state, r.key), "prepare_ledger_unavailable:")
	next := preparePreflightResponses(t, r.s, preparePreflightState(r.s, r.key), `ws.todo.list({});`, nil)
	requirePrepareRefusal(t, next[0], "prepare_ledger_unavailable:")
}
