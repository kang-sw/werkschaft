package wsagent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCodexCaptureScrubsPrivateMetadata(t *testing.T) {
	t.Parallel()
	capture := &codexLiveCapture{}
	for _, line := range []string{
		`>> {"id":"client-id","method":"thread/start","params":{"cwd":"/example/private-work","threadId":"opaque-thread","config":{"mcp_servers":{"ws":{"http_headers":{"Authorization":"Bearer private-token","X-Probe":"private-header"},"required":true}}}}}`,
		`{"method":"remoteControl/status/changed","params":{"status":"disabled","serverName":"machine.private.invalid","installationId":"installation-identity"}}`,
		`{"method":"account/updated","params":{"authMode":"private-auth","planType":"private-plan","account_id":"private-account","email":"owner@example.invalid"}}`,
		`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":88,"resetsAt":1111111111,"windowDurationMins":300},"credits":{"hasCredits":true,"balance":"private-balance"},"availableAccessPrograms":{"private-program":true},"planType":"private-plan"}}}`,
		`{"result":{"userAgent":"private-machine","codexHome":"/example/private-home","data":[{"path":"/example/private-file","hostname":"machine.private.invalid","sourcePath":"/example/private-source","environmentId":"private-environment","projectId":"private-project","runtimeWorkspaceRoots":["/example/private-work"],"gitInfo":{"originUrl":"private-origin"},"instructionSources":["private-instructions"],"model":"synthetic-model"}]}}`,
		`>> {"method":"thread/resume","params":{"config":{"mcp_servers":{"ws":{"HtTp_HeAdErS":{"X-Key":"private-key"}}},"mcp_servers.other.httpHeaders.Authorization":"private-dotted"}}}`,
		`{"result":{"data":[{"aUtHoRiZaTiOn":"private-auth-value","nested":["ok",["trace bEaReR\tprivate-echo",{"detail":"Authorization: Bearer private-detail"}]]},{"Bearer private-key":"hidden","message":"{\"authorization\":\"private-embedded\"}"}]}}`,
	} {
		if input, ok := strings.CutPrefix(line, ">> "); ok {
			capture.record(">> ", []byte(input))
		} else {
			capture.record("", []byte(line))
		}
	}
	if buffered := strings.ToLower(strings.Join(capture.lines, "\n")); strings.Contains(buffered, "private-") || strings.Contains(buffered, "bearer") {
		t.Fatal("capture buffered private metadata")
	}
	path := t.TempDir() + "/capture.jsonl"
	capture.save(t, path, nil)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"private-", "private.", "@", "/example/"} {
		if strings.Contains(string(raw), marker) {
			t.Fatalf("capture retained private metadata marker %q", marker)
		}
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 7 || !strings.HasPrefix(lines[5], ">> ") || !strings.HasPrefix(lines[0], ">> ") {
		t.Fatal("sanitization changed line order or client-line direction")
	}
	for _, line := range lines {
		var message map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, ">> ")), &message); err != nil {
			t.Fatal(err)
		}
		assertCodexCapturePrivacy(t, message)
	}
	var first codexWire
	_ = json.Unmarshal([]byte(strings.TrimPrefix(lines[0], ">> ")), &first)
	if rawString(first.ID) != "client-id" || jsonAt(first.Params, "threadId") != "opaque-thread" {
		t.Fatal("sanitization must preserve opaque protocol correlation ids")
	}
	if jsonAt(first.Params, "config", "mcp_servers", "ws", "required") != true {
		t.Fatal("sanitization removed non-private MCP configuration")
	}
	var limits codexWire
	_ = json.Unmarshal([]byte(lines[3]), &limits)
	if jsonAt(limits.Params, "rateLimits", "primary", "windowDurationMins") != float64(300) {
		t.Fatal("sanitization must preserve the limit window's protocol shape")
	}
}

func TestCodexHostedFixturePrivacy(t *testing.T) {
	t.Parallel()
	messages := readCodexFixture(t, "codex-0.160.0-hosted-lead.jsonl")
	accounts, limits, remote := 0, 0, 0
	for _, message := range messages {
		raw, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		assertCodexCapturePrivacy(t, value)
		switch message.Method {
		case "account/updated":
			accounts++
		case "account/rateLimits/updated":
			limits++
		case "remoteControl/status/changed":
			remote++
		}
	}
	if accounts == 0 || limits == 0 || remote == 0 {
		t.Fatal("privacy checks must exercise recorded account, quota and remote-control messages")
	}
}

func assertCodexCapturePrivacy(t *testing.T, value any) {
	t.Helper()
	switch value := value.(type) {
	case map[string]any:
		for key, child := range value {
			if codexCaptureHeader.MatchString(key) || codexCaptureCredential.MatchString(key) {
				t.Error("capture retained an authentication field")
			}
			switch strings.ToLower(strings.ReplaceAll(key, "_", "")) {
			case "cwd", "hostname", "accountid", "email", "installationid", "environmentid", "projectid",
				"codexhome", "runtimeworkspaceroots", "sourcepath", "path", "gitinfo", "instructionsources",
				"credits", "individuallimit", "spendcontrolreached", "ratelimitreachedtype", "availableaccessprograms":
				t.Errorf("capture retained private field %q", key)
			case "plantype":
				if child != "synthetic-plan" {
					t.Error("plan must be synthetic")
				}
			case "authmode":
				if child != "synthetic-auth" {
					t.Error("authentication mode must be synthetic")
				}
			case "usedpercent":
				if child != float64(42) {
					t.Error("quota consumption must be synthetic")
				}
			case "resetsat":
				if child != float64(2_000_000_000) {
					t.Error("quota reset must be synthetic")
				}
			case "useragent":
				if child != "synthetic-agent" {
					t.Error("user agent must not retain machine details")
				}
			case "servername":
				if strings.Contains(child.(string), ".") {
					t.Error("server name must not be a hostname")
				}
			}
			assertCodexCapturePrivacy(t, child)
		}
	case []any:
		for _, child := range value {
			assertCodexCapturePrivacy(t, child)
		}
	case string:
		if codexCaptureCredential.MatchString(value) {
			t.Error("capture retained an authentication credential")
		}
		if strings.Contains(value, "@") || strings.Contains(value, ".local") || strings.Contains(value, "/Users/") {
			t.Error("capture contains an email, local hostname or user home")
		}
	}
}
