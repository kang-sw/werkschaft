package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	routerAttachmentKey    = "router_0123456789abcdef0123456789abcdef"
	routerAttachmentPNG    = "0123456789abcdef-1.png"
	routerAttachmentText   = "0123456789abcdef-1.txt"
	routerAttachmentSecret = "router-attachment-secret-5521"
)

// routerAttachmentBinding is the connection-proved explorer binding plus the
// runner's live owner lookup. owner "" refuses, as for a board or revoked
// worker; flip refuses after the first lookup.
type routerAttachmentBinding struct {
	*routerTestBinding
	owner   string
	lookups int
	flip    bool
}

func (b *routerAttachmentBinding) RouterExploreLead(id, key string) (string, bool) {
	b.lookups++
	if !b.RouterExploreActive(id, key) || b.owner == "" || b.flip && b.lookups > 1 {
		return "", false
	}
	return b.owner, true
}

type routerAttachmentFixture struct {
	*hostedKeyFixture
	s     *Server
	b     *routerAttachmentBinding
	state string
	lead  string
}

// A synthetic router_ key has no session store entry and so no lineage: any
// Lead relation the guard admits can only come from the owner lookup.
func newRouterAttachmentFixture(t *testing.T) *routerAttachmentFixture {
	t.Helper()
	f := newHostedKeyFixture(t)
	lead := wsmailbox.ReplyID(f.hosted)
	// A real silent worker and its owning lead both have live runner records,
	// even though its private router_ key has no ordinary session-store row.
	f.records.Set(wsagent.Record{ReplyID: lead, WSKey: f.hosted, Root: f.root, Lead: true})
	f.records.Set(wsagent.Record{ReplyID: wsmailbox.ReplyID(routerAttachmentKey), WSKey: routerAttachmentKey, Root: f.root,
		Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead}})
	b := &routerAttachmentBinding{routerTestBinding: &routerTestBinding{
		stubCallerBinding: stubCallerBinding{backend: wsagent.BackendClaude}, fakeTranscriptHost: newFakeTranscriptHost(),
		childKey: routerAttachmentKey, leadID: lead, root: f.root,
	}, owner: lead}
	env := append(os.Environ(), EnvFromMap(map[string]string{
		wsagent.EnvAgentSessionKey: routerAttachmentKey, wsagent.EnvAllowedTools: routerReadTools,
		wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), wsagent.EnvNoDashboard: "1",
	})...)
	s := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Env: env, Harness: wsagent.BackendClaude, Conversation: wsmailbox.ReplyID(routerAttachmentKey),
		RouterExplore: true, CallerBinding: b, RecordReader: f.records, Transcript: b, ExecCutover: wsagent.BackendClaude,
	})
	t.Cleanup(s.Close)
	state := t.TempDir()
	s.dashboard.dir = func() (string, error) { return state, nil }
	if !s.routerExploreActive() {
		t.Fatal("precondition: explorer connection is live")
	}
	return &routerAttachmentFixture{hostedKeyFixture: f, s: s, b: b, state: state, lead: lead}
}

func (f *routerAttachmentFixture) attachment(id, name string) string {
	return filepath.Join(f.state, "sessions", id, "inbox", "attachments", name)
}

func (f *routerAttachmentFixture) call(tool string, args map[string]any) response {
	raw, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
	return f.s.callTool(context.Background(), request{ID: json.RawMessage("1"), Method: "tools/call", Params: raw})
}

// refused asserts a protected refusal that discloses neither text nor pixels.
func (f *routerAttachmentFixture) refused(t *testing.T, tool string, args map[string]any, want string) {
	t.Helper()
	resp := f.call(tool, args)
	text := doResponseText(resp)
	if resp.Error != nil {
		text = resp.Error.Message
	}
	if (resp.Error == nil && !responseIsError(resp)) || !strings.Contains(text, want) || strings.Contains(text, routerAttachmentSecret) {
		t.Errorf("%s %v: want refusal %q without content: %s", tool, args["path"], want, text)
		return
	}
	if resp.Error == nil {
		for _, block := range studioBlocks(t, resp) {
			if block.Type == "image" {
				t.Errorf("%s %v returned pixels", tool, args["path"])
			}
		}
	}
}

