package wsproctree

// Synthetic suites for the harness image census and confirmed stop,
// built on the shared cutoverFakeBackend: no real process table is
// read and no real process is signalled. The fake is wrapped so List
// rows never carry ImagePath (the production Windows Toolhelp shape
// for non-family images); only targeted Inspect proves image paths.

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"
	"time"
)

const (
	hiClaudeExe = `C:\Users\u\AppData\Roaming\npm\node_modules\@anthropic-ai\claude-code\bin\claude.exe`
	hiCodexExe  = `C:\Users\u\AppData\Roaming\npm\node_modules\@openai\codex\node_modules\@openai\codex-win32-x64\vendor\x86_64-pc-windows-msvc\codex\codex.exe`
	hiNodeExe   = `C:\Program Files\nodejs\node.exe`
	hiBashExe   = `C:\Program Files\Git\bin\bash.exe`
	hiHolderExe = `C:\Users\u\.local\bin\ws-mcp.exe`
	hiSelfPID   = 100
)

// harnessListStripBackend models the production Windows List: image
// paths are absent from enumeration rows and come only from Inspect.
type harnessListStripBackend struct{ *cutoverFakeBackend }

func (b harnessListStripBackend) List(ctx context.Context) ([]ProcInfo, error) {
	rows, err := b.cutoverFakeBackend.List(ctx)
	for i := range rows {
		rows[i].ImagePath = ""
	}
	return rows, err
}

func newHarnessFake(t *testing.T) *cutoverFakeBackend {
	t.Helper()
	f := newCutoverFakeBackend(hiSelfPID, cutoverTestOwnUser)
	t.Cleanup(InstallCutoverBackend(harnessListStripBackend{f}))
	return f
}

func hiProc(pid, ppid int, imagePath, uid string) ProcInfo {
	p := cutoverFakeProc(pid, ppid, harnessBase(imagePath), uid)
	p.ImagePath = imagePath
	return p
}

func hiRefs(ps ...ProcInfo) []HarnessProcessRef {
	out := make([]HarnessProcessRef, 0, len(ps))
	for _, p := range ps {
		out = append(out, HarnessProcessRef{PID: p.PID, Birth: p.Birth})
	}
	return out
}

func hiPIDs(ps []HarnessImageProcess) []int {
	out := []int{}
	for _, p := range ps {
		out = append(out, p.PID)
	}
	return out
}

func hiOwnedPIDs(ps []HarnessImageProcess) []int {
	out := []int{}
	for _, p := range ps {
		if p.Owned {
			out = append(out, p.PID)
		}
	}
	return out
}

func hiAssertPIDs(t *testing.T, label string, got []int, want ...int) {
	t.Helper()
	if want == nil {
		want = []int{}
	}
	g := append([]int{}, got...)
	sort.Ints(g)
	w := append([]int{}, want...)
	sort.Ints(w)
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("%s = %v, want %v", label, g, w)
	}
}

func hiAddAll(f *cutoverFakeBackend, ps ...ProcInfo) {
	for _, p := range ps {
		f.add(p)
	}
}

