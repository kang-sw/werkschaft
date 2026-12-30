package wsfspipe

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeOutputExactAndOverflow(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact", true: "overflow"}[overflow], func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			var code string
			i := pipeTestInvocation(t, dir, &pipeTestGuard{}, func(reason string) { code = reason })
			for _, writer := range []io.Writer{i.stdout, i.stderr} {
				if n, err := io.WriteString(writer, strings.Repeat("x", MaxOutput/2)); err != nil || n != MaxOutput/2 {
					t.Fatalf("write %d %v", n, err)
				}
			}
			if overflow {
				if n, err := io.WriteString(i.stdout, "!"); n != 0 || !errors.Is(err, errOutputLimit) {
					t.Fatalf("overflow write %d %v", n, err)
				}
			}
			result := i.finish(0)
			total := len(result.Stdout) + len(result.Stderr)
			if total > MaxOutput || result.Truncated != overflow {
				t.Fatalf("output cap: total=%d %+v", total, result)
			}
			if overflow {
				if result.ExitCode == 0 || !strings.HasSuffix(result.Stderr, outputMarker) || code != reasonOutputLimit {
					t.Fatalf("missing overflow: exit=%d truncated=%v code=%q", result.ExitCode, result.Truncated, code)
				}
			} else if result.ExitCode != 0 || code != "" || total != MaxOutput {
				t.Fatalf("exact output failed: exit=%d bytes=%d code=%q", result.ExitCode, total, code)
			}
		})
	}
}

func TestPipeOutputConcurrent(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, nil)
	var wg sync.WaitGroup
	for n := 0; n < 32; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			writer := i.stdout
			if n%2 == 0 {
				writer = i.stderr
			}
			_, _ = io.WriteString(writer, strings.Repeat("x", 4096))
		}(n)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "output writers joined", done)
	result := i.finish(0)
	if len(result.Stdout)+len(result.Stderr) > MaxOutput || !result.Truncated || result.ExitCode == 0 || strings.Count(result.Stderr, outputMarker) != 1 {
		t.Fatalf("concurrent output: stdout=%d stderr=%d exit=%d truncated=%v", len(result.Stdout), len(result.Stderr), result.ExitCode, result.Truncated)
	}
}

func TestPipeOutputUTF8FinalBudget(t *testing.T) {
	for _, data := range []string{
		strings.Repeat("x", MaxOutput-1) + "界",
		strings.Repeat(string([]byte{0xff, 'a'}), MaxOutput/2),
	} {
		dir := wstestutil.CanonicalTempDir(t)
		i := pipeTestInvocation(t, dir, &pipeTestGuard{}, nil)
		_, _ = io.WriteString(i.stdout, data)
		result := i.finish(0)
		if len(result.Stdout)+len(result.Stderr) > MaxOutput || !utf8.ValidString(result.Stdout) || !utf8.ValidString(result.Stderr) || !result.Truncated || result.ExitCode == 0 {
			t.Fatalf("final UTF8 budget: out=%d err=%d exit=%d truncated=%v", len(result.Stdout), len(result.Stderr), result.ExitCode, result.Truncated)
		}
	}
}