func TestRouterAttachmentOwnLeadImageAndText(t *testing.T) {
	f := newRouterAttachmentFixture(t)
	data := studioTestPNG(t)
	png := f.attachment(f.lead, routerAttachmentPNG)
	fsCacheGuardWrite(t, png, string(data))
	text := f.attachment(f.lead, routerAttachmentText)
	fsCacheGuardWrite(t, text, routerAttachmentSecret)
	for _, format := range []string{"text", "json"} {
		checkFSImage(t, f.call("fs.read", map[string]any{"path": png, "format": format}), png, "image/png", data, format == "json")
		if resp := f.call("fs.read", map[string]any{"path": text, "format": format}); responseIsError(resp) || !strings.Contains(doResponseText(resp), routerAttachmentSecret) {
			t.Fatalf("own-Lead text attachment (%s): %s", format, doResponseText(resp))
		}
	}
	// The relation is fs.read-only and adds no lineage or stored session.
	g := f.s.newFSCacheGuard(routerAttachmentKey)
	if g.related(f.lead) || g.exploreLead != nil {
		t.Fatal("plain guard related the explorer to its Lead")
	}
	if _, ok := f.s.lookupSession(f.hosted); ok {
		t.Fatal("explorer adopted the Lead session")
	}
	for _, tool := range []string{"fs.list", "fs.grep", "fs.glob"} {
		for _, path := range []string{png, filepath.Dir(png)} {
			f.refused(t, tool, fsCacheGuardArgs(tool, path, ""), errFSCacheProtected.Error())
		}
	}
}

