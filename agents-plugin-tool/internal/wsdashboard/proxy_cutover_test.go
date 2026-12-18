package wsdashboard

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// TestProxyCutoverRefusesOldMinorHelloThenAdmitsCurrent exercises the direct
// /mcp proxy route across the 0.55.11 -> 0.56.0 minor boundary: an old versioned
// launcher hello is refused before a session exists, while the updated 0.56.0
// launcher is accepted and drives a normal bidirectional MCP exchange.
func TestProxyCutoverRefusesOldMinorHelloThenAdmitsCurrent(t *testing.T) {
	h := &echoHandler{}
	d, err := StartDaemon(DaemonOptions{
		Dir: t.TempDir(), Port: 0, Version: "0.56.0",
		LockWait: 200 * time.Millisecond, Proxy: h,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	old := testHello(map[string]string{"PATH": "/usr/bin"})
	old.Version = "0.55.11"
	conn, reader, status := proxyUpgrade(t, d, d.Endpoint().Token)
	if !strings.Contains(status, "101") {
		t.Fatalf("old minor upgrade: %s", status)
	}
	refused := sendHello(t, conn, reader, old)
	if refused.OK || refused.Reason == "" {
		t.Fatalf("old 0.55.11 hello accept = %+v, want refusal with reason", refused)
	}
	if !strings.Contains(refused.Reason, "0.55.11") || !strings.Contains(refused.Reason, "0.56.0") {
		t.Fatalf("old 0.55.11 refusal reason = %q, want both launcher and daemon versions", refused.Reason)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("old minor stream after refusal = %v, want EOF", err)
	}
	if d.ProxySessions() != 0 {
		t.Fatalf("refused old minor opened %d session(s)", d.ProxySessions())
	}
	h.mu.Lock()
	oldHellos := len(h.hellos)
	h.mu.Unlock()
	if oldHellos != 0 {
		t.Fatalf("handler saw %d refused old minor hello(s), want 0", oldHellos)
	}

	current := testHello(map[string]string{"PATH": "/usr/bin"})
	current.Version = "0.56.0"
	conn, reader, status = proxyUpgrade(t, d, d.Endpoint().Token)
	if !strings.Contains(status, "101") {
		t.Fatalf("current minor upgrade: %s", status)
	}
	accept := sendHello(t, conn, reader, current)
	if !accept.OK || accept.Version != "0.56.0" || accept.PID != d.Endpoint().PID {
		t.Fatalf("current 0.56.0 hello accept = %+v", accept)
	}
	request := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	if _, err := conn.Write([]byte(request + "\n")); err != nil {
		t.Fatal(err)
	}
	reply, err := reader.ReadString('\n')
	if err != nil || reply != request+"\n" {
		t.Fatalf("initialize exchange = %q (%v)", reply, err)
	}
	second := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	if _, err := conn.Write([]byte(second + "\n")); err != nil {
		t.Fatal(err)
	}
	reply, err = reader.ReadString('\n')
	if err != nil || reply != second+"\n" {
		t.Fatalf("tools/list exchange = %q (%v)", reply, err)
	}
	h.mu.Lock()
	seen := append([]ProxyHello(nil), h.hellos...)
	h.mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("accepted handler hellos = %d, want 1", len(seen))
	}
	if seen[0].Version != "0.56.0" || seen[0].OwnerPID != current.OwnerPID || seen[0].Env["PATH"] != "/usr/bin" {
		t.Fatalf("handler saw current hello %+v", seen[0])
	}
	raw, _ := json.Marshal(seen[0])
	if !strings.Contains(string(raw), `"version":"0.56.0"`) {
		t.Fatalf("recorded hello = %s, want version 0.56.0", raw)
	}
}
