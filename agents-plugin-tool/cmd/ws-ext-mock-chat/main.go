// ws-ext-mock-chat serves deterministic ws-ext/v1 chat fixtures over stdio.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
	"os"
	"os/signal"
)

func main() {
	var o mockadapter.Options
	flag.StringVar(&o.Scenario, "scenario", "lv1-basic", "deterministic scenario name")
	flag.Int64Var(&o.Seed, "seed", 42, "fixture seed")
	flag.IntVar(&o.MaxTextBytes, "max-text-bytes", 0, "maximum send text bytes (0 unlimited)")
	flag.IntVar(&o.MaxAttachments, "max-attachments", 0, "maximum attachments per send (0 unlimited)")
	flag.Int64Var(&o.MaxAttachmentBytes, "max-attachment-bytes", 0, "maximum bytes per attachment (0 unlimited)")
	flag.IntVar(&o.EphemeralIntervalMS, "ephemeral-interval-ms", 0, "repeat ephemeral burst interval (0 disabled)")
	flag.IntVar(&o.DelayMS, "delay-ms", 0, "delay before handling each host request")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := mockadapter.Run(ctx, os.Stdin, os.Stdout, o); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
