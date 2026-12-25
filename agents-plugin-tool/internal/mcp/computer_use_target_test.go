package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

const computerUseTestProfile = "win-desk"

// computerUseGrantRecord is an open hosted top-level lead with the given
// local and remote desktop grants; remote binds computerUseTestProfile.
func computerUseGrantRecord(id string, local, remote bool) wsagent.Record {
	rec := wsagent.Record{ReplyID: id, Lead: true, Backend: wsagent.BackendClaude, ComputerUseAccess: local}
	if remote {
		rec.ComputerUseRemoteAccess, rec.ComputerUseRemoteProfile = true, computerUseTestProfile
	}
	return rec
}

// callComputerUseTarget issues one call directly or through ws/do. targetJS
// is a JSON/JS literal for target, or "" to omit the argument.
func callComputerUseTarget(t *testing.T, s *Server, key string, inner bool, targetJS string) response {
	t.Helper()
	if inner {
		arg := ""
		if targetJS != "" {
			arg = "target:" + targetJS + ", "
		}
		return runDo(t, s, key, `return ws.computer_use({`+arg+`args:["--help"]});`)
	}
	args := map[string]any{"args": []string{"--help"}, "session_key": key}
	if targetJS != "" {
		var value any
		if err := json.Unmarshal([]byte(targetJS), &value); err != nil {
			t.Fatal(err)
		}
		args["target"] = value
	}
	return invokeCompanionTestToolRaw(t, s, computerUseTool, args)
}

// TestComputerUseTargetFourWayDirectAndDo covers every grant combination and
// target form on both surfaces: the sole enabled desktop is the default, the
// other is refused, both-on requires an explicit target, and a refusal never
// reaches the host. A dispatched remote call carries the profile bound in the
// record read that resolved it.
func TestComputerUseTargetFourWayDirectAndDo(t *testing.T) {
	t.Parallel()
	type outcome struct {
		target, profile string // dispatched resolution; "" target means refused
		refusal         string
	}
	local := outcome{target: wsagent.ComputerUseTargetLocal}
	remote := outcome{target: wsagent.ComputerUseTargetRemote, profile: computerUseTestProfile}
	disabled := outcome{refusal: "both disabled"}
	for _, tc := range []struct {
		name          string
		local, remote bool
		halfRemote    bool // remote bit set without a bound profile
		omitted       outcome
		explicitLocal outcome
		explicitRem   outcome
	}{
		{name: "both-off", omitted: disabled, explicitLocal: disabled, explicitRem: disabled},
		{name: "remote-bit-without-profile", halfRemote: true, omitted: disabled, explicitLocal: disabled, explicitRem: disabled},
		{name: "local-only", local: true, omitted: local, explicitLocal: local, explicitRem: outcome{refusal: `target "remote" is refused: remote desktop control is turned off`}},
		{name: "remote-only", remote: true, omitted: remote, explicitLocal: outcome{refusal: `target "local" is refused: local desktop control is turned off`}, explicitRem: remote},
		{name: "both-on", local: true, remote: true, omitted: outcome{refusal: `pass target: "local" or target: "remote" explicitly`}, explicitLocal: local, explicitRem: remote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, key, host, reader := computerUseTestServer(t, true)
			rec := computerUseGrantRecord(s.conversation, tc.local, tc.remote)
			if tc.halfRemote {
				rec.ComputerUseRemoteAccess = true
			}
			reader.Set(rec)
			live := tc.local || tc.remote
			if got := s.computerUseToolsListed(); got != live {
				t.Fatalf("listed=%v want %v", got, live)
			}
			_, surface := s.codeModeCapabilityKeys(key, sessionEntry{scope: roleLead}, true)
			if surface.ComputerUseLive != live {
				t.Fatalf("code-mode surface live=%v want %v", surface.ComputerUseLive, live)
			}
			for _, inner := range []bool{false, true} {
				for _, step := range []struct {
					target string
					want   outcome
				}{{"", tc.omitted}, {`"local"`, tc.explicitLocal}, {`"remote"`, tc.explicitRem}} {
					before := host.calls
					host.target, host.profile = "", ""
					resp := callComputerUseTarget(t, s, key, inner, step.target)
					text := doResponseText(resp)
					if step.want.refusal != "" {
						if resp.Error == nil && !responseIsError(resp) || host.calls != before {
							t.Fatalf("inner=%v target=%s admitted (calls %d->%d): %s", inner, step.target, before, host.calls, text)
						}
						if !strings.Contains(text, step.want.refusal) {
							t.Fatalf("inner=%v target=%s refusal %q missing %q", inner, step.target, text, step.want.refusal)
						}
						continue
					}
					if resp.Error != nil || responseIsError(resp) || host.calls != before+1 || host.codeMode != inner {
						t.Fatalf("inner=%v target=%s not dispatched (calls %d->%d): %s", inner, step.target, before, host.calls, text)
					}
					if host.target != step.want.target || host.profile != step.want.profile {
						t.Fatalf("inner=%v target=%s dispatched %q/%q, want %q/%q", inner, step.target, host.target, host.profile, step.want.target, step.want.profile)
					}
				}
			}
		})
	}
}

