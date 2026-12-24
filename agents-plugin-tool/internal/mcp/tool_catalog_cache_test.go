package mcp

import (
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// mutateCatalogValue exercises every generated mutable container shape. It
// changes descendants before replacing entries so shallow copies cannot hide.
func mutateCatalogValue(value any) {
	switch v := value.(type) {
	case map[string]any:
		if v == nil {
			return
		}
		for _, child := range v {
			mutateCatalogValue(child)
		}
		v["mutation"] = true
	case map[string]string:
		if v == nil {
			return
		}
		v["description"] = "mutation"
	case []map[string]any:
		for _, child := range v {
			mutateCatalogValue(child)
		}
		if len(v) > 0 {
			v[0] = map[string]any{"mutation": true}
		}
	case []any:
		for _, child := range v {
			mutateCatalogValue(child)
		}
		if len(v) > 0 {
			v[0] = "mutation"
		}
	case []string:
		if len(v) > 0 {
			v[0] = "mutation"
		}
	}
}

func catalogSnapshot(t testing.TB, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestToolSchemaCacheConcurrentInitialization(t *testing.T) {
	// A fresh instance exercises sync.Once publication independently of test
	// order, without resetting the process-wide cache used by other tests.
	var cache toolSchemaCatalog
	want := withSessionKeyToolSchemas(generatedToolDefs())
	start, done := make(chan struct{}), make(chan struct{})
	errors := make(chan string, 16)
	var group sync.WaitGroup
	for range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			cache.load()
			if !reflect.DeepEqual(cache.definitions, want) {
				errors <- "catalog published before augmentation completed"
				return
			}
			for _, tool := range cache.definitions {
				name := tool["name"].(string)
				if !reflect.DeepEqual(cache.byName[name], tool) {
					errors <- "index differs from definitions"
					return
				}
				// This is also read by augmentation; no registry mutation or
				// recursive schema-cache initialization is needed.
				entry, found := configKeyEntryForTool(name)
				if found && entry.RequiresLeadAuthority && !toolSchemaRequiresSessionKey(name) {
					errors <- "config lead-authority schema lost session_key"
					return
				}
			}
		}()
	}
	go func() { group.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "concurrent schema catalog initialization", done)
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	if len(cache.definitions) == 0 {
		t.Fatal("empty cache")
	}
	first := cache.definitions[0]
	cache.load()
	first["private-instance"] = true
	if cache.definitions[0]["private-instance"] != true || cache.byName[first["name"].(string)]["private-instance"] != true {
		t.Fatal("cache rebuilt instead of retaining its initialized index")
	}
}

