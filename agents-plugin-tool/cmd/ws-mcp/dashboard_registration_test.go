package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

type daemonRegistrationSource struct{}

func (daemonRegistrationSource) ReadSession(wsdashboard.Registration) (wsdashboard.SessionData, bool, error) {
	return wsdashboard.SessionData{}, true, nil
}

func TestDaemonRegistrationWiringAndHolderExit(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	row := wsdashboard.Registration{ReplyID: "daemonexit", Project: project, Hosted: true, HeartbeatAt: time.Now().UTC().Format(time.RFC3339)}
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: daemonRegistrationSource{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.Index().RefreshSession(row.ReplyID)
	_, _, readers := newDaemonReaders(nil)
	host := &proxyHost{logw: io.Discard}
	readers.bind(host, d)
	for _, lookup := range []func(string, string) (wsdashboard.Registration, bool){readers.registration, host.registration} {
		if _, ok := lookup(dir, row.ReplyID); !ok {
			t.Fatal("bound daemon registration missing")
		}
		if _, ok := lookup(t.TempDir(), row.ReplyID); ok {
			t.Fatal("lookup crossed cache roots")
		}
	}
	code := 9
	desc := wsholder.Descriptor{Session: json.RawMessage(`{"kind":"lead","reply_id":"daemonexit"}`)}
	exit := wsholder.Exit{ExitCode: &code, Reason: "child_exit", StoppedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := persistHolderExit(dir, nil, func() wsholder.Listing { return wsholder.Listing{} })(desc, exit); err != nil {
		t.Fatal(err)
	}
	if got, ok := d.Index().Registration(row.ReplyID); !ok || got.HostExitCode == nil || *got.HostExitCode != code || got.HostExitReason != exit.Reason {
		t.Fatalf("holder exit missed RAM: %+v %v", got, ok)
	}
	if got, ok := d.Index().Session(row.ReplyID); !ok || got.HostStoppedAt != exit.StoppedAt {
		t.Fatalf("holder exit missed session: %+v %v", got, ok)
	}
	// Exercise the actual daemon server constructors, then inspect their
	// private function binding without exposing it as another public API.
	conn, err := host.Accept(wsdashboard.ProxyHello{Mode: wsdashboard.ProxyModeMCP, Cwd: project, Env: map[string]string{"WS_CACHE_HOME": os.Getenv("WS_CACHE_HOME"), "WS_CONFIG_HOME": os.Getenv("WS_CONFIG_HOME")}})
	if err != nil {
		t.Fatal(err)
	}
	proxy := conn.(*proxyMCPSession).server
	t.Cleanup(proxy.Close)
	cli := (&hostedCLI{host: host, env: []string{}, stderr: io.Discard}).server(project)
	t.Cleanup(cli.Close)
	for name, server := range map[string]*mcp.Server{"proxy": proxy, "cli": cli} {
		if reflect.ValueOf(server).Elem().FieldByName("registrationLookup").IsNil() {
			t.Fatalf("%s missing registration lookup", name)
		}
	}
}

func TestDaemonNudgeRegistrationReaderWiring(t *testing.T) {
	dir, otherDir, project, otherProject := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	now := time.Now().UTC().Format(time.RFC3339)
	row := wsdashboard.Registration{ReplyID: "nudgereg", Project: project, Hosted: true, HeartbeatAt: now}
	if err := wsdashboard.WriteRegistration(dir, row); err != nil {
		t.Fatal(err)
	}
	otherRow := wsdashboard.Registration{ReplyID: row.ReplyID, Project: otherProject, Hosted: false, HeartbeatAt: now}
	if err := wsdashboard.WriteRegistration(otherDir, otherRow); err != nil {
		t.Fatal(err)
	}

	var nilReaders *daemonReaders
	if got, err := nilReaders.readRegistration(dir, row.ReplyID); err != nil || got.Project != project {
		t.Fatalf("nil reader matched dir = %+v, %v; want project %q", got, err, project)
	}
	if _, err := nilReaders.readRegistration(dir, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nil reader missing = %v, want os.ErrNotExist", err)
	}

	records, _, readers := newDaemonReaders(nil)
	nudges := mcp.NewWhiteboardNudges(dir, nil, io.Discard)
	t.Cleanup(nudges.Close)
	readers.bindNudges(nudges, records, dir)
	nudgesVal := reflect.ValueOf(nudges).Elem()
	if nudgesVal.FieldByName("registrationReader").IsNil() {
		t.Fatal("nudges missing registration reader")
	}
	if !nudgesVal.FieldByName("registrationLookup").IsNil() {
		t.Fatal("nudges unexpectedly retained legacy registration lookup")
	}

	// Before bind, r.live.Load() is nil and readRegistration falls back to disk.
	if got, err := readers.readRegistration(dir, row.ReplyID); err != nil || got.Project != project {
		t.Fatalf("unbound reader = %+v, %v; want project %q", got, err, project)
	}
	if _, err := readers.readRegistration(dir, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unbound reader missing = %v, want os.ErrNotExist", err)
	}

	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: daemonRegistrationSource{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	dirOnly := wsdashboard.Registration{ReplyID: "dironly", Project: project, Hosted: true, HeartbeatAt: now}
	if err := wsdashboard.WriteRegistration(dir, dirOnly); err != nil {
		t.Fatal(err)
	}
	d.Index().RefreshSession(row.ReplyID)
	d.Index().RefreshSession(dirOnly.ReplyID)

	readers.bind(&proxyHost{logw: io.Discard}, d)

	if got, err := readers.readRegistration(dir, row.ReplyID); err != nil || got.Project != project {
		t.Fatalf("bound reader matched dir = %+v, %v; want project %q", got, err, project)
	}
	if got, err := readers.readRegistration(filepath.Join(dir, "."), row.ReplyID); err != nil || got.Project != project {
		t.Fatalf("bound reader cleaned dir = %+v, %v; want project %q", got, err, project)
	}
	if _, err := readers.readRegistration(dir, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bound reader missing = %v, want os.ErrNotExist", err)
	}
	if got, err := readers.readRegistration(otherDir, row.ReplyID); err != nil || got.Project != otherProject {
		t.Fatalf("bound reader mismatched dir = %+v, %v; want project %q", got, err, otherProject)
	}
	if _, err := readers.readRegistration(otherDir, dirOnly.ReplyID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bound reader leaked dir-only session across roots: %v", err)
	}
}
