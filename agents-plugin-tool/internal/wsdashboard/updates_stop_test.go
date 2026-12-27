package wsdashboard

// Harness-scoped stop suites. Every process row lives in an injected
// synthetic wsproctree backend (no host process table is read and no
// real process is signalled); runner, holder hub and warm pool are
// fakes that record every call. The npm layouts are temp-dir fixtures
// of the two Windows shim shapes: a .cmd shim running the package's
// native exe, and a .cmd shim running node.exe plus the package script
// with a vendored exe.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	hsUser    = "uid:501"
	hsSelfPID = 100
	hsCorePID = 500
)

var hsBase = time.Date(2026, 12, 26, 1, 2, 3, 0, time.UTC)

// --- synthetic process table ----------------------------------------------

type hsBackend struct {
	t      *testing.T
	mu     sync.Mutex
	procs  map[int]wsproctree.ProcInfo
	killed []int
	// noScan fails the test on any process-table enumeration.
	noScan bool
}

func newHSBackend(t *testing.T) *hsBackend {
	t.Helper()
	b := &hsBackend{t: t, procs: map[int]wsproctree.ProcInfo{}}
	b.procs[1] = wsproctree.ProcInfo{PID: 1, Image: "init", UID: "uid:0", Birth: "birth-1", BirthTime: hsBase, CmdlineKnown: true}
	b.add(hsProc(hsSelfPID, 1, "/synthetic/ws-mcp-daemon"))
	b.add(hsProc(hsCorePID, 1, "/synthetic/ws-mcp-core"))
	t.Cleanup(wsproctree.InstallCutoverBackend(b))
	return b
}

func hsProc(pid, ppid int, image string) wsproctree.ProcInfo {
	return wsproctree.ProcInfo{
		PID: pid, PPID: ppid, Image: filepath.Base(image), ImagePath: image, UID: hsUser,
		Birth: fmt.Sprintf("birth-%d", pid), BirthTime: hsBase.Add(time.Duration(pid) * time.Millisecond),
		Cmdline: []string{image}, CmdlineKnown: true,
	}
}

func (b *hsBackend) add(ps ...wsproctree.ProcInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range ps {
		b.procs[p.PID] = p
	}
}

func (b *hsBackend) remove(pids ...int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, pid := range pids {
		delete(b.procs, pid)
	}
}

func (b *hsBackend) killedPIDs() []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := append([]int{}, b.killed...)
	sort.Ints(out)
	return out
}

// List models the production Windows enumeration: no image paths.
func (b *hsBackend) List(context.Context) ([]wsproctree.ProcInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.noScan {
		b.t.Errorf("process table enumerated on a read path that must not scan")
	}
	out := make([]wsproctree.ProcInfo, 0, len(b.procs))
	for _, p := range b.procs {
		p.ImagePath = ""
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

func (b *hsBackend) Inspect(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.procs[pid]
	return p, ok, nil
}

func (b *hsBackend) CurrentUser(context.Context) (string, error) { return hsUser, nil }
func (b *hsBackend) SelfPID() int                                { return hsSelfPID }

func (b *hsBackend) Terminate(_ context.Context, p wsproctree.ProcInfo, _ bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur, ok := b.procs[p.PID]
	if !ok || cur.Birth != p.Birth || cur.UID != p.UID {
		return nil
	}
	delete(b.procs, p.PID)
	b.killed = append(b.killed, p.PID)
	return nil
}

// --- fake runner, holder hub and warm pool --------------------------------

// hsAgents embeds a nil AgentHost: any runner call beyond the harness
// update surface (Close included) panics the test.
type hsAgents struct {
	AgentHost
	mu       sync.Mutex
	sessions map[string][]HarnessUpdateSession
	pauseErr map[string]error
	// switched marks a refused pause whose session moved to another
	// harness: it drops out of this harness's listing.
	switched map[string]bool
	// onPause runs after a successful pause (outside the lock).
	onPause func(name, id string)
	paused  []string
	slots   []AccountSlotConversation
}

func (a *hsAgents) HarnessUpdateDir() string { return "" }

func (a *hsAgents) HarnessUpdateSessions(name string) []HarnessUpdateSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]HarnessUpdateSession{}, a.sessions[name]...)
}

