package wstasks

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// spawnPattern matches the names that start a process, in Go identifiers,
// imports, native symbol names and assembly. The bare identifier Exec is checked
// apart, because "exec" is also a role.
var spawnPattern = regexp.MustCompile(`(?i)os/exec|startprocess|forkexec|posix_?spawn|\bv?fork\b|sys_v?fork|sys_clone|execve|createprocess|createuserprocess|shellexecute|winexec`)

// spawnNames lists what a Go file uses to start a process. Prose in comments
// does not count, but compiler directives can bind native symbols.
func spawnNames(t *testing.T, path string, src any) (found, imports []string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	check := func(text string) {
		if spawnPattern.MatchString(text) {
			found = append(found, text)
		}
	}
	for _, spec := range file.Imports {
		name, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if name == "C" || name == "plugin" {
			found = append(found, name)
		}
		imports = append(imports, name)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if check(n.Name); n.Name == "Exec" {
				found = append(found, n.Name)
			}
		case *ast.BasicLit:
			check(n.Value)
		}
		return true
	})
	for _, group := range file.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "//go:") {
				check(c.Text)
			}
		}
	}
	return found, imports
}

// Gate 4. It reads the files of every platform, whatever the build host is, and
// follows imports inside this module.
func TestTaskBudgetNoSpawn(t *testing.T) {
	for _, bad := range []string{
		`import x "os/exec"`, `import "C"`, `import . "os"; var _ = StartProcess`,
		`import "syscall"; var _ = syscall.ForkExec`, `import "syscall"; var _ = syscall.Exec`,
		`import "golang.org/x/sys/unix"; var _ = unix.SYS_EXECVE`,
		`import "golang.org/x/sys/windows"; var _ = windows.CreateProcess`,
		`var _ = proc("ShellExecuteW")`,
		"//go:cgo_import_dynamic x posix_spawn \"/usr/lib/libSystem.B.dylib\"\nvar x uintptr",
	} {
		if found, _ := spawnNames(t, "bad.go", "package p\n"+bad); len(found) == 0 {
			t.Errorf("the guard misses %q", bad)
		}
	}

	const module = "github.com/kang-sw/devenv/internal/"
	seen := map[string]bool{}
	packages := []string{"wstasks"}
	known := map[string]bool{"wstasks": true}
	for len(packages) > 0 {
		pkg := packages[0]
		packages = packages[1:]
		entries, err := os.ReadDir(filepath.Join("..", filepath.FromSlash(pkg)))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			path := filepath.Join("..", filepath.FromSlash(pkg), name)
			switch ext := filepath.Ext(name); {
			case entry.IsDir() || strings.HasSuffix(name, "_test.go"):
				continue
			case ext == ".go":
				found, imports := spawnNames(t, path, nil)
				if len(found) > 0 {
					t.Errorf("%s/%s can start a process: %q", pkg, name, found)
				}
				for _, dep := range imports {
					first, _, _ := strings.Cut(dep, "/")
					local, inModule := strings.CutPrefix(dep, module)
					switch {
					case inModule:
						if !known[local] {
							known[local] = true
							packages = append(packages, local)
						}
					case dep == "golang.org/x/sys/unix", dep == "golang.org/x/sys/windows", !strings.Contains(first, "."):
					default:
						t.Errorf("%s/%s imports %s, which this guard does not read", pkg, name, dep)
					}
				}
			default: // assembly, or anything else that a build could pick up
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if found := spawnPattern.FindAllString(string(b), -1); len(found) > 0 {
					t.Errorf("%s/%s can start a process: %q", pkg, name, found)
				}
			}
			seen[pkg+"/"+name] = true
		}
	}
	for _, name := range []string{"source_darwin.go", "source_darwin.s", "source_linux.go", "source_windows.go", "source_other.go"} {
		if !seen["wstasks/"+name] {
			t.Errorf("%s was not checked", name)
		}
	}
	t.Logf("checked %d files in %d packages", len(seen), len(known))
}

// budgetSource is a fixed workload whose counters move with every call. It
// hands out its own storage, so allocation counts are those of the collector.
type budgetSource struct {
	reading       hostReading
	cores         [2][]cpuTicks // the collector keeps the previous one
	rows          []processReading
	hosts, passes int
}

