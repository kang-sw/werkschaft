//go:build browser

package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The same daemon/assets serve both modes. Only the published source rendering
// path and the client's existing localStorage opt-out differ. No timing ratio is
// a correctness gate; optional elapsed/heap evidence uses WS_BOARD_JSON_METRICS.
func TestBoardJSONMetricsBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("requires Chromium and full-page fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Sessions = &boardJSONPageFake{pageFake: o.Sessions.(*pageFake)}
	})
	var mu sync.Mutex
	var st *wswhiteboard.State
	mode, tick, answer, metadata := "", 0, 0, 0
	type topicMemo struct {
		rev  string
		unit wswhiteboard.TopicUnit
	}
	type projectionMemo struct {
		rev  string
		unit wswhiteboard.TopicProjectionUnit
	}
	topics := map[string]topicMemo{}
	projections := map[string]projectionMemo{}
	nodes := map[string]wswhiteboard.NodeRender{}
	apply := func(xml string) error {
		tick++
		_, problems := wswhiteboard.Apply(st, xml, wswhiteboard.Env{
			Now: time.Date(2026, 12, 1, 0, 0, tick, 0, time.UTC),
		})
		if len(problems) != 0 {
			return fmt.Errorf("apply: %v", problems)
		}
		return nil
	}
	seed := func() error {
		st, tick, answer, metadata = &wswhiteboard.State{}, 0, 0, 0
		clear(topics)
		clear(projections)
		clear(nodes)
		for i := 0; i < 10; i++ {
			name := fmt.Sprintf("metrics-%02d", i)
			for j := 0; j < 180; j++ {
				if err := apply(fmt.Sprintf("<wb:topic name=%q><wb:log>History %d/%d. %s</wb:log></wb:topic>",
					name, i, j, "Long retained context with **formatting**, links and enough batches for real lazy history.")); err != nil {
					return err
				}
			}
			for v := 0; v < 3; v++ {
				if err := apply(fmt.Sprintf("<wb:topic name=%q><wb:panel name=\"report\" recap=\"Versioned report\">Version %d of report %d.\n\nRetained panel history.</wb:panel></wb:topic>", name, v, i)); err != nil {
					return err
				}
			}
			// An actual consecutive system run remains foldable in every topic.
			for j := 0; j < 6; j++ {
				st.EntrySeq++
				st.Topics[i].Entries = append(st.Topics[i].Entries, wswhiteboard.Entry{
					ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: wswhiteboard.EntrySystem,
					Seq: st.Seq, At: "2026-12-01T00:00:00Z", Text: fmt.Sprintf("System receipt %d/%d", i, j),
				})
			}
		}
		// Item 13 owns the live note. Answers mutate other items in that SAME
		// topic, so input protection cannot pass by avoiding the changed topic.
		for i := 0; i < 13; i++ {
			if err := apply(fmt.Sprintf("<wb:topic name=\"metrics-00\"><wb:add class=\"policy\"><wb:title>Choice %d</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>", i)); err != nil {
				return err
			}
		}
		return nil
	}
	publish := func(op, requestedMode string) (map[string]any, error) {
		mu.Lock()
		defer mu.Unlock()
		if op == "reset" {
			mode = requestedMode
			if err := seed(); err != nil {
				return nil, err
			}
		} else {
			switch op {
			case "log":
				if err := apply(fmt.Sprintf("<wb:topic name=\"metrics-00\"><wb:log>Measured append %d</wb:log></wb:topic>", tick)); err != nil {
					return nil, err
				}
			case "metadata":
				st.Seq++
				tick++
				metadata++
				st.Topics[0].Recap = fmt.Sprintf("Measured recap %06d", tick)
			case "item":
				answer++
				if err := apply(fmt.Sprintf("<wb:answer id=%q value=\"a\">Measured answer</wb:answer>", fmt.Sprint(answer))); err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("unknown mutation %q", op)
			}
		}
		counts := map[string]int{}
		var topicStarted time.Time
		var topicDuration time.Duration
		measure := os.Getenv("WS_BOARD_JSON_METRICS") == "1"
		view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{
			ReplyID: "boardsession", Location: time.UTC, LazyHistory: true,
			Observe: func(stage string) {
				counts[stage]++
				if measure && stage == "render/topic-html" {
					topicStarted = time.Now()
				}
			},
		})
		view.Lang = "en"
		for i := range view.Topics {
			// Stable authored ws:view documents stay mounted during all changes.
			view.Topics[i].Doc = fmt.Sprintf("<ws:view><v:card title=\"Mounted %d\">Stable interactive document.</v:card></ws:view>", i)
			view.Topics[i].BodyUpdatedAt = "2026-12-01T00:00:00Z"
			if view.Topics[i].Name == "metrics-00" && st.Topics[0].Recap != "" {
				view.Topics[i].Label = fmt.Sprintf("Measured label %06d", metadata)
				view.Topics[i].State = &wswhiteboard.TopicState{
					Value: wswhiteboard.StateResearching, Owner: "worker", ETAMinutes: int64(metadata),
				}
			}
		}
		var page PageContent
		page.HasBoard, page.Seq = true, st.Seq
		const marker = `<template data-history-images="fixture-images" data-board-incarnation="fixture-incarnation"></template>`
		if mode == "legacy" {
			regions, units, err := wswhiteboard.RenderUnits(view, func(name, rev string, render func() (wswhiteboard.TopicUnit, error)) (wswhiteboard.TopicUnit, error) {
				if cached, ok := topics[name]; ok && cached.rev == rev {
					return cached.unit, nil
				}
				unit, err := render()
				// The entry observer starts AFTER prepareTopic. The closure's
				// return ends template/hash work (plus negligible unit trimming).
				if measure && !topicStarted.IsZero() {
					topicDuration += time.Since(topicStarted)
					topicStarted = time.Time{}
				}
				if err == nil {
					topics[name] = topicMemo{rev, unit}
				}
				return unit, err
			})
			if err != nil {
				return nil, err
			}
			units.Shell += template.HTML(marker)
			regions.Board = units.Serialize()
			page.Board, page.BoardUnits = regions, NewBoardUnits(units)
		} else {
			regions, projection, err := wswhiteboard.ProjectBoard(view, wswhiteboard.BoardJSONReuse{
				Topic: func(name, rev string, build func() (wswhiteboard.TopicProjectionUnit, error)) (wswhiteboard.TopicProjectionUnit, error) {
					if cached, ok := projections[name]; ok && cached.rev == rev {
						return cached.unit, nil
					}
					unit, err := build()
					if err == nil {
						projections[name] = projectionMemo{rev, unit}
					}
					return unit, err
				},
				Node: func(key string, render func() (wswhiteboard.NodeRender, error)) (wswhiteboard.NodeRender, error) {
					if cached, ok := nodes[key]; ok {
						return cached, nil
					}
					unit, err := render()
					if err == nil {
						if len(nodes) >= 8192 {
							clear(nodes) // bounded test source; not a production cache
						}
						nodes[key] = unit
					}
					return unit, err
				},
			})
			if err != nil {
				return nil, err
			}
			// Match DashboardSessionSource.renderBoardJSONFor: its marker is a
			// shell-owned root and participates in shell/revision identity.
			shell := projection.Fragments[projection.Shell.Ref]
			delete(projection.Fragments, shell.Hash)
			shell.HTML += marker
			raw, err := json.Marshal(struct {
				Kind, HTML string
				Frame      *wswhiteboard.FramedDocSpec
			}{shell.Kind, shell.HTML, shell.Frame})
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(raw)
			shell.Hash = hex.EncodeToString(sum[:])
			projection.Fragments[shell.Hash] = shell
			projection.Shell.Ref = shell.Hash
			sum = sha256.Sum256([]byte(projection.Rev + "\x00" + shell.Hash))
			projection.Rev = wswhiteboard.BoardJSONRevPrefix + hex.EncodeToString(sum[:])
			regions.Board = template.HTML(projection.AssembleBoardHTML())
			page.Board, page.BoardProjection = regions, projection
			if op != "reset" && counts["render/topic-html"] != 0 {
				return nil, fmt.Errorf("JSON rendered topic HTML: %v", counts)
			}
		}
		f.src.setPage("boardsession", page)
		f.d.index.Nudge("boardsession", f.project)
		f.d.index.Settle()
		return map[string]any{"counts": counts, "topic_ns": topicDuration.Nanoseconds(), "seq": st.Seq}, nil
	}
	if _, err := publish("reset", "json"); err != nil {
		t.Fatal(err)
	}
	controls := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result, err := publish(r.URL.Query().Get("op"), r.URL.Query().Get("mode"))
		if err != nil {
			t.Errorf("mutation: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer controls.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/board-json-metrics.browser.cjs", f.base, controls.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("measured board JSON acceptance: %v", err)
	}
}
