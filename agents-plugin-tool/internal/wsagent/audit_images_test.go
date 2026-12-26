package wsagent

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestCountAuditImages(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		raw  string
		want auditImageStats
	}{
		"block":           {`[{"type":"text","text":"x"},{"type":"image","data":"abcd"}]`, auditImageStats{1, 4, true}},
		"source":          {`[{"type":"image","source":{"type":"base64","data":"abcdef"}}]`, auditImageStats{1, 6, true}},
		"data url":        {`{"content":[{"type":"input_image","image_url":"DATA:image/png;BASE64,abc"}]}`, auditImageStats{1, 3, true}},
		"url object":      {`[{"type":"image_url","image_url":{"url":"data:image/png;base64,ab"}}]`, auditImageStats{1, 2, true}},
		"uri":             {`[{"type":"image","data":"","uri":"data:image/png;base64,ab"}]`, auditImageStats{1, 2, true}},
		"reference":       {`[{"type":"image","data":"ab"},{"type":"image","url":"https://x/a.png"}]`, auditImageStats{2, 2, false}},
		"empty data url":  {`[{"type":"image","url":"data:image/png;base64,"}]`, auditImageStats{1, 0, false}},
		"wrapped content": {`[{"type":"content","content":{"type":"image","data":"ab"}}]`, auditImageStats{1, 2, true}},
		"content items":   {`{"contentItems":[{"type":"image","data":"ab"}]}`, auditImageStats{1, 2, true}},
		"too deep":        {`[[[[[{"type":"image","data":"ab"}]]]]]`, auditImageStats{0, 0, true}},
		"not json":        {`plain`, auditImageStats{0, 0, true}},
	} {
		if got := countAuditImages(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
	if got := countAuditImages(nil); got.Count != 0 {
		t.Errorf("nil = %+v", got)
	}
}

func TestAttachAuditImageMeta(t *testing.T) {
	t.Parallel()
	var ev wsaudit.Envelope
	attachAuditImageMeta(&ev, auditImageStats{AllInline: true})
	if ev.Meta != nil {
		t.Fatalf("meta without images = %+v", ev.Meta)
	}
	attachAuditImageMeta(&ev, auditImageStats{Count: 2, Bytes: 3})
	if want := map[string]any{wsaudit.MetaImageCount: 2}; !reflect.DeepEqual(ev.Meta, want) {
		t.Fatalf("meta = %+v", ev.Meta)
	}
	if a, b := newAuditRequestNonce(), newAuditRequestNonce(); a == b || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(a) {
		t.Fatalf("nonces %q %q", a, b)
	}
}

func checkImageMeta(t *testing.T, name string, ev wsaudit.Envelope, count int, bytes any) {
	t.Helper()
	if ev.Meta[wsaudit.MetaImageCount] != count || ev.Meta[wsaudit.MetaImageBytes] != bytes {
		t.Errorf("%s: meta = %+v", name, ev.Meta)
	}
}

func mappedAudit(a auditAdapter, line string) []wsaudit.Envelope {
	_, carried, evs := a.mapLine([]byte(line), time.Now())
	var out []wsaudit.Envelope
	for _, ev := range append(carried, evs...) {
		out = append(out, ev.ev)
	}
	return out
}

func resultOf(t *testing.T, evs []wsaudit.Envelope, kind wsaudit.Kind) wsaudit.Envelope {
	t.Helper()
	got := find(evs, ofKind(kind))
	if len(got) != 1 {
		t.Fatalf("%s events = %+v", kind, evs)
	}
	return got[0]
}

func TestClaudeAuditResultImages(t *testing.T) {
	t.Parallel()
	const content = `[{"type":"image","source":{"type":"base64","data":"abcd"}}]`
	a := newClaudeAudit("s1")
	for name, tc := range map[string]struct {
		line string
		kind wsaudit.Kind
	}{
		"server tool": {`{"type":"assistant","message":{"id":"m1","content":[{"type":"web_fetch_tool_result","tool_use_id":"t1","content":` + content + `}]}}`, wsaudit.KindToolResult},
		"user":        {`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":` + content + `}]}}`, wsaudit.KindToolResult},
		"subagent":    {`{"type":"user","parent_tool_use_id":"p","message":{"content":[{"type":"tool_result","tool_use_id":"t3","content":` + content + `}]}}`, wsaudit.KindSubagent},
	} {
		checkImageMeta(t, name, resultOf(t, mappedAudit(a, tc.line), tc.kind), 1, 4)
	}
}

func TestPiRPCAuditResultImages(t *testing.T) {
	t.Parallel()
	a := newPiRPCAudit("s1", "")
	evs := mappedAudit(a, `{"type":"tool_execution_end","toolCallId":"c1","toolName":"read","result":{"content":[{"type":"text","text":"ok"},{"type":"image","data":"abcd"}]}}`)
	ev := resultOf(t, evs, wsaudit.KindToolResult)
	checkImageMeta(t, "pirpc", ev, 1, 4)
	if ev.Out != "ok" {
		t.Fatalf("out = %q", ev.Out)
	}
}

func TestAgyAuditResultImages(t *testing.T) {
	t.Parallel()
	_, a := newAgyMapper("acp-id").newAudit("s1")
	const image = `{"type":"image","data":"abcd"}`
	for name, fields := range map[string]string{
		"raw output": `"rawOutput":{"content":[` + image + `]}`,
		"content":    `"rawOutput":{"text":"x"},"content":[{"type":"content","content":` + image + `}]`,
		"mirrored":   `"rawOutput":[` + image + `],"content":[{"type":"content","content":` + image + `}]`,
	} {
		evs := mappedAudit(a, agyAuditLine(`{"sessionUpdate":"tool_call","toolCallId":"c","status":"completed",`+fields+`}`))
		checkImageMeta(t, name, resultOf(t, evs, wsaudit.KindToolResult), 1, 4)
	}
}

func TestCodexAuditResultImages(t *testing.T) {
	t.Parallel()
	a := newCodexAudit("s1")
	for name, tc := range map[string]struct{ item, out string }{
		"text and image": {`"type":"mcpToolCall","result":{"content":[{"type":"text","text":"ok"},{"type":"image","data":"abcd"}]}`, "ok"},
		"image only":     {`"type":"mcpToolCall","result":{"content":[{"type":"image","data":"abcd"}]}`, ""},
		"content items":  {`"type":"dynamicToolCall","contentItems":[{"type":"input_image","image_url":"data:image/png;base64,abcd"}]`, ""},
	} {
		evs := mappedAudit(a, `{"method":"item/completed","params":{"threadId":"t","item":{"id":"`+name+`",`+tc.item+`}}}`)
		ev := resultOf(t, evs, wsaudit.KindToolResult)
		checkImageMeta(t, name, ev, 1, 4)
		if tc.out != "" && ev.Out != tc.out {
			t.Errorf("%s: out = %q", name, ev.Out)
		}
	}
}

func auditRequest(ev wsaudit.Envelope) map[string]any {
	req, _ := ev.Meta[wsaudit.MetaRequest].(map[string]any)
	return req
}

func TestAgyAuditRequestChain(t *testing.T) {
	t.Parallel()
	_, a := newAgyMapper("acp-id").newAudit("s1")
	line := func(body string) []wsaudit.Envelope { return mappedAudit(a, agyAuditLine(body)) }
	call := func(id string) map[string]any {
		return auditRequest(resultOf(t, line(`{"sessionUpdate":"tool_call","toolCallId":"`+id+`"}`), wsaudit.KindToolCall))
	}
	usage := func(used string) map[string]any {
		return auditRequest(line(`{"sessionUpdate":"usage_update","used":` + used + `,"size":1000000}`)[0])
	}
	if req := call("c0"); req != nil {
		t.Fatalf("call before usage = %+v", req)
	}
	first := usage("100")
	if first["ctx"] != int64(100) || !strings.HasPrefix(first["id"].(string), "agy-") {
		t.Fatalf("first = %+v", first)
	}
	if got := call("c1"); !reflect.DeepEqual(got, first) {
		t.Fatalf("call = %+v, want %+v", got, first)
	}
	if got := usage("0"); got != nil {
		t.Fatalf("zero usage = %+v", got)
	}
	if second := usage("200"); second["prev_id"] != first["id"] || second["ctx"] != int64(200) {
		t.Fatalf("second = %+v", second)
	}
}

// codexFixtureRequests maps recordings through one adapter and returns the
// usage report events keyed by file and 1-based line.
func codexFixtureRequests(t *testing.T, a *codexAudit, name string) map[int]map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]map[string]any{}
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, ">> ") || line == "" {
			continue
		}
		for _, ev := range mappedAudit(a, line) {
			if ev.Subkind == "thread/tokenUsage/updated" {
				got[i+1] = auditRequest(ev)
			}
		}
	}
	return got
}

