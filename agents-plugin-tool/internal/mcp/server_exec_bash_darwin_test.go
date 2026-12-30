package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecDarwinBashReplies(t *testing.T) {
	fx := newLockedMCPFixture(t, "unused-controller")
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'GNU bash, version 3.2.57'; exit 0; fi\nprintf 'diagnostic  \\n' >&2\nexit 2\n"
	if err := os.WriteFile(filepath.Join(dir, "bash"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	legacy := NewServer(fx.root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, legacy, 900004, fx.root, nil))
	for _, mode := range []string{"exec.shell", "exec.locked", "hosted legacy", "file legacy"} {
		t.Run(mode, func(t *testing.T) {
			args := map[string]any{"env": map[string]string{"PATH": dir}}
			s, k, name := fx.s, fx.key, mode
			switch mode {
			case "exec.shell", "exec.locked":
				args["cmd"] = "fi"
			default:
				name = "exec.shell"
				args["command"] = "fi"
				args["shell"] = "bash"
				if mode == "file legacy" {
					s, k = legacy, key
				}
			}
			text, isErr := callExecTool(t, s, k, name, args)
			if !isErr || text != name+": bash -n failed (exit 2): diagnostic  \n" {
				t.Fatalf("isError=%v text=%q", isErr, text)
			}
		})
	}
}
