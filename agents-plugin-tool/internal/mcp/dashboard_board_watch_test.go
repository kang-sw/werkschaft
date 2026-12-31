package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The projected reader exercises ReadPage; the classic reader uses the same
// source and owner-held store but requests the complete state for BuildView.
func dashboardBoardWatchFixture(t *testing.T, projected bool) (*whiteboardFixture, *DashboardSessionSource, func() boardRender) {
	t.Helper()
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	src.boards.topicRenders = map[string]int{}
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	read := func() boardRender {
		t.Helper()
		if projected {
			page := readPageOK(t, src, reg)
			if !page.HasBoard || page.BoardUnits == nil {
				t.Fatal("projected page has no board units")
			}
			return boardRender{regions: page.Board, units: page.BoardUnits, watch: page.Watch}
		}
		key, _, record, ok, err := src.lookupRecord(reg)
		if err != nil || !ok || record.Whiteboard == nil || record.boardDisplay != nil {
			t.Fatalf("classic record: found=%t err=%v", ok, err)
		}
		board, ok := src.renderBoard(key, record, reg.ReplyID, "", record.Whiteboard.ReaskTimes())
		if !ok {
			t.Fatal("classic board render failed")
		}
		return board
	}
	return f, src, read
}

func dashboardBoardWatchMemo(t *testing.T, src *DashboardSessionSource) boardMemoEntry {
	t.Helper()
	src.boards.mu.Lock()
	defer src.boards.mu.Unlock()
	if len(src.boards.entries) != 1 {
		t.Fatalf("board memo entries=%d, want exactly one", len(src.boards.entries))
	}
	for _, entry := range src.boards.entries {
		return entry
	}
	panic("unreachable")
}

func dashboardBoardWatchChanged(t *testing.T, paths []string, before string) string {
	t.Helper()
	var stamp string
	wstestutil.Wait(t, "external board watch stamp changed", func() (bool, string) {
		stamp = boardWatchStamp(paths)
		return stamp != before, fmt.Sprintf("paths=%v stamp=%s previous=%s", paths, stamp, before)
	})
	return stamp
}

func dashboardBoardWatchImageVersion(t *testing.T, root, rel string) string {
	t.Helper()
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 36) + "." + strconv.FormatInt(info.Size(), 36)
}

func dashboardBoardWatchRenderedVersion(t *testing.T, html string) string {
	t.Helper()
	match := regexp.MustCompile("shots%2Fa[.]png&(?:amp;)*v=([0-9a-z.]+)").FindStringSubmatch(html)
	if match == nil {
		t.Fatal("rendered topic lacks the image relay version")
	}
	return match[1]
}

func TestDashboardBoardColdReusesCanonicalImageWatch(t *testing.T) {
	for _, projected := range []bool{true, false} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("projected=%t/reverse=%t", projected, reverse), func(t *testing.T) {
				f, src, read := dashboardBoardWatchFixture(t, projected)
				mustWrite(t, f.root, "shots/a.png", "image-a")
				mustWrite(t, f.root, "shots/z.png", "image-z")
				body := "![z](shots/z.png) ![a](shots/a.png) ![z again](shots/z.png)"
				if reverse {
					body = "![a](shots/a.png) ![z](shots/z.png) ![a again](shots/a.png)"
				}
				f.update(t, "<wb:topic name=\"images\"><wb:body>"+body+"</wb:body></wb:topic>")
				if boardRenders(src) != 0 {
					t.Fatal("fixture unexpectedly warmed the source")
				}
				first := read()
				want := []string{filepath.Join(f.root, "shots", "a.png"), filepath.Join(f.root, "shots", "z.png")}
				if !slices.Equal(first.watch, want) {
					t.Fatalf("canonical watch=%v, want %v", first.watch, want)
				}
				entry := dashboardBoardWatchMemo(t, src)
				if !entry.stampOK || entry.stamp != boardWatchStamp(want) {
					t.Fatal("cold memo did not retain a valid dependency stamp")
				}
				counts := topicRenderCounts(src)
				second := read()
				if boardRenders(src) != 1 || second.units != first.units || second.regions != first.regions {
					t.Fatal("immediate unchanged read rebuilt the cold board")
				}
				if !slices.Equal(second.watch, want) || topicRenderCounts(src)["images"] != counts["images"] || counts["images"] != 1 {
					t.Fatal("cold hit lost its watch or rebuilt its topic")
				}
			})
		}
	}
}

