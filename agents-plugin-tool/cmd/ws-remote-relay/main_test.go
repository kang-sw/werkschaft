package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOptionsFlagsOverrideEnvironment(t *testing.T) {
	env := map[string]string{"HOST_TOKEN": "fixture-secret", "LISTEN_ADDR": "127.0.0.1:9000", "DB_PATH": "fixture.sqlite", "MAX_ENVELOPE_BYTES": "1024"}
	getenv := func(k string) string { return env[k] }
	o, err := parseOptions([]string{"-listen", "127.0.0.1:0", "-max-envelope-bytes", "512"}, getenv, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if o.listen != "127.0.0.1:0" || o.token != "fixture-secret" || o.db != "fixture.sqlite" || o.max != 512 {
		t.Fatalf("options %#v", o)
	}
	o, err = parseOptions([]string{"-host-token", "override"}, getenv, &bytes.Buffer{})
	if err != nil || o.token != "override" {
		t.Fatalf("explicit token override: %v", err)
	}
}
func TestHelpAndFlagErrorsDoNotPrintEnvironmentSecret(t *testing.T) {
	getenv := func(k string) string {
		if k == "HOST_TOKEN" {
			return "fixture-secret-never-in-usage"
		}
		return ""
	}
	for _, args := range [][]string{{"-help"}, {"-unknown"}, {"-max-envelope-bytes", "bad"}} {
		var output bytes.Buffer
		_, err := parseOptions(args, getenv, &output)
		if err == nil {
			t.Fatal("expected help or parse error")
		}
		if strings.Contains(output.String(), "fixture-secret") || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatal("secret leaked through flag output")
		}
		if args[0] == "-help" && !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("help: %v", err)
		}
	}
}
func TestOptionsRejectInvalidInput(t *testing.T) {
	for _, args := range [][]string{{}, {"-host-token", "x", "-max-envelope-bytes", "0"}, {"-host-token", "x", "-max-envelope-bytes", "65537"}, {"-host-token", "x", "extra"}} {
		if _, err := parseOptions(args, func(string) string { return "" }, &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if _, err := parseOptions(nil, func(k string) string {
		if k == "MAX_ENVELOPE_BYTES" {
			return "invalid"
		}
		return "x"
	}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted invalid environment integer")
	}
}
func TestServeCancellationClosesListenerAndStore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	listener, listenErr := net.Listen("tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	t.Cleanup(func() { listener.Close() })
	databasePath := filepath.Join(t.TempDir(), "relay.sqlite")
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		err = serveListener(ctx, options{token: "fixture-secret", db: databasePath, max: 65536}, listener)
	}()
	requestCtx, requestCancel := context.WithDeadline(ctx, wstestutil.Deadline(t, 5*time.Second))
	defer requestCancel()
	request, _ := http.NewRequestWithContext(requestCtx, "GET", "http://"+listener.Addr().String()+"/v1/health", nil)
	response, requestErr := http.DefaultClient.Do(request)
	if requestErr != nil {
		t.Fatal(requestErr)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil || response.StatusCode != 200 || !strings.Contains(string(body), "ws-remote-relay/v1") {
		t.Fatalf("health: %s %v", body, readErr)
	}
	cancel()
	wstestutil.WaitSignal(t, "CLI cancellation joins HTTP server", done)
	if err != nil {
		t.Fatal(err)
	}
}