// TestComputerUseTargetRefusesExplicitInvalidValues keeps explicit empty,
// null, mis-cased, unknown, and non-string targets from being read as
// omission, on both surfaces and for every enabled grant shape.
func TestComputerUseTargetRefusesExplicitInvalidValues(t *testing.T) {
	t.Parallel()
	for _, grant := range []struct {
		name          string
		local, remote bool
	}{{"local-only", true, false}, {"remote-only", false, true}, {"both-on", true, true}} {
		t.Run(grant.name, func(t *testing.T) {
			t.Parallel()
			s, key, host, reader := computerUseTestServer(t, true)
			reader.Set(computerUseGrantRecord(s.conversation, grant.local, grant.remote))
			for _, inner := range []bool{false, true} {
				for _, target := range []string{`""`, `null`, `"LOCAL"`, `"Remote"`, `"win-desk"`, `" local"`, `1`, `true`, `["remote"]`} {
					resp := callComputerUseTarget(t, s, key, inner, target)
					if resp.Error == nil && !responseIsError(resp) {
						t.Fatalf("inner=%v target=%s admitted: %s", inner, target, doResponseText(resp))
					}
					if !strings.Contains(doResponseText(resp), "target") {
						t.Fatalf("inner=%v target=%s refusal does not name target: %s", inner, target, doResponseText(resp))
					}
				}
			}
			if host.calls != 0 {
				t.Fatalf("invalid targets dispatched %d calls", host.calls)
			}
		})
	}
}

// TestComputerUseLaunchSnapshotListing pins the ServerOptions launch
// snapshot (ProxyHello local/remote bits) as an OR, ANDed with the live OR,
// including a remote-only rejoin whose snapshot carries only the remote bit.
func TestComputerUseLaunchSnapshotListing(t *testing.T) {
	t.Parallel()
	for _, snap := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		for _, live := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
			host := &computerUseTestHost{}
			reader := newTestRecordReader(computerUseGrantRecord("lead-snap", live[0], live[1]))
			s := NewServerWithOptions(ServerOptions{
				Root: t.TempDir(), Version: "test", Conversation: "lead-snap", RecordReader: reader,
				ComputerUse: host, ComputerUseAccess: snap[0], ComputerUseRemoteAccess: snap[1],
			})
			want := (snap[0] || snap[1]) && (live[0] || live[1])
			if got := s.computerUseToolsListed(); got != want {
				t.Errorf("snapshot local=%v remote=%v live local=%v remote=%v: listed=%v want %v", snap[0], snap[1], live[0], live[1], got, want)
			}
			s.Close()
		}
	}
}

// TestComputerUseRemoteOnlyRejoinListsAndRoutes is the attach/rejoin path for
// a remote-only session: the snapshot has only the remote bit, the tool is
// listed in tools/list, and an omitted target routes to the bound profile.
func TestComputerUseRemoteOnlyRejoinListsAndRoutes(t *testing.T) {
	t.Parallel()
	s, key, host, reader := computerUseTestServer(t, false)
	reader.Set(computerUseGrantRecord(s.conversation, false, true))
	ordinaryToolInventory(t, s)
	if listToolNames(t, s)[computerUseTool] {
		t.Fatal("listed without any launch snapshot bit")
	}
	// Apply the rejoin's in-process hello (remote bit only) through the real
	// options path, then list on the isolated test server.
	rejoined := NewServerWithOptions(ServerOptions{
		Root: s.root, Version: "test", Conversation: s.conversation, RecordReader: reader,
		ComputerUse: host, ComputerUseRemoteAccess: true,
	})
	defer rejoined.Close()
	s.computerUseListed = rejoined.computerUseListed
	if !s.computerUseListed || !listToolNames(t, s)[computerUseTool] {
		t.Fatal("remote-only snapshot lost ws/computer_use on rejoin")
	}
	resp := callComputerUseTarget(t, s, key, false, "")
	if resp.Error != nil || responseIsError(resp) || host.target != wsagent.ComputerUseTargetRemote || host.profile != computerUseTestProfile {
		t.Fatalf("rejoin routed %q/%q: %s", host.target, host.profile, doResponseText(resp))
	}
}

// TestComputerUseTargetBindsProfileOfResolvingRead pins the profile the
// handler read when it resolved a remote call; a rebinding after that read is
// the host admission's to refuse, never a silent switch.
func TestComputerUseTargetBindsProfileOfResolvingRead(t *testing.T) {
	t.Parallel()
	s, key, host, reader := computerUseTestServer(t, true)
	rec := computerUseGrantRecord(s.conversation, true, true)
	rec.ComputerUseRemoteProfile = "mac-studio"
	reader.Set(rec)
	resp := callComputerUseTarget(t, s, key, true, `"remote"`)
	if resp.Error != nil || responseIsError(resp) || host.target != wsagent.ComputerUseTargetRemote || host.profile != "mac-studio" {
		t.Fatalf("dispatched %q/%q: %s", host.target, host.profile, doResponseText(resp))
	}
	resp = callComputerUseTarget(t, s, key, false, `"local"`)
	if resp.Error != nil || responseIsError(resp) || host.target != wsagent.ComputerUseTargetLocal || host.profile != "" {
		t.Fatalf("local call carried profile %q/%q: %s", host.target, host.profile, doResponseText(resp))
	}
}