func TestHarnessImagePlanAndConfirmation(t *testing.T) {
	f := newHarnessFake(t)
	root := hiProc(200, 1, hiClaudeExe, cutoverTestOwnUser)
	child := hiProc(201, 200, hiBashExe, cutoverTestOwnUser)
	other := hiProc(300, 1, hiClaudeExe, cutoverTestOwnUser)
	hiAddAll(f, root, child, other)
	scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

	scan, err := ScanHarnessImages(context.Background(), scope)
	if err != nil {
		t.Fatalf("dry-run scan: %v", err)
	}
	hiAssertPIDs(t, "dry-run processes", hiPIDs(scan.Processes), 200, 201, 300)
	hiAssertPIDs(t, "dry-run external", hiPIDs(scan.External()), 200, 201, 300)
	for _, p := range scan.Processes {
		if p.Birth == "" || p.ImagePath == "" {
			t.Fatalf("dry-run identity incomplete: %+v", p)
		}
	}
	if scan.Processes[0].ImagePath != hiClaudeExe || scan.Processes[1].ImagePath != hiBashExe {
		t.Fatalf("image paths must come from Inspect: %+v", scan.Processes)
	}
	if !scan.Blocking() || len(scan.Unproven) != 0 {
		t.Fatalf("scan blocking/unproven = %v/%v", scan.Blocking(), scan.Unproven)
	}
	if k := f.killPIDs(); len(k) != 0 {
		t.Fatalf("dry-run scan signalled %v", k)
	}

	stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(root, child), HarnessImageStopOptions{})
	if !errors.Is(err, ErrSurvivorsRemain) {
		t.Fatalf("partial confirmation err = %v, want ErrSurvivorsRemain", err)
	}
	if got := f.killPIDs(); !reflect.DeepEqual(got, []int{201, 200}) {
		t.Fatalf("kills = %v, want children-first [201 200]", got)
	}
	hiAssertPIDs(t, "terminated", hiPIDs(stop.Terminated), 200, 201)
	hiAssertPIDs(t, "final after partial confirmation", hiPIDs(stop.Final.Processes), 300)

	stop, err = StopConfirmedHarnessImages(context.Background(), scope, hiRefs(other), HarnessImageStopOptions{})
	if err != nil {
		t.Fatalf("full confirmation err = %v", err)
	}
	if stop.Final.Blocking() {
		t.Fatalf("final must prove zero survivors: %+v", stop.Final)
	}
	hiAssertPIDs(t, "all kills", f.killPIDs(), 200, 201, 300)
}

func TestHarnessImageGenericParentExclusion(t *testing.T) {
	f := newHarnessFake(t)
	node := hiProc(400, 1, hiNodeExe, cutoverTestOwnUser)
	codex := hiProc(401, 400, hiCodexExe, cutoverTestOwnUser)
	hiAddAll(f, node, codex)
	scope := HarnessImageScope{ImagePaths: []string{hiCodexExe}}

	scan, err := ScanHarnessImages(context.Background(), scope)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	hiAssertPIDs(t, "processes", hiPIDs(scan.Processes), 401)

	stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(node, codex), HarnessImageStopOptions{})
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	hiAssertPIDs(t, "kills", f.killPIDs(), 401)
	if _, alive := f.get(400); !alive {
		t.Fatal("generic node.exe parent must never be terminated")
	}
	if stop.Final.Blocking() {
		t.Fatalf("final = %+v", stop.Final)
	}

	for _, bad := range [][]string{
		nil,
		{hiNodeExe},
		{`C:\Python312\python3.12.exe`},
		{`C:\Windows\System32\cmd.exe`},
		{`node_modules\@anthropic-ai\claude-code\bin\claude.exe`},
		{`C:\Users\u\npm\..\claude.exe`},
		{`C:\Users\u\npm\\claude.exe`},
		{"claude.exe"},
	} {
		if _, err := ScanHarnessImages(context.Background(), HarnessImageScope{ImagePaths: bad}); !errors.Is(err, ErrHarnessImageSet) {
			t.Fatalf("image set %q err = %v, want ErrHarnessImageSet", bad, err)
		}
	}
	if len(f.kills()) != 1 {
		t.Fatalf("rejected sets must not signal: %v", f.kills())
	}
}