func (a *hsAgents) PauseHarnessSession(name, id string) error {
	a.mu.Lock()
	a.paused = append(a.paused, name+"/"+id)
	if err := a.pauseErr[id]; err != nil {
		if a.switched[id] {
			a.dropLocked(name, id)
		}
		a.mu.Unlock()
		return err
	}
	a.dropLocked(name, id)
	hook := a.onPause
	a.mu.Unlock()
	if hook != nil {
		hook(name, id)
	}
	return nil
}

func (a *hsAgents) dropLocked(name, id string) {
	var keep []HarnessUpdateSession
	for _, s := range a.sessions[name] {
		if s.ID != id {
			keep = append(keep, s)
		}
	}
	a.sessions[name] = keep
}

func (a *hsAgents) AccountSlotConversations(harness string) []AccountSlotConversation {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []AccountSlotConversation
	for _, c := range a.slots {
		if harness == "" || c.Backend == harness {
			out = append(out, c)
		}
	}
	return out
}

func (a *hsAgents) setSessions(name string, s ...HarnessUpdateSession) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions[name] = s
}

func (a *hsAgents) pausedCalls() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string{}, a.paused...)
}

// hsHolders embeds a nil HolderHost: List (durable retries),
// StopAllFenced, Run and Close panic the test if ever called.
type hsHolders struct {
	HolderHost
	mu         sync.Mutex
	listing    wsholder.Listing
	shared     []int
	stops      []string
	shardStops []string
	drains     []string
	onStop     func(id string)
	onDrain    func(harness, slot string)
}

func (h *hsHolders) Snapshot() wsholder.Listing {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.listing
	out.Holders = nil
	for _, info := range h.listing.Holders {
		if info.Child != nil {
			child := *info.Child
			info.Child = &child
		}
		out.Holders = append(out.Holders, info)
	}
	return out
}

func (h *hsHolders) SharedProcessPIDs() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int{}, h.shared...)
}

func (h *hsHolders) exit(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.listing.Holders {
		if h.listing.Holders[i].ID == id {
			h.listing.Holders[i].PID = 0
			h.listing.Holders[i].Child = &wsholder.ChildStatus{State: "exited"}
		}
	}
}

func (h *hsHolders) put(info wsholder.Info) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.listing.Holders {
		if h.listing.Holders[i].ID == info.ID {
			h.listing.Holders[i] = info
			return
		}
	}
	h.listing.Holders = append(h.listing.Holders, info)
}

func (h *hsHolders) stop(list *[]string, id string) error {
	h.mu.Lock()
	*list = append(*list, id)
	hook := h.onStop
	h.mu.Unlock()
	h.exit(id)
	if hook != nil {
		hook(id)
	}
	return nil
}

func (h *hsHolders) Stop(id string) error             { return h.stop(&h.stops, id) }
func (h *hsHolders) StopShardSession(id string) error { return h.stop(&h.shardStops, id) }

func (h *hsHolders) DrainShards(harness, slot string, credGen uint64) {
	h.mu.Lock()
	h.drains = append(h.drains, fmt.Sprintf("%s/%s/%d", harness, slot, credGen))
	hook := h.onDrain
	h.mu.Unlock()
	if hook != nil {
		hook(harness, slot)
	}
}

func (h *hsHolders) calls() (stops, shardStops, drains []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.stops...), append([]string{}, h.shardStops...), append([]string{}, h.drains...)
}

type hsPool struct {
	CompanionEphemeralRunner
	mu          sync.Mutex
	invalidated []string
}

func (p *hsPool) InvalidateHarness(harness string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalidated = append(p.invalidated, harness)
	return 0
}

func (p *hsPool) calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.invalidated...)
}

func hsHolder(t *testing.T, id string, pid int, session map[string]string) wsholder.Info {
	t.Helper()
	raw, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	return wsholder.Info{ID: id, PID: pid, Attached: true, Protocol: 1, Session: raw, Child: &wsholder.ChildStatus{State: "running", PID: pid}}
}

// --- npm install fixtures -------------------------------------------------

type hsInstall struct {
	shim   string
	launch func() (string, []string, error)
	// main is the harness's primary image; node is the interpreter
	// (codex shape only).
	main, node string
}

func hsWrite(t *testing.T, p, data string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func hsPackage(t *testing.T, name string) string {
	t.Helper()
	for _, target := range wsharnessupdate.Catalog() {
		if target.Name == name && target.NPMPackage != "" {
			return target.NPMPackage
		}
	}
	t.Fatalf("no npm package for %s", name)
	return ""
}

func hsManifest(t *testing.T, dir, pkg string) {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"name": pkg})
	if err != nil {
		t.Fatal(err)
	}
	hsWrite(t, filepath.Join(dir, "package.json"), string(raw))
}