func TestCodexAuditRequestChainSkipsReplayedUsage(t *testing.T) {
	t.Parallel()
	hosted := codexFixtureRequests(t, newCodexAudit("s1"), "codex-0.160.0-hosted-lead.jsonl")
	for _, n := range []int{79, 105} {
		if req, ok := hosted[n]; !ok || req != nil {
			t.Errorf("zero-input line %d = %+v (present %v)", n, req, ok)
		}
	}
	if hosted[138] == nil || hosted[138]["prev_id"] != hosted[68]["id"] {
		t.Errorf("chain across the replays: %+v then %+v", hosted[68], hosted[138])
	}

	a := newCodexAudit("s1")
	lead := codexFixtureRequests(t, a, "codex-0.160.0-lead-session.jsonl")
	if lead[384]["ctx"] != int64(16806) {
		t.Fatalf("lead line 384 = %+v", lead[384])
	}
	resumed := codexFixtureRequests(t, a, "codex-0.160.0-resume.jsonl")
	if resumed[15] != nil {
		t.Errorf("repeated total on a live chain = %+v", resumed[15])
	}
	if resumed[30] == nil || resumed[30]["prev_id"] != lead[384]["id"] {
		t.Errorf("first report after the replay = %+v", resumed[30])
	}
}

func TestCodexAuditRequestChainPerThread(t *testing.T) {
	t.Parallel()
	a := newCodexAudit("s1")
	call := func(thread, id string) map[string]any {
		return auditRequest(resultOf(t, mappedAudit(a, `{"method":"item/started","params":{"threadId":"`+thread+`","item":{"id":"`+id+`","type":"commandExecution"}}}`), wsaudit.KindToolCall))
	}
	usage := func(thread, total string) map[string]any {
		return auditRequest(mappedAudit(a, `{"method":"thread/tokenUsage/updated","params":{"threadId":"`+thread+`","tokenUsage":{"last":{"inputTokens":10},"total":{"totalTokens":`+total+`}}}}`)[0])
	}
	first, parallel, other := call("a", "1"), call("a", "2"), call("", "3")
	if !reflect.DeepEqual(first, parallel) || first["ctx"] != nil || first["id"] == other["id"] || !strings.Contains(other["id"].(string), "-default-1") {
		t.Fatalf("provisional = %+v %+v %+v", first, parallel, other)
	}
	closed := usage("a", "1")
	if closed["id"] != first["id"] || closed["ctx"] != int64(10) {
		t.Fatalf("closed = %+v", closed)
	}
	// A turn without tool calls still opens and closes its own request.
	if text := usage("a", "2"); text["prev_id"] != first["id"] || text["ctx"] != int64(10) {
		t.Fatalf("text-only turn = %+v", text)
	}
	_, b := (&codexMapper{}).newAudit("s1")
	if b.(*codexAudit).reqNonce == a.reqNonce {
		t.Fatal("two adapters share a request nonce")
	}
}
