package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Observe pointer identity without adding a production accessor for a private
// store binding. All observed constructors finish before their stores are read.
func sessionRecordsPointer(v reflect.Value) uintptr {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v.FieldByName("records").Pointer()
}

func serverSessionRecords(server *mcp.Server) uintptr {
	return sessionRecordsPointer(reflect.ValueOf(server).Elem().FieldByName("sessions"))
}

func TestDaemonSessionRecordsEndpointWiring(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	records, src := newDaemonSessionRecords(nil)
	want := reflect.ValueOf(records).Pointer()
	if got := sessionRecordsPointer(reflect.ValueOf(src).Elem().FieldByName("store")); got != want {
		t.Fatalf("source cache = %x, want %x", got, want)
	}
	host := &proxyHost{sessionRecords: records, logw: io.Discard}
	session, err := host.Accept(wsdashboard.ProxyHello{Mode: wsdashboard.ProxyModeMCP, Cwd: t.TempDir(), Env: map[string]string{"WS_CACHE_HOME": os.Getenv("WS_CACHE_HOME"), "WS_CONFIG_HOME": os.Getenv("WS_CONFIG_HOME")}})
	if err != nil {
		t.Fatal(err)
	}
	proxy := session.(*proxyMCPSession).server
	t.Cleanup(proxy.Close)
	if reflect.ValueOf(proxy).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("proxy lost daemon endpoint")
	}
	if got := serverSessionRecords(proxy); got != want {
		t.Fatalf("proxy cache = %x", got)
	}
	cli := (&hostedCLI{host: host, env: []string{}, stderr: io.Discard}).server(t.TempDir())
	t.Cleanup(cli.Close)
	if reflect.ValueOf(cli).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("CLI lost daemon endpoint")
	}
	if got := serverSessionRecords(cli); got != want {
		t.Fatalf("CLI cache = %x", got)
	}

	_, _, mini := startMiniWiringFixtureWithOptions(t, t.TempDir(), func(_ *wsagent.Runner, wiring *miniChatWiring) {
		wiring.host.sessionRecords = records
	})
	if reflect.ValueOf(mini.catalogServer).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("mini lost daemon endpoint")
	}
	if got := serverSessionRecords(mini.catalogServer); got != want {
		t.Fatalf("mini cache = %x", got)
	}

	runner := newAgentRunnerWithHooks(t.TempDir(), io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, companionRunnerHooks{sessionRecords: records, endpoint: host.endpoint}, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(runner.Close)
	opts := reflect.ValueOf(runner).Elem().FieldByName("opts")
	if got := sessionRecordsPointer(opts.FieldByName("LeadKeys").Elem().Elem().FieldByName("store")); got != want {
		t.Fatalf("agent keys cache = %x", got)
	}
	mail := opts.FieldByName("Mail").Elem().Elem().FieldByName("server")
	if mail.Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("lead mail lost daemon endpoint")
	}
	if got := sessionRecordsPointer(mail.Elem().FieldByName("sessions")); got != want {
		t.Fatalf("lead mail cache = %x", got)
	}

	nudges := mcp.NewWhiteboardNudges(t.TempDir(), nil, io.Discard)
	nudges.ShareSessionRecords(records)
	t.Cleanup(nudges.Close)
	if got := sessionRecordsPointer(reflect.ValueOf(nudges)); got != want {
		t.Fatalf("nudge cache = %x", got)
	}
	unshared := mcp.NewServerWithOptions(mcp.ServerOptions{Env: []string{}})
	t.Cleanup(unshared.Close)
	if !reflect.ValueOf(unshared).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("unshared server received daemon endpoint")
	}
	if got := serverSessionRecords(unshared); got != 0 {
		t.Fatalf("unshared server unexpectedly shared: %x", got)
	}
}

// Render callbacks run only when a conversation launches. Pin their capture
// alongside the runtime constructor checks above, without launching harnesses.
func TestDaemonSessionRecordsRenderAndStandaloneConstruction(t *testing.T) {
	runner, err := os.ReadFile("dashboard_runner.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(runner)
	if !strings.Contains(source, "r.Endpoint = companion.endpoint") {
		t.Fatal("render lost daemon endpoint")
	}
	if !strings.Contains(source, "r.SessionRecords = companion.sessionRecords") {
		t.Fatal("render lost daemon cache")
	}
	if strings.Count(source, "render(backends[") != 8 {
		t.Fatal("a hosted renderer bypasses the shared capture")
	}
	if !strings.Contains(source, "return renderHostedLeadStartState(render(backends[backend]), dir, key)") {
		t.Fatal("first-turn renderer bypasses the backend's shared capture")
	}
	startHook, err := os.ReadFile("agent_lead_start.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"hostedRenderEnv(dir)", "mcp.RenderHostedLeadStartState(env, dir, render, key)", "Delivered: state.Delivered"} {
		if !strings.Contains(string(startHook), required) {
			t.Fatalf("first-turn hook lost %q", required)
		}
	}
	startRenderer, err := os.ReadFile("../../internal/mcp/hosted_lead_start.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(startRenderer), "hostedRenderServer(env, root, render, key, true)") {
		t.Fatal("first-turn renderer bypasses the shared render server")
	}
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "mcp" && (sel.Sel.Name == "NewServerWithOptions" || sel.Sel.Name == "NewServer") {
			t.Errorf("main.go unexpectedly constructs %s outside daemon host", sel.Sel.Name)
		}
		return true
	})
}