func TestHarnessImageChangedPID(t *testing.T) {
	t.Run("scan", func(t *testing.T) {
		f := newHarnessFake(t)
		row := hiProc(500, 1, hiClaudeExe, cutoverTestOwnUser)
		f.add(row)
		changed := row
		changed.Birth = "birth-500-reused"
		f.inspOver[500] = changed
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		scan, err := ScanHarnessImages(context.Background(), scope)
		if !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("err = %v, want ErrIncompleteProof", err)
		}
		hiAssertPIDs(t, "unproven", hiPIDs(scan.Unproven), 500)
		if scan.Unproven[0].Birth != row.Birth {
			t.Fatalf("unproven birth = %q, want listed %q", scan.Unproven[0].Birth, row.Birth)
		}
		if _, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(row), HarnessImageStopOptions{}); !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("stop err = %v, want ErrIncompleteProof", err)
		}
		if k := f.killPIDs(); len(k) != 0 {
			t.Fatalf("changed PID signalled: %v", k)
		}
	})
	t.Run("kill time", func(t *testing.T) {
		f := newHarnessFake(t)
		row := hiProc(510, 1, hiClaudeExe, cutoverTestOwnUser)
		f.add(row)
		inspects := 0
		f.onInspect = func(f *cutoverFakeBackend, pid int) {
			if pid != 510 {
				return
			}
			inspects++
			if inspects == 2 { // kill-time re-proof: PID reused
				p := f.procs[510]
				p.Birth = "birth-510-reused"
				f.procs[510] = p
			}
		}
		stop, err := StopConfirmedHarnessImages(context.Background(), HarnessImageScope{ImagePaths: []string{hiClaudeExe}}, hiRefs(row), HarnessImageStopOptions{})
		if !errors.Is(err, ErrSurvivorsRemain) {
			t.Fatalf("err = %v, want ErrSurvivorsRemain for the unconfirmed new incarnation", err)
		}
		if k := f.killPIDs(); len(k) != 0 {
			t.Fatalf("reused PID signalled: %v", k)
		}
		if len(stop.Final.Processes) != 1 || stop.Final.Processes[0].Birth != "birth-510-reused" {
			t.Fatalf("final = %+v, want the new incarnation reported", stop.Final.Processes)
		}
	})
}