func TestDashboardBoardWatchMutationAfterDependentReads(t *testing.T) {
	for _, projected := range []bool{true, false} {
		t.Run(fmt.Sprintf("projected=%t", projected), func(t *testing.T) {
			f, src, read := dashboardBoardWatchFixture(t, projected)
			mustWrite(t, f.root, "shots/a.png", "before")
			f.update(t, "<wb:topic name=\"image\"><wb:body>![shot](shots/a.png)</wb:body></wb:topic>")
			paths := []string{filepath.Join(f.root, "shots", "a.png")}
			beforeStamp := boardWatchStamp(paths)
			beforeVersion := dashboardBoardWatchImageVersion(t, f.root, "shots/a.png")
			var changedStamp, changedVersion string
			hookCalls := 0
			src.boards.afterDependentReads = func() {
				hookCalls++
				if hookCalls != 1 {
					t.Fatal("mutation boundary ran more than once")
				}
				// Rendering has read the old image metadata. Advance the real
				// coalesced watch while publication is still held at this hook.
				mustWrite(t, f.root, "shots/a.png", "replacement-image-with-a-different-size")
				changedVersion = dashboardBoardWatchImageVersion(t, f.root, "shots/a.png")
				changedStamp = dashboardBoardWatchChanged(t, paths, beforeStamp)
			}
			stale := read()
			src.boards.afterDependentReads = nil
			if hookCalls != 1 || changedVersion == beforeVersion || changedStamp == beforeStamp {
				t.Fatal("fixture did not mutate the dependent image before publication")
			}
			if got := dashboardBoardWatchRenderedVersion(t, string(stale.units.HTML(""))); got != beforeVersion {
				t.Fatalf("in-flight render version=%s, want prior %s", got, beforeVersion)
			}
			entry := dashboardBoardWatchMemo(t, src)
			if !entry.stampOK || entry.stamp != beforeStamp || entry.stamp == changedStamp {
				t.Fatal("cold memo bound stale HTML to a post-render stamp")
			}
			if boardRenders(src) != 1 || topicRenderCounts(src)["image"] != 1 {
				t.Fatal("cold read did not render the image topic exactly once")
			}
			fresh := read()
			if got := dashboardBoardWatchRenderedVersion(t, string(fresh.units.HTML(""))); got != changedVersion {
				t.Fatalf("next read version=%s, want fresh %s", got, changedVersion)
			}
			if boardRenders(src) != 2 || topicRenderCounts(src)["image"] != 2 {
				t.Fatal("watch validation did not rebuild both board and stale topic")
			}
			entry = dashboardBoardWatchMemo(t, src)
			if !entry.stampOK || entry.stamp != changedStamp || string(entry.topics["image"].unit.HTML) == "" ||
				dashboardBoardWatchRenderedVersion(t, string(entry.topics["image"].unit.HTML)) != changedVersion {
				t.Fatal("fresh memo retained stale topic output or dependency stamp")
			}
			hit := read()
			if boardRenders(src) != 2 || topicRenderCounts(src)["image"] != 2 || hit.units != fresh.units {
				t.Fatal("unchanged read after watch validation failed to hit")
			}
		})
	}
}