// hsClaudeShape: claude.cmd runs the package's native claude.exe.
func hsClaudeShape(t *testing.T) hsInstall {
	t.Helper()
	prefix := filepath.Join(wstestutil.CanonicalTempDir(t), "npm")
	pkg := filepath.Join(prefix, "node_modules", filepath.FromSlash(hsPackage(t, "claude")))
	hsManifest(t, pkg, hsPackage(t, "claude"))
	exe := hsWrite(t, filepath.Join(pkg, "bin", "claude.exe"), "exe")
	return hsInstall{
		shim:   hsWrite(t, filepath.Join(prefix, "claude.cmd"), "@ECHO off\r\n"),
		launch: func() (string, []string, error) { return exe, nil, nil },
		main:   exe,
	}
}

// hsCodexShape: codex.cmd runs node.exe with the package script, which
// starts the package's vendored codex.exe.
func hsCodexShape(t *testing.T) hsInstall {
	t.Helper()
	prefix := filepath.Join(wstestutil.CanonicalTempDir(t), "npm")
	pkg := filepath.Join(prefix, "node_modules", filepath.FromSlash(hsPackage(t, "codex")))
	hsManifest(t, pkg, hsPackage(t, "codex"))
	script := hsWrite(t, filepath.Join(pkg, "bin", "codex.js"), "js")
	node := hsWrite(t, filepath.Join(prefix, "node.exe"), "interpreter")
	return hsInstall{
		shim:   hsWrite(t, filepath.Join(prefix, "codex.cmd"), "@ECHO off\r\n"),
		launch: func() (string, []string, error) { return node, []string{script}, nil },
		main:   hsWrite(t, filepath.Join(pkg, "vendor", "x86_64-pc-windows-msvc", "codex", "codex.exe"), "exe"),
		node:   node,
	}
}

func hsBinary(in hsInstall) *HarnessBinaryTraits {
	return &HarnessBinaryTraits{
		Status: func() HarnessBinaryStatus { return HarnessBinaryStatus{BinaryPath: in.shim, BinarySource: "path"} },
		Launch: in.launch,
	}
}

// --- world ----------------------------------------------------------------

type hsWorld struct {
	d       *Daemon
	be      *hsBackend
	agents  *hsAgents
	holders *hsHolders
	pool    *hsPool
}

func newHSWorld(t *testing.T, binaries map[string]hsInstall) *hsWorld {
	t.Helper()
	w := &hsWorld{
		be:      newHSBackend(t),
		agents:  &hsAgents{sessions: map[string][]HarnessUpdateSession{}, pauseErr: map[string]error{}, switched: map[string]bool{}},
		holders: &hsHolders{shared: []int{hsCorePID}},
		pool:    &hsPool{},
	}
	traits := HarnessTraitSet{}
	for name, in := range binaries {
		traits[name] = HarnessTraits{Binary: hsBinary(in)}
	}
	w.d = &Daemon{harnesses: traits, agents: w.agents, holders: w.holders}
	w.d.director.pool = w.pool
	return w
}

func hsSessionIDs(s []HarnessUpdateSession) []string {
	out := []string{}
	for _, x := range s {
		out = append(out, x.ID)
	}
	return out
}

func hsExternalPIDs(ps []harnessExternalProcess) []int {
	out := []int{}
	for _, p := range ps {
		out = append(out, p.PID)
	}
	return out
}

func hsEqual(t *testing.T, label string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %#v, want %#v", label, got, want)
	}
}

func hsLocked(t *testing.T, err error) *harnessStopError {
	t.Helper()
	var se *harnessStopError
	if !errors.As(err, &se) || se.Code != harnessStopCodeLocked || se.Details == nil {
		t.Fatalf("error = %v, want binary_locked with details", err)
	}
	return se
}

func hsRef(p wsproctree.ProcInfo) wsproctree.HarnessProcessRef {
	return wsproctree.HarnessProcessRef{PID: p.PID, Birth: p.Birth}
}

// --- suites ---------------------------------------------------------------

