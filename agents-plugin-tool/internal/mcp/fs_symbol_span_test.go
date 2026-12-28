package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
)

// TestFSSymbolFormatSpanOpen pins how a candidate whose end was not found is
// told apart from a closed one in text and in JSON.
func TestFSSymbolFormatSpanOpen(t *testing.T) {
	t.Parallel()
	page := fsSymbolPage{
		Query: wscodeindex.Query{Pattern: "Run", Kinds: []string{"def"}, Limit: 20},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("r.cpp", "fn", "RunOpen", "RunOpen", "int RunOpen(int a)", 2, 90, 2, map[string]any{"span_open": true}),
				fsSymbolRow("r.cpp", "fn", "RunClosed", "RunClosed", "int RunClosed(int a)", 4, 9, 2, nil),
			},
			Candidates: 2,
		},
		TextCounted: true,
	}
	text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	for _, want := range []string{"int RunOpen(int a)  [span_open]\n", "int RunClosed(int a)\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("text reply lacks %q:\n%s", want, text)
		}
	}
	_, raw := fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
	if got, want := string(raw["meta"]), `{"0":{"span_open":true}}`; got != want {
		t.Errorf("meta = %s, want %s", got, want)
	}
}

// TestFSSymbolSpanOpenThroughHandler follows the flag from extraction through
// the index to both reply formats.
func TestFSSymbolSpanOpenThroughHandler(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "cpp")
	mustWrite(t, fx.root, "src/run.cpp", `#ifdef M
int RunClosed(int a) {
#else
int RunOther(int a, int b) {
#endif
  return a;
}
#ifdef M
int RunOpen(int a) {
  return a;
`)
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ("Run", "kind", "def"))
	flags := map[string]bool{}
	for i, row := range out.Rows {
		flags[fsSymbolRowQName(row)] = out.Meta[fmt.Sprint(i)]["span_open"] == true
	}
	if open, found := flags["RunOpen"]; !found || !open {
		t.Errorf("RunOpen is not flagged: %v %v", out.Rows, out.Meta)
	}
	if open, found := flags["RunClosed"]; !found || open {
		t.Errorf("RunClosed is missing or flagged: %v %v", out.Rows, out.Meta)
	}

	text, failed := fx.call("code.symbols", fsSymbolQ("Run", "kind", "def"))
	if failed || !strings.Contains(text, "int RunOpen(int a)  [span_open]\n") || strings.Count(text, "span_open") != 1 {
		t.Errorf("text reply (failed %v):\n%s", failed, text)
	}
}