func TestRouterAttachmentBoundaryMatrix(t *testing.T) {
	f := newRouterAttachmentFixture(t)
	data := studioTestPNG(t)
	child := wsmailbox.ReplyID(f.child)
	allowed := f.attachment(f.lead, routerAttachmentPNG)
	fsCacheGuardWrite(t, allowed, string(data))
	leadDir := filepath.Join(f.state, "sessions", f.lead)
	inboxSecret := filepath.Join(leadDir, "inbox", "0123456789abcdef-1.json")
	fsCacheGuardWrite(t, inboxSecret, routerAttachmentSecret)
	denied := map[string]string{
		"cross-Lead":         f.attachment(wsmailbox.ReplyID(f.peer), routerAttachmentPNG),
		"Lead descendant":    f.attachment(child, routerAttachmentPNG),
		"directory":          filepath.Dir(allowed),
		"unvalidated name":   f.attachment(f.lead, "bad.png"),
		"traversal":          filepath.Dir(allowed) + string(filepath.Separator) + ".." + string(filepath.Separator) + "0123456789abcdef-1.json",
		"Lead inbox entry":   inboxSecret,
		"Lead screenshot":    filepath.Join(leadDir, "screenshots", fsCacheGuardShot),
		"Lead session state": filepath.Join(leadDir, "meta.json"),
		"daemon state":       filepath.Join(f.state, "dashboard.db"),
	}
	for name, path := range denied {
		if name != "directory" && name != "traversal" && name != "Lead inbox entry" {
			fsCacheGuardWrite(t, path, string(data)+routerAttachmentSecret)
		}
		t.Run(name, func(t *testing.T) { f.refused(t, "fs.read", map[string]any{"path": path}, errFSCacheProtected.Error()) })
	}
	t.Run("symlink", func(t *testing.T) {
		link := f.attachment(f.lead, "0123456789abcdef-2.txt")
		if err := os.Symlink(inboxSecret, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink privilege unavailable: %v", err)
			}
			t.Fatal(err)
		}
		f.refused(t, "fs.read", map[string]any{"path": link}, errFSCacheProtected.Error())
		outside := filepath.Join(f.root, "peer.png")
		if err := os.Symlink(denied["cross-Lead"], outside); err != nil {
			t.Fatal(err)
		}
		f.refused(t, "fs.read", map[string]any{"path": outside}, errFSCacheProtected.Error())
	})
	t.Run("wrong key", func(t *testing.T) {
		f.refused(t, "fs.read", map[string]any{"path": allowed, "session_key": f.hosted}, "read-only exploration")
		if f.s.routerExploreAttachmentLead(f.hosted) != "" || f.s.routerExploreAttachmentLead("") != "" {
			t.Fatal("owner relation followed a non-connection key")
		}
	})
	t.Run("ancestor", func(t *testing.T) {
		// Owning a child Lead never reaches its parent's attachments.
		f.b.owner = child
		defer func() { f.b.owner = f.lead }()
		fsCacheGuardWrite(t, f.attachment(child, routerAttachmentText), routerAttachmentSecret)
		if resp := f.call("fs.read", map[string]any{"path": f.attachment(child, routerAttachmentText)}); responseIsError(resp) {
			t.Fatalf("owned child Lead: %s", doResponseText(resp))
		}
		f.refused(t, "fs.read", map[string]any{"path": allowed}, errFSCacheProtected.Error())
	})
	t.Run("owner refused", func(t *testing.T) {
		// A board or otherwise ineligible worker has no owner: no fallback.
		f.b.owner = ""
		defer func() { f.b.owner = f.lead }()
		f.refused(t, "fs.read", map[string]any{"path": allowed}, errFSCacheProtected.Error())
	})
	t.Run("revoked between checks", func(t *testing.T) {
		probe, err := os.Open(allowed)
		if err != nil {
			t.Fatal(err)
		}
		_, handle := fsHandlePath(probe)
		probe.Close()
		if !handle && fsGuardResolve(allowed) == filepath.Clean(allowed) {
			return // only one judgement on this platform; nothing to re-prove
		}
		f.b.flip, f.b.lookups = true, 0
		defer func() { f.b.flip = false }()
		f.refused(t, "fs.read", map[string]any{"path": allowed}, errFSCacheProtected.Error())
		if f.b.lookups < 2 {
			t.Fatalf("ownership proved %d time(s); every judgement must re-prove it", f.b.lookups)
		}
	})
	t.Run("retired", func(t *testing.T) {
		f.b.retired = true
		defer func() { f.b.retired = false }()
		f.refused(t, "fs.read", map[string]any{"path": allowed}, "read-only exploration")
		if f.s.routerExploreAttachmentLead(routerAttachmentKey) != "" {
			t.Fatal("retired explorer kept its owner relation")
		}
	})
	t.Run("ordinary connection", func(t *testing.T) {
		// Without the pinned explorer marker the same binding grants nothing.
		s := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", CallerBinding: f.b, RecordReader: f.records,
			Env: append(os.Environ(), EnvFromMap(map[string]string{wsagent.EnvAgentSessionKey: f.peer})...)})
		t.Cleanup(s.Close)
		s.dashboard.dir = func() (string, error) { return f.state, nil }
		// Enable daemon read tools as newFSCacheGuardFixture does, so the
		// refusal below is the cache guard's.
		s.conversation, s.execCutover = wsmailbox.ReplyID(f.peer), "codex"
		if s.routerExplore || s.routerExploreAttachmentLead(f.peer) != "" {
			t.Fatal("ordinary connection gained the explorer relation")
		}
		if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": allowed, "session_key": f.peer}); !failed || !strings.Contains(text, errFSCacheProtected.Error()) {
			t.Fatalf("ordinary peer read the Lead attachment: %s", text)
		}
	})
	if resp := f.call("fs.read", map[string]any{"path": allowed}); responseIsError(resp) {
		t.Fatalf("matrix left the owned read broken: %s", doResponseText(resp))
	}
}

// The real runner proves ownership: a connected explorer reads its Lead's
// attachment image, and a restart revokes the relation.
func routerAttachmentRealRead(t *testing.T, s *Server, dir, lead, peer string) func() {
	t.Helper()
	data := studioTestPNG(t)
	s.dashboard.dir = func() (string, error) { return dir, nil }
	path := filepath.Join(wsdashboard.SessionDir(dir, lead), "inbox", "attachments", routerAttachmentPNG)
	fsCacheGuardWrite(t, path, string(data))
	checkFSImage(t, s.callTool(context.Background(), doRequest(json.RawMessage("1"), "fs.read", map[string]any{"path": path}, nil)), path, "image/png", data, false)
	other := filepath.Join(wsdashboard.SessionDir(dir, peer), "inbox", "attachments", routerAttachmentPNG)
	fsCacheGuardWrite(t, other, string(data))
	if _, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": other}); !failed {
		t.Fatal("explorer read another session's attachment")
	}
	return func() {
		t.Helper()
		if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": path}); !failed {
			t.Fatalf("revoked explorer read its former Lead's attachment: %s", text)
		}
	}
}