func TestDashboardBoardWatchTicketDirectoriesAndCreation(t *testing.T) {
	for _, projected := range []bool{true, false} {
		for _, waitingOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("projected=%t/waitingOnly=%t", projected, waitingOnly), func(t *testing.T) {
				f, src, read := dashboardBoardWatchFixture(t, projected)
				const stem = "261231-feat-board-watch"
				command := "<wb:topic name=\"ticket\" tickets=\"" + stem + "\"><wb:body>linked ticket</wb:body></wb:topic>"
				if waitingOnly {
					// No tickets= badge: only the active waiting declaration
					// causes BuildView to resolve ticket status.
					command = "<wb:topic name=\"ticket\"><wb:body>waiting ticket</wb:body><wb:state value=\"waiting\" on=\"ticket:" + stem + "\"/></wb:topic>"
				}
				f.update(t, command)
				first := read()
				for _, dir := range wsdoc.TicketStatusDirs {
					path := filepath.Join(f.root, filepath.FromSlash(wsdoc.TicketsDir), dir)
					if !slices.Contains(first.watch, path) {
						t.Fatalf("missing ticket directory watch: %s", path)
					}
				}
				entry := dashboardBoardWatchMemo(t, src)
				if !entry.stampOK {
					t.Fatal("cold ticket dependency set did not validate")
				}
				if next := read(); boardRenders(src) != 1 || next.units != first.units {
					t.Fatal("unchanged cold ticket read rebuilt the board")
				}
				beforeStamp := boardWatchStamp(first.watch)
				// This status directory and ticket did not exist during the
				// cold render. No board write or source invalidation follows.
				writeTicket(t, f.root, ".done", stem, "Completed dependency")
				dashboardBoardWatchChanged(t, first.watch, beforeStamp)
				fresh := read()
				if boardRenders(src) != 2 || topicRenderCounts(src)["ticket"] != 2 ||
					fresh.units.HTML("") == first.units.HTML("") {
					t.Fatal("new ticket was hidden by the board or topic memo")
				}
				if waitingOnly && !strings.Contains(string(fresh.units.HTML("")), "data-waiting-ready=\"true\"") {
					t.Fatal("completed waiting-only dependency did not become ready")
				}
				if hit := read(); boardRenders(src) != 2 || hit.units != fresh.units || !slices.Equal(hit.watch, first.watch) {
					t.Fatal("ticket refresh did not retain watches on the subsequent hit")
				}
			})
		}
	}
}

func TestDashboardBoardWatchRetainsOffscreenImages(t *testing.T) {
	for _, projected := range []bool{true, false} {
		t.Run(fmt.Sprintf("projected=%t", projected), func(t *testing.T) {
			f, src, read := dashboardBoardWatchFixture(t, projected)
			mustWrite(t, f.root, "shots/a.png", "old-offscreen-image")
			f.update(t, "<wb:topic name=\"offscreen\"><wb:body>![shot](shots/a.png) ![missing](shots/missing.png)</wb:body><wb:close result=\"done\"/></wb:topic>")
			var commands strings.Builder
			for i := 0; i < wswhiteboard.ClosedCap; i++ {
				fmt.Fprintf(&commands, "<wb:topic name=\"recent-%d\"><wb:log>line</wb:log><wb:close result=\"done\"/></wb:topic>", i)
			}
			f.update(t, commands.String())
			first := read()
			if !strings.Contains(string(first.units.HTML("")), "<template data-history-topic=\"offscreen\" data-lazy></template>") {
				t.Fatal("fixture did not defer the image topic")
			}
			for _, rel := range []string{"shots/a.png", "shots/missing.png"} {
				if !slices.Contains(first.watch, filepath.Join(f.root, filepath.FromSlash(rel))) {
					t.Fatalf("offscreen image not watched before hydration: %s", rel)
				}
			}
			if hit := read(); boardRenders(src) != 1 || hit.units != first.units || !slices.Equal(hit.watch, first.watch) {
				t.Fatal("cold offscreen hit lost watches or rebuilt the board")
			}
			beforeStamp := boardWatchStamp(first.watch)
			mustWrite(t, f.root, "shots/missing.png", "newly-created-offscreen-image")
			dashboardBoardWatchChanged(t, first.watch, beforeStamp)
			fresh := read()
			if boardRenders(src) != 2 || fresh.units.HTML("") == first.units.HTML("") || !slices.Equal(fresh.watch, first.watch) {
				t.Fatal("creating an offscreen image did not refresh the board marker and retain watches")
			}
			if hit := read(); boardRenders(src) != 2 || hit.units != fresh.units {
				t.Fatal("offscreen image refresh failed to settle")
			}
		})
	}
}

