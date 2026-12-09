package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestLockCLIHelp(t *testing.T) {
	for _, args := range [][]string{
		{"--help"}, {"-h"}, {"-help"}, {"--h"},
		{"--lane", "x"}, {"--lane", "x", "--help", "--", "true"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stderr bytes.Buffer
			if code := lockMain(args, strings.NewReader(""), &bytes.Buffer{}, &stderr); code != 2 {
				t.Fatalf("exit=%d stderr=%s", code, &stderr)
			}
			for _, want := range []string{"usage: lock [options] -- PROGRAM [ARGS...]", "-priority", "-profile-file", "--priority user", "job_breakaway"} {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("missing %q: %s", want, &stderr)
				}
			}
			for _, hidden := range []string{"ssh-program", "scp-program", "cancel-address", "cancel-token"} {
				if strings.Contains(stderr.String(), hidden) {
					t.Errorf("internal flag %q: %s", hidden, &stderr)
				}
			}
		})
	}
}
