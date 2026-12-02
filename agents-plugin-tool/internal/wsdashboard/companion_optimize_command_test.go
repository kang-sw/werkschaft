package wsdashboard

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"strings"
	"testing"
	"time"
)

func TestCompanionOptimizeMessageWrite(t *testing.T) {
	for _, command := range []messageRequest{{Command: "optimize-avatar-animation", Args: "calmer"}, {Text: "/optimize-avatar-animation calmer"}, {Text: "/optimize-avatar-animation\tcalmer"}, {Text: "/optimize-avatar-animation"}} {
		for _, mode := range []string{"remote", "unbound", "upstream", "valid"} {
			t.Run(mode+command.Text+command.Command, func(t *testing.T) {
				d := &Daemon{}
				pack := &companionPack{info: companionPackInfo{ID: "avatar", Source: "local", Schema: companionPackVRMSchema}, manifest: []byte(`{"clips_v2":{"wave":"wave.clip2.json"},"expressions":{"happy":{}},"gestures":{"hello":{}}}`)}
				if mode == "upstream" {
					pack.info.Origin = &companionSidecar{Kind: "git"}
				}
				d.companionPacks.active.Store(&companionSnapshot{byID: map[string]*companionPack{"avatar": pack}})
				if mode != "unbound" {
					d.companionStudio.byReply = map[string]*companionStudioBinding{"studio": {session: CompanionStudioSession{PackID: "avatar", Cwd: "/pack/root"}}}
				}
				raw, _ := json.Marshal(command)
				dir := t.TempDir()
				status, answer := d.messageWrite(dir, "studio", raw, mode != "remote", time.Now())
				want := 200
				if mode == "remote" {
					want = 403
				} else if mode != "valid" {
					want = 409
				}
				if status != want {
					t.Fatalf("status=%d want %d: %v", status, want, answer)
				}
				if want != 200 {
					return
				}
				held, err := wsinbox.Held(dir)
				if err != nil || len(held) != 1 {
					t.Fatalf("held=%v err=%v", held, err)
				}
				e := held[0].Entry
				if e.Command != nil {
					t.Fatal("sent as command")
				}
				text := e.Text()
				for _, s := range []string{"wave", "happy", "hello", "onEvent(event, ctx)", "tick(dtMs, ctx)", "id?: string", "1..55", "harness-native file tools", "/pack/root", "reference.js", `"stateMachine": "state-machine.js"`, "state-machine-validation", "last_validation_error"} {
					if !strings.Contains(text, s) {
						t.Errorf("missing %q", s)
					}
				}
				if strings.Contains(text, "Read the `optimize-avatar-animation` playbook") {
					t.Fatal("playbook fallback leaked")
				}
			})
		}
	}
}

func TestCompanionOptimizeExactToken(t *testing.T) {
	d := &Daemon{}
	for _, text := range []string{"/optimize-avatar-animation-extra", " /optimize-avatar-animation", "say /optimize-avatar-animation"} {
		req := messageRequest{Text: text}
		if status, _ := d.companionOptimizeCommand("", &req, true); status != 0 || req.Text != text {
			t.Fatalf("intercepted %q", text)
		}
	}
}
