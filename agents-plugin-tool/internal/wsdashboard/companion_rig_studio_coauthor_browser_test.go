//go:build browser

package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Agent writes use a subprocess pipe, never an endpoint shipped by the daemon.
func TestCompanionRigStudioCoauthorBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	backend := companionSettingsBackend(t, CompanionConfig{Director: "rules", Pack: "default"})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		id, env, version string
		v1               bool
	}{
		{"coauthor0", "WS_VRM0_SAMPLE", "0.x", false},
		{"coauthor1", "WS_VRM1_SAMPLE", "1.0", true},
		{"official", "WS_VRM1_SAMPLE", "1.0", true},
	} {
		raw := buildRenderableSyntheticVRM(sample.v1)
		if file := os.Getenv(sample.env); file != "" {
			raw, err = os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
		}
		if version, err := inspectCompanionVRM(raw); err != nil || version != sample.version {
			t.Fatalf("%s VRM: %s %v", sample.id, version, err)
		}
		dir := filepath.Join(paths.packs, sample.id)
		companionTestWriteFile(t, dir, "model.vrm", raw)
		companionTestWriteFile(t, dir, "pack.json", []byte(`{"schema":"ws-companion-vrm/v1","id":"`+sample.id+`","name":"`+sample.id+`","model":"model.vrm"}`))
		if sample.id == "official" {
			companionTestWriteFile(t, dir, companionSidecarName, []byte(`{"source":"https://example.test/packs.zip","kind":"zip","version":"1","installedAt":"2026-12-01T00:00:00Z"}`))
		}
	}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
	})
	for _, replyID := range []string{"livesession", "studiovrm0"} {
		if replyID != "livesession" {
			register(t, f.dir, replyID, f.project, time.Now())
			f.src.setPage(replyID, PageContent{Seq: 1})
		}
		if err := os.MkdirAll(filepath.Join(f.dir, "sessions", replyID), 0700); err != nil {
			t.Fatal(err)
		}
		writeSnapshot(t, f.dir, replyID, &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	}
	f.d.Index().Refresh()
	waitFor(t, "Studio VRM0 session registration", func() bool { _, ok := f.d.Index().Session("studiovrm0"); return ok })
	f.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		replyID := "livesession"
		if id == "coauthor0" {
			replyID = "studiovrm0"
		}
		return CompanionStudioSession{ReplyID: replyID, SessionKey: "browser-coauthor-" + id}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-coauthor.browser.cjs", f.base, os.Getenv("WS_RIG_STUDIO_QA_SHOTS"))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr, transcript bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		transcript.WriteString(line + "\n")
		if !strings.HasPrefix(line, "QA ") {
			continue
		}
		var request struct {
			ID                 int
			Op, Pack, Key, Raw string
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "QA ")), &request); err != nil {
			t.Fatal(err)
		}
		var actionErr error
		if request.Op == "agent" {
			if !companionPackID.MatchString(request.Pack) || strings.ContainsAny(request.Key, "/\\.") {
				t.Fatal("unsafe fixture path")
			}
			dir := filepath.Join(paths.packs, request.Pack, "clips-v2")
			if actionErr = os.MkdirAll(dir, 0700); actionErr == nil {
				actionErr = os.WriteFile(filepath.Join(dir, request.Key+".clip2.json"), []byte(request.Raw), 0600)
			}
			if actionErr == nil {
				actionErr = f.d.NotifyCompanionStudioFiles("livesession")
			}
		}
		ack := map[string]any{"id": request.ID, "context": f.d.CompanionStudioContext("livesession")}
		if actionErr != nil {
			ack["error"] = actionErr.Error()
		}
		if err := json.NewEncoder(input).Encode(ack); err != nil {
			t.Fatal(err)
		}
	}
	_ = input.Close()
	err = cmd.Wait()
	t.Log(transcript.String() + stderr.String())
	if scanErr := scanner.Err(); scanErr != nil {
		t.Fatal(scanErr)
	}
	if err != nil {
		t.Fatalf("coauthor browser: %v", err)
	}
}
