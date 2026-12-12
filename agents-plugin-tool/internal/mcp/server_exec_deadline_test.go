package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestLocalExecDeadline(t *testing.T) {
	for _, name := range []string{"exec.shell", "exec.run"} {
		t.Run(name, func(t *testing.T) {
			fx := newHostedExecFixture(t, 5*time.Second)
			for _, sec := range []any{nil, 0, 604801, 9223372036} {
				args := map[string]any{}
				if name == "exec.shell" {
					args["cmd"] = "echo deadline"
				} else {
					args["exe"] = "echo"
					args["args"] = []string{"deadline"}
				}
				if sec != nil {
					args["timeout_sec"] = sec
				}
				out, failed := fx.call(name, args)
				if failed {
					t.Fatal(out)
				}
				views, _ := fx.hosted.List("lead")
				id := lineValue(t, execIDLine, out)
				found := false
				for _, v := range views {
					if v.ID == id {
						found = true
						want := time.Duration(0)
						if sec != nil {
							want = time.Duration(sec.(int)) * time.Second
						}
						if v.Timeout() != want {
							t.Fatalf("timeout %v want %v", v.Timeout(), want)
						}
					}
				}
				if !found {
					t.Fatal("launched job missing")
				}
			}
			before, _ := fx.hosted.List("lead")
			for _, sec := range []any{-1, 9223372037, json.Number("1e30")} {
				args := map[string]any{"timeout_sec": sec}
				if name == "exec.shell" {
					args["cmd"] = "echo deadline"
				} else {
					args["exe"] = "echo"
				}
				out, failed := fx.call(name, args)
				if !failed || !strings.Contains(out, name+": timeout_sec") {
					t.Fatalf("%v %s", failed, out)
				}
			}
			after, _ := fx.hosted.List("lead")
			if len(after) != len(before) {
				t.Fatal("invalid call launched")
			}
		})
	}
}
func TestHostedDeadlineMeta(t *testing.T) {
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{State: execjob.HostedTimedOut, StartedAt: 1000, DeadlineAt: 4000}}
	if got := hostedStatus(v); got != "timed out after 3s" {
		t.Fatal(got)
	}
	var b strings.Builder
	writeHostedMeta(&b, v, 0)
	if !strings.Contains(b.String(), "timeout_sec: 3\n") {
		t.Fatal(b.String())
	}
}

func TestLocalExecDeadlineReadOnly(t *testing.T) {
	for _, name := range []string{"exec.shell", "exec.run"} {
		t.Run(name, func(t *testing.T) {
			fx := newHostedExecFixture(t, 5*time.Second)
			fx.s.fileWrites = &FileWriteSession{Authority: wsfs.AuthorityReadOnly}
			args := map[string]any{"timeout_sec": 604801}
			if name == "exec.shell" {
				args["cmd"] = "echo deadline"
			} else {
				args["exe"] = "echo"
				args["args"] = []string{"deadline"}
			}
			out, bad := fx.call(name, args)
			if bad {
				t.Fatal(out)
			}
			views, _ := fx.hosted.List("lead")
			if len(views) != 1 || views[0].Timeout() != 604801*time.Second {
				t.Fatalf("%+v", views)
			}
		})
	}
}
