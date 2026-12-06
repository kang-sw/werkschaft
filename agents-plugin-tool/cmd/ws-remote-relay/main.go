package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

type options struct {
	listen, token, bootstrapToken, db string
	max                               int
}

func parseOptions(args []string, getenv func(string) string, output io.Writer) (options, error) {
	env := func(key, fallback string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return fallback
	}
	max, err := strconv.Atoi(env("MAX_ENVELOPE_BYTES", "65536"))
	if err != nil {
		return options{}, errors.New("MAX_ENVELOPE_BYTES must be an integer")
	}
	o := options{}
	fs := flag.NewFlagSet("ws-remote-relay", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&o.listen, "listen", env("LISTEN_ADDR", ":8080"), "HTTP listen address")
	fs.StringVar(&o.token, "host-token", "", "host bearer secret (prefer HOST_TOKEN)")
	fs.StringVar(&o.bootstrapToken, "account-bootstrap-token", "", "account bootstrap secret (prefer ACCOUNT_BOOTSTRAP_TOKEN)")
	fs.StringVar(&o.db, "db", env("DB_PATH", "relay.sqlite"), "SQLite database path")
	fs.IntVar(&o.max, "max-envelope-bytes", max, "maximum decoded ciphertext bytes (1..65536)")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.token == "" {
		o.token = getenv("HOST_TOKEN")
	}
	if o.bootstrapToken == "" {
		o.bootstrapToken = getenv("ACCOUNT_BOOTSTRAP_TOKEN")
	}
	if fs.NArg() != 0 {
		return o, errors.New("unexpected positional arguments")
	}
	if o.token == "" && o.bootstrapToken == "" {
		return o, errors.New("HOST_TOKEN or ACCOUNT_BOOTSTRAP_TOKEN is required")
	}
	if o.max < 1 || o.max > wsremoterelay.DefaultMaxEnvelopeBytes {
		return o, errors.New("maximum envelope bytes must be between 1 and 65536")
	}
	return o, nil
}

func serve(ctx context.Context, o options) error {
	listener, err := net.Listen("tcp", o.listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	return serveListener(ctx, o, listener)
}
func serveListener(ctx context.Context, o options, listener net.Listener) error {
	store, err := wsremoterelay.OpenSQLite(o.db)
	if err != nil {
		return fmt.Errorf("open relay database: %w", err)
	}
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{HostToken: o.token, AccountBootstrapToken: o.bootstrapToken, Store: store, MaxEnvelopeBytes: o.max})
	if err != nil {
		_ = store.Close()
		return err
	}
	defer relay.Close()
	server := &http.Server{Handler: relay, ReadHeaderTimeout: 10 * time.Second}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	select {
	case err := <-finished:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		_ = server.Close()
		if err := <-finished; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
func main() {
	o, err := parseOptions(os.Args[1:], os.Getenv, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err == nil {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err = serve(ctx, o)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ws-remote-relay:", err)
		os.Exit(1)
	}
}