func TestDashboardBoardWatchSetMismatchFailsClosed(t *testing.T) {
	root := t.TempDir()
	a, z := filepath.Join(root, "a.png"), filepath.Join(root, "z.png")
	images := []string{z, a, z}
	candidates := boardWatchCandidates(root, images)
	if !slices.Equal(images, []string{z, a, z}) {
		t.Fatal("watch discovery mutated its caller's image paths")
	}
	actual := []string{a, z, a}
	if candidate, ok := matchingBoardWatch(candidates, actual); !ok || !slices.Equal(candidate.paths, []string{a, z}) {
		t.Fatal("duplicate, reordered actual watches did not match the image set")
	}
	if !slices.Equal(actual, []string{a, z, a}) {
		t.Fatal("watch matching mutated its caller's paths")
	}
	for _, watch := range [][]string{
		{a},
		{a, z, filepath.Join(root, "unexpected.png")},
		{a, z, filepath.Join(root, filepath.FromSlash(wsdoc.TicketsDir), "ready")},
	} {
		if candidate, ok := matchingBoardWatch(candidates, watch); ok || candidate.stamp != "" || len(candidate.paths) != 0 {
			t.Fatalf("incomplete or unexpected watch set accepted: %v", watch)
		}
	}
	withTickets := slices.Clone(actual)
	for _, dir := range wsdoc.TicketStatusDirs {
		withTickets = append(withTickets, filepath.Join(root, filepath.FromSlash(wsdoc.TicketsDir), dir))
	}
	slices.Reverse(withTickets)
	if _, ok := matchingBoardWatch(candidates, withTickets); !ok {
		t.Fatal("complete reordered ticket and image watch set rejected")
	}
}

func TestDashboardBoardWatchWarmTicketMoveAndNudge(t *testing.T) {
	for _, projected := range []bool{true, false} {
		for _, waitingOnly := range []bool{false, true} {
			for _, sweep := range []bool{false, true} {
				t.Run(fmt.Sprintf("projected=%t/waitingOnly=%t/sweep=%t", projected, waitingOnly, sweep), func(t *testing.T) {
					f, src, read := dashboardBoardWatchFixture(t, projected)
					const stem = "261231-feat-warm-ticket-move"
					writeTicket(t, f.root, "ready", stem, "Warm ticket")
					command := `<wb:topic name="ticket" tickets="` + stem + `"><wb:body>linked ticket</wb:body></wb:topic>`
					to, want := "idea", `data-ticket="`+stem+`" data-status="idea"`
					if waitingOnly {
						command = `<wb:topic name="ticket"><wb:body>waiting ticket</wb:body><wb:state value="waiting" on="ticket:` + stem + `"/></wb:topic>`
						to, want = ".done", `data-waiting-ready="true"`
					}
					f.update(t, command)
					reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
					refresh := func() {
						t.Helper()
						if sweep {
							if _, ok, err := src.ReadSessionSweep(reg, &wsdashboard.RefreshSweep{}); !ok || err != nil {
								t.Fatalf("session sweep: found=%t err=%v", ok, err)
							}
						} else {
							readFingerprint(t, src, reg)
						}
					}
					first := read()
					if hit := read(); boardRenders(src) != 1 || topicRenderCounts(src)["ticket"] != 1 || hit.units != first.units {
						t.Fatal("cold ticket board did not hit after one render")
					}
					before := dashboardBoardWatchMemo(t, src)
					refresh()
					if hit := read(); boardRenders(src) != 1 || topicRenderCounts(src)["ticket"] != 1 || hit.units != first.units {
						t.Fatal("unchanged authoritative refresh rebuilt the warm ticket board")
					}
					base := filepath.Join(f.root, filepath.FromSlash(wsdoc.TicketsDir))
					dest := filepath.Join(base, to, stem+".md")
					if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(filepath.Join(base, "ready", stem+".md"), dest); err != nil {
						t.Fatal(err)
					}
					// The completed move and authoritative refresh are the causal
					// boundaries: read immediately without advancing watch caches.
					refresh()
					fresh := read()
					entry := dashboardBoardWatchMemo(t, src)
					if boardRenders(src) != 2 || topicRenderCounts(src)["ticket"] != 2 ||
						!strings.Contains(string(fresh.units.HTML("")), want) ||
						!strings.Contains(string(entry.topics["ticket"].unit.HTML), want) {
						t.Fatal("authoritative ticket move was hidden by the board or topic memo")
					}
					if before.ticketStamp == "" || before.ticketStamp == entry.ticketStamp || before.shared == entry.shared {
						t.Fatal("refreshed ticket evidence did not change both memo keys")
					}
					refresh()
					if hit := read(); boardRenders(src) != 2 || topicRenderCounts(src)["ticket"] != 2 || hit.units != fresh.units {
						t.Fatal("unchanged nudge after the move rebuilt the board or topic")
					}
				})
			}
		}
	}
}

