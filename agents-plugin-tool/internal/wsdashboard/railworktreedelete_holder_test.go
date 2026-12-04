package wsdashboard_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type deleteHolderSessions struct{}

func (deleteHolderSessions) ReadSession(wsdashboard.Registration) (wsdashboard.SessionData, bool, error) {
	return wsdashboard.SessionData{}, true, nil
}

// This external package avoids the wsagent -> wsdashboard import cycle while
// exercising the real holder census, runner occupancy gate and HTTP routes.
func TestWorktreeDeleteThroughRunnerHolderCensus(t *testing.T) {
	for _, mode := range []string{"dead", "malformed", "live unauthenticated"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			root, wt, state := filepath.Join(base, "repo"), filepath.Join(base, "checkout"), filepath.Join(base, "state")
			git := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", args...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
			}
			git("init", "-q", root)
			git("-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "--allow-empty", "-m", "fixture")
			git("-C", root, "worktree", "add", "-q", "-b", "kept", wt)
			holderDir := filepath.Join(state, "holders-go")
			if err := os.MkdirAll(holderDir, 0700); err != nil {
				t.Fatal(err)
			}
			record := core.Record{Schema: 1, ID: strings.Repeat("1", 32), PID: 1, Port: 1, Token: strings.Repeat("2", 64), Kind: "core", ProtocolVersion: 1, BinaryHash: strings.Repeat("3", 64), StartedAt: time.Now().UTC().Format(time.RFC3339Nano), StartTicks: 1}
			if mode == "live unauthenticated" {
				// Obtain the real current-process creation identity through publication,
				// then copy it with a wrong credential. The original service stays live.
				serviceDir := t.TempDir()
				ctx, cancel := context.WithCancel(context.Background())
				ended := make(chan struct{})
				var serviceErr error
				serviceHash := record.BinaryHash
				executable, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				go func() {
					defer close(ended)
					serviceErr = core.ServeCoreHolder(ctx, core.ServeOptions{CacheDir: serviceDir, Executable: core.ExecutableIdentity{Path: executable, Hash: serviceHash}, IdleGrace: time.Hour})
				}()
				t.Cleanup(func() {
					cancel()
					wstestutil.WaitSignal(t, "holder shutdown", ended)
					if serviceErr != nil {
						t.Errorf("holder shutdown: %v", serviceErr)
					}
				})
				published := filepath.Join(serviceDir, "holders-go", record.Generation()+".json")
				wstestutil.Wait(t, "live holder publication", func() (bool, string) {
					raw, err := os.ReadFile(published)
					if err == nil {
						err = json.Unmarshal(raw, &record)
					}
					return err == nil, fmt.Sprint(err)
				})
				record.Token = strings.Repeat("f", 64)
			} else {
				child := exec.Command("git", "--version")
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				record.PID = child.Process.Pid
				if err := child.Wait(); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "malformed" {
				raw = []byte("{")
			}
			recordPath := filepath.Join(holderDir, record.Generation()+".json")
			if err := os.WriteFile(recordPath, raw, 0600); err != nil {
				t.Fatal(err)
			}
			manager, err := core.NewManager(core.EnsureOptions{CacheDir: state})
			if err != nil {
				t.Fatal(err)
			}
			hub := holderhub.New(holderhub.Options{Core: manager, Legacy: wsholder.New(wsholder.Options{Dir: filepath.Join(state, "holders")})})
			t.Cleanup(hub.Close)
			runner := wsagent.NewRunner(wsagent.Options{Dir: state, Holders: hub})
			t.Cleanup(runner.Close)
			now := time.Now().UTC().Format(time.RFC3339)
			if err := wsdashboard.WriteRegistration(state, wsdashboard.Registration{SchemaVersion: 1, ReplyID: "inactiveholder", Project: wt, Harness: "pi", RegisteredAt: now, EndedAt: now}); err != nil {
				t.Fatal(err)
			}
			workspaceFile := filepath.Join(base, "workspaces.json")
			raw, err = json.Marshal(map[string]any{"version": 1, "workspaces": []map[string]string{{"path": root}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(workspaceFile, raw, 0600); err != nil {
				t.Fatal(err)
			}
			daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: state, Home: base, Agents: runner, Sessions: deleteHolderSessions{}, WorkspacesFile: workspaceFile, PollInterval: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(daemon.Close)
			wstestutil.Wait(t, "inactive session indexed", func() (bool, string) {
				s, ok := daemon.Index().Session("inactiveholder")
				return ok && !s.Registration.Live(time.Now()), fmt.Sprintf("present=%v session=%+v", ok, s)
			})
			origin := fmt.Sprintf("http://localhost:%d", daemon.Endpoint().Port)
			client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}
			defer client.CloseIdleConnections()
			authReq, err := http.NewRequest(http.MethodPost, origin+"/auth/cookie", nil)
			if err != nil {
				t.Fatal(err)
			}
			authReq.Header.Set("Authorization", "Bearer "+daemon.Endpoint().Token)
			authResp, err := client.Do(authReq)
			if err != nil {
				t.Fatal(err)
			}
			var cookie struct {
				Name  string
				Value string
			}
			err = json.NewDecoder(authResp.Body).Decode(&cookie)
			authResp.Body.Close()
			if err != nil || authResp.StatusCode != http.StatusOK || cookie.Value == "" {
				t.Fatalf("native cookie: status=%d err=%v", authResp.StatusCode, err)
			}

			type deleteAnswer struct {
				Refusal string `json:"refusal"`
			}
			post := func(route string) (int, deleteAnswer) {
				t.Helper()
				body, err := json.Marshal(map[string]string{"workspace": root, "path": wt})
				if err != nil {
					t.Fatal(err)
				}
				req, err := http.NewRequest(http.MethodPost, origin+route, bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
				req.Header.Set("Origin", origin)
				req.Header.Set("Content-Type", "application/json")
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				raw, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				var answer deleteAnswer
				if err := json.Unmarshal(raw, &answer); err != nil {
					t.Fatalf("%s: %d %s: %v", route, resp.StatusCode, raw, err)
				}
				return resp.StatusCode, answer
			}
			for _, route := range []string{"/rail/worktrees/delete/preview", "/rail/worktrees/delete"} {
				code, answer := post(route)
				wantCode, wantRefusal := http.StatusOK, ""
				if mode != "dead" {
					wantRefusal = "busy"
					if route == "/rail/worktrees/delete" {
						wantCode = http.StatusConflict
					}
				}
				if code != wantCode || answer.Refusal != wantRefusal {
					t.Fatalf("%s: status=%d refusal=%q, want %d %q", route, code, answer.Refusal, wantCode, wantRefusal)
				}
			}
			_, err = os.Stat(wt)
			if mode == "dead" {
				if !os.IsNotExist(err) {
					t.Fatalf("deleted worktree stat: %v", err)
				}
				git("-C", root, "rev-parse", "--verify", "refs/heads/kept")
			} else if err != nil {
				t.Fatalf("busy worktree removed: %v", err)
			}
			retained, err := os.ReadFile(recordPath)
			if mode == "dead" {
				if !os.IsNotExist(err) {
					t.Fatalf("dead discovery record was not reclaimed: %v", err)
				}
			} else if err != nil || !bytes.Equal(retained, rawRecord(t, record, mode)) {
				t.Fatalf("discovery record changed: %v", err)
			}
		})
	}
}

func rawRecord(t *testing.T, record core.Record, mode string) []byte {
	t.Helper()
	if mode == "malformed" {
		return []byte("{")
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