func TestToolCatalogCacheMutationIsolation(t *testing.T) {
	baseline := catalogSnapshot(t, readOnlyTools())
	schemas := make(map[string]string)
	for _, tool := range readOnlyTools() {
		name := tool["name"].(string)
		schemas[name] = catalogSnapshot(t, toolInputSchema(name))
	}
	for _, path := range []string{"tools", "session-keys", "public", "worker", "namespace", "detail", "filtered", "filtered-worker", "code-mode", "code-mode-worker", "hosted"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			worker := path == "filtered-worker" || path == "code-mode-worker"
			token, endpoint := "", ""
			if worker {
				token, endpoint = "test-token", "http://127.0.0.1:1"
			}
			env := parallelTestEnv(t, "WS_CACHE_HOME="+root, "WS_CONFIG_HOME="+root, "WS_MCP_NAMESPACE=wsflow", "WS_RSRC_DEV_CHECKOUT=", wsagent.EnvPiToken+"="+token, wsagent.EnvPiEndpoint+"="+endpoint)
			s := newCallTestServerWithEnv(root, env)
			t.Cleanup(s.Close)
			s.descriptor.leadRender = true
			s.renderWorkerForwards = worker
			s.codeModeWorkerForwards = worker
			var project func() any
			switch path {
			case "tools":
				project = func() any { return tools() }
			case "session-keys":
				project = func() any { return withSessionKeyToolSchemas(tools()) }
			case "public":
				project = func() any {
					out := make([]map[string]any, 0, len(readOnlyTools()))
					for _, tool := range readOnlyTools() {
						out = append(out, publicToolDefinition(tool, "alias", "wsflow"))
					}
					return out
				}
			case "worker":
				project = func() any {
					var out []map[string]any
					for _, tool := range readOnlyTools() {
						if isAgentTool(tool["name"].(string)) {
							out = append(out, agentWorkerTool(tool))
						}
					}
					return out
				}
			case "namespace":
				project = func() any { return namespaceValue(readOnlyTools(), "wsflow") }
			case "detail":
				project = func() any {
					var schemas []map[string]any
					for _, tool := range readOnlyTools() {
						detail, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{Namespace: "wsflow"})
						if !ok {
							continue
						}
						schemas = append(schemas, detail.InputSchema)
						for _, param := range detail.Parameters {
							schemas = append(schemas, param.Schema)
						}
					}
					return schemas
				}
			case "filtered", "filtered-worker":
				project = func() any { return s.filteredToolsFor(sessionEntry{scope: roleLead}, false) }
			case "code-mode", "code-mode-worker":
				entry := sessionEntry{scope: roleLead}
				ck, sk := s.codeModeCapabilityKeys("", entry, true)
				project = func() any { return s.codeModeVisibleTools("", entry, true, ck, sk) }
			case "hosted":
				key, err := s.sessions.mint(root, roleLead, "")
				if err != nil {
					t.Fatal(err)
				}
				hosted, _, err := hostedRenderServer(env, root, HostedRender{ToolNameScheme: wsagent.ToolNameSchemeSanitize, WorkerForwards: true}, key)
				if err != nil {
					t.Fatal(err)
				}
				// No render handler starts a tracker check in this test.
				t.Cleanup(hosted.Close)
				project = func() any { return hosted.filteredToolsFor(sessionEntry{scope: roleLead}, false) }
			}
			original := project()
			if defs, ok := original.([]map[string]any); !ok || len(defs) == 0 {
				t.Fatalf("projection produced no definitions: %T", original)
			}
			if worker {
				found := false
				for _, tool := range original.([]map[string]any) {
					if tool["name"] != "agent.spawn" {
						continue
					}
					found = true
					props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
					if props["session_key"].(map[string]string)["description"] != "Your own ws session key, from your instructions." {
						t.Fatal("worker rewrite was not exercised")
					}
				}
				if !found {
					t.Fatal("worker fixture omitted agent.spawn")
				}
			}
			expected := catalogSnapshot(t, original)
			for range 3 {
				mutable := project()
				mutateCatalogValue(mutable)
				if catalogSnapshot(t, original) != expected || catalogSnapshot(t, project()) != expected {
					t.Fatal("mutating one projection changed another projection")
				}
				if catalogSnapshot(t, readOnlyTools()) != baseline {
					t.Fatal("projection leaked mutation into cached catalog")
				}
				for name, expected := range schemas {
					if catalogSnapshot(t, toolInputSchema(name)) != expected {
						t.Fatalf("%s schema lookup changed", name)
					}
					if got, ok := readOnlyTool(name); !ok || got["name"] != name {
						t.Fatalf("%s name lookup changed", name)
					}
				}
			}
		})
	}
}

