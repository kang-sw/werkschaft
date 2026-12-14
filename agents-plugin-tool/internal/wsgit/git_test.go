package wsgit

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDiffArgsAppendsPathFiltersAfterDoubleDash(t *testing.T) {
	args, mode, err := DiffArgs(DiffOptions{Range: "HEAD~1..HEAD", Mode: DiffModeNameOnly, Paths: []string{"a.txt", "dir/b.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"diff", "--name-only", "HEAD~1..HEAD", "--", "a.txt", "dir/b.txt"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("DiffArgs = %#v, want %#v", args, want)
	}
	if mode != DiffModeNameOnly {
		t.Fatalf("mode = %q", mode)
	}
}

func TestDiffArgsDefaultsToStatMode(t *testing.T) {
	args, mode, err := DiffArgs(DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"diff", "--stat"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("DiffArgs = %#v, want %#v", args, want)
	}
	if mode != DiffModeStat {
		t.Fatalf("mode = %q, want %q", mode, DiffModeStat)
	}
}

func TestLogArgsBoundsLimitAndKeepsRange(t *testing.T) {
	args, limit, err := LogArgs(LogOptions{Range: "main..HEAD", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if limit != 100 {
		t.Fatalf("limit = %d, want 100", limit)
	}
	if got, want := args[len(args)-1], "main..HEAD"; got != want {
		t.Fatalf("last arg = %q, want %q; args=%#v", got, want, args)
	}
}

func TestRevisionFieldsRejectGitOptions(t *testing.T) {
	if _, _, err := DiffArgs(DiffOptions{Range: "--output=/tmp/ws-mcp-diff"}); err == nil {
		t.Fatal("DiffArgs accepted option-like range")
	}
	if _, _, err := LogArgs(LogOptions{Range: "--output=/tmp/ws-mcp-log"}); err == nil {
		t.Fatal("LogArgs accepted option-like range")
	}
	if _, err := (Client{}).MergeBase(context.Background(), "/repo", "--is-ancestor", "HEAD"); err == nil {
		t.Fatal("MergeBase accepted option-like base")
	}
}

func TestDiffArgsRejectsUnsupportedMode(t *testing.T) {
	if _, _, err := DiffArgs(DiffOptions{Mode: "patch-with-stat"}); err == nil {
		t.Fatal("DiffArgs accepted unsupported mode")
	}
}

func TestClientDiffStatIncludesUntrackedFiles(t *testing.T) {
	runner := &sequenceRunner{outs: [][]byte{
		[]byte(" tracked.go | 2 +-\n 1 file changed, 1 insertion(+), 1 deletion(-)\n"),
		[]byte("notes/\x00"),
	}}
	result, err := (Client{Runner: runner}).Diff(context.Background(), "/repo", DiffOptions{Mode: DiffModeStat})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "tracked.go | 2 +-") || !strings.Contains(result.Output, "Untracked files:\n  notes/ (untracked directory)\n") {
		t.Fatalf("diff output missing tracked or untracked content:\n%s", result.Output)
	}
	wantCalls := [][]string{
		{"diff", "--stat"},
		{"ls-files", "--others", "--exclude-standard", "-z", "--directory", "--no-empty-directory"},
	}
	for i, want := range wantCalls {
		if !reflect.DeepEqual(runner.calls[i].args, want) {
			t.Fatalf("call %d args = %#v, want %#v", i, runner.calls[i].args, want)
		}
	}
}

func TestClientDiffNameOnlyIncludesPathFilteredUntrackedFiles(t *testing.T) {
	runner := &sequenceRunner{outs: [][]byte{
		[]byte("src/tracked.go\n"),
		[]byte("src/new.go\x00"),
	}}
	result, err := (Client{Runner: runner}).Diff(context.Background(), "/repo", DiffOptions{Mode: DiffModeNameOnly, Paths: []string{"src"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "src/tracked.go\nsrc/new.go\n" {
		t.Fatalf("diff output = %q", result.Output)
	}
	want := []string{"ls-files", "--others", "--exclude-standard", "-z", "--", "src"}
	if !reflect.DeepEqual(runner.calls[1].args, want) {
		t.Fatalf("ls-files args = %#v, want %#v", runner.calls[1].args, want)
	}
}

func TestClientDiffNameOnlyIncludesSpecificFileInsideUntrackedDirectory(t *testing.T) {
	runner := &sequenceRunner{outs: [][]byte{
		{},
		[]byte("ai-docs/.old/spec/260505/agent-system.md\x00"),
	}}
	path := "ai-docs/.old/spec/260505/agent-system.md"
	result, err := (Client{Runner: runner}).Diff(context.Background(), "/repo", DiffOptions{Mode: DiffModeNameOnly, Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != path+"\n" {
		t.Fatalf("diff output = %q", result.Output)
	}
	want := []string{"ls-files", "--others", "--exclude-standard", "-z", "--", path}
	if !reflect.DeepEqual(runner.calls[1].args, want) {
		t.Fatalf("ls-files args = %#v, want %#v", runner.calls[1].args, want)
	}
}

func TestClientDiffRangeDoesNotIncludeWorktreeUntrackedFiles(t *testing.T) {
	runner := &sequenceRunner{outs: [][]byte{[]byte("src/tracked.go\n")}}
	result, err := (Client{Runner: runner}).Diff(context.Background(), "/repo", DiffOptions{Range: "HEAD~1..HEAD", Mode: DiffModeNameOnly})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "src/tracked.go\n" {
		t.Fatalf("diff output = %q", result.Output)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("calls = %#v, want only git diff for revision range", runner.calls)
	}
}

func TestMergeBaseArgsUsesSeparateArgvEntries(t *testing.T) {
	want := []string{"merge-base", "main", "HEAD"}
	if got := MergeBaseArgs("main", "HEAD"); !reflect.DeepEqual(got, want) {
		t.Fatalf("MergeBaseArgs = %#v, want %#v", got, want)
	}
}

func TestParseStatusPorcelainV2(t *testing.T) {
	status := ParseStatus([]byte("# branch.oid abc123\n# branch.head main\n# branch.upstream origin/main\n# branch.ab +2 -1\n1 M. N... 100644 100644 100644 aaa bbb file.txt\n? new file.txt\n"))
	if status.Clean {
		t.Fatal("status unexpectedly clean")
	}
	if status.Branch.Head != "main" || status.Branch.OID != "abc123" || status.Branch.Upstream != "origin/main" || status.Branch.Ahead != 2 || status.Branch.Behind != 1 {
		t.Fatalf("branch parsed incorrectly: %#v", status.Branch)
	}
	want := []FileStatus{
		{Path: "file.txt", Status: "M.", IndexStatus: "M", WorktreeStatus: "."},
		{Path: "new file.txt", Status: "?"},
	}
	if !reflect.DeepEqual(status.ChangedFiles, want) {
		t.Fatalf("files = %#v, want %#v", status.ChangedFiles, want)
	}
}

func TestParseLogOmitsBodyUnlessRequested(t *testing.T) {
	raw := []byte("abc\x1fAda\x1f2026-05-03T00:00:00Z\x1fSubject\x1fBody text\x1e")
	withoutBody := ParseLog(raw, false)
	if len(withoutBody) != 1 || withoutBody[0].Body != "" {
		t.Fatalf("without body = %#v", withoutBody)
	}
	withBody := ParseLog(raw, true)
	if len(withBody) != 1 || withBody[0].Body != "Body text" {
		t.Fatalf("with body = %#v", withBody)
	}
}

type recordingRunner struct {
	root string
	args []string
	out  []byte
	err  error
}

func (r *recordingRunner) RunGit(_ context.Context, root string, args ...string) ([]byte, error) {
	r.root = root
	r.args = append([]string(nil), args...)
	return r.out, r.err
}

func TestClientStatusUsesPorcelainBranchArgs(t *testing.T) {
	runner := &recordingRunner{out: []byte("# branch.head main\n")}
	_, err := (Client{Runner: runner}).Status(context.Background(), "/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--no-optional-locks", "status", "--porcelain=v2", "--branch"}
	if runner.root != "/repo" || !reflect.DeepEqual(runner.args, want) {
		t.Fatalf("root,args = %q,%#v; want /repo,%#v", runner.root, runner.args, want)
	}
}

func TestClientPropagatesRunnerError(t *testing.T) {
	runnerErr := errors.New("not a git repository")
	runner := &recordingRunner{err: runnerErr}
	if _, err := (Client{Runner: runner}).Status(context.Background(), "/repo"); !errors.Is(err, runnerErr) {
		t.Fatalf("Status error = %v, want %v", err, runnerErr)
	}
}

func TestCurrentUserEmailTrimsOutput(t *testing.T) {
	runner := &recordingRunner{out: []byte("  Dev@Example.com \n")}
	got := CurrentUserEmail(context.Background(), runner, "/repo")
	if got != "Dev@Example.com" {
		t.Fatalf("CurrentUserEmail = %q, want trimmed original-case email", got)
	}
	want := []string{"config", "user.email"}
	if runner.root != "/repo" || !reflect.DeepEqual(runner.args, want) {
		t.Fatalf("root,args = %q,%#v; want /repo,%#v", runner.root, runner.args, want)
	}
}

func TestCurrentUserEmailFoldsErrorToEmpty(t *testing.T) {
	// user.email unset (or a bot with no identity) makes git exit non-zero;
	// the ownership gate must degrade to assign-any, so the error folds to "".
	runner := &recordingRunner{err: errors.New("exit status 1")}
	if got := CurrentUserEmail(context.Background(), runner, "/repo"); got != "" {
		t.Fatalf("CurrentUserEmail on git error = %q, want empty", got)
	}
}

func TestMergeBaseRequiresRevisions(t *testing.T) {
	if _, err := (Client{}).MergeBase(context.Background(), "/repo", "", "HEAD"); err == nil {
		t.Fatal("MergeBase accepted missing base")
	}
	if _, err := (Client{}).MergeBase(context.Background(), "/repo", "main", ""); err == nil {
		t.Fatal("MergeBase accepted missing head")
	}
}

type sequenceRunner struct {
	calls []gitCall
	outs  [][]byte
	errs  []error
}

type gitCall struct {
	root string
	args []string
}

func (r *sequenceRunner) RunGit(_ context.Context, root string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, gitCall{root: root, args: append([]string(nil), args...)})
	index := len(r.calls) - 1
	var out []byte
	if index < len(r.outs) {
		out = r.outs[index]
	}
	var err error
	if index < len(r.errs) {
		err = r.errs[index]
	}
	return out, err
}

func TestLogArgsPathFilters(t *testing.T) {
	for _, revision := range []string{"", "HEAD~1..HEAD"} {
		paths := []string{"a.txt", "-option.txt"}
		args, _, err := LogArgs(LogOptions{Range: revision, Paths: paths})
		if err != nil {
			t.Fatal(err)
		}
		want := append([]string{"--"}, paths...)
		if !reflect.DeepEqual(args[len(args)-3:], want) {
			t.Fatalf("args = %#v", args)
		}
		if revision != "" && args[len(args)-4] != revision {
			t.Fatalf("range misplaced: %#v", args)
		}
	}
	for _, revision := range []string{"-- foo", "--", "-n"} {
		_, _, err := LogArgs(LogOptions{Range: revision})
		if err == nil || !strings.Contains(err.Error(), "pass path filters via the paths parameter") {
			t.Fatalf("error = %v", err)
		}
	}
}

func TestClientLogFiltersByPath(t *testing.T) {
	root := t.TempDir()
	sparseTestInitGit(t, root)
	for _, name := range []string{"chosen.txt", "other.txt"} {
		mustWriteGitTestFixture(t, root, name, name)
		sparseTestRunGit(t, root, "add", "--", name)
		sparseTestRunGit(t, root, "commit", "-m", name)
	}
	result, err := (Client{}).Log(context.Background(), root, LogOptions{Paths: []string{"chosen.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Commits) != 1 || result.Commits[0].Subject != "chosen.txt" || !reflect.DeepEqual(result.Paths, []string{"chosen.txt"}) {
		t.Fatalf("result = %#v", result)
	}
}

func TestMain(m *testing.M) {
	if mode := os.Getenv("WS_TEST_WSGIT_HELPER"); mode != "" {
		os.Exit(runWSGitHelper(mode))
	}
	os.Exit(m.Run())
}

func runWSGitHelper(mode string) int {
	blockUntilKilled := func() int {
		pr, pw, err := os.Pipe()
		if err != nil {
			return 2
		}
		defer pr.Close()
		defer pw.Close()
		var buf [1]byte
		_, _ = pr.Read(buf[:])
		return 0
	}

	switch mode {
	case "payload-block":
		chunk := strings.Repeat("PAYLOAD_MARKER_", 256) + "\n"
		for i := 0; i < 70; i++ {
			if _, err := os.Stdout.WriteString(chunk); err != nil {
				return 1
			}
		}
		if ready := os.Getenv("WS_TEST_WSGIT_READY"); ready != "" {
			if err := os.WriteFile(ready, []byte("ready\n"), 0o644); err != nil {
				return 1
			}
		}
		return blockUntilKilled()
	case "exit1-diagnostic":
		fmt.Fprintln(os.Stdout, "boom diagnostic")
		return 1
	case "stream-normal":
		fmt.Fprint(os.Stdout, "chunk-1\n")
		fmt.Fprint(os.Stdout, "chunk-2\n")
		return 0
	case "stream-first-block":
		fmt.Fprint(os.Stdout, "FIRST_LINE\n")
		return blockUntilKilled()
	case "stream-payload-block":
		fmt.Fprint(os.Stdout, "STREAM_PAYLOAD\n")
		return blockUntilKilled()
	case "stream-oversized-stderr":
		fmt.Fprint(os.Stderr, "STDERR_PREFIX:"+strings.Repeat("e", 33<<10)+"\n")
		return 1
	default:
		return 2
	}
}

func newWSGitHelperRunner(t *testing.T, mode, readyPath string) ExecRunner {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	binDir := t.TempDir()
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	dst := filepath.Join(binDir, name)
	if err := os.Link(exe, dst); err != nil {
		srcFile, err := os.Open(exe)
		if err != nil {
			t.Fatalf("open test binary: %v", err)
		}
		defer srcFile.Close()
		dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			t.Fatalf("create helper binary: %v", err)
		}
		if _, err := io.Copy(dstFile, srcFile); err != nil {
			_ = dstFile.Close()
			t.Fatalf("copy helper binary: %v", err)
		}
		if err := dstFile.Close(); err != nil {
			t.Fatalf("close helper binary: %v", err)
		}
	}

	var baseEnv []string
	hasPATHEXT := false
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "PATH") {
			continue
		}
		if strings.EqualFold(k, "PATHEXT") {
			hasPATHEXT = true
		}
		baseEnv = append(baseEnv, entry)
	}
	baseEnv = append(baseEnv, "PATH="+binDir)
	if !hasPATHEXT {
		baseEnv = append(baseEnv, "PATHEXT=.EXE")
	}

	extraEnv := []string{"WS_TEST_WSGIT_HELPER=" + mode}
	if readyPath != "" {
		extraEnv = append(extraEnv, "WS_TEST_WSGIT_READY="+readyPath)
	}
	return ExecRunner{
		Environ: func() []string { return baseEnv },
		Env:     extraEnv,
	}
}

func TestExecRunnerRunGitMidRunCancel(t *testing.T) {
	readyPath := filepath.Join(t.TempDir(), "ready")
	runner := newWSGitHelperRunner(t, "payload-block", readyPath)
	repo := t.TempDir()

	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	ctx, cancel := context.WithCancel(waitCtx)
	defer cancel()

	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := runner.RunGit(ctx, repo, "log")
		errCh <- err
	}()

	wstestutil.Wait(t, "helper emitted payload and ready file", func() (bool, string) {
		data, err := os.ReadFile(readyPath)
		return err == nil && string(data) == "ready\n", fmt.Sprintf("err=%v len=%d", err, len(data))
	})

	cancel()
	wstestutil.WaitSignal(t, "RunGit return after cancel", done)

	err := <-errCh
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(err.Error()) >= 4096 {
		t.Fatalf("error too large (%d bytes): %s", len(err.Error()), err.Error()[:256])
	}
	if strings.Contains(err.Error(), "PAYLOAD_MARKER_") {
		t.Fatalf("canceled RunGit error leaked stdout payload: %v", err)
	}
}

func TestExecRunnerRunGitDeadline(t *testing.T) {
	runner := newWSGitHelperRunner(t, "payload-block", "")
	ctx, cancel := wstestutil.ShortTimeoutContext(t, 200*time.Millisecond)
	defer cancel()

	_, err := runner.RunGit(ctx, t.TempDir(), "log")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if len(err.Error()) >= 4096 {
		t.Fatalf("error too large (%d bytes)", len(err.Error()))
	}
	if strings.Contains(err.Error(), "PAYLOAD_MARKER_") {
		t.Fatalf("deadline RunGit error leaked stdout payload: %v", err)
	}
}

func TestExecRunnerRunGitFailurePreservesFormat(t *testing.T) {
	runner := newWSGitHelperRunner(t, "exit1-diagnostic", "")
	_, err := runner.RunGit(context.Background(), t.TempDir(), "status")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected cancellation error: %v", err)
	}
	if !strings.HasPrefix(err.Error(), "git status: ") || !strings.Contains(err.Error(), "exit status 1: boom diagnostic") {
		t.Fatalf("unexpected error format: %q", err.Error())
	}
}

func TestExecRunnerStreamGitNormal(t *testing.T) {
	runner := newWSGitHelperRunner(t, "stream-normal", "")
	var buf bytes.Buffer
	err := runner.StreamGit(context.Background(), t.TempDir(), func(rd io.Reader) error {
		_, copyErr := io.Copy(&buf, rd)
		return copyErr
	}, "log")
	if err != nil {
		t.Fatalf("StreamGit error = %v", err)
	}
	if got := buf.String(); got != "chunk-1\nchunk-2\n" {
		t.Fatalf("streamed = %q, want %q", got, "chunk-1\nchunk-2\n")
	}
}

func TestExecRunnerStreamGitEarlyStop(t *testing.T) {
	runner := newWSGitHelperRunner(t, "stream-first-block", "")
	repo := t.TempDir()

	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()

	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		errCh <- runner.StreamGit(waitCtx, repo, func(rd io.Reader) error {
			line, readErr := bufio.NewReader(rd).ReadString('\n')
			if readErr != nil {
				return readErr
			}
			if line != "FIRST_LINE\n" {
				return fmt.Errorf("unexpected line %q", line)
			}
			return ErrStopStream
		}, "log")
	}()

	wstestutil.WaitSignal(t, "StreamGit early stop", done)
	if err := <-errCh; err != nil {
		t.Fatalf("StreamGit early stop err = %v, want nil", err)
	}
}

func TestExecRunnerStreamGitCancelAndDeadline(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		runner := newWSGitHelperRunner(t, "stream-payload-block", "")
		waitCtx, waitCancel := wstestutil.WaitContext(t)
		defer waitCancel()
		ctx, cancel := context.WithCancel(waitCtx)
		defer cancel()

		err := runner.StreamGit(ctx, t.TempDir(), func(rd io.Reader) error {
			br := bufio.NewReader(rd)
			line, readErr := br.ReadString('\n')
			if readErr != nil {
				return readErr
			}
			if line != "STREAM_PAYLOAD\n" {
				return fmt.Errorf("unexpected line %q", line)
			}
			cancel()
			_, copyErr := io.Copy(io.Discard, br)
			return copyErr
		}, "log")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if strings.Contains(err.Error(), "STREAM_PAYLOAD") {
			t.Fatalf("canceled StreamGit error leaked payload: %v", err)
		}
	})

	t.Run("deadline", func(t *testing.T) {
		runner := newWSGitHelperRunner(t, "stream-payload-block", "")
		ctx, cancel := wstestutil.ShortTimeoutContext(t, 200*time.Millisecond)
		defer cancel()

		err := runner.StreamGit(ctx, t.TempDir(), func(rd io.Reader) error {
			br := bufio.NewReader(rd)
			line, readErr := br.ReadString('\n')
			if readErr != nil {
				return readErr
			}
			if line != "STREAM_PAYLOAD\n" {
				return fmt.Errorf("unexpected line %q", line)
			}
			_, copyErr := io.Copy(io.Discard, br)
			return copyErr
		}, "log")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if strings.Contains(err.Error(), "STREAM_PAYLOAD") {
			t.Fatalf("deadline StreamGit error leaked payload: %v", err)
		}
	})
}

func TestExecRunnerStreamGitOversizedStderrCapped(t *testing.T) {
	runner := newWSGitHelperRunner(t, "stream-oversized-stderr", "")
	err := runner.StreamGit(context.Background(), t.TempDir(), nil, "log")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if len(err.Error()) >= 12<<10 {
		t.Fatalf("error length = %d, want < %d", len(err.Error()), 12<<10)
	}
	if !strings.Contains(err.Error(), "STDERR_PREFIX:") || !strings.Contains(err.Error(), "exit status 1") {
		t.Fatalf("missing expected prefix or exit status in %q", err.Error()[:min(256, len(err.Error()))])
	}
}

func TestExecRunnerStreamGitCustomHook(t *testing.T) {
	type ctxKey struct{}
	callerCtx := context.WithValue(context.Background(), ctxKey{}, "marker")

	var called bool
	var gotCtx context.Context
	var gotHasCancel bool
	var gotCmd *exec.Cmd
	var gotArgs []string
	var gotConsumed string

	runner := ExecRunner{
		Stream: func(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, args []string, consume func(io.Reader) error) error {
			called = true
			gotCtx = ctx
			gotHasCancel = cancel != nil
			gotCmd = cmd
			gotArgs = append([]string(nil), args...)
			if consume == nil {
				return errors.New("nil consume")
			}
			return consume(strings.NewReader("hook-ok"))
		},
	}

	err := runner.StreamGit(callerCtx, t.TempDir(), func(rd io.Reader) error {
		b, readErr := io.ReadAll(rd)
		gotConsumed = string(b)
		return readErr
	}, "status", "--short")
	if err != nil {
		t.Fatalf("StreamGit error = %v", err)
	}
	if !called {
		t.Fatal("custom Stream hook was not called")
	}
	if gotCtx != callerCtx {
		t.Fatalf("hook ctx = %v, want callerCtx %v", gotCtx, callerCtx)
	}
	if !gotHasCancel {
		t.Fatal("hook received nil cancel func")
	}
	if gotCmd == nil {
		t.Fatal("hook received nil *exec.Cmd")
	}
	if !reflect.DeepEqual(gotArgs, []string{"status", "--short"}) {
		t.Fatalf("hook args = %#v, want [status --short]", gotArgs)
	}
	if gotConsumed != "hook-ok" {
		t.Fatalf("consumed = %q, want %q", gotConsumed, "hook-ok")
	}
}
