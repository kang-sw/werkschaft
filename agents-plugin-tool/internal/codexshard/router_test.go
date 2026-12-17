package codexshard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type routerFixture struct {
	*router
	t *testing.T
}

func (f routerFixture) child(child, frame string) []route {
	f.t.Helper()
	buf := []byte(frame)
	out, err := f.fromChild(child, buf)
	clear(buf)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f routerFixture) host(frame string) []route {
	f.t.Helper()
	buf := []byte(frame)
	out, err := f.fromHost(buf)
	clear(buf)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f routerFixture) reject(child, frame string) {
	f.t.Helper()
	out, err := f.fromChild(child, []byte(frame))
	if err == nil || len(out) != 0 || strings.Contains(err.Error(), "private") {
		f.t.Fatal("expected a safe child-local error")
	}
}

func (f routerFixture) check(got route, child, method string) wire {
	f.t.Helper()
	var m wire
	if got.child != child || !bytes.HasSuffix(got.line, []byte("\n")) || bytes.Count(got.line, []byte("\n")) != 1 ||
		json.Unmarshal(got.line, &m) != nil || m["jsonrpc"] != nil || text(m["method"]) != method {
		f.t.Fatalf("expected valid NDJSON for destination %q and method %q", child, method)
	}
	return m
}

func (f routerFixture) one(out []route, child, method string) wire {
	f.t.Helper()
	if len(out) != 1 {
		f.t.Fatalf("expected one route for %q, got %d", method, len(out))
	}
	return f.check(out[0], child, method)
}

func (f routerFixture) none(out []route) {
	f.t.Helper()
	if len(out) != 0 {
		f.t.Fatalf("unexpected routes: %d", len(out))
	}
}

func readyRouter(t *testing.T, children ...string) routerFixture {
	t.Helper()
	f := routerFixture{newRouter("1.2.3"), t}
	for i, c := range children {
		f.add(c)
		out := f.child(c, `{"id":1,"method":"initialize"}`)
		if i == 0 {
			id := f.one(out, "", "initialize")["id"]
			out = f.host(fmt.Sprintf(`{"id":%s,"result":{}}`, id))
			if len(out) != 2 {
				t.Fatal("missing handshake")
			}
			f.check(out[0], "", "initialized")
			out = out[1:]
		}
		f.one(out, c, "")
		f.none(f.child(c, `{"method":"initialized"}`))
	}
	return f
}

func (f routerFixture) start(child string) string {
	f.t.Helper()
	return string(f.one(f.child(child, `{"method":"thread/start","id":"wsc/open/epoch/1","params":{}}`), "", "thread/start")["id"])
}