func TestToolCatalogCacheConcreteShapes(t *testing.T) {
	t.Parallel()
	source := map[string]any{
		"properties": map[string]any{"text": map[string]string{"description": "ws/fs.read"}},
		"required":   []string{"session_key", "path"},
		"objects":    []map[string]any{{"description": "ws/fs.read", "nested": []any{map[string]string{"description": "ws/fs.read"}}}},
		"number":     int64(23),
		"nil-map":    map[string]any(nil), "nil-strings": []string(nil),
		"nil-objects": []map[string]any(nil), "nil-values": []any(nil), "nil-string-map": map[string]string(nil),
		"empty-map": map[string]any{}, "empty-strings": []string{}, "empty-objects": []map[string]any{}, "empty-values": []any{},
	}
	want := cloneToolValue(source)
	copy := cloneToolValue(source)
	if !reflect.DeepEqual(source, copy) {
		t.Fatal("clone changed concrete types or nil/empty shape")
	}
	mutateCatalogValue(copy)
	if !reflect.DeepEqual(source, want) {
		t.Fatal("deep clone aliases its input")
	}
	projected := namespaceValue(source, "wsflow").(map[string]any)
	if got := projected["objects"].([]map[string]any)[0]["description"]; got != "ws/fs.read" {
		t.Fatalf("legacy opaque object slice text changed: %v", got)
	}
	nested := projected["objects"].([]map[string]any)[0]["nested"].([]any)[0].(map[string]string)
	if nested["description"] != "ws/fs.read" {
		t.Fatal("namespace rewrite entered a legacy opaque object slice")
	}
	projected["required"] = slices.DeleteFunc(projected["required"].([]string), func(name string) bool { return name == "session_key" })
	mutateCatalogValue(projected)
	if !reflect.DeepEqual(source, want) {
		t.Fatal("namespace projection aliases its input")
	}
}

func TestToolCatalogCacheGeneratedShapes(t *testing.T) {
	// Fail explicitly if generation adds a mutable container shape not covered
	// by cloning and the legacy namespace projection rules.
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for _, child := range v {
				visit(child)
			}
		case map[string]string, []string, nil:
		case []map[string]any:
			for _, child := range v {
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		default:
			kind := reflect.TypeOf(value).Kind()
			if kind == reflect.Map || kind == reflect.Slice || kind == reflect.Pointer {
				t.Fatalf("unhandled generated mutable type %T", value)
			}
		}
	}
	visit(generatedToolDefs())
	visit(readOnlyTools())
	if toolInputSchema("missing-tool") != nil {
		t.Fatal("unknown tool has a schema")
	}
	// The fixed hot-path benchmark remains unchanged; this guards its zero
	// allocation expectation without introducing a replacement benchmark.
	if got := testing.AllocsPerRun(100, func() { _ = toolInputSchema("fs.read") }); got != 0 {
		t.Fatalf("warm schema lookup allocs = %v", got)
	}
}

func TestToolCatalogCacheProjectionFields(t *testing.T) {
	t.Parallel()
	source, _ := readOnlyTool("agent.spawn")
	input := cloneToolValue(source).(map[string]any)
	// Cover mutable fields outside inputSchema as well as the generated schema.
	input["_meta"] = map[string]any{"values": []any{map[string]string{"label": "ws/fs.read"}}}
	input["annotations"] = map[string]any{"hints": []string{"ws/fs.read"}}
	input["outputSchema"] = map[string]any{"oneOf": []map[string]any{{"description": "ws/fs.read"}}}
	baseline := catalogSnapshot(t, input)
	for _, path := range []string{"public", "worker", "public-worker"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			var project func() map[string]any
			switch path {
			case "public":
				project = func() map[string]any { return publicToolDefinition(input, "spawn_alias", "wsflow") }
			case "worker":
				project = func() map[string]any { return agentWorkerTool(input) }
			case "public-worker":
				project = func() map[string]any { return projectToolDefinition(input, "spawn_alias", "wsflow", true) }
			}
			fresh := project()
			expected := catalogSnapshot(t, fresh)
			mutateCatalogValue(project())
			if catalogSnapshot(t, input) != baseline || catalogSnapshot(t, fresh) != expected || catalogSnapshot(t, project()) != expected {
				t.Fatal("projection aliases input or another projection outside inputSchema")
			}
		})
	}
}

