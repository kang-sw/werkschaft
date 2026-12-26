package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

var (
	auditImplementers = []string{"ticket-worker", "ticket-worker-elevated", "delegate-implementer", "implementer"}
	auditReviewers    = []string{"reviewer", "code-review-integration", "code-review-lite", "code-review-correctness", "code-review-performance", "code-review-fit", "code-review-test"}
	auditRgWord       = regexp.MustCompile(`\brg\b`)
	auditStrayClause  = regexp.MustCompile(`\n\s*[;,.]`)
	auditGateMarker   = regexp.MustCompile(`(?m)^- \*\*Gate (\d+)\b`)
)

// assertGateMarkers checks that the numbered review gate markers form the
// sequence 1..N (N >= 3) with each number exactly once, without pinning any
// gate's wording.
func assertGateMarkers(t *testing.T, name, body string) {
	t.Helper()
	var got []int
	for _, m := range auditGateMarker.FindAllStringSubmatch(body, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("%s gate marker %q: %v", name, m[0], err)
		}
		got = append(got, n)
	}
	ok := len(got) >= 3
	for i, n := range got {
		ok = ok && n == i+1
	}
	if !ok {
		t.Errorf("%s gate markers = %v, want 1..N (N >= 3) each exactly once", name, got)
	}
}

// assertAuditBodies checks the implementer and reviewer renderings: template
// expansion and rendering artifacts, header and review-gate non-duplication,
// required and banned tool names, and the hosted-only explore dispatch
// against daemonAgents.
func assertAuditBodies(t *testing.T, namespace string, daemonAgents bool, render func(name string) string) {
	t.Helper()
	const (
		explore   = "explore:small"
		spawnCall = "agent.spawn_playbook(playbook: \"explore:small\""
	)
	check := func(name, body string) {
		if strings.Contains(body, "{{") {
			t.Errorf("%s has unexpanded template text", name)
		}
		if auditRgWord.MatchString(body) {
			t.Errorf("%s leaks a hardcoded rg tool", name)
		}
		if auditStrayClause.MatchString(body) {
			t.Errorf("%s has a line opening with stray punctuation", name)
		}
		leaked := strings.Contains(body, spawnCall)
		if daemonAgents {
			if want := namespace + "/" + spawnCall; !strings.Contains(body, want) {
				t.Errorf("%s lacks hosted dispatch %q", name, want)
			}
			if strings.Contains(body, "ws:hosted-only") {
				t.Errorf("%s keeps a hosted-only marker", name)
			}
		} else if leaked {
			t.Errorf("%s leaks agent.spawn_playbook to a caller without daemon agents", name)
		}
	}
	for _, name := range auditImplementers {
		body := render(name)
		switch name {
		case "delegate-implementer":
			if !strings.Contains(body, explore) {
				t.Errorf("%s lacks the %s dispatch target", name, explore)
			}
		case "implementer":
			if !strings.Contains(body, namespace+"/playbook.read(name: \"delegate-implementer\"") {
				t.Errorf("deprecated implementer lacks its delegate-implementer redirect")
			}
		default:
			for _, header := range []string{"# Implementation Playbook", "# Worker Protocol"} {
				if n := strings.Count(body, header); n != 1 {
					t.Errorf("%s carries %q %d times, want 1", name, header, n)
				}
			}
		}
		if strings.Contains(body, "{{") || auditRgWord.MatchString(body) {
			t.Errorf("%s leaks template text or rg", name)
		}
	}
	for _, name := range auditReviewers {
		body := render(name)
		// ws.exec.shell is named in reviewer bodies only to ban it during
		// read-only reviews; its presence is the guard, not its sentence.
		for _, want := range []string{namespace + "/fs.grep", namespace + "/fs.read", "`ws.exec.shell`"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks review tool guard %q", name, want)
			}
		}
		if got := strings.Contains(body, explore); got != daemonAgents {
			t.Errorf("%s explore delegation = %v, want hosted=%v", name, got, daemonAgents)
		}
		assertGateMarkers(t, name, body)
		check(name, body)
	}
}

func readRendered(t *testing.T, lines []string, name string) string {
	t.Helper()
	b, err := os.ReadFile(lines[0])
	if err != nil {
		t.Fatalf("read rendered %s: %v", name, err)
	}
	return string(b)
}

// Without daemon agents (agentless callers) the hosted-only blocks are stripped.
func TestPlaybookRenderPreEditAuditAndReviewGates(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			s, _, key := setupPlanRenderServer(t, namespace)
			id := 10
			assertAuditBodies(t, namespace, false, func(name string) string {
				id++
				args := map[string]any{"name": name, "session_key": key}
				if name == "implementer" {
					args["context"] = map[string]any{
						"RoleModel": "m", "PlanPath": "p", "VerificationHint": "v",
						"ResultExpectations": "r", "CommitRangeHint": "c",
					}
				}
				return readRendered(t, renderLines(t, callToolOnce(t, s, id, "playbook.render", args)), name)
			})
		})
	}
}

// A daemon-delegating caller keeps the hosted-only blocks, namespaced.
func TestPlaybookRenderPreEditAuditAndReviewGatesHosted(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			f, key := hostedWorkerRenderFixture(t, wsagent.BackendCodex)
			// The fixture pins "ws"; rebuild the worker's server under namespace.
			t.Setenv(envNamespace, namespace)
			t.Setenv("WS_RSRC_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
			f.s = NewServer(f.root, "test")
			f.s.recordReader = f.records
			f.s.agentBackendSource = wsagent.NewRunner(wsagent.Options{Backends: wsagent.BuiltinBackendRegistrations()})
			if got := f.s.runtimeNamespace(); got != namespace {
				t.Fatalf("runtime namespace = %q, want %q", got, namespace)
			}
			if daemon, err := f.s.callerDaemonAgents(key); err != nil || !daemon {
				t.Fatalf("fixture caller delegates = %v, %v", daemon, err)
			}
			assertAuditBodies(t, namespace, true, func(name string) string {
				if name == "implementer" {
					return renderedBodyWithContext(t, f.s, key, name)
				}
				return renderedBody(t, f.s, key, name)
			})
		})
	}
}

func renderedBodyWithContext(t *testing.T, s *Server, key, name string) string {
	t.Helper()
	args := map[string]any{"name": name, "session_key": key, "context": map[string]any{
		"RoleModel": "m", "PlanPath": "p", "VerificationHint": "v",
		"ResultExpectations": "r", "CommitRangeHint": "c",
	}}
	return readRendered(t, renderLines(t, callToolOnce(t, s, 98, "playbook.render", args)), name)
}