func (s *budgetSource) host(wall time.Time) hostReading {
	s.hosts++
	old, next := s.cores[(s.hosts+1)%2], s.cores[s.hosts%2]
	for i := range next {
		next[i] = cpuTicks{total: old[i].total + 10_000, busy: old[i].busy + 3333}
	}
	s.reading.aggregate.At = wall
	s.reading.cores = next
	s.reading.rx += 1<<40 + 1
	s.reading.tx += 1<<41 + 1
	return s.reading
}

func (s *budgetSource) processes() ([]processReading, error) {
	s.passes++
	for i := range s.rows {
		r := &s.rows[i]
		r.cpu += time.Duration(i%97) * 10 * time.Microsecond
		r.read += 1<<40 + uint64(i)
		r.write += 1<<41 + uint64(i)
	}
	return s.rows, nil
}

func (s *budgetSource) Close() error { return nil }

func newBudgetSource(cores int) *budgetSource {
	s := &budgetSource{reading: hostFixture()}
	s.cores = [2][]cpuTicks{make([]cpuTicks, cores), make([]cpuTicks, cores)}
	return s
}

// budgetWorkload describes a process list with concurrent hosted work.
type budgetWorkload struct {
	processes, jobs, perJob int
}

const (
	budgetCores  = 16
	budgetAgents = 3
)

func (w budgetWorkload) tagged() int { return 2 + budgetAgents*11 + w.jobs*(1+w.perJob) }

// source builds the workload: a daemon, a shared holder below it, agents with
// ten descendants each, and jobs that run a session each. A quarter of every
// job is reparented to pid 1, so only the membership evidence links it. Odd jobs
// have Windows members as evidence instead of a Unix session.
func (w budgetWorkload) source() (*budgetSource, Attribution) {
	s := newBudgetSource(budgetCores)
	// Above every pid limit, so that no row collides with the test process.
	const first = 1 << 24
	add := func(ppid, sid int) int {
		pid := first + len(s.rows)
		p := proc(pid, ppid)
		p.sid, p.rss, p.handles = sid, uint64(pid)*4096, pid%97
		s.rows = append(s.rows, p)
		return pid
	}
	s.rows = append(s.rows, proc(1, 0), proc(os.Getpid(), 1))
	holder := add(os.Getpid(), 0)
	tags := Attribution{Shared: []int{holder}}
	for range budgetAgents {
		root := add(holder, 0)
		tags.Agents = append(tags.Agents, root)
		for i := range 10 {
			add(root+i/3, 0)
		}
	}
	for j := range w.jobs {
		controller := add(holder, 0)
		leader := controller + 1
		members := map[int]uint64{}
		for i := range w.perJob {
			ppid := leader + (i-1)/3
			switch {
			case i == 0:
				ppid = controller
			case i%4 == 0:
				ppid = 1
			}
			pid := add(ppid, leader)
			members[pid] = uint64(pid)
		}
		job := Job{ID: "job-" + strconv.Itoa(j), PID: controller, PayloadPID: leader}
		if j%2 == 0 {
			job.SessionID, job.LeaderStart = leader, uint64(leader)
		} else {
			job.Members = members
		}
		tags.Jobs = append(tags.Jobs, job)
	}
	base := first + len(s.rows)
	for i := 0; len(s.rows) < w.processes; i++ {
		ppid := 1
		if i%5 != 0 {
			ppid = base + i/5*5
		}
		add(ppid, base+i)
	}
	return s, tags
}

// check verifies that a tree still shows the whole workload.
func (w budgetWorkload) check(t *testing.T, tree *Tree) {
	t.Helper()
	tagged := 0
	for _, p := range tree.Processes {
		if p.Role != "" {
			tagged += max(1, p.ChildCount)
		}
	}
	if tree.Total != w.processes || tagged != w.tagged() || len(tree.Processes) > maxRows || len(tree.Processes) < maxRows-3 ||
		tree.Attribution != "complete" || tree.Status != measured {
		t.Errorf("%d rows of %d processes, %d tagged, %s, %s, want workload %+v with %d tagged",
			len(tree.Processes), tree.Total, tagged, tree.Attribution, tree.Status, w, w.tagged())
	}
}

// budgetRig sends requests to a collector on a logical clock. Every request is
// later than the reuse window, so each one collects.
type budgetRig struct {
	*taskRig
	hook  func() Attribution
	hooks int
	last  Snapshot
}

func newBudgetRig(t *testing.T, open func() source, tags Attribution) *budgetRig {
	r := &budgetRig{taskRig: newTaskRig(t)}
	r.c.open = open
	r.hook = func() Attribution { r.hooks++; return tags }
	t.Cleanup(r.c.Close)
	return r
}