func TestDashboardBoardWatchTicketMoveAfterDependentReads(t *testing.T) {
	for _, projected := range []bool{true, false} {
		t.Run(fmt.Sprintf("projected=%t", projected), func(t *testing.T) {
			f, src, read := dashboardBoardWatchFixture(t, projected)
			const stem = "261231-feat-ticket-read-race"
			writeTicket(t, f.root, "ready", stem, "Ticket race")
			f.update(t, `<wb:topic name="ticket" tickets="`+stem+`"><wb:body>ticket race</wb:body></wb:topic>`)
			reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
			beforeStamp := src.boards.ticketDirectoryStamp(f.root, boardTicketDirectoryStamp)
			hookCalls := 0
			src.boards.afterDependentReads = func() {
				hookCalls++
				if hookCalls != 1 {
					t.Fatal("ticket mutation hook ran more than once")
				}
				base := filepath.Join(f.root, filepath.FromSlash(wsdoc.TicketsDir))
				if err := os.MkdirAll(filepath.Join(base, "idea"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(base, "ready", stem+".md"), filepath.Join(base, "idea", stem+".md")); err != nil {
					t.Fatal(err)
				}
				readFingerprint(t, src, reg)
			}
			stale := read()
			src.boards.afterDependentReads = nil
			entry := dashboardBoardWatchMemo(t, src)
			if hookCalls != 1 || !strings.Contains(string(stale.units.HTML("")), `data-status="ready"`) || entry.ticketStamp != beforeStamp {
				t.Fatal("in-flight ticket HTML was not retained with its pre-render evidence")
			}
			fresh := read()
			if boardRenders(src) != 2 || topicRenderCounts(src)["ticket"] != 2 ||
				!strings.Contains(string(fresh.units.HTML("")), `data-status="idea"`) {
				t.Fatal("nudge during rendering blessed stale board or topic HTML")
			}
			if hit := read(); boardRenders(src) != 2 || hit.units != fresh.units {
				t.Fatal("ticket race refresh did not settle to a hit")
			}
		})
	}
}

func TestDashboardBoardWatchTicketStampInvalidation(t *testing.T) {
	var memo boardMemo
	reads := 0
	fresh := func(string) string {
		reads++
		return "fresh"
	}
	// Re-enter at the metadata-read boundary. This models the exact ordering
	// of a held pre-nudge calculation finishing after a newer one publishes,
	// and also proves neither shared-map nor detached-slot locks block it.
	stale := memo.ticketDirectoryStamp("root", func(root string) string {
		reads++
		memo.invalidateTicketDirectoryStamp(root)
		if got := memo.ticketDirectoryStamp(root, fresh); got != "fresh" {
			t.Fatalf("post-nudge stamp=%q", got)
		}
		return "stale"
	})
	if stale != "stale" || memo.ticketDirectoryStamp("root", fresh) != "fresh" || reads != 2 {
		t.Fatalf("detached calculation republished stale evidence: reads=%d", reads)
	}
	// Expire only the slot's clock evidence, without waiting on elapsed time.
	memo.ticketStamps["root"].at = time.Time{}
	if got := memo.ticketDirectoryStamp("root", fresh); got != "fresh" || reads != 3 {
		t.Fatalf("expired stamp did not revalidate: stamp=%q reads=%d", got, reads)
	}
	for i := 0; i < boardMemoMax+1; i++ {
		memo.ticketDirectoryStamp(fmt.Sprint(i), fresh)
		if len(memo.ticketStamps) > boardMemoMax {
			t.Fatal("ticket stamp roots exceeded the board memo bound")
		}
	}
}
