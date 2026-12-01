//go:build timing

package wsdashboard

import (
	"fmt"
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// TestUserCommandPerfProbe prints the latency of the user command actions
// (timing build tag), the numbers the release record cites next to the store
// operations pinned above. It is no substitute for the Windows file-touch
// baseline the performance manual asks for.
func TestUserCommandPerfProbe(t *testing.T) {
	f := startUserCommandFixture(t)
	reg := f.users.reg
	stat := func(name string, d []time.Duration) {
		sort.Slice(d, func(a, b int) bool { return d[a] < d[b] })
		t.Logf("%-44s n=%-3d p50=%-10s p95=%-10s max=%s", name, len(d), d[len(d)/2], d[len(d)*95/100], d[len(d)-1])
	}
	get := func(path string) time.Duration {
		start := time.Now()
		if res := composerGet(f.d, path); res.Code != 200 {
			t.Fatalf("%s = %d", path, res.Code)
		}
		return time.Since(start)
	}
	var registers, unchanged, replaces, removes, lists, pages, pagesBare, acks, events []time.Duration
	f.d.SetUserCommands(nil)
	get("/s/livesession")
	for range 60 {
		pagesBare = append(pagesBare, get("/s/livesession"))
	}
	f.d.SetUserCommands(f.users)
	get("/s/livesession")
	for range 60 {
		pages = append(pages, get("/s/livesession"))
	}
	for i := range 30 {
		in := wsusercmd.Input{ID: fmt.Sprintf("cmd%d", i), Label: "label", Description: "description", Line: "make all"}
		start := time.Now()
		if _, _, err := reg.Set("livesession", f.users.root, in); err != nil {
			t.Fatal(err)
		}
		registers = append(registers, time.Since(start))
		start = time.Now()
		_, _, _ = reg.Set("livesession", f.users.root, in)
		unchanged = append(unchanged, time.Since(start))
		in.Line = "make clean all"
		start = time.Now()
		_, _, _ = reg.Set("livesession", f.users.root, in)
		replaces = append(replaces, time.Since(start))
		lists = append(lists, get("/s/livesession/user-commands"))
	}
	cur, _, _, _ := f.users.Get("livesession", wsusercmd.SourceAgent, "cmd0")
	for i := range 40 {
		id := fmt.Sprintf("perf-click-%04d", i)
		start := time.Now()
		if res := f.run("cmd0", cur.Revision, id, false); res.Code != http.StatusAccepted {
			t.Fatal(res.Body)
		}
		acks = append(acks, time.Since(start))
		waitCard(t, f.d, id, "done")
	}
	sse := openSSE(t, f.base+"/s/livesession/events")
	collect(sse)
	for i := range 20 {
		start := time.Now()
		in := wsusercmd.Input{ID: "evt", Label: "label", Line: fmt.Sprintf("echo %d", i)}
		_, _, _ = reg.Set("livesession", f.users.root, in)
	wait:
		for {
			select {
			case ev, ok := <-sse:
				if !ok {
					t.Fatal("stream closed")
				}
				if ev.name == "usercmd" {
					events = append(events, time.Since(start))
					break wait
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no usercmd event")
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	for i := range 30 {
		start := time.Now()
		_ = reg.Remove("livesession", f.users.root, fmt.Sprintf("cmd%d", i))
		removes = append(removes, time.Since(start))
	}
	stat("register (one WAL commit)", registers)
	stat("register, unchanged (no commit)", unchanged)
	stat("replace (one WAL commit)", replaces)
	stat("remove (one WAL commit)", removes)
	stat("list read (page load / refetch)", lists)
	stat("session page, user commands unbound", pagesBare)
	stat("session page, user commands bound", pages)
	stat("click acknowledgement", acks)
	stat("registration -> usercmd stream event", events)
}
