//go:build timing

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// This is supporting local evidence, not an elapsed-time correctness assertion
// or the Windows/security-scanner baseline. Both the build tag and env opt-in
// keep repeated wall-clock sampling out of the default suite.
func TestDoFSBatchMeasurement(t *testing.T) {
	// TestMain intentionally scrubs inherited WS_* session authority.
	if os.Getenv("DEVENV_FS_BATCH_MEASURE") != "1" {
		t.Skip("set DEVENV_FS_BATCH_MEASURE=1 with -tags timing")
	}
	fx := newExternalGrantFixture(t, wsagent.BackendCodex, true, nil)
	tree := filepath.Join(fx.root, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(filepath.Join(tree, fmt.Sprintf("file-%02d.json", i)), []byte(`{"value":"old"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.runner.AgentSpawn(fx.parent, wsagent.AgentSpawnRequest{
		Tier: wsagent.BackendCodex + ".small", Prompt: "measure filesystem batch", Authority: string(wsagent.PermissionWorkdirWrite),
	}); err != nil {
		t.Fatal(err)
	}
	spec := fx.waitStart()
	key := spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
	client := newExternalWorkerMCPClient(t, fx.mcpURL(), spec.MCPSession.Token)
	client.initialize()
	for _, name := range []string{"do", "fs.glob", "fs.read", "fs.edit"} {
		if !slices.Contains(client.listTools(), name) {
			t.Fatalf("cutover measurement fixture does not list %s", name)
		}
	}
	const script = `const found = ws.fs.glob({path:"tree",pattern:"*.json",format:"json"});
if (found.entries.length !== 20) throw new Error("expected 20 files");
for (let i = 0; i < 10; i++) {
  const read = ws.fs.read({path:"tree/"+found.entries[i].path,format:"json"});
  if (JSON.parse(read.content).value !== ws.blob("old")) throw new Error("unexpected read");
}
for (let i = 0; i < 5; i++) ws.fs.edit({path:"tree/"+found.entries[i].path,edits:[{oldText:ws.blob("old"),newText:ws.blob("new")}]});
return "batch-complete";`
	call := func(name string, args map[string]any) externalMCPToolReply {
		t.Helper()
		args["session_key"] = key
		reply := client.callTool(name, args)
		if reply.IsError {
			t.Fatalf("%s: %+v", name, reply)
		}
		return reply
	}
	run := func(batch bool) time.Duration {
		t.Helper()
		// Fixture reset and postcondition reads are outside the measured action.
		for i := 0; i < 5; i++ {
			if err := os.WriteFile(filepath.Join(tree, fmt.Sprintf("file-%02d.json", i)), []byte(`{"value":"old"}`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		if batch {
			reply := call("do", map[string]any{"code": script, "blobs": map[string]string{"old": "old", "new": "new"}})
			if !strings.Contains(reply.Text, "batch-complete") {
				t.Fatalf("batch did not complete: %+v", reply)
			}
		} else {
			reply := call("fs.glob", map[string]any{"path": "tree", "pattern": "*.json", "format": "json"})
			var found struct{ Entries []struct{ Path string } }
			if err := json.Unmarshal([]byte(reply.Text), &found); err != nil || len(found.Entries) != 20 {
				t.Fatalf("glob: %+v %v", reply, err)
			}
			for i := 0; i < 10; i++ {
				reply := call("fs.read", map[string]any{"path": "tree/" + found.Entries[i].Path, "format": "json"})
				var read struct{ Content string }
				var value struct{ Value string }
				if err := json.Unmarshal([]byte(reply.Text), &read); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(read.Content), &value); err != nil || value.Value != "old" {
					t.Fatalf("JSON read: %+v %v", value, err)
				}
			}
			for i := 0; i < 5; i++ {
				call("fs.edit", map[string]any{"path": "tree/" + found.Entries[i].Path,
					"edits": []map[string]string{{"oldText": "old", "newText": "new"}}})
			}
		}
		elapsed := time.Since(start)
		for i := 0; i < 20; i++ {
			want := `{"value":"old"}` + "\n"
			if i < 5 {
				want = `{"value":"new"}` + "\n"
			}
			if data, err := os.ReadFile(filepath.Join(tree, fmt.Sprintf("file-%02d.json", i))); err != nil || string(data) != want {
				t.Fatalf("file %d = %q %v, want %q", i, data, err, want)
			}
		}
		return elapsed
	}
	// Warm connection, catalog, authorization and credential-protection caches
	// for both routes before sampling. Alternate order to reduce ordering bias.
	run(false)
	run(true)
	const runs = 11
	var direct, batch []time.Duration
	for i := 0; i < runs; i++ {
		if i%2 == 0 {
			direct = append(direct, run(false))
			batch = append(batch, run(true))
		} else {
			batch = append(batch, run(true))
			direct = append(direct, run(false))
		}
	}
	slices.Sort(direct)
	slices.Sort(batch)
	depth := len(strings.Split(strings.Trim(filepath.ToSlash(tree), "/"), "/")) + 1
	t.Logf("host=%s/%s go=%s runs=%d direct_p50=%s do_p50=%s direct_outer_calls=16 do_outer_calls=1 inner_calls=16 pinned_parent_opens_per_walk=%d",
		runtime.GOOS, runtime.GOARCH, runtime.Version(), runs, direct[runs/2], batch[runs/2], depth)
	t.Logf("all direct samples=%v; all do samples=%v; operation counts are source-derived, not a syscall trace (see measurement report)", direct, batch)
}
