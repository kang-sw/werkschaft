package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// agendaReadbackServer is a lead-profile server with a minted lead key.
func agendaReadbackServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	return server, root, key
}

// workerAgendaServer serves the same root and cache under a hosted worker's
// allowlist, which lists agenda.set and agenda.list but not agenda.clear.
func workerAgendaServer(t *testing.T, root string) *Server {
	t.Helper()
	if !strings.Contains(","+strings.Join(wsagent.AgentWSTools, ",")+",", ",agenda.set,") {
		t.Fatal("worker allowlist lacks agenda.set")
	}
	worker := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: append(os.Environ(), envAllowedTools+"="+strings.Join(workerToolsWithoutAgendaClear(), ","))})
	t.Cleanup(worker.Close)
	return worker
}

// workerToolsWithoutAgendaClear is a worker allowlist minus agenda.clear.
// Default workers now hold agenda.clear (worker agenda CRUD), so size-note
// gating tests need an explicit profile that lacks it.
func workerToolsWithoutAgendaClear() []string {
	var tools []string
	for _, tool := range wsagent.AgentWSTools {
		if tool != "agenda.clear" {
			tools = append(tools, tool)
		}
	}
	return tools
}

func TestAgendaListKeyReturnsCompleteValue(t *testing.T) {
	server, _, key := agendaReadbackServer(t)
	long := strings.Repeat("0123456789abcdef", 1200) // 19200 bytes, past any 16 KiB cut
	stored := `{"n":123456789012345678901234567890,"f":0.10000000000000000000001,"long":"` + long + `","nested":{"k":[1,2]}}`
	if err := server.sessions.setAgenda(key, "big", json.RawMessage(stored)); err != nil {
		t.Fatal(err)
	}
	got := callToolWithKey(t, server, 1, key, "agenda.list", map[string]any{"key": "big"})
	want := agendaPrettyValue(json.RawMessage(stored)) + "\n"
	if got != want {
		t.Fatalf("agenda.list key output differs:\n got: %.200q\nwant: %.200q", got, want)
	}
	for _, exact := range []string{"123456789012345678901234567890", "0.10000000000000000000001", long} {
		if !strings.Contains(got, exact) {
			t.Fatalf("agenda.list key lost %.40q", exact)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("agenda.list key output is not JSON: %v", err)
	}
}

func TestAgendaListFullReturnsEverySortedValue(t *testing.T) {
	server, _, key := agendaReadbackServer(t)
	long := strings.Repeat("x", 20000)
	for k, raw := range map[string]string{
		"zeta":  `{"long":"` + long + `"}`,
		"alpha": `{"n":9007199254740993}`,
		"mid":   `"plain"`,
	} {
		if err := server.sessions.setAgenda(key, k, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}
	got := callToolWithKey(t, server, 1, key, "agenda.list", map[string]any{"full": true})
	want := "### agenda: alpha\n```json\n{\n  \"n\": 9007199254740993\n}\n```\n" +
		"\n### agenda: mid\n```json\n\"plain\"\n```\n" +
		"\n### agenda: zeta\n```json\n{\n  \"long\": \"" + long + "\"\n}\n```\n"
	if got != want {
		t.Fatalf("agenda.list full output differs:\n got: %.300q\nwant: %.300q", got, want)
	}
	// full: false is the default summary.
	summary := callToolWithKey(t, server, 2, key, "agenda.list", map[string]any{"full": false})
	if summary != callToolWithKey(t, server, 3, key, "agenda.list", nil) || !strings.HasPrefix(summary, "- alpha: {n}\n") {
		t.Fatalf("full: false must keep the default summary: %q", summary)
	}
}

func TestAgendaListFullOnEmptyAgenda(t *testing.T) {
	server, _, key := agendaReadbackServer(t)
	if got := callToolWithKey(t, server, 1, key, "agenda.list", map[string]any{"full": true}); got != "no agenda blobs\n" {
		t.Fatalf("full on empty agenda = %q", got)
	}
}

func TestAgendaListMissingKeyAndArgumentErrors(t *testing.T) {
	server, _, key := agendaReadbackServer(t)
	if err := server.sessions.setAgenda(key, "present", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	resp := callToolOnce(t, server, 1, "agenda.list", map[string]any{"session_key": key, "key": "nope"})
	if !toolIsError(t, resp) || toolText(t, resp) != `agenda.list: agenda key "nope" not found` {
		t.Fatalf("missing key = %s", resp)
	}
	resp = callToolOnce(t, server, 2, "agenda.list", map[string]any{"session_key": key, "key": "present", "full": true})
	if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "key and full are mutually exclusive") {
		t.Fatalf("key with full = %s", resp)
	}
	resp = callToolOnce(t, server, 3, "agenda.list", map[string]any{"session_key": key, "full": "yes"})
	if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "full must be a boolean") {
		t.Fatalf("non-boolean full = %s", resp)
	}
}

// TestAgendaSizeNoteRequiresAgendaClear: the size note's only remedy is
// agenda.clear, so a caller whose allowlist lacks it gets no note on
// agenda.set, compact agenda_updates, or the restore bundle; a lead keeps it.
func TestAgendaSizeNoteRequiresAgendaClear(t *testing.T) {
	lead, root, key := agendaReadbackServer(t)
	worker := workerAgendaServer(t, root)
	if err := lead.sessions.setAgenda(key, "a", sizedBlob(8192)); err != nil {
		t.Fatal(err)
	}

	if got := callToolWithKey(t, lead, 1, key, "agenda.set", map[string]any{"key": "b", "value": "y"}); !strings.Contains(got, agendaNotePrefix) {
		t.Fatalf("lead agenda.set lost the size note: %q", got)
	}
	if got := callToolWithKey(t, worker, 2, key, "agenda.set", map[string]any{"key": "b", "value": "z"}); got != "agenda set: b\n" {
		t.Fatalf("worker agenda.set reply = %q, want no size note", got)
	}
	if got := callToolWithKey(t, worker, 3, key, "agenda.set", map[string]any{"key": "b", "merge": true, "value": map[string]any{"m": 1}}); got != "agenda set: b\n" {
		t.Fatalf("worker agenda.set merge reply = %q, want no size note", got)
	}
	if lead.gatedAgendaSizeNote(key, "note") != "note" || worker.gatedAgendaSizeNote(key, "note") != "" {
		t.Fatal("gatedAgendaSizeNote does not follow agenda.clear availability")
	}

	t.Cleanup(func() { drainMCPBackground(t) })
	leadBundle, err := RenderHostedRestoreBundle(os.Environ(), root, HostedRender{Harness: wsagent.BackendClaude}, key, "compaction", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(leadBundle, agendaNotePrefix) {
		t.Fatalf("lead restore lost the size note:\n%s", leadBundle)
	}
	workerEnv := append(os.Environ(), envAllowedTools+"="+strings.Join(workerToolsWithoutAgendaClear(), ","), wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionWorkdirWrite))
	workerBundle, err := RenderHostedRestoreBundle(workerEnv, root, HostedRender{Harness: wsagent.BackendClaude, Worker: true}, key, "compaction", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{agendaNotePrefix, "agenda.clear", "workflow_state"} {
		if strings.Contains(workerBundle, banned) {
			t.Fatalf("worker restore names %q:\n%s", banned, workerBundle)
		}
	}
}

func TestCompactAgendaUpdatesSizeNoteRequiresAgendaClear(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	queued := wsagent.CompactResult{Status: "queued", Reason: "waits for the idle boundary"}
	lead := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: &compactAgendaTestRunner{result: queued}})
	t.Cleanup(lead.Close)
	// Workers receive agenda.clear by default (worker agenda CRUD), so they get
	// the size note; a worker profile without agenda.clear must not be pointed at it.
	worker := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: &compactAgendaTestRunner{result: queued}, Env: append(os.Environ(), envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","))})
	t.Cleanup(worker.Close)
	noClearWorker := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: &compactAgendaTestRunner{result: queued}, Env: append(os.Environ(), envAllowedTools+"="+strings.Join(workerToolsWithoutAgendaClear(), ","))})
	t.Cleanup(noClearWorker.Close)
	key, err := lead.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := lead.sessions.setAgenda(key, "a", sizedBlob(8192)); err != nil {
		t.Fatal(err)
	}
	update := func() map[string]any {
		return map[string]any{"agenda_updates": map[string]any{"b": map[string]any{"value": map[string]any{"x": 1}}}}
	}
	if got := toolText(t, keyedCall(t, lead, 1, key, "compact", update())); !strings.Contains(got, agendaNotePrefix) {
		t.Fatalf("lead compact agenda_updates lost the size note: %q", got)
	}
	if got := toolText(t, keyedCall(t, worker, 2, key, "compact", update())); !strings.Contains(got, agendaNotePrefix) || !strings.HasPrefix(got, "queued:") {
		t.Fatalf("worker compact agenda_updates reply = %q, want queued with size note", got)
	}
	if got := toolText(t, keyedCall(t, noClearWorker, 3, key, "compact", update())); strings.Contains(got, agendaNotePrefix) || !strings.HasPrefix(got, "queued:") {
		t.Fatalf("worker without agenda.clear compact agenda_updates reply = %q, want queued without size note", got)
	}
}