// Claude shim shape: dry run is side-effect free and lists only true
// external processes; the confirmed stop pauses only this harness's
// sessions, stops the leftover shard session once, drains every slot,
// terminates only confirmed external incarnations and reports a
// process started after the plan as binary_locked.
func TestHarnessUpdateStopClaudeShimPlanAndConsent(t *testing.T) {
	claude := hsClaudeShape(t)
	codex := hsCodexShape(t)
	w := newHSWorld(t, map[string]hsInstall{"claude": claude, "codex": codex})
	reg := wscred.NewAccountSlotRegistry(filepath.Join(wstestutil.CanonicalTempDir(t), "account-slots.json"))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{Harness: "claude", ID: "work", ConfigDir: filepath.Join(wstestutil.CanonicalTempDir(t), "work")}); err != nil {
		t.Fatal(err)
	}
	w.d.accountSlots = reg

	lead := hsProc(510, hsCorePID, claude.main)
	direct := hsProc(520, hsSelfPID, claude.main)
	shard := hsProc(530, hsCorePID, claude.main)
	idleShard := hsProc(540, hsCorePID, claude.main)
	ext := hsProc(600, 1, claude.main)
	extChild := hsProc(601, 600, "/bin/bash")
	codexProc := hsProc(800, hsCorePID, codex.main)
	w.be.add(lead, direct, shard, idleShard, ext, extChild, codexProc)

	w.agents.setSessions("claude",
		HarnessUpdateSession{ID: "r-lead", Title: "Lead A", Kind: "lead"},
		HarnessUpdateSession{ID: "r-direct", Title: "Worker", Kind: "worker"})
	w.agents.setSessions("codex", HarnessUpdateSession{ID: "r-codex", Title: "Codex lead", Kind: "lead"})
	w.agents.slots = []AccountSlotConversation{
		{ID: "r-lead", Backend: "claude", AccountSlotID: "alt"},
		{ID: "r-codex", Backend: "codex", AccountSlotID: "codex-only"},
	}
	w.holders.listing.Holders = []wsholder.Info{
		hsHolder(t, "gc-lead", lead.PID, map[string]string{"kind": "lead", "backend": "claude", "reply_id": "r-lead", "label": "Lead A", "capability": "cap-secret-value"}),
		hsHolder(t, "gs-shard1", shard.PID, map[string]string{"kind": "agent-worker", "backend": "claude", "reply_id": "r-shard"}),
		hsHolder(t, "gc-codex", codexProc.PID, map[string]string{"kind": "lead", "backend": "codex", "reply_id": "r-codex"}),
	}
	w.agents.onPause = func(name, id string) {
		switch id {
		case "r-lead":
			w.holders.exit("gc-lead")
			w.be.remove(lead.PID)
		case "r-direct":
			w.be.remove(direct.PID)
		}
	}
	w.holders.onStop = func(id string) {
		if id == "gs-shard1" {
			w.be.remove(shard.PID)
		}
	}
	w.holders.onDrain = func(harness, slot string) {
		if harness == "claude" {
			w.be.remove(idleShard.PID)
		}
	}

	plan, err := w.d.planHarnessStop(context.Background(), "claude")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	hsEqual(t, "plan sessions", hsSessionIDs(plan.Sessions), []string{"r-lead", "r-direct", "r-shard"})
	hsEqual(t, "plan external", hsExternalPIDs(plan.ExternalProcesses), []int{600, 601})
	for _, p := range plan.ExternalProcesses {
		if p.Birth == "" || p.ImagePath == "" {
			t.Fatalf("external identity incomplete: %+v", p)
		}
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cap-secret-value") {
		t.Fatalf("plan leaks a holder credential field: %s", raw)
	}
	stops, shardStops, drains := w.holders.calls()
	if len(w.agents.pausedCalls())+len(stops)+len(shardStops)+len(drains)+len(w.pool.calls())+len(w.be.killedPIDs()) != 0 {
		t.Fatalf("dry run had side effects: paused=%v stops=%v shard=%v drains=%v pool=%v killed=%v",
			w.agents.pausedCalls(), stops, shardStops, drains, w.pool.calls(), w.be.killedPIDs())
	}

	late := hsProc(700, 1, claude.main)
	w.be.add(late)
	confirmed := []wsproctree.HarnessProcessRef{
		hsRef(ext), hsRef(extChild),
		hsRef(idleShard), hsRef(lead), hsRef(codexProc), // owned or foreign: never killed
		{PID: 600, Birth: "birth-stale"},
	}
	_, err = w.d.stopHarnessWith(context.Background(), "claude", confirmed, harnessStopTiming{settle: 50 * time.Millisecond, terminate: 50 * time.Millisecond})
	se := hsLocked(t, err)
	hsEqual(t, "locked pids", se.Details.PIDs, []int{700})
	hsEqual(t, "locked binary path", se.Details.BinaryPath, claude.shim)
	hsEqual(t, "killed", w.be.killedPIDs(), []int{600, 601})
	hsEqual(t, "paused", w.agents.pausedCalls(), []string{"claude/r-lead", "claude/r-direct"})
	stops, shardStops, drains = w.holders.calls()
	hsEqual(t, "holder stops", stops, []string{})
	hsEqual(t, "shard stops", shardStops, []string{"gs-shard1"})
	hsEqual(t, "drains", drains, []string{"claude//0", "claude/alt/0", "claude/default/0", "claude/work/0"})
	hsEqual(t, "pool invalidations", w.pool.calls(), []string{"claude"})
	hsEqual(t, "codex sessions untouched", hsSessionIDs(w.agents.HarnessUpdateSessions("codex")), []string{"r-codex"})

	// The late process is never killed without its own consent; once it
	// is gone, a stop with nothing left proves zero survivors.
	w.be.remove(late.PID)
	res, err := w.d.stopHarnessWith(context.Background(), "claude", nil, harnessStopTiming{settle: 50 * time.Millisecond, terminate: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("second stop: %v", err)
	}
	hsEqual(t, "second stop count", res.Stopped, 0)
	if err := w.d.preflightHarnessUpdate(context.Background(), "claude"); err != nil {
		t.Fatalf("preflight after stop: %v", err)
	}
	hsEqual(t, "killed after second stop", w.be.killedPIDs(), []int{600, 601})
}

