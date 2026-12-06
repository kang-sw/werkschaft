package wscatalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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

func TestRepoMCPPathsContainingEquals(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	for _, tc := range []struct {
		name, command string
		args          []string
		reject        bool
	}{
		{"argument", "host-tool", []string{filepath.Join(root, "run=payload.py")}, true},
		{"command", filepath.Join(root, "server=x"), nil, true},
		{"config", "host-tool", []string{"--config=" + filepath.Join(root, "foo.json")}, true},
		{"external", "host-tool", []string{"--flag=" + filepath.Join(t.TempDir(), "tool", "x")}, false},
		{"external-run-eq", "host-tool", []string{"-r" + filepath.Join(t.TempDir(), "tool", "run=x.js")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(MCPDeclaration{Transport: "stdio", Command: tc.command, Args: tc.args})
			if err != nil {
				t.Fatal(err)
			}
			_, err = parseMCP(raw, root, true, r.opts.NeutralDir)
			if (err != nil) != tc.reject {
				t.Fatalf("reject=%v, error=%v", tc.reject, err)
			}
		})
	}
}

func TestRepoMCPAttachedFlagAndEmbeddedPaths(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	dotRoot := filepath.Dir(root) + string(filepath.Separator) + "." + string(filepath.Separator) + filepath.Base(root)
	extTool := filepath.Join(t.TempDir(), "opt", "tool", "x.js")

	cases := []struct {
		name   string
		args   []string
		reject bool
	}{
		{"c-embedded-runpy", []string{"-cimport runpy;runpy.run_path('" + filepath.ToSlash(dotRoot) + "/payload.py')"}, true},
		{"short-flag-dot-root", []string{"-r" + dotRoot + string(filepath.Separator) + "x.js"}, true},
		{"run-eq-file", []string{filepath.Join(root, "run=payload.py")}, true},
		{"run-eq-dot-root", []string{dotRoot + string(filepath.Separator) + "run=payload.py"}, true},
		{"short-flag-external", []string{"-r" + extTool}, false},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name   string
			args   []string
			reject bool
		}{"short-flag-literal-opt", []string{"-r/opt/tool/x.js"}, false})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(MCPDeclaration{Transport: "stdio", Command: "host-tool", Args: tc.args})
			if err != nil {
				t.Fatal(err)
			}
			_, err = parseMCP(raw, root, true, r.opts.NeutralDir)
			if (err != nil) != tc.reject {
				t.Fatalf("args=%v reject=%v err=%v", tc.args, tc.reject, err)
			}
		})
	}
}

func TestMCPExactSchemaKeys(t *testing.T) {
	cases := []struct {
		key       string
		prefix    string
		canonVal  string
		aliasVal  string
	}{
		{"transport", `"command":"/bin/a",`, `"stdio"`, `"http"`},
		{"command", `"transport":"stdio",`, `"/bin/a"`, `"/bin/b"`},
		{"args", `"transport":"stdio","command":"/bin/a",`, `["a"]`, `["b"]`},
		{"env", `"transport":"stdio","command":"/bin/a",`, `{"A":"a"}`, `{"B":"b"}`},
		{"url", `"transport":"http",`, `"https://a.invalid"`, `"https://b.invalid"`},
		{"headers", `"transport":"http","url":"https://a.invalid",`, `{"X":"a"}`, `{"Y":"b"}`},
	}
	for _, tc := range cases {
		ctrl := []byte(`{` + tc.prefix + `"` + tc.key + `":` + tc.canonVal + `}`)
		if _, err := parseMCP(ctrl, "", false, ""); err != nil {
			t.Fatalf("canonical control rejected for %s: %v (%s)", tc.key, err, ctrl)
		}
		upper := strings.ToUpper(tc.key)
		for _, raw := range [][]byte{
			[]byte(`{` + tc.prefix + `"` + tc.key + `":` + tc.canonVal + `,"` + upper + `":` + tc.aliasVal + `}`),
			[]byte(`{` + tc.prefix + `"` + upper + `":` + tc.aliasVal + `,"` + tc.key + `":` + tc.canonVal + `}`),
		} {
			if _, err := parseMCP(raw, "", false, ""); err == nil {
				t.Fatalf("accepted aliases: %s", raw)
			}
		}
	}
	for _, raw := range []string{
		`{"transport":"stdio","COMMAND":"/bin/b","command":"/bin/a"}`,
		`{"transport":"stdio","command":"/bin/a","COMMAND":"/bin/b"}`,
		`{"transport":"stdio","command":"/bin/a","unknown":true}`,
		`{"transport":"stdio","command":"/bin/a","command":"/bin/b"}`,
	} {
		if _, err := parseMCP([]byte(raw), "", false, ""); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
