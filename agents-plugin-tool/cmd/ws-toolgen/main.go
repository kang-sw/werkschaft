// Command ws-toolgen compiles TypeScript tool declarations into Go definitions.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"

	"github.com/kang-sw/devenv/internal/mcp/toolgen"
)

func main() {
	in := flag.String("in", "", "directory containing .d.ts declarations")
	out := flag.String("out", "", "generated Go file")
	check := flag.Bool("check", false, "verify output freshness without writing")
	flag.Parse()
	if *in == "" || *out == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*in, *out, *check); err != nil {
		fmt.Fprintln(os.Stderr, "ws-toolgen:", err)
		os.Exit(1)
	}
}

func run(in, out string, check bool) error {
	source, err := toolgen.GenerateDir(in)
	if err != nil {
		return err
	}
	if check {
		existing, err := os.ReadFile(out)
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, source) {
			return fmt.Errorf("%s is stale; regenerate with ws-toolgen -in %s -out %s", out, in, out)
		}
		return nil
	}
	return os.WriteFile(out, source, 0644)
}
