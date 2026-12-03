package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestExtChatHostMemoryPolicyAndLabel(t *testing.T) {
	lead, child := "leadextchat001", "childextchat001"
	host := &fakeConvAgentHost{records: map[string]AgentRecordSnapshot{
		lead:  {ReplyID: lead, Lead: true, Label: "Owner label", ExtChatAccess: []string{"alpha"}},
		child: {ReplyID: child, Lead: true, Parent: &AgentRecordParent{ReplyID: lead}, ExtChatAccess: []string{"alpha"}},
	}}
	d := &Daemon{agents: host}
	before := wsstate.FileIOCounters()
	if got := d.ExtChatAccess(lead); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("lead=%v", got)
	}
	if d.ExtChatAccess(child) != nil || d.ExtChatAccess("missing") != nil {
		t.Fatal("child/missing access")
	}
	if d.ExtChatSessionLabel(lead) != "Owner label" || d.ExtChatSessionLabel("missing") != "missing" {
		t.Fatal("bound label")
	}
	grants := d.ExtChatAccess(lead)
	grants[0] = "changed"
	if d.ExtChatAccess(lead)[0] != "alpha" {
		t.Fatal("snapshot alias")
	}
	rec := host.records[lead]
	rec.ExtChatAccess = nil
	host.records[lead] = rec
	if d.ExtChatAccess(lead) != nil {
		t.Fatal("revocation not live")
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
		t.Fatalf("RAM reads touched files: before=%v after=%v", before, after)
	}
}

type liveExtChatAgent struct {
	*fakeConvAgentHost
	plugins []string
}

func (h *liveExtChatAgent) ExtChatAccess(string) []string { return h.plugins }

func TestExtChatHostOptionalPolicyAndPluginMetadata(t *testing.T) {
	d, mux, _ := extChatAPIFixture(t)
	host := &liveExtChatAgent{fakeConvAgentHost: &fakeConvAgentHost{}, plugins: []string{"chat-test"}}
	d.agents = host
	if got := d.ExtChatAccess("leadextchat001"); !slices.Equal(got, host.plugins) {
		t.Fatalf("live host: %v", got)
	}
	got := d.ExtChatAccess("leadextchat001")
	got[0] = "mutated"
	if host.plugins[0] != "chat-test" {
		t.Fatal("live policy alias")
	}
	d.rememberExtChatPlugin("private-plugin", "Private name")
	// Closing the cache proves these public projections cannot query SQLite.
	if err := d.extCache.Close(); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	plugins := d.ExtChatPlugins([]string{"chat-test", "missing", "chat-test"})
	if len(plugins) != 1 || plugins[0].PluginID != "chat-test" || plugins[0].DisplayName != "Chat Test" || plugins[0].Status != "ready" || !plugins[0].Capabilities["chat"] {
		t.Fatalf("plugins=%+v", plugins)
	}
	plugins[0].Capabilities["chat"] = false
	plugins[0].Limits.SupportedReactions[0] = "changed"
	if again := d.ExtChatPlugins([]string{"chat-test"}); !again[0].Capabilities["chat"] || again[0].Limits.SupportedReactions[0] == "changed" {
		t.Fatal("runtime metadata alias")
	}
	if got := d.ExtChatPlugins(nil); len(got) != 0 {
		t.Fatal("metadata escaped allowlist")
	}
	res := extChatAPIRequest(mux, http.MethodGet, "/api/ext/chat/plugins", "")
	if res.Code != 200 {
		t.Fatalf("picker: %d %s", res.Code, res.Body.String())
	}
	var body struct {
		Plugins []ExtChatPluginInfo `json:"plugins"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Plugins) != 2 || body.Plugins[0].PluginID != "chat-test" || body.Plugins[1].PluginID != "private-plugin" {
		t.Fatalf("picker=%s", res.Body.String())
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
		t.Fatalf("RAM plugin views touched files: before=%v after=%v", before, after)
	}
	t.Log("plugin metadata and picker: 0 file operations, closed SQLite handle")
}

func TestExtChatPluginsNilServiceAndLocalGate(t *testing.T) {
	d := &Daemon{}
	mux := http.NewServeMux()
	d.registerExtChatAPI(mux)
	w := extChatAPIRequest(mux, http.MethodGet, "/api/ext/chat/plugins", "")
	if w.Code != 200 || w.Body.String() != "{\"plugins\":[]}\n" {
		t.Fatalf("nil service=%d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/ext/chat/plugins", nil)
	r.RemoteAddr = "203.0.113.1:1234"
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("remote status=%d", w.Code)
	}
	if w := extChatAPIRequest(mux, http.MethodPost, "/api/ext/chat/plugins", "{}"); w.Code != 405 {
		t.Fatalf("method=%d", w.Code)
	}
}