func TestHarnessImageUnrelatedUserAndPath(t *testing.T) {
	f := newHarnessFake(t)
	foreign := hiProc(600, 1, hiClaudeExe, cutoverTestOtherUser)
	elsewhere := hiProc(601, 1, `C:\Users\u\tools\claude.exe`, cutoverTestOwnUser)
	variant := hiProc(602, 1, `c:/users/U/APPDATA/roaming/npm/node_modules/@anthropic-ai/claude-code/bin/CLAUDE.EXE`, cutoverTestOwnUser)
	prefixed := hiProc(603, 1, `\\?\`+hiClaudeExe, cutoverTestOwnUser)
	throughForeign := hiProc(604, 602, hiBashExe, cutoverTestOtherUser)
	grandchild := hiProc(605, 604, hiBashExe, cutoverTestOwnUser)
	hiAddAll(f, foreign, elsewhere, variant, prefixed, throughForeign, grandchild)
	scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

	scan, err := ScanHarnessImages(context.Background(), scope)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	hiAssertPIDs(t, "processes", hiPIDs(scan.Processes), 602, 603, 605)

	all := hiRefs(foreign, elsewhere, variant, prefixed, throughForeign, grandchild)
	stop, err := StopConfirmedHarnessImages(context.Background(), scope, all, HarnessImageStopOptions{})
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if got := f.killPIDs(); !reflect.DeepEqual(got, []int{605, 602, 603}) {
		t.Fatalf("kills = %v, want [605 602 603]", got)
	}
	if stop.Final.Blocking() {
		t.Fatalf("final = %+v", stop.Final)
	}

	same := func(a, b string) bool {
		na, _, aok := normalizeHarnessImagePath(a)
		nb, _, bok := normalizeHarnessImagePath(b)
		return aok && bok && na == nb
	}
	if !same(`\\?\UNC\srv\share\bin\claude.exe`, `\\srv\share\bin\claude.exe`) {
		t.Fatal(`\\?\UNC\ prefix must normalize to the UNC form`)
	}
	if same("C:\\\u00c4\\claude.exe", "C:\\\u00e4\\claude.exe") {
		t.Fatal("non-ASCII case must not fold (lookalike aliasing)")
	}
	if !same("/opt/tool/claude", "/opt/tool/claude") || same("/opt/tool/claude", "/opt/tool/Claude") {
		t.Fatal("POSIX paths must match exactly and case-sensitively")
	}
	for _, bad := range []string{"", " C:\\a\\b.exe", `C:\a\b.exe `, `C:\a\b.exe.`, `C:\a\.\b.exe`, "/opt/../claude", "//srv/x", `\\srv`, `C:relative\b.exe`} {
		if _, _, ok := normalizeHarnessImagePath(bad); ok {
			t.Fatalf("normalizeHarnessImagePath(%q) accepted", bad)
		}
	}
}

func TestHarnessImageSelfAncestry(t *testing.T) {
	t.Run("launcher harness", func(t *testing.T) {
		f := newHarnessFake(t)
		launcher := hiProc(700, 1, hiClaudeExe, cutoverTestOwnUser)
		sibling := hiProc(701, 700, hiBashExe, cutoverTestOwnUser)
		hiAddAll(f, launcher, sibling)
		self := f.procs[hiSelfPID]
		self.PPID = 700
		f.add(self)
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		scan, err := ScanHarnessImages(context.Background(), scope)
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		hiAssertPIDs(t, "processes", hiPIDs(scan.Processes), 700, 701)
		hiAssertPIDs(t, "owned", hiOwnedPIDs(scan.Processes), 700, 701)
		if len(scan.External()) != 0 {
			t.Fatalf("launcher subtree must not be external: %+v", scan.External())
		}
		stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(launcher, sibling, self), HarnessImageStopOptions{})
		if !errors.Is(err, ErrSurvivorsRemain) {
			t.Fatalf("err = %v, want ErrSurvivorsRemain", err)
		}
		if k := f.killPIDs(); len(k) != 0 {
			t.Fatalf("self ancestry signalled: %v", k)
		}
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 700, 701)
	})
	t.Run("incomplete chain", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(710, 1, hiClaudeExe, cutoverTestOwnUser)
		f.add(root)
		self := f.procs[hiSelfPID]
		self.PPID = 150
		f.add(self)
		f.add(hiProc(150, hiSelfPID, hiBashExe, cutoverTestOwnUser)) // cycle
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		scan, err := ScanHarnessImages(context.Background(), scope)
		if !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("err = %v, want ErrIncompleteProof", err)
		}
		hiAssertPIDs(t, "unproven", hiPIDs(scan.Unproven), 710)
		if _, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(root), HarnessImageStopOptions{}); !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("stop err = %v, want ErrIncompleteProof", err)
		}
		if k := f.killPIDs(); len(k) != 0 {
			t.Fatalf("incomplete ancestry signalled: %v", k)
		}
	})
}

func TestHarnessImageHolderOwned(t *testing.T) {
	f := newHarnessFake(t)
	holder := hiProc(800, 1, hiHolderExe, cutoverTestOwnUser)
	held := hiProc(801, 800, hiClaudeExe, cutoverTestOwnUser)
	heldChild := hiProc(802, 801, hiBashExe, cutoverTestOwnUser)
	idleShard := hiProc(810, 1, hiCodexExe, cutoverTestOwnUser) // idle shard host: no sessions, no children
	runnerSession := hiProc(820, hiSelfPID, hiClaudeExe, cutoverTestOwnUser)
	external := hiProc(830, 1, hiClaudeExe, cutoverTestOwnUser)
	hiAddAll(f, holder, held, heldChild, idleShard, runnerSession, external)
	scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe, hiCodexExe}, OwnedPIDs: []int{800, 810, 9999}}

	scan, err := ScanHarnessImages(context.Background(), scope)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	hiAssertPIDs(t, "processes", hiPIDs(scan.Processes), 801, 802, 810, 820, 830)
	hiAssertPIDs(t, "owned", hiOwnedPIDs(scan.Processes), 801, 802, 810, 820)
	hiAssertPIDs(t, "external", hiPIDs(scan.External()), 830)

	stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(holder, held, heldChild, idleShard, runnerSession, external), HarnessImageStopOptions{})
	if !errors.Is(err, ErrSurvivorsRemain) {
		t.Fatalf("err = %v, want ErrSurvivorsRemain for owned blockers", err)
	}
	hiAssertPIDs(t, "kills", f.killPIDs(), 830)
	hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 801, 802, 810, 820)
	hiAssertPIDs(t, "final owned", hiOwnedPIDs(stop.Final.Processes), 801, 802, 810, 820)
}

func TestHarnessImageIncompleteIdentity(t *testing.T) {
	t.Run("candidates", func(t *testing.T) {
		f := newHarnessFake(t)
		denied := hiProc(900, 1, hiClaudeExe, cutoverTestOwnUser)
		noOwner := hiProc(901, 1, hiClaudeExe, "")
		noBirth := hiProc(902, 1, hiClaudeExe, cutoverTestOwnUser)
		noBirth.Birth = ""
		noPath := hiProc(903, 1, hiClaudeExe, cutoverTestOwnUser)
		good := hiProc(904, 1, hiClaudeExe, cutoverTestOwnUser)
		deniedKid := hiProc(905, 904, hiBashExe, cutoverTestOwnUser)
		grandkid := hiProc(906, 905, hiBashExe, cutoverTestOwnUser)
		hiAddAll(f, denied, noOwner, noBirth, noPath, good, deniedKid, grandkid)
		f.inspErrs[900] = errors.New("access is denied")
		f.inspErrs[905] = errors.New("access is denied")
		pathless := noPath
		pathless.ImagePath = ""
		f.inspOver[903] = pathless
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		scan, err := ScanHarnessImages(context.Background(), scope)
		if !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("err = %v, want ErrIncompleteProof", err)
		}
		hiAssertPIDs(t, "unproven", hiPIDs(scan.Unproven), 900, 901, 902, 903, 905, 906)
		hiAssertPIDs(t, "processes", hiPIDs(scan.Processes), 904)
		if _, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(good), HarnessImageStopOptions{}); !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("stop err = %v, want ErrIncompleteProof", err)
		}
		if k := f.killPIDs(); len(k) != 0 {
			t.Fatalf("incomplete proof signalled: %v", k)
		}
	})
	t.Run("current user", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(910, 1, hiClaudeExe, cutoverTestOwnUser)
		f.add(root)
		f.userErr = errors.New("token query failed")
		scan, err := ScanHarnessImages(context.Background(), HarnessImageScope{ImagePaths: []string{hiClaudeExe}})
		if !errors.Is(err, ErrIncompleteProof) {
			t.Fatalf("err = %v, want ErrIncompleteProof", err)
		}
		hiAssertPIDs(t, "unproven", hiPIDs(scan.Unproven), 910)
	})
}

func TestHarnessImageStaleBirthAndParentReuse(t *testing.T) {
	f := newHarnessFake(t)
	root := hiProc(1000, 1, hiClaudeExe, cutoverTestOwnUser)
	recycled := hiProc(1010, 1, hiClaudeExe, cutoverTestOwnUser)
	recycled.BirthTime = cutoverTestBirthTime.Add(10 * time.Second)
	olderChild := hiProc(1011, 1010, hiBashExe, cutoverTestOwnUser) // born before its claimed parent
	hiAddAll(f, root, recycled, olderChild)
	scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

	scan, err := ScanHarnessImages(context.Background(), scope)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	hiAssertPIDs(t, "processes", hiPIDs(scan.Processes), 1000, 1010)

	stale := []HarnessProcessRef{{PID: 1000, Birth: "birth-stale"}, {PID: 1010, Birth: recycled.Birth}}
	stop, err := StopConfirmedHarnessImages(context.Background(), scope, stale, HarnessImageStopOptions{})
	if !errors.Is(err, ErrSurvivorsRemain) {
		t.Fatalf("err = %v, want ErrSurvivorsRemain", err)
	}
	hiAssertPIDs(t, "kills", f.killPIDs(), 1010)
	hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 1000)
	if _, alive := f.get(1011); !alive {
		t.Fatal("a process born before its claimed parent must not be adopted")
	}

	for _, bad := range [][]HarnessProcessRef{{{PID: 0, Birth: "x"}}, {{PID: 1000, Birth: ""}}, {{PID: 1000, Birth: "a"}, {PID: 1000, Birth: "b"}}} {
		if _, err := StopConfirmedHarnessImages(context.Background(), scope, bad, HarnessImageStopOptions{}); !errors.Is(err, ErrHarnessProcessRef) {
			t.Fatalf("confirmed %+v err = %v, want ErrHarnessProcessRef", bad, err)
		}
	}
}

func TestHarnessImageDescendantsConfirmedIndividually(t *testing.T) {
	t.Run("root exited before first scan", func(t *testing.T) {
		f := newHarnessFake(t)
		orphan := hiProc(1101, 1100, hiBashExe, cutoverTestOwnUser) // root 1100 already exited
		orphanKid := hiProc(1102, 1101, hiBashExe, cutoverTestOwnUser)
		liveParent := hiProc(1300, 1, `C:\Windows\explorer.exe`, cutoverTestOwnUser)
		notOrphan := hiProc(1301, 1300, hiBashExe, cutoverTestOwnUser)
		hiAddAll(f, orphan, orphanKid, liveParent, notOrphan)
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(orphan, orphanKid, notOrphan), HarnessImageStopOptions{})
		if err != nil {
			t.Fatalf("err = %v, want nil: nothing is proven in scope", err)
		}
		hiAssertPIDs(t, "kills", f.killPIDs())
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes))
	})
	t.Run("unrelated confirmed orphan beside a live root", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(1800, 1, hiClaudeExe, cutoverTestOwnUser)
		stranger := hiProc(1801, 1799, hiBashExe, cutoverTestOwnUser) // dead parent, no harness descent
		hiAddAll(f, root, stranger)
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(stranger), HarnessImageStopOptions{})
		if !errors.Is(err, ErrSurvivorsRemain) {
			t.Fatalf("err = %v, want ErrSurvivorsRemain for the unconfirmed root", err)
		}
		hiAssertPIDs(t, "kills", f.killPIDs())
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 1800)
		if _, alive := f.get(1801); !alive {
			t.Fatal("a confirmed process outside harness scope must never be signalled")
		}
	})
	t.Run("known survivor retained after root exits", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(1900, 1, hiClaudeExe, cutoverTestOwnUser)
		kid := hiProc(1901, 1900, hiBashExe, cutoverTestOwnUser)
		hiAddAll(f, root, kid)
		f.survive[1901] = 1
		scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}

		stop, err := StopConfirmedHarnessImages(context.Background(), scope, hiRefs(root, kid), HarnessImageStopOptions{SettleTimeout: time.Millisecond})
		if err != nil {
			t.Fatalf("err = %v, want nil once the retained survivor exits", err)
		}
		// Root is gone after round 0, yet the kid stays targeted by PID+birth.
		hiAssertPIDs(t, "terminated", hiPIDs(stop.Terminated), 1900, 1901)
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes))
		if n := len(f.kills()); n < 3 {
			t.Fatalf("kills = %d, want the survivor re-signalled in a later round", n)
		}
	})
	t.Run("root confirmed alone", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(1200, 1, hiClaudeExe, cutoverTestOwnUser)
		kid := hiProc(1201, 1200, hiBashExe, cutoverTestOwnUser)
		hiAddAll(f, root, kid)
		stop, err := StopConfirmedHarnessImages(context.Background(), HarnessImageScope{ImagePaths: []string{hiClaudeExe}}, hiRefs(root), HarnessImageStopOptions{})
		if !errors.Is(err, ErrSurvivorsRemain) {
			t.Fatalf("err = %v, want ErrSurvivorsRemain", err)
		}
		hiAssertPIDs(t, "kills", f.killPIDs(), 1200)
		// The orphaned descendant stays tracked by PID+birth: no false zero.
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 1201)
	})
}

func TestHarnessImageSurvivors(t *testing.T) {
	t.Run("does not exit", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(1400, 1, hiClaudeExe, cutoverTestOwnUser)
		f.add(root)
		f.survive[1400] = 10
		stop, err := StopConfirmedHarnessImages(context.Background(), HarnessImageScope{ImagePaths: []string{hiClaudeExe}}, hiRefs(root), HarnessImageStopOptions{SettleTimeout: time.Millisecond})
		if !errors.Is(err, ErrSurvivorsRemain) {
			t.Fatalf("err = %v, want ErrSurvivorsRemain", err)
		}
		kills := f.kills()
		if len(kills) != harnessStopRounds || kills[0].Force || !kills[len(kills)-1].Force {
			t.Fatalf("kills = %+v, want %d bounded rounds escalating to force", kills, harnessStopRounds)
		}
		hiAssertPIDs(t, "terminated", hiPIDs(stop.Terminated), 1400)
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 1400)
	})
	t.Run("denied", func(t *testing.T) {
		f := newHarnessFake(t)
		root := hiProc(1410, 1, hiClaudeExe, cutoverTestOwnUser)
		f.add(root)
		denied := errors.New("access is denied")
		f.termErr = denied
		stop, err := StopConfirmedHarnessImages(context.Background(), HarnessImageScope{ImagePaths: []string{hiClaudeExe}}, hiRefs(root), HarnessImageStopOptions{SettleTimeout: time.Millisecond})
		if !errors.Is(err, ErrSurvivorsRemain) || !errors.Is(err, denied) {
			t.Fatalf("err = %v, want ErrSurvivorsRemain joined with the denial", err)
		}
		if len(stop.Terminated) != 0 {
			t.Fatalf("denied termination reported as terminated: %+v", stop.Terminated)
		}
		hiAssertPIDs(t, "final", hiPIDs(stop.Final.Processes), 1410)
	})
}

func TestHarnessImageWaitProcessesExited(t *testing.T) {
	f := newHarnessFake(t)
	hiAddAll(f,
		hiProc(1500, 1, hiHolderExe, cutoverTestOwnUser),
		hiProc(1501, 1, hiHolderExe, cutoverTestOwnUser),
		hiProc(1502, 1, hiHolderExe, cutoverTestOwnUser),
	)
	counts := map[int]int{}
	f.onInspect = func(f *cutoverFakeBackend, pid int) {
		counts[pid]++
		switch {
		case pid == 1500 && counts[pid] == 3:
			delete(f.procs, 1500) // retires after a few polls
		case pid == 1501 && counts[pid] == 2:
			p := f.procs[1501]
			p.Birth = "birth-1501-reused"
			f.procs[1501] = p
		}
	}
	remaining, err := WaitHarnessProcessesExited(context.Background(), []HarnessProcessRef{{PID: 1500}, {PID: 1501, Birth: "birth-1501"}}, 0)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("settle = %v, %v; want all selected incarnations gone", remaining, err)
	}
	if _, ok := counts[1502]; ok {
		t.Fatal("settle must poll only the selected incarnations")
	}

	remaining, err = WaitHarnessProcessesExited(context.Background(), []HarnessProcessRef{{PID: 1502}}, time.Millisecond)
	if !errors.Is(err, ErrSurvivorsRemain) {
		t.Fatalf("err = %v, want ErrSurvivorsRemain", err)
	}
	if !reflect.DeepEqual(remaining, []HarnessProcessRef{{PID: 1502, Birth: "birth-1502"}}) {
		t.Fatalf("remaining = %+v, want adopted birth", remaining)
	}
	if _, err := WaitHarnessProcessesExited(context.Background(), []HarnessProcessRef{{PID: 0}}, 0); !errors.Is(err, ErrHarnessProcessRef) {
		t.Fatalf("invalid ref err = %v", err)
	}
	if k := f.killPIDs(); len(k) != 0 {
		t.Fatalf("settle signalled: %v", k)
	}
}

func TestHarnessImageGoTestGuard(t *testing.T) {
	t.Cleanup(InstallCutoverBackend(nil))
	scope := HarnessImageScope{ImagePaths: []string{hiClaudeExe}}
	if _, err := ScanHarnessImages(context.Background(), scope); !errors.Is(err, ErrGoTestGuard) {
		t.Fatalf("scan err = %v, want ErrGoTestGuard", err)
	}
	if _, err := StopConfirmedHarnessImages(context.Background(), scope, nil, HarnessImageStopOptions{}); !errors.Is(err, ErrGoTestGuard) {
		t.Fatalf("stop err = %v, want ErrGoTestGuard", err)
	}
	if _, err := WaitHarnessProcessesExited(context.Background(), []HarnessProcessRef{{PID: 1}}, 0); !errors.Is(err, ErrGoTestGuard) {
		t.Fatalf("settle err = %v, want ErrGoTestGuard", err)
	}
}