func TestToolCatalogCacheRouterExploreIsolation(t *testing.T) {
	f := newHostedKeyFixture(t)
	binding := &routerTestBinding{
		stubCallerBinding:  stubCallerBinding{backend: wsagent.BackendClaude},
		fakeTranscriptHost: newFakeTranscriptHost(),
		childKey:           f.child, leadID: wsmailbox.ReplyID(f.hosted), root: f.root,
	}
	hello := wsdashboard.ProxyHello{
		Conversation: wsmailbox.ReplyID(f.child), Harness: wsagent.BackendClaude,
		ExecCutover: wsagent.BackendClaude, RouterExplore: true,
		Env: map[string]string{
			wsagent.EnvAgentSessionKey: f.child, wsagent.EnvAllowedTools: routerReadTools,
			wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), wsagent.EnvNoDashboard: "1",
		},
	}
	server := routerTestServer(t, f, binding, hello)
	baseline := catalogSnapshot(t, readOnlyTools())
	// Parallel subtests share immutable inputs and exercise the destructive
	// required-slice deletion while ordinary public projections run alongside.
	for range 4 {
		t.Run("projection", func(t *testing.T) {
			t.Parallel()
			projected := server.filteredToolsFor(sessionEntry{scope: roleLeaf}, false)
			if len(projected) == 0 {
				t.Fatal("router-explorer fixture has no tools")
			}
			found := false
			for _, tool := range projected {
				if tool["name"] != "fs.read" {
					continue
				}
				found = true
				schema := tool["inputSchema"].(map[string]any)
				props := schema["properties"].(map[string]any)
				if props["session_key"] != nil || slices.Contains(schema["required"].([]string), "session_key") {
					t.Fatal("router-explorer projection retained private session key")
				}
			}
			if !found {
				t.Fatal("router-explorer fixture did not exercise fs.read")
			}
			mutateCatalogValue(projected)
			ordinary, _ := readOnlyTool("fs.read")
			ordinaryCopy := publicToolDefinition(ordinary, "", "ws")
			if !slices.Contains(ordinaryCopy["inputSchema"].(map[string]any)["required"].([]string), "session_key") {
				t.Fatal("router-explorer removal changed ordinary required fields")
			}
			if catalogSnapshot(t, readOnlyTools()) != baseline {
				t.Fatal("router-explorer projection changed cached catalog")
			}
		})
	}
}

func TestToolCatalogCacheNamespaceEmptyContainers(t *testing.T) {
	t.Parallel()
	// tools() copies preserve nil; existing namespace/public projections
	// historically normalize these four typed nil shapes to empty containers.
	for _, value := range []any{map[string]any(nil), map[string]string(nil), []any(nil), []string(nil)} {
		copy := cloneToolValue(value)
		if !reflect.DeepEqual(copy, value) {
			t.Fatalf("clone changed typed nil %T", value)
		}
		projected := namespaceValue(value, "ws")
		if reflect.TypeOf(projected) != reflect.TypeOf(value) || reflect.ValueOf(projected).IsNil() || reflect.ValueOf(projected).Len() != 0 {
			t.Fatalf("namespace projection changed nil-to-empty contract for %T", value)
		}
	}
	for _, name := range []string{"ext.chat.list_conversations", "ext.chat.list_linked_mail_drafts"} {
		tool, ok := readOnlyTool(name)
		if !ok {
			t.Fatal(name)
		}
		rawRequired := tool["inputSchema"].(map[string]any)["required"].([]string)
		if rawRequired != nil {
			t.Fatalf("%s fixture no longer has nil required", name)
		}
		projected := publicToolDefinition(tool, "", "ws")
		required := projected["inputSchema"].(map[string]any)["required"].([]string)
		if required == nil || len(required) != 0 {
			t.Fatalf("%s public required should be an empty string slice", name)
		}
		if toolInputSchema(name)["required"].([]string) != nil {
			t.Fatalf("%s public normalization changed cached required", name)
		}
	}
}
