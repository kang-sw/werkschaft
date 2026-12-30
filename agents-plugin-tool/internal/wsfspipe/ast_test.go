package wsfspipe

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeASTRejectsBeforeExecution(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, script := range []string{
		"echo before; echo x >&7 | cat", "echo before; echo x >out", "echo before; cat 3<input",
		"echo before; cat <(echo x)", "echo before; echo >(cat)", "echo before; echo $(pwd)",
		"echo before; echo $((1+2))", "echo before; echo " + string(rune(96)) + "pwd" + string(rune(96)), "echo before; echo ~root",
		"echo before; echo {1..999999999}", "echo before; echo $" + "{PWD:0:999999999}",
		"echo before; echo $" + "{!PWD}", "echo before; echo $" + "{PWD[0]}",
		"echo before; (pwd)", "echo before; { pwd; }", "echo before; while true; do pwd; done",
		"echo before; if true; then pwd; fi", "echo before; pwd &", "echo before; function f() { pwd; }; f",
		"echo before; $COMMAND", "echo before; e'va'l echo x", "echo before; command cat", "echo before; /bin/cat",
		"echo before; read -s x", "echo before; source file", "echo before; exec cat", "echo before; cat <<EOF\nx\nEOF",
		"echo before; cat <<<x", "echo before; cat 0<&1", "echo before; echo x |& cat",
		"echo before; x=1", "echo before; HOME=/tmp pwd", "echo before; printf '%9999999999s' x",
		"echo before; printf '%s' x >out", "echo before; printf \"$PWD\" x",
		"echo before; pwd -P", "echo before; test -t 0",
	} {
		t.Run(script, func(t *testing.T) {
			var fsCalls int
			_, err := Run(context.Background(), Options{Dir: dir, Script: script, Guard: &pipeTestGuard{path: func(string) error { fsCalls++; return nil }}})
			if err == nil || fsCalls != 0 {
				t.Fatalf("admission err=%v filesystem calls=%d", err, fsCalls)
			}
		})
	}
}

func TestPipeASTBounds(t *testing.T) {
	for _, script := range []string{
		strings.Repeat(" ", maxScriptBytes+1),
		strings.Repeat("true;", maxASTNodes),
		strings.Repeat("true | ", maxPipeStages) + "cat",
		"echo " + strings.Repeat("x ", maxArguments),
	} {
		if _, err := admitScript(script, commandTable{"cat": catBuiltin}); err == nil {
			t.Fatal("accepted oversized syntax")
		}
	}
}

func TestPipeASTXargsLiteralTarget(t *testing.T) {
	table := commandTable{"cat": catBuiltin, "xargs": func(context.Context, VFS, io.Reader, io.Writer, io.Writer, Budget, []string, []string) (int, error) {
		return 0, nil
	}}
	for _, script := range []string{"xargs", "xargs -0 -n2 -r cat", "xargs -n 2 -- cat \"$PWD\"", "xargs printf '%s\\n'"} {
		if _, err := admitScript(script, table); err != nil {
			t.Fatalf("%q: %v", script, err)
		}
	}
	for _, script := range []string{"xargs $PWD cat", "xargs -n $COUNT cat", "xargs -n2 $COMMAND cat", "xargs -- $COMMAND", "xargs xargs", "xargs cd", "xargs /bin/cat", "xargs -I{} cat", "xargs printf", "xargs printf $FORMAT"} {
		if _, err := admitScript(script, table); err == nil {
			t.Fatalf("accepted %q", script)
		}
	}
}

func TestPipeASTPrintfAggregateWork(t *testing.T) {
	format := strings.Repeat("x", 32000) + "%s"
	script := "printf '" + format + "' " + strings.Repeat("a ", 128)
	if _, err := admitScript(script, commandTable{}); err == nil {
		t.Fatal("admitted excessive repeated printf work")
	}
}
