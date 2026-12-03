package wsext

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPythonSDKTemplateSupervisor(t *testing.T) {
	// Only absence of Python 3 is a skip; malformed templates, SDK imports, and
	// failed protocol exchanges remain failures in every test lane.
	var python string
	for _, name := range []string{"python3", "python"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		raw, err := exec.Command(path, "-c", "import sys; print(sys.version_info.major)").Output()
		if err == nil && strings.TrimSpace(string(raw)) == "3" {
			python = path
			break
		}
	}
	if python == "" {
		t.Skip("Python 3 interpreter is not installed")
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	root := t.TempDir()
	cache, err := OpenCache(root, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	// This package's generic smoke validates transport and raw cache ownership;
	// dashboard E2E separately validates the domain projection.
	for _, spec := range []RecordTypeSpec{
		{Name: "chat.workspace", KeyFields: []string{"workspace_id"}},
		{Name: "chat.conversation", KeyFields: []string{"workspace_id", "conv_id"}},
		{Name: "chat.message", KeyFields: []string{"workspace_id", "conv_id", "ext_msg_id"}},
	} {
		if err := cache.RegisterRecordType(spec); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "sdk", "ws-ext-python", "template-chat-adapter"))
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(SupervisorOptions{StateStore: NewStateStore(filepath.Join(root, StateFileName)), Cache: cache, PythonResolver: func() (string, []string, error) { return python, nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close(context.Background())
	if _, err := sup.Register(PluginSpec{ID: "template-chat-adapter", Dir: dir, Runtime: RuntimePython, Entrypoint: "adapter.py", RunMode: RunModeOnDemand, TrustConsentValid: true}, true); err != nil {
		t.Fatal(err)
	}
	if err := sup.Call(ctx, "template-chat-adapter", MethodExtPing, nil, nil); err != nil {
		t.Fatal(err)
	}
	snap, ok := sup.Snapshot("template-chat-adapter")
	if !ok || !snap.Running || snap.AuthState != AuthStateAuthenticated {
		t.Fatalf("handshake %+v", snap)
	}
	if err := sup.SyncNow(ctx, "template-chat-adapter", "general", "demo"); err != nil {
		t.Fatal(err)
	}
	var result struct {
		ExtMsgID    string `json:"ext_msg_id"`
		ClientMsgID string `json:"client_msg_id"`
	}
	if err := sup.Call(ctx, "template-chat-adapter", "msg/send", map[string]any{"workspace_id": "demo", "conversation_ext_id": "general", "client_msg_id": "sdk-smoke", "text_md": "Python supervisor smoke"}, &result); err != nil {
		t.Fatal(err)
	}
	if result.ExtMsgID == "" || result.ClientMsgID != "sdk-smoke" {
		raw, _ := json.Marshal(result)
		t.Fatalf("send result %s", raw)
	}
	record, found, err := cache.GetRecord(ctx, "template-chat-adapter", "chat.message", map[string]any{"workspace_id": "demo", "conv_id": "general", "ext_msg_id": result.ExtMsgID})
	if err != nil || !found || record.Data["client_msg_id"] != "sdk-smoke" {
		t.Fatalf("committed Python echo: %+v found=%v err=%v", record, found, err)
	}
}