// Codex shim shape: node.exe is never in scope (only the vendored exe
// and its descendants are), the idle shard host under the Core is owned
// and retires through the drain, and a non-target harness is untouched.
func TestHarnessUpdateStopCodexShimSucceeds(t *testing.T) {
	claude := hsClaudeShape(t)
	codex := hsCodexShape(t)
	w := newHSWorld(t, map[string]hsInstall{"claude": claude, "codex": codex})

	leadNode := hsProc(510, hsCorePID, codex.node)
	leadExe := hsProc(511, 510, codex.main)
	idleNode := hsProc(540, hsCorePID, codex.node)
	idleExe := hsProc(541, 540, codex.main)
	extNode := hsProc(600, 1, codex.node)
	extExe := hsProc(601, 600, codex.main)
	claudeProc := hsProc(900, hsCorePID, claude.main)
	w.be.add(leadNode, leadExe, idleNode, idleExe, extNode, extExe, claudeProc)

	w.agents.setSessions("codex", HarnessUpdateSession{ID: "r-cx", Title: "Codex lead", Kind: "lead"})
	w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-cl", Title: "Claude lead", Kind: "lead"})
	w.holders.listing.Holders = []wsholder.Info{
		hsHolder(t, "gc-cx", leadNode.PID, map[string]string{"kind": "lead", "backend": "codex", "reply_id": "r-cx", "label": "Codex lead"}),
		hsHolder(t, "gc-cl", claudeProc.PID, map[string]string{"kind": "lead", "backend": "claude", "reply_id": "r-cl"}),
	}
	w.agents.onPause = func(name, id string) {
		if id == "r-cx" {
			w.holders.exit("gc-cx")
			w.be.remove(leadNode.PID, leadExe.PID)
		}
	}
	w.holders.onDrain = func(harness, slot string) {
		if harness == "codex" {
			w.be.remove(idleNode.PID, idleExe.PID)
		}
	}

	plan, err := w.d.planHarnessStop(context.Background(), "codex")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	hsEqual(t, "plan sessions", hsSessionIDs(plan.Sessions), []string{"r-cx"})
	hsEqual(t, "plan external", hsExternalPIDs(plan.ExternalProcesses), []int{601})

	confirmed := []wsproctree.HarnessProcessRef{hsRef(extExe), hsRef(extNode), hsRef(idleExe)}
	res, err := w.d.stopHarnessWith(context.Background(), "codex", confirmed, harnessStopTiming{settle: 50 * time.Millisecond, terminate: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	hsEqual(t, "stopped", res.Stopped, 2)
	hsEqual(t, "killed", w.be.killedPIDs(), []int{601})
	hsEqual(t, "paused", w.agents.pausedCalls(), []string{"codex/r-cx"})
	stops, shardStops, drains := w.holders.calls()
	hsEqual(t, "holder stops", append(stops, shardStops...), []string{})
	for _, d := range drains {
		if !strings.HasPrefix(d, "codex/") {
			t.Fatalf("drain outside the selected harness: %v", drains)
		}
	}
	hsEqual(t, "pool invalidations", w.pool.calls(), []string{"codex"})
	hsEqual(t, "claude sessions untouched", hsSessionIDs(w.agents.HarnessUpdateSessions("claude")), []string{"r-cl"})
	if err := w.d.preflightHarnessUpdate(context.Background(), "codex"); err != nil {
		t.Fatalf("preflight: %v", err)
	}
}

// An idle shard host that does not retire is owned: never listed as
// external, never terminated even under a stale confirmation, and it
// blocks with binary_locked.
func TestHarnessUpdateStopIdleShardHostNeverKilled(t *testing.T) {
	claude := hsClaudeShape(t)
	w := newHSWorld(t, map[string]hsInstall{"claude": claude})
	idleShard := hsProc(540, hsCorePID, claude.main)
	w.be.add(idleShard)

	plan, err := w.d.planHarnessStop(context.Background(), "claude")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	hsEqual(t, "plan external", hsExternalPIDs(plan.ExternalProcesses), []int{})

	_, err = w.d.stopHarnessWith(context.Background(), "claude", []wsproctree.HarnessProcessRef{hsRef(idleShard)}, harnessStopTiming{settle: 50 * time.Millisecond, terminate: 50 * time.Millisecond})
	se := hsLocked(t, err)
	hsEqual(t, "locked pids", se.Details.PIDs, []int{540})
	hsEqual(t, "killed", w.be.killedPIDs(), []int{})
	_, _, drains := w.holders.calls()
	if len(drains) == 0 {
		t.Fatal("idle shard host was not drained through holderhub")
	}
}

// hsFast bounds the settle and terminate waits of a synthetic stop.
var hsFast = harnessStopTiming{settle: 50 * time.Millisecond, terminate: 50 * time.Millisecond}

// hsNoSideEffects fails when anything was paused, stopped, drained,
// invalidated or terminated.
func hsNoSideEffects(t *testing.T, w *hsWorld, label string) {
	t.Helper()
	stops, shardStops, drains := w.holders.calls()
	if len(w.agents.pausedCalls())+len(stops)+len(shardStops)+len(drains)+len(w.pool.calls())+len(w.be.killedPIDs()) != 0 {
		t.Fatalf("%s had side effects: paused=%v stops=%v shard=%v drains=%v pool=%v killed=%v",
			label, w.agents.pausedCalls(), stops, shardStops, drains, w.pool.calls(), w.be.killedPIDs())
	}
}

// A session that cannot be paused keeps the binary locked: its holder is
// never stopped behind the runner's back, nothing is drained or killed.
// A refused pause of a session that switched harness does not block.
func TestHarnessUpdateStopPauseFailureFailsClosed(t *testing.T) {
	claude := hsClaudeShape(t)
	w := newHSWorld(t, map[string]hsInstall{"claude": claude})
	ext := hsProc(600, 1, claude.main)
	w.be.add(ext)
	w.agents.setSessions("claude",
		HarnessUpdateSession{ID: "r-busy", Title: "Busy", Kind: "lead"},
		HarnessUpdateSession{ID: "r-ok", Title: "Ok", Kind: "worker"})
	w.agents.pauseErr["r-busy"] = errors.New("busy")
	w.holders.listing.Holders = []wsholder.Info{
		hsHolder(t, "gc-busy", 0, map[string]string{"kind": "lead", "backend": "claude", "reply_id": "r-busy"}),
		hsHolder(t, "gs-left", 0, map[string]string{"kind": "agent-worker", "backend": "claude", "reply_id": "r-left"}),
	}

	_, err := w.d.stopHarnessWith(context.Background(), "claude", []wsproctree.HarnessProcessRef{hsRef(ext)}, hsFast)
	se := hsLocked(t, err)
	hsEqual(t, "message", se.Message, harnessStopMsgPauseFailed)
	hsEqual(t, "locked sessions", hsSessionIDs(se.Details.Sessions), []string{"r-busy"})
	hsEqual(t, "paused", w.agents.pausedCalls(), []string{"claude/r-busy", "claude/r-ok"})
	stops, shardStops, drains := w.holders.calls()
	hsEqual(t, "holder stops", append(stops, shardStops...), []string{})
	hsEqual(t, "drains", drains, []string{})
	hsEqual(t, "killed", w.be.killedPIDs(), []int{})

	sw := newHSWorld(t, map[string]hsInstall{"claude": claude})
	sw.agents.setSessions("claude", HarnessUpdateSession{ID: "r-sw", Title: "Switched", Kind: "lead"})
	sw.agents.pauseErr["r-sw"] = errors.New("harness switched")
	sw.agents.switched["r-sw"] = true
	if _, err := sw.d.stopHarnessWith(context.Background(), "claude", nil, hsFast); err != nil {
		t.Fatalf("stop after a switched-harness refusal: %v", err)
	}
	hsEqual(t, "switched paused", sw.agents.pausedCalls(), []string{"claude/r-sw"})
}

// An incomplete inventory, an unidentifiable image set and an unknown
// harness all refuse before any side effect.
func TestHarnessUpdateStopIncompleteInventoryFailsClosed(t *testing.T) {
	claude := hsClaudeShape(t)
	ctx := context.Background()
	check := func(t *testing.T, w *hsWorld, wantMsg string) {
		t.Helper()
		_, err := w.d.planHarnessStop(ctx, "claude")
		hsEqual(t, "plan message", hsLocked(t, err).Message, wantMsg)
		_, err = w.d.stopHarnessWith(ctx, "claude", []wsproctree.HarnessProcessRef{{PID: 600, Birth: "birth-600"}}, hsFast)
		hsEqual(t, "stop message", hsLocked(t, err).Message, wantMsg)
		hsEqual(t, "preflight message", hsLocked(t, w.d.preflightHarnessUpdate(ctx, "claude")).Message, wantMsg)
		hsNoSideEffects(t, w, "refused stop")
	}

	t.Run("incomplete listing", func(t *testing.T) {
		w := newHSWorld(t, map[string]hsInstall{"claude": claude})
		w.be.add(hsProc(600, 1, claude.main))
		w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-a", Kind: "lead"})
		w.holders.listing.Incomplete = true
		check(t, w, harnessStopMsgInventory)
	})
	t.Run("holder host without snapshot", func(t *testing.T) {
		w := newHSWorld(t, map[string]hsInstall{"claude": claude})
		w.be.add(hsProc(600, 1, claude.main))
		w.d.holders = hsBareHolders{}
		check(t, w, harnessStopMsgInventory)
	})
	t.Run("no binary path", func(t *testing.T) {
		w := newHSWorld(t, map[string]hsInstall{"claude": claude})
		w.be.noScan = true
		w.d.harnesses["claude"] = HarnessTraits{Binary: &HarnessBinaryTraits{
			Status: func() HarnessBinaryStatus { return HarnessBinaryStatus{} },
			Launch: claude.launch,
		}}
		check(t, w, harnessStopMsgNoImages)
	})
	t.Run("unknown harness", func(t *testing.T) {
		w := newHSWorld(t, map[string]hsInstall{"claude": claude})
		w.be.noScan = true
		for _, err := range []error{
			func() error { _, err := w.d.planHarnessStop(ctx, "nope"); return err }(),
			func() error { _, err := w.d.stopHarnessWith(ctx, "nope", nil, hsFast); return err }(),
			w.d.preflightHarnessUpdate(ctx, "nope"),
		} {
			var se *harnessStopError
			if !errors.As(err, &se) || se.Code != harnessStopCodeNotFound {
				t.Fatalf("error = %v, want not_found", err)
			}
		}
		hsNoSideEffects(t, w, "unknown harness")
	})
}

// hsBareHolders is a holder host without the side-effect-free Snapshot.
type hsBareHolders struct{ HolderHost }

// The immediately-before-update preflight is one read-only check: a live
// session (runner or holder-only) or a blocking image locks, a clean
// state passes, and nothing is ever paused, stopped or signalled.
func TestHarnessUpdateStopPreflight(t *testing.T) {
	claude := hsClaudeShape(t)
	ctx := context.Background()
	w := newHSWorld(t, map[string]hsInstall{"claude": claude})
	ext := hsProc(600, 1, claude.main)
	w.be.add(ext)

	w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-a", Title: "Lead", Kind: "lead"})
	se := hsLocked(t, w.d.preflightHarnessUpdate(ctx, "claude"))
	hsEqual(t, "runner session message", se.Message, harnessStopMsgSessions)
	hsEqual(t, "runner sessions", hsSessionIDs(se.Details.Sessions), []string{"r-a"})

	w.agents.setSessions("claude")
	w.holders.put(hsHolder(t, "gs-w", 0, map[string]string{"kind": "agent-worker", "backend": "claude", "reply_id": "r-w"}))
	se = hsLocked(t, w.d.preflightHarnessUpdate(ctx, "claude"))
	hsEqual(t, "holder sessions", hsSessionIDs(se.Details.Sessions), []string{"r-w"})

	w.holders.exit("gs-w")
	se = hsLocked(t, w.d.preflightHarnessUpdate(ctx, "claude"))
	hsEqual(t, "running message", se.Message, harnessStopMsgRunning)
	hsEqual(t, "running pids", se.Details.PIDs, []int{600})
	hsEqual(t, "running binary path", se.Details.BinaryPath, claude.shim)

	w.be.remove(ext.PID)
	w.be.add(hsProc(540, hsCorePID, claude.main)) // owned idle shard still blocks
	se = hsLocked(t, w.d.preflightHarnessUpdate(ctx, "claude"))
	hsEqual(t, "owned pids", se.Details.PIDs, []int{540})

	w.be.remove(540)
	if err := w.d.preflightHarnessUpdate(ctx, "claude"); err != nil {
		t.Fatalf("clean preflight: %v", err)
	}
	hsNoSideEffects(t, w, "preflight")
}

// A runner session that relaunches during the stop re-locks the binary.
func TestHarnessUpdateStopRelaunchFailsLocked(t *testing.T) {
	claude := hsClaudeShape(t)
	w := newHSWorld(t, map[string]hsInstall{"claude": claude})
	lead := HarnessUpdateSession{ID: "r-lead", Title: "Lead", Kind: "lead"}
	w.agents.setSessions("claude", lead)
	relaunched := false
	w.holders.onDrain = func(harness, slot string) {
		if !relaunched {
			relaunched = true
			w.agents.setSessions("claude", lead)
		}
	}
	_, err := w.d.stopHarnessWith(context.Background(), "claude", nil, hsFast)
	se := hsLocked(t, err)
	hsEqual(t, "message", se.Message, harnessStopMsgSessions)
	hsEqual(t, "locked sessions", hsSessionIDs(se.Details.Sessions), []string{"r-lead"})
	hsEqual(t, "killed", w.be.killedPIDs(), []int{})
}

// The GET listing never scans processes, dedupes by reply ID, matches
// only the JSON backend key, skips exited holders, falls back to the
// holder ID and never carries credential fields.
func TestHarnessUpdateStopSessionsListing(t *testing.T) {
	claude := hsClaudeShape(t)
	w := newHSWorld(t, map[string]hsInstall{"claude": claude})
	w.be.noScan = true
	w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-a", Title: "Lead A", Kind: "lead"})
	exited := hsHolder(t, "gc-x", 0, map[string]string{"kind": "lead", "backend": "claude", "reply_id": "r-x"})
	exited.Child = &wsholder.ChildStatus{State: "exited"}
	w.holders.listing.Holders = []wsholder.Info{
		hsHolder(t, "gc-a", 0, map[string]string{"kind": "lead", "backend": "claude", "reply_id": "r-a", "capability": "cap-secret-value"}),
		exited,
		hsHolder(t, "gs-w1", 0, map[string]string{"kind": "agent-worker", "backend": "claude", "reply_id": "r-w", "label": "W"}),
		hsHolder(t, "gs-w2", 0, map[string]string{"kind": "agent-worker", "backend": "claude", "reply_id": "r-w", "label": "W"}),
		hsHolder(t, "gc-anon", 0, map[string]string{"kind": "lead", "backend": "claude"}),
		hsHolder(t, "gc-codex", 0, map[string]string{"kind": "lead", "backend": "codex", "reply_id": "r-c"}),
		hsHolder(t, "gc-legacy", 0, map[string]string{"kind": "lead", "harness": "claude", "reply_id": "r-l"}),
	}
	got := w.d.harnessUpdateSessions("claude")
	hsEqual(t, "sessions", got, []HarnessUpdateSession{
		{ID: "r-a", Title: "Lead A", Kind: "lead"},
		{ID: "gc-anon", Title: "gc-anon", Kind: "lead"},
		{ID: "r-w", Title: "W", Kind: "worker"},
	})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cap-secret-value") {
		t.Fatalf("listing leaks a holder credential field: %s", raw)
	}
	hsNoSideEffects(t, w, "listing")
}