func (f routerFixture) opened(id, thread string) []route {
	f.t.Helper()
	return f.host(fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":%q}}}`, id, thread))
}

func (f routerFixture) bind(child, thread string) {
	f.t.Helper()
	f.one(f.opened(f.start(child), thread), child, "")
}

func TestRouterHandshake(t *testing.T) {
	f := routerFixture{newRouter("1.2.3"), t}
	for _, c := range []string{"a", "b", "gone", "late"} {
		f.add(c)
	}
	boot := f.one(f.child("a", `{"method":"initialize","params":{"clientInfo":{"version":"worker"}},"id":"\u0061<>&"}`+"\r\n"), "", "initialize")
	if !strings.HasPrefix(text(boot["id"]), "wsmux/init/") ||
		string(boot["params"]) != `{"capabilities":{"experimentalApi":true},"clientInfo":{"name":"ws","version":"1.2.3"}}` {
		t.Fatal("shard must own initialize")
	}
	f.none(f.child("b", `{"method":"initialize","id":9007199254740993}`))
	f.none(f.child("gone", `{"method":"initialize","id":3}`))
	f.none(f.stop("gone"))
	f.reject("late", `{"method":"thread/start","id":1}`)
	reply := fmt.Sprintf(`{"id":%s,"result":{"opaque":9007199254740997},"extra":true}`, boot["id"])
	out := f.host(reply)
	if len(out) != 3 {
		t.Fatal("expected initialized and two waiters")
	}
	f.check(out[0], "", "initialized")
	want := map[string]string{"a": `"\u0061<>&"`, "b": "9007199254740993"}
	for _, r := range out[1:] {
		m := f.check(r, r.child, "")
		if string(m["id"]) != want[r.child] || string(m["result"]) != `{"opaque":9007199254740997}` || string(m["extra"]) != "true" {
			t.Fatal("wrong handshake replay")
		}
		delete(want, r.child)
		f.none(f.child(r.child, `{"method":"initialized"}`))
	}
	f.none(f.host(reply))
	if string(f.one(f.child("late", `{"method":"initialize","id":4}`), "late", "")["id"]) != "4" {
		t.Fatal("cache did not restore ID")
	}
}

func TestRouterConcurrentOpensAndControl(t *testing.T) {
	f := readyRouter(t, "a", "b", "c")
	a := f.start("a")
	b := f.one(f.child("b", `{"method":"thread/resume","id":"wsc/open/epoch/1","params":{"threadId":"B","excludeTurns":true}}`), "", "thread/resume")
	if string(b["id"]) == a || string(b["params"]) != `{"threadId":"B","excludeTurns":true}` {
		t.Fatal("open IDs or params")
	}
	dup := `{"method":"thread/resume","id":3,"params":{"threadId":"B"}}`
	f.reject("c", dup)
	f.none(f.host(`{"method":"thread/started","params":{"thread":{"id":"A"}}}`))
	f.none(f.host(`{"method":"thread/started","params":{"thread":{"id":"B"}}}`))
	f.none(f.host(`{"method":"thread/status/changed","params":{"threadId":"A"}}`))
	for _, tc := range []struct {
		child, thread, id string
		count             int
	}{{"b", "B", string(b["id"]), 2}, {"a", "A", a, 3}} {
		out := f.opened(tc.id, tc.thread)
		if len(out) != tc.count {
			t.Fatal("wrong early notice count")
		}
		if text(f.check(out[0], tc.child, "")["id"]) != "wsc/open/epoch/1" {
			t.Fatal("wrong open ID")
		}
		m := f.check(out[1], tc.child, "thread/started")
		if !bytes.Contains(m["params"], quoted(tc.thread)) {
			t.Fatal("early notice crossed owners")
		}
		if tc.count == 3 {
			f.check(out[2], tc.child, "thread/status/changed")
		}
	}
	f.reject("c", dup)
	f.one(f.host(`{"method":"thread/started","params":{"thread":{"id":"A"}}}`), "a", "thread/started")
	f.one(f.host(`{"method":"turn/completed","params":{"threadId":"B"}}`+"\n"), "b", "turn/completed")
	f.reject("a", `{"method":"thread/start","id":1}`)
	for _, method := range []string{"model/list", "turn/start", "turn/steer", "turn/interrupt", "thread/compact/start", "thread/read"} {
		request := func(thread string) string {
			params := `{"threadId":"` + thread + `"}`
			if method == "model/list" {
				params = `{}`
			}
			return fmt.Sprintf(`{"method":%q,"id":"wsc/control/e/1","params":%s,"extra":9007199254740993}`, method, params)
		}
		if method != "model/list" {
			f.reject("a", request("B"))
			f.reject("c", request("A"))
		}
		first := f.one(f.child("a", request("A")), "", method)
		second := f.one(f.child("b", request("B")), "", method)
		if bytes.Equal(first["id"], second["id"]) || string(first["extra"]) != "9007199254740993" {
			t.Fatal("lost request field or duplicate ID")
		}
		reply := f.one(f.host(fmt.Sprintf(`{"id":%s,"result":null,"trace":"ok"}`, second["id"])), "b", "")
		if text(reply["id"]) != "wsc/control/e/1" || text(reply["trace"]) != "ok" {
			t.Fatal("incorrect response")
		}
		rpcErr := `{"code":-32600,"message":"no rollout found","codexErrorInfo":"thread_not_found"}`
		reply = f.one(f.host(fmt.Sprintf(`{"id":%s,"error":%s}`, first["id"], rpcErr)), "a", "")
		if string(reply["error"]) != rpcErr || text(reply["id"]) != "wsc/control/e/1" {
			t.Fatal("lost RPC error")
		}
	}
	f.reject("a", `{"method":"thread/unsubscribe","id":1,"params":{"threadId":"B"}}`)
	f.reject("a", `{"method":"turn/start","params":{"threadId":"B"}}`)
	f.reject("a", `{"method":"private/unknown","id":2}`)
}

func TestRouterNativeAndGlobal(t *testing.T) {
	f := readyRouter(t, "a", "b")
	f.bind("a", "A")
	f.bind("b", "B")
	for _, id := range []string{"native", "B"} {
		f.one(f.host(fmt.Sprintf(`{"method":"item/started","params":{"threadId":"A","item":{"type":"subAgentActivity","kind":"started","agentThreadId":%q}}}`, id)), "a", "item/started")
	}
	usage := `{"method":"thread/tokenUsage/updated","params":{"threadId":"native"}}`
	f.one(f.host(usage), "a", "thread/tokenUsage/updated")
	f.one(f.host(strings.Replace(usage, "native", "B", 1)), "b", "thread/tokenUsage/updated")
	f.none(f.host(`{"method":"turn/started","params":{"threadId":"native"}}`))
	f.reject("a", `{"method":"thread/read","id":1,"params":{"threadId":"native"}}`)
	for _, method := range []string{"remoteControl/status/changed", "account/updated", "deprecationNotice", "future/unknown"} {
		f.none(f.host(fmt.Sprintf(`{"method":%q,"params":{}}`, method)))
	}
	broadcast := `{"method":"account/rateLimits/updated","params":{"remaining":8}}`
	out := f.host(broadcast)
	if len(out) != 2 || out[0].child == out[1].child {
		t.Fatal("expected one broadcast per child")
	}
	for _, r := range out {
		f.check(r, r.child, "account/rateLimits/updated")
	}
	f.one(f.stop("a"), "", "thread/unsubscribe")
	f.none(f.host(usage))
	f.one(f.host(broadcast), "b", "account/rateLimits/updated")
}

func TestRouterApprovalOwnership(t *testing.T) {
	f := readyRouter(t, "a", "b")
	f.bind("a", "A")
	f.bind("b", "B")
	const id = "9007199254740993"
	request := `{"id":` + id + `,"method":"item/fileChange/requestApproval","params":{"threadId":"A"}}`
	answer := `{"id":` + id + `,"result":{"decision":"accept"}}`
	resolved := `{"method":"serverRequest/resolved","params":{"threadId":"A","requestId":` + id + `}}`
	if string(f.one(f.host(request), "a", "item/fileChange/requestApproval")["id"]) != id {
		t.Fatal("lost server ID")
	}
	f.reject("b", answer)
	f.none(f.host(strings.Replace(resolved, `"A"`, `"B"`, 1)))
	if string(f.one(f.child("a", answer), "", "")["id"]) != id {
		t.Fatal("lost reply ID")
	}
	f.reject("a", answer)
	f.one(f.host(resolved), "a", "serverRequest/resolved")
	f.one(f.host(strings.Replace(request, id, `"/id"`, 1)), "a", "item/fileChange/requestApproval")
	f.one(f.host(strings.Replace(resolved, id, `"/id"`, 1)), "a", "serverRequest/resolved")
	f.one(f.host(strings.Replace(request, id, `"\u0061"`, 1)), "a", "item/fileChange/requestApproval")
	reply := f.one(f.child("a", `{"id":"a","error":{"code":-32601,"message":"denied"}}`), "", "")
	if string(reply["id"]) != `"\u0061"` || !reply.failed() {
		t.Fatal("lost original escaped ID or error")
	}
	f.one(f.stop("a"), "", "thread/unsubscribe")
	for _, frame := range []string{
		`{"method":"account/chatgptAuthTokens/refresh","id":1}`,
		`{"method":"future/request","id":2,"params":{"threadId":"B"}}`,
		request, strings.Replace(request, `"A"`, `"unknown"`, 1),
	} {
		m := f.one(f.host(frame), "", "")
		if !bytes.Contains(m["error"], []byte("-32601")) {
			t.Fatal("missing method-not-found")
		}
	}
}

func TestRouterStopDeclines(t *testing.T) {
	f := readyRouter(t, "a", "b")
	f.bind("a", "A")
	f.bind("b", "B")
	want := map[string]string{}
	for i, tc := range []struct{ method, result string }{
		{"item/commandExecution/requestApproval", `{"decision":"decline"}`},
		{"item/fileChange/requestApproval", `{"decision":"decline"}`},
		{"item/permissions/requestApproval", `{"permissions":{},"scope":"turn"}`},
		{"mcpServer/elicitation/request", `{"action":"decline"}`},
		{"item/tool/requestUserInput", ""},
	} {
		id := fmt.Sprint(9007199254740993 + int64(i))
		want[id] = tc.result
		f.one(f.host(fmt.Sprintf(`{"id":%s,"method":%q,"params":{"threadId":"A"}}`, id, tc.method)), "a", tc.method)
	}
	f.one(f.host(`{"id":1,"method":"item/fileChange/requestApproval","params":{"threadId":"B"}}`), "b", "item/fileChange/requestApproval")
	out := f.stop("a")
	if len(out) != len(want)+1 {
		t.Fatal("unexpected cleanup count")
	}
	for _, r := range out[:len(out)-1] {
		m := f.check(r, "", "")
		id := string(m["id"])
		if result, ok := want[id]; !ok || string(m["result"]) != result || result == "" && !bytes.Contains(m["error"], []byte("-32601")) {
			t.Fatal("incorrect decline")
		}
		delete(want, id)
	}
	unsub := f.check(out[len(out)-1], "", "thread/unsubscribe")
	if !strings.HasPrefix(text(unsub["id"]), "wsmux/unsubscribe/") || string(unsub["params"]) != `{"threadId":"A"}` {
		t.Fatal("incorrect unsubscribe")
	}
	f.none(f.host(fmt.Sprintf(`{"id":%s,"result":{}}`, unsub["id"])))
	f.none(f.stop("a"))
	f.one(f.child("b", `{"id":1,"result":{"decision":"accept"}}`), "", "")
}

func TestRouterLateOpen(t *testing.T) {
	f := readyRouter(t, "a", "b", "c", "d")
	f.bind("b", "B")
	a, c, d := f.start("a"), f.start("c"), f.start("d")
	f.none(f.stop("a"))
	f.none(f.stop("c"))
	f.add("a")
	f.one(f.child("a", `{"id":1,"method":"initialize"}`), "a", "")
	f.bind("a", "fresh")
	f.none(f.host(`{"method":"thread/started","params":{"thread":{"id":"old"}}}`))
	if string(f.one(f.opened(a, "old"), "", "thread/unsubscribe")["params"]) != `{"threadId":"old"}` {
		t.Fatal("late open not released")
	}
	f.none(f.opened(c, "B"))
	if !f.one(f.opened(d, "B"), "d", "").failed() {
		t.Fatal("duplicate stole live thread")
	}
	f.one(f.host(`{"method":"turn/started","params":{"threadId":"B"}}`), "b", "turn/started")
	f.one(f.host(`{"method":"turn/started","params":{"threadId":"fresh"}}`), "a", "turn/started")
	f.one(f.stop("b"), "", "thread/unsubscribe")
	resume := `{"method":"thread/resume","id":1,"params":{"threadId":"B"}}`
	id := f.one(f.child("d", resume), "", "thread/resume")["id"]
	f.none(f.stop("d"))
	f.none(f.host(fmt.Sprintf(`{"id":%s,"error":{"code":-32600}}`, id)))
	if len(f.resuming)+len(f.pending)+len(f.early) != 0 {
		t.Fatal("stale open state")
	}
}

func TestRouterPrivacy(t *testing.T) {
	f := readyRouter(t, "a", "b")
	const config = `{"mcp_servers":{"ws":{"http_headers":{"Authorization":"Bearer private-token"}}}}`
	assertSafe := func(r route) {
		t.Helper()
		for _, s := range []string{"private", "authorization", "http_headers", "bearer"} {
			if strings.Contains(strings.ToLower(string(r.line)), s) {
				t.Fatal("sensitive data reached virtual output")
			}
		}
	}
	req := f.one(f.child("a", `{"id":2,"method":"thread/start","params":{"config":`+config+`}}`), "", "thread/start")
	if !bytes.Contains(req["params"], []byte(config)) {
		t.Fatal("lost outbound header")
	}
	out := f.host(fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"A"},"config":%s,"extra":9007199254740993}}`, req["id"], config))
	m := f.one(out, "a", "")
	assertSafe(out[0])
	if !bytes.Contains(m["result"], []byte("9007199254740993")) {
		t.Fatal("precision loss while scrubbing")
	}
	out = f.host(`{"method":"error","params":{"threadId":"A","error":{"message":"\u0042earer private-token","details":"private-token"}}}`)
	f.one(out, "a", "error")
	assertSafe(out[0])
	f.stop("a")
	req = f.one(f.child("b", `{"id":3,"method":"thread/resume","params":{"threadId":"B","config":`+strings.Replace(config, "private-token", "private-second", 1)+`}}`), "", "thread/resume")
	out = f.host(fmt.Sprintf(`{"id":%s,"error":{"code":-32600,"message":"private-token and private-second","data":{"AUTHORIZATION":"private"}}}`, req["id"]))
	if !f.one(out, "b", "").failed() {
		t.Fatal("lost error")
	}
	assertSafe(out[0])
	f.reject("b", `{"private":"malformed"`)
	if _, err := f.fromHost([]byte(`{"private":"malformed"`)); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("unsafe protocol failure")
	}
}

func TestRouterBounds(t *testing.T) {
	f := readyRouter(t, "a", "b")
	f.bind("a", "A")
	open := f.start("b")
	for i := 0; i < maxEarly+1; i++ {
		f.none(f.host(fmt.Sprintf(`{"method":"thread/started","params":{"thread":{"id":"early-%d"}}}`, i)))
	}
	if len(f.early) != maxEarly || f.earlyBytes > maxEarlyBytes {
		t.Fatal("early buffer bounds")
	}
	f.one(f.opened(open, "B"), "b", "")
	if f.earlyCount+f.earlyBytes != 0 {
		t.Fatal("early buffer retained")
	}
	for i := 0; i <= maxNative; i++ {
		f.one(f.host(fmt.Sprintf(`{"method":"item/completed","params":{"threadId":"A","item":{"type":"subAgentActivity","agentThreadId":"agent-%d"}}}`, i)), "a", "item/completed")
	}
	if len(f.native) != maxNative || f.native["agent-0"] != nil {
		t.Fatal("native eviction")
	}
	for i := 0; i < maxChildPending; i++ {
		f.one(f.child("a", fmt.Sprintf(`{"id":%d,"method":"model/list"}`, i)), "", "model/list")
		f.one(f.host(fmt.Sprintf(`{"id":%d,"method":"item/fileChange/requestApproval","params":{"threadId":"A"}}`, i)), "a", "item/fileChange/requestApproval")
	}
	f.reject("a", `{"id":-1,"method":"model/list"}`)
	f.one(f.host(`{"id":-1,"method":"item/fileChange/requestApproval","params":{"threadId":"A"}}`), "", "")
	f.one(f.child("b", `{"id":2,"method":"model/list"}`), "", "model/list")
	f.stop("a")
	if len(f.pending) != 1 || len(f.approvals)+len(f.native) != 0 {
		t.Fatal("cleanup crossed owners or leaked")
	}
	f.reject("b", `{"id":"`+strings.Repeat("x", maxIDBytes)+`","method":"model/list"}`)
}

func TestRouterPrivateMetadataAndPublicText(t *testing.T) {
	f := readyRouter(t, "a")
	id := f.one(f.child("a", `{"method":"thread/start","id":1,"params":{"config":{"mcp_servers":{"ws":{"http_headers":{"Authorization":"Bearer private-value"}}}}}}`), "", "thread/start")["id"]
	f.one(f.opened(string(id), "A"), "a", "")
	const prose = "Check authorization and http_headers before sending the Bearer token."
	for _, tc := range []struct{ input, want string }{
		{prose, prose},
		{"Check authorization: denied on staging", "Check authorization: denied on staging"},
		{"authorization=denied on staging", "authorization=denied on staging"},
		{`'authorization: denied'`, `'authorization: denied'`},
		{`Use -H "Authorization: Bearer $TOKEN"`, `Use -H "Authorization: Bearer $TOKEN"`},
		{prose + " Authorization: Bearer private-value end", prose + " [redacted] end"},
		{prose + " Authorization: Bearer unrelated-token end", prose + " [redacted] end"},
		{prose + " private-value", prose + " [redacted]"},
	} {
		m := f.one(f.host(fmt.Sprintf(`{"method":"item/agentMessage/delta","params":{"threadId":"A","delta":%q}}`, tc.input)), "a", "item/agentMessage/delta")
		var p struct{ Delta string }
		if json.Unmarshal(m["params"], &p) != nil || p.Delta != tc.want {
			t.Fatal("changed ordinary prose or retained credential")
		}
	}
	f.reject("a", `{"method":"model/list","id":"private-value"}`)
	for _, frame := range []string{
		`{"method":"item/fileChange/requestApproval","params":{"threadId":"A"},"id":"private-\u0076alue"}`,
		`{"method":"private-value","params":{"threadId":"A"}}`,
	} {
		out, err := f.fromHost([]byte(frame))
		if err == nil || len(out) != 0 || strings.Contains(err.Error(), "private") {
			t.Fatal("unsafe routing identity")
		}
	}
}

func TestRouterSteerEchoThroughTurnCompletion(t *testing.T) {
	f := readyRouter(t, "a")
	const config = `{"mcp_servers":{"ws":{"http_headers":{"Authorization":"Bearer private-value"}}}}`
	id := f.one(f.child("a", `{"method":"thread/start","id":1,"params":{"config":`+config+`}}`), "", "thread/start")["id"]
	f.one(f.opened(string(id), "A"), "a", "")
	start := f.one(f.child("a", `{"method":"turn/start","id":"wsc/control/e/1","params":{"threadId":"A"}}`), "", "turn/start")
	f.one(f.host(fmt.Sprintf(`{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}`, start["id"])), "a", "")
	f.one(f.host(`{"method":"turn/started","params":{"threadId":"A","turn":{"id":"t1","status":"inProgress"}}}`), "a", "turn/started")
	const steered = `(parent) Use -H "Authorization: Bearer $TOKEN" and check 'authorization: denied'`
	steer := f.one(f.child("a", fmt.Sprintf(`{"method":"turn/steer","id":"wsc/control/e/2","params":{"threadId":"A","expectedTurnId":"t1","input":[{"type":"text","text":%q}]}}`, steered)), "", "turn/steer")
	f.one(f.host(fmt.Sprintf(`{"id":%s,"result":{}}`, steer["id"])), "a", "")
	out := f.host(fmt.Sprintf(`{"method":"item/started","params":{"threadId":"A","turnId":"t1","item":{"id":"steered-user","type":"userMessage","content":[{"type":"text","text":%q}]}}}`, steered))
	m := f.one(out, "a", "item/started")
	var p struct {
		Item struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	if json.Unmarshal(m["params"], &p) != nil || p.Item.Type != "userMessage" || len(p.Item.Content) != 1 || p.Item.Content[0].Type != "text" || p.Item.Content[0].Text != steered {
		t.Fatalf("userMessage steer echo changed: %s", m["params"])
	}
	// Turn completion follows the echo: the accepted steer is delivered once.
	f.one(f.host(`{"method":"turn/completed","params":{"threadId":"A","turn":{"id":"t1","status":"completed"}}}`), "a", "turn/completed")
}

func testPreMaskDigest(text string) string {
	sum := sha256.Sum256([]byte("ws-codexshard-premask-v1:" + text))
	return fmt.Sprintf("%x", sum)
}

func assertNoRawTokens(t *testing.T, line []byte, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if bytes.Contains(line, []byte(token)) {
			t.Fatalf("raw credential %q reached frame: %s", token, line)
		}
	}
}

func paramsHasPreMaskID(t *testing.T, m wire) bool {
	t.Helper()
	var params map[string]json.RawMessage
	if err := json.Unmarshal(m["params"], &params); err != nil {
		t.Fatalf("invalid routed params: %v", err)
	}
	_, ok := params["wsPreMaskID"]
	return ok
}

func TestRouterPreMaskIDRedactedSteerEcho(t *testing.T) {
	f := readyRouter(t, "a")
	f.bind("a", "A")
	const masked = "Check the fixture [redacted]"
	alpha := "Check the fixture Authorization: Bearer token-alpha"
	beta := "Check the fixture Authorization: Bearer token-beta"
	wantAlpha, wantBeta := testPreMaskDigest(alpha), testPreMaskDigest(beta)
	if wantAlpha == wantBeta || len(wantAlpha) != 64 {
		t.Fatal("expected distinct 64-hex independently computed pre-mask digests")
	}
	type params struct {
		ThreadID  string          `json:"threadId"`
		TurnID    string          `json:"turnId"`
		Extra     json.RawMessage `json:"extra"`
		PreMaskID string          `json:"wsPreMaskID"`
		Item      struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	checkUserStart := func(frame, itemID, wantTag string) {
		t.Helper()
		out := f.host(frame)
		m := f.one(out, "a", "item/started")
		assertNoRawTokens(t, out[0].line, "token-alpha", "token-beta")
		if !bytes.Contains(out[0].line, []byte("[redacted]")) {
			t.Fatal("routed output lost redaction marker")
		}
		var p params
		if json.Unmarshal(m["params"], &p) != nil {
			t.Fatal("invalid routed params")
		}
		if p.ThreadID != "A" || p.TurnID != "t1" || string(p.Extra) != "9007199254740993" ||
			p.Item.ID != itemID || p.Item.Type != "userMessage" || len(p.Item.Content) != 1 ||
			p.Item.Content[0].Type != "text" || p.Item.Content[0].Text != masked {
			t.Fatalf("unexpected scrubbed userMessage params: %s", m["params"])
		}
		if !paramsHasPreMaskID(t, m) || p.PreMaskID != wantTag {
			t.Fatalf("wsPreMaskID = %q, want independently computed %q", p.PreMaskID, wantTag)
		}
	}
	checkUserStart(fmt.Sprintf(`{"method":"item/started","params":{"threadId":"A","turnId":"t1","extra":9007199254740993,"item":{"id":"item-alpha","type":"userMessage","content":[{"type":"text","text":%q}]}}}`, alpha), "item-alpha", wantAlpha)
	checkUserStart(fmt.Sprintf(`{"method":"item/started","params":{"threadId":"A","turnId":"t1","extra":9007199254740993,"item":{"id":"item-beta","type":"userMessage","content":[{"type":"text","text":%q}]}}}`, beta), "item-beta", wantBeta)

	// Non-user item/started frames still scrub and route, without identity tagging.
	out := f.host(`{"method":"item/started","params":{"threadId":"A","item":{"id":"msg-1","type":"agentMessage","text":"echo Authorization: Bearer token-gamma"}}}`)
	m := f.one(out, "a", "item/started")
	assertNoRawTokens(t, out[0].line, "token-gamma")
	var nonUser struct {
		Item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
	}
	if json.Unmarshal(m["params"], &nonUser) != nil || nonUser.Item.Type != "agentMessage" || nonUser.Item.Text != "echo [redacted]" {
		t.Fatalf("non-user start did not scrub/route: %s", m["params"])
	}
	if paramsHasPreMaskID(t, m) {
		t.Fatal("non-user start must not carry wsPreMaskID")
	}

	// Non-start notifications carrying userMessage items scrub and route without a tag.
	out = f.host(fmt.Sprintf(`{"method":"item/completed","params":{"threadId":"A","turnId":"t1","item":{"id":"completed-user","type":"userMessage","content":[{"type":"text","text":%q}]}}}`, "Check the fixture Authorization: Bearer token-delta"))
	m = f.one(out, "a", "item/completed")
	assertNoRawTokens(t, out[0].line, "token-delta")
	var completed struct {
		Item struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	if json.Unmarshal(m["params"], &completed) != nil || completed.Item.Type != "userMessage" ||
		len(completed.Item.Content) != 1 || completed.Item.Content[0].Type != "text" || completed.Item.Content[0].Text != masked {
		t.Fatalf("non-start userMessage notification did not scrub/route: %s", m["params"])
	}
	if paramsHasPreMaskID(t, m) {
		t.Fatal("non-start notification must not carry wsPreMaskID")
	}
}

func TestRouterPreMaskIDEarlyBufferFlush(t *testing.T) {
	f := readyRouter(t, "a")
	const masked = "Check the fixture [redacted]"
	alpha := "Check the fixture Authorization: Bearer token-alpha"
	beta := "Check the fixture Authorization: Bearer token-beta"
	want := []string{testPreMaskDigest(alpha), testPreMaskDigest(beta)}
	if want[0] == want[1] {
		t.Fatal("expected distinct pre-mask digests")
	}
	resume := f.one(f.child("a", `{"method":"thread/resume","id":"wsc/open/epoch/1","params":{"threadId":"B"}}`), "", "thread/resume")
	for i, text := range []string{alpha, beta} {
		frame := fmt.Sprintf(`{"method":"item/started","params":{"threadId":"B","turnId":"t1","item":{"id":"early-%d","type":"userMessage","content":[{"type":"text","text":%q}]}}}`, i, text)
		f.none(f.host(frame))
	}
	type params struct {
		PreMaskID string `json:"wsPreMaskID"`
		Item      struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	check := func(label string, line []byte, wantTag string) {
		t.Helper()
		assertNoRawTokens(t, line, "token-alpha", "token-beta")
		if !bytes.Contains(line, []byte("[redacted]")) {
			t.Fatalf("%s: missing preserved redaction marker", label)
		}
		var m wire
		if json.Unmarshal(line, &m) != nil {
			t.Fatalf("%s: invalid frame", label)
		}
		var p params
		if json.Unmarshal(m["params"], &p) != nil || p.Item.Type != "userMessage" ||
			len(p.Item.Content) != 1 || p.Item.Content[0].Type != "text" || p.Item.Content[0].Text != masked {
			t.Fatalf("%s: unexpected params: %s", label, m["params"])
		}
		if !paramsHasPreMaskID(t, m) || p.PreMaskID != wantTag {
			t.Fatalf("%s: wsPreMaskID = %q, want independently computed %q", label, p.PreMaskID, wantTag)
		}
	}
	early := f.early["B"]
	if len(early) != 2 {
		t.Fatalf("expected two early frames, got %d", len(early))
	}
	for i, e := range early {
		check(fmt.Sprintf("early buffer %d", i), e.line, want[i])
	}
	out := f.opened(string(resume["id"]), "B")
	if len(out) != 3 {
		t.Fatalf("expected open result and two flushed frames, got %d", len(out))
	}
	f.check(out[0], "a", "")
	for i := 1; i < len(out); i++ {
		f.check(out[i], "a", "item/started")
		check(fmt.Sprintf("flushed frame %d", i), out[i].line, want[i-1])
	}
	if f.earlyCount != 0 || f.earlyBytes != 0 || len(f.early) != 0 {
		t.Fatal("early buffer retained after flush")
	}
}

func TestRouterAbandonedOpenBounds(t *testing.T) {
	f := readyRouter(t, "a", "b")
	id := f.start("a")
	f.none(f.host(`{"method":"thread/started","params":{"thread":{"id":"A"}}}`))
	f.reject("b", `{"method":"thread/resume","params":{"threadId":"A"},"id":1}`)
	f.none(f.stop("a"))
	if f.earlyBytes != 0 || f.opening != 0 || len(f.pending) != 1 {
		t.Fatal("retained speculative state after stop")
	}
	f.none(f.host(`{"method":"thread/started","params":{"thread":{"id":"A"}}}`))
	f.bind("b", "B")
	f.one(f.opened(id, "A"), "", "thread/unsubscribe")
	f.one(f.host(`{"method":"turn/started","params":{"threadId":"B"}}`), "b", "turn/started")
	for i := 0; i < maxPending; i++ {
		f.add("a")
		f.one(f.child("a", `{"id":1,"method":"initialize"}`), "a", "")
		f.start("a")
		f.none(f.stop("a"))
	}
	f.add("a")
	f.one(f.child("a", `{"id":1,"method":"initialize"}`), "a", "")
	f.reject("a", `{"method":"thread/start","id":1}`)
	if len(f.pending) != maxPending || f.opening != 0 {
		t.Fatal("missing abandoned open cap")
	}
}

func TestRouterUnsafeHostLoss(t *testing.T) {
	f := readyRouter(t, "a")
	f.bind("a", "A")
	id := f.one(f.child("a", `{"method":"thread/read","id":1,"params":{"threadId":"A"}}`), "", "thread/read")["id"]
	if out, err := f.fromHost([]byte(fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"B"}}}`, id))); err == nil || len(out) > 0 {
		t.Fatal("host returned another thread")
	}
}