func (r *budgetRig) tick(processes, history bool, ring *wsostelemetry.Ring) {
	r.elapse(reuseWindow + time.Millisecond)
	var err error
	if r.last, err = r.c.Snapshot(processes, history, ring, r.hook); err != nil {
		r.t.Fatal(err)
	}
}

// Gate 6. Baselines on darwin/arm64 for the three workloads, in order: 19, 48 and
// 83 allocations per request with Go 1.26.2, and 17, 41 and 59 with Go 1.23.12.
// The difference comes from the map implementation. The ceilings leave room for
// that and still catch one more allocation per core, job member or returned row.
func TestTaskBudgetAllocations(t *testing.T) {
	for _, tt := range []struct {
		name      string
		workload  budgetWorkload
		processes bool
		ceiling   float64
	}{
		{"host", budgetWorkload{1000, 8, 12}, false, 30},
		{"1000 processes", budgetWorkload{1000, 8, 12}, true, 100},
		{"5000 processes folded", budgetWorkload{5000, 8, 240}, true, 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src, tags := tt.workload.source()
			r := newBudgetRig(t, func() source { return src }, tags)
			// Each slot of the live ring allocates its cores once.
			const warm, runs = livePoints + 1, 100
			for range warm {
				r.tick(tt.processes, false, nil)
			}
			got := testing.AllocsPerRun(runs, func() { r.tick(tt.processes, false, nil) })
			passes := 0
			if tt.processes {
				passes = warm + runs + 1
				tt.workload.check(t, r.last.Tree)
			}
			if src.hosts != warm+runs+1 || src.passes != passes || r.hooks != passes {
				t.Errorf("%d host samples, %d process passes, %d hook calls, want %d, %d and %d", src.hosts, src.passes, r.hooks, warm+runs+1, passes, passes)
			}
			t.Logf("fixture, %s/%s, %s: %d cores, %+v, %d runs: %.0f allocs/request, ceiling %.0f",
				runtime.GOOS, runtime.GOARCH, runtime.Version(), budgetCores, tt.workload, runs, got, tt.ceiling)
			if got > tt.ceiling {
				t.Errorf("%.0f allocations per request, want at most %.0f", got, tt.ceiling)
			}
		})
	}
}

// encodedSize encodes like the endpoint does.
func encodedSize(t *testing.T, s Snapshot) int {
	t.Helper()
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(s); err != nil {
		t.Fatal(err)
	}
	return b.Len()
}

// widen sets every field to its longest JSON form. A string or list without a
// bound here fails, so new ones must state theirs.
func widen(t *testing.T, v reflect.Value, key string, omitEmpty bool) {
	t.Helper()
	// JSON writes a control character as six bytes, the most for any byte.
	texts := map[string]string{
		"name": strings.Repeat("\x01", maxNameBytes), "state": strings.Repeat("\x01", maxStateBytes),
		"role": "ws-mcp", "os": "dragonfly", "attribution": "degraded", "process_status": unsupported,
		"cpu": unsupported, "rss": unsupported, "io": unsupported, "handles": unsupported,
	}
	lists := map[string]int{"processes": maxRows, "core_pct": maxCores, "live": livePoints, "aggregate": aggregatePoints}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		widen(t, v.Elem(), key, false)
	case reflect.Struct:
		for i := range v.NumField() {
			name, options, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
			widen(t, v.Field(i), name, options == "omitempty")
		}
	case reflect.Slice:
		n, ok := lists[key]
		if !ok {
			t.Fatalf("list %q has no bound", key)
		}
		v.Set(reflect.MakeSlice(v.Type(), n, n))
		for i := range n {
			widen(t, v.Index(i), key, false)
		}
	case reflect.Map: // only the host status
		v.Set(reflect.ValueOf(hostStatuses(unsupported)))
	case reflect.String:
		text, ok := texts[key]
		if !ok {
			t.Fatalf("string %q has no bound", key)
		}
		v.SetString(text)
	case reflect.Int, reflect.Int64:
		v.SetInt(math.MinInt64)
	case reflect.Uint64:
		v.SetUint(math.MaxUint64)
	case reflect.Float64:
		if key == "core_pct" {
			v.SetFloat(99.99) // hundredths, from 0 to 100
		} else {
			v.SetFloat(1.2345678901234567e-6) // 24 bytes, the most without a sign
		}
	case reflect.Bool:
		v.SetBool(omitEmpty) // false is longer, unless it is left out
	default:
		t.Fatalf("field %q has kind %v", key, v.Kind())
	}
}

