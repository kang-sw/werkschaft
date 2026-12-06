package wscatalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepoMCPRefusalListingGrantAndLaunch(t *testing.T) {
	for _, name := range []string{"command", "argument", "flag", "env", "pythonpath", "nodepath", "list", "reserved", "interpolate", "env-interpolate", "symlink"} {
		t.Run(name, func(t *testing.T) {
			r, root, _, _ := catalogFixture(t)
			inside := writeBundleFile(t, root, "run.py", "code")
			m := MCPDeclaration{Transport: "stdio", Command: "catalog-test-nonexistent-host-tool", Env: map[string]string{}}
			switch name {
			case "command":
				m.Command = inside
			case "argument":
				m.Args = []string{"./run.py"}
			case "flag":
				m.Args = []string{"--script=" + inside}
			case "env":
				m.Env["SCRIPT"] = inside
			case "pythonpath":
				m.Env["PYTHONPATH"] = r.opts.NeutralDir + string(os.PathListSeparator) + root
			case "nodepath":
				m.Env["NODE_PATH"] = root
			case "list":
				m.Env["EXTRA"] = r.opts.NeutralDir + string(os.PathListSeparator) + root
			case "reserved":
				m.Env[RootEnv] = "override"
			case "interpolate":
				m.Args = []string{"${WERKSCHAFT_SESSION_ROOT}/run.py"}
			case "env-interpolate":
				m.Env["K"] = "%WERKSCHAFT_SESSION_ROOT%/run.py"
			case "symlink":
				link := filepath.Join(r.opts.NeutralDir, "link")
				mustSymlink(t, root, link)
				m.Args = []string{filepath.Join(link, "run.py")}
			}
			raw, _ := json.Marshal(m)
			writeBundleFile(t, root, ".werkschaft/mcp/server.json", string(raw))
			e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "server")
			if e.Hash == "" || e.Refusal == "" || e.Consented {
				t.Fatal(e)
			}
			if err := r.Grant(root, MCP, "server", e.Hash, true); err == nil || err.Error() != e.Refusal {
				t.Fatalf("grant: %v listing: %s", err, e.Refusal)
			}
			if _, err := r.PrepareLaunch(root, MCP, "server"); err == nil || err.Error() != e.Refusal {
				t.Fatalf("launch: %v listing: %s", err, e.Refusal)
			}
		})
	}
}

func TestRepoMCPNeutralCWDAndReservedInjection(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	// Use an absolute executable outside the root with data-only argv.
	command := filepath.Join(r.opts.NeutralDir, "host-tool")
	writeBundleFile(t, r.opts.NeutralDir, "host-tool", "tool")
	m := MCPDeclaration{Transport: "stdio", Command: command, Args: []string{"--verbose"}, Env: map[string]string{"OPTION": "value"}}
	raw, _ := json.Marshal(m)
	writeBundleFile(t, root, ".werkschaft/mcp/server.json", string(raw))
	e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "server")
	if e.Refusal != "" {
		t.Fatal(e)
	}
	if err := r.Grant(root, MCP, "server", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	plan, err := r.PrepareLaunch(root, MCP, "server")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Dir != r.opts.NeutralDir || within(root, plan.Dir) || plan.Env[RootEnv] != root || plan.Env["OPTION"] != "value" {
		t.Fatalf("%+v", plan)
	}
	if len(plan.Declaration.Args) != 1 || strings.Contains(plan.Declaration.Args[0], root) {
		t.Fatal(plan)
	}
	r.opts.NeutralDir = root
	if _, err := r.PrepareLaunch(root, MCP, "server"); err == nil {
		t.Fatal("unsafe cwd allowed")
	}
}

func TestRepoMCPRechecksCodePathAfterConsent(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	host := writeBundleFile(t, r.opts.NeutralDir, "host-tool", "tool")
	local := writeBundleFile(t, root, "run", "code")
	raw, _ := json.Marshal(MCPDeclaration{Transport: "stdio", Command: host})
	writeBundleFile(t, root, ".werkschaft/mcp/server.json", string(raw))
	e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "server")
	if err := r.Grant(root, MCP, "server", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(host); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, local, host)
	if _, err := r.PrepareLaunch(root, MCP, "server"); err == nil {
		t.Fatal("symlink changed executable")
	}
}

func TestRepoMCPRemoteSkipsLocalPathRefusalButReservesRoot(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	for _, m := range []MCPDeclaration{
		{Transport: "http", URL: "https://example.test", Env: map[string]string{"DATA": root}},
		{Transport: "stdio", Command: "host-tool"},
	} {
		raw, _ := json.Marshal(m)
		if _, err := parseMCP(raw, root, true, r.opts.NeutralDir); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`{"transport":"ftp"}`, `{"transport":"stdio"}`, `{"transport":"http","url":"file:///x"}`, `{"transport":"http","url":"https://example.test","env":{"WERKSCHAFT_SESSION_ROOT":"x"}}`} {
		if _, err := parseMCP([]byte(raw), root, true, r.opts.NeutralDir); err == nil {
			t.Fatal(raw)
		}
	}
}