// Gate 5. The ceilings are the encoded size of a snapshot in which every value
// is as wide as its type and bound allow. No real answer can be that large,
// since a value and the status of a missing one exclude each other. In bytes,
// commas between list items included:
//
//	host       3,992
//	processes  162 + 200 rows of 1,340 + 199 = 268,361
//	history    106 + 60 live points of 3,188 + 59 + 12 aggregate points of 198 + 11 = 193,832
//
// The ceilings are the sums, rounded up to whole KiB.
func TestTaskBudgetJSON(t *testing.T) {
	var widest Snapshot
	widen(t, reflect.ValueOf(&widest).Elem(), "", false)

	const processes = 5000
	src := newBudgetSource(maxCores + 88)
	var tags Attribution
	for i := range processes {
		p := proc(math.MaxInt32-processes+i, math.MaxInt32) // the parent is not listed
		p.name, p.state = strings.Repeat("\x01", 2*maxNameBytes), strings.Repeat("<", 2*maxStateBytes)
		p.rss, p.handles = 1<<50, math.MaxInt32
		src.rows = append(src.rows, p)
		if i%(processes/maxRows) == 0 {
			tags.Shared = append(tags.Shared, p.pid)
		}
	}
	src.reading.swapTotal, src.reading.swapUsed = math.MaxUint64, math.MaxUint64
	src.reading.uptimeSeconds = math.MaxUint32
	src.reading.aggregate.CPUPct, src.reading.aggregate.MemPct = 100.0/3, 200.0/3
	src.reading.aggregate.MemTotalBytes, src.reading.aggregate.MemUsedBytes = 1<<50, 1<<50
	src.reading.aggregate.DiskReadBps, src.reading.aggregate.DiskWriteBps = 1e12/3, 2e12/3

	ring := wsostelemetry.NewRing(wsostelemetry.RingBucket, 100)
	r := newBudgetRig(t, func() source { return src }, tags)
	for range livePoints + 1 {
		ring.Put(wsostelemetry.SeriesPoint{TS: r.now.UnixMilli(), CPUPct: 100.0 / 3, MemPct: 200.0 / 3, DiskReadBps: 1e12 / 3, DiskWriteBps: 2e12 / 3})
		r.tick(true, true, ring)
	}
	full := r.last
	if len(full.Processes) != maxRows || full.Total != processes || !full.Truncated || len(full.Host.Cores) != maxCores ||
		len(full.History.Live) != livePoints || len(full.History.Aggregate) != aggregatePoints {
		t.Fatalf("%d rows of %d, truncated %v, %d cores, %d live and %d aggregate points", len(full.Processes), full.Total, full.Truncated,
			len(full.Host.Cores), len(full.History.Live), len(full.History.Aggregate))
	}
	for _, p := range full.Processes {
		if len(p.Name) != maxNameBytes || len(p.State) != maxStateBytes || p.Role != "ws-mcp" || !p.Root || p.CPU == nil || p.Read == nil || p.Write == nil {
			t.Fatalf("row is not as wide as it can be: %+v", p)
		}
	}
	for i, p := range full.History.Live[1:] {
		if len(p.Cores) != maxCores || p.Cores[maxCores-1] == nil || *p.Cores[maxCores-1] != 33.33 || p.RX == nil {
			t.Fatalf("live point %d is not as wide as it can be: %+v", i+1, p)
		}
	}

	for _, tt := range []struct {
		name               string
		processes, history bool
		ceiling            int
	}{
		{"host", false, false, 4 << 10},
		{"host and processes", true, false, 266 << 10},
		{"host, processes and history", true, true, 456 << 10},
	} {
		size := func(s Snapshot) int {
			if !tt.processes {
				s.Tree = nil
			}
			if !tt.history {
				s.History = nil
			}
			return encodedSize(t, s)
		}
		got, bound := size(full), size(widest)
		t.Logf("%s: %d bytes from %d processes, schema maximum %d, ceiling %d", tt.name, got, processes, bound, tt.ceiling)
		if got > bound {
			t.Errorf("%s: %d bytes exceed the schema maximum of %d", tt.name, got, bound)
		}
		if bound > tt.ceiling {
			t.Errorf("%s: the schema allows %d bytes, want at most %d", tt.name, bound, tt.ceiling)
		}
	}
}
