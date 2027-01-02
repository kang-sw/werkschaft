package wsharnessupdate

import (
	"context"
	"errors"
	"io"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func installTestRunner(platform string, launch launchFunc) installerRunner {
	return installerRunner{
		goos: platform,
		environ: func() []string {
			return []string{`SystemRoot=C:\Windows`, "HOME=/fixture", "PATH=/fixture/bin:/usr/bin:/bin"}
		},
		launch: launch, timeout: InstallTimeout,
	}
}

func TestHarnessInstallCommands(t *testing.T) {
	cases := []struct{ name, url, unix, windows, shell string }{
		{"claude", "https://claude.ai/install", "curl -fsSL https://claude.ai/install.sh | bash", "irm https://claude.ai/install.ps1 | iex", "/bin/bash"},
		{"codex", "https://chatgpt.com/codex/install", "curl -fsSL https://chatgpt.com/codex/install.sh | sh", `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"`, "/bin/sh"},
		{"agy", "https://antigravity.google/cli/install", "curl -fsSL https://antigravity.google/cli/install.sh | bash", "irm https://antigravity.google/cli/install.ps1 | iex", "/bin/bash"},
	}
	for _, platform := range []string{"darwin", "linux", "windows"} {
		for _, tc := range cases {
			t.Run(platform+"/"+tc.name, func(t *testing.T) {
				want := InstallPreview{HostOS: platform, Shell: "bash", Command: tc.unix}
				if platform == "windows" {
					want.Shell, want.Command = "powershell", tc.windows
				}
				if got, ok := PreviewInstall(platform, tc.name); !ok || got != want {
					t.Fatalf("preview = %+v, %v; want %+v", got, ok, want)
				}
				r := installTestRunner(platform, nil)
				c, _, err := r.plan(tc.name)
				if err != nil {
					t.Fatal(err)
				}
				var path, dir string
				var args []string
				if platform == "windows" {
					dir = `C:\Windows\System32`
					path = dir + `\WindowsPowerShell\v1.0\powershell.exe`
					script := "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; " +
						"try { $installer=Invoke-RestMethod -Uri '" + tc.url + ".ps1' -ErrorAction Stop } catch { Write-Output $_; exit 80 }; " +
						"$LASTEXITCODE=0; try { . ([scriptblock]::Create($installer)); " +
						"if (-not $? -or $LASTEXITCODE -ne 0) { exit 1 }; exit 0 } catch { Write-Output $_; exit 1 }"
					args = []string{path, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script}
				} else {
					path, dir = "/bin/bash", "/"
					script := "curl -q -fsSL '" + tc.url + ".sh' | " + tc.shell +
						"; status=(\"${PIPESTATUS[@]}\"); if (( status[0] != 0 )); then exit 80; fi; " +
						"if (( status[1] != 0 )); then exit 1; fi; exit 0"
					args = []string{path, "-o", "pipefail", "-c", script}
				}
				if c.Path != path || c.Dir != dir || !slices.Equal(c.Args, args) {
					t.Errorf("plan = %+v; want path %q dir %q args %q", c, path, dir, args)
				}
				wantEnv := "CODEX_NON_INTERACTIVE=1"
				if slices.Contains(c.Env, wantEnv) != (tc.name == "codex") {
					t.Errorf("noninteractive environment for %s = %q", tc.name, c.Env)
				}
				called := false
				r.launch = func(_ context.Context, launched command, _ io.Writer) (int, error) {
					called = true
					if !reflect.DeepEqual(launched, c) {
						t.Error("run changed the allowlisted plan")
					}
					return 0, nil
				}
				if reason := r.run(context.Background(), tc.name, nil); reason != "" || !called {
					t.Errorf("run = %q, launched = %v", reason, called)
				}
			})
		}
	}
}

func TestHarnessInstallRefusal(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux", "freebsd", "plan9", "", "WINDOWS"} {
		for _, name := range []string{"claude", "codex", "agy", "", "pi", "Claude", "codex; echo injected", "../agy", "claude --help"} {
			validPlatform := platform == "windows" || platform == "darwin" || platform == "linux"
			validName := name == "claude" || name == "codex" || name == "agy"
			if validPlatform && validName {
				continue
			}
			t.Run(platform+"/"+name, func(t *testing.T) {
				if p, ok := PreviewInstall(platform, name); ok || p != (InstallPreview{}) {
					t.Errorf("refused preview = %+v, %v", p, ok)
				}
				r := installTestRunner(platform, func(context.Context, command, io.Writer) (int, error) {
					t.Fatal("launched refused installer")
					return 0, nil
				})
				if c, secrets, err := r.plan(name); !errors.Is(err, errNotAllowlisted) || !reflect.DeepEqual(c, command{}) || len(secrets) != 0 {
					t.Errorf("refused plan = %+v, %q, %v", c, secrets, err)
				}
				if got := r.run(context.Background(), name, nil); got != "install_failed" {
					t.Errorf("refused run = %q", got)
				}
			})
		}
	}
	for _, root := range []string{"", "relative", `\Windows`, `C:Windows`} {
		r := installTestRunner("windows", nil)
		r.environ = func() []string { return []string{"SystemRoot=" + root} }
		if _, _, err := r.plan("claude"); !errors.Is(err, errNotAllowlisted) {
			t.Errorf("unsafe SystemRoot %q accepted: %v", root, err)
		}
	}
	def := defaultInstallerRunner()
	if def.goos != runtime.GOOS || def.timeout != 5*time.Minute || def.environ == nil || def.launch == nil {
		t.Error("default runner does not preserve the host and five-minute bound")
	}
	if got := RunInstall(context.Background(), "unlisted", nil); got != "install_failed" {
		t.Errorf("public refusal = %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := RunInstall(ctx, "codex", nil); got != "cancelled" {
		t.Errorf("public pre-cancellation = %q", got)
	}
}

func TestHarnessInstallEnvironment(t *testing.T) {
	for _, platform := range []string{"linux", "darwin", "windows"} {
		t.Run(platform, func(t *testing.T) {
			if platform != "windows" && runtime.GOOS == "windows" {
				t.Skip("Unix PATH filtering uses host filepath.IsAbs semantics")
			}
			base := []string{
				`SystemRoot=C:\Windows`, `TEMP=C:\fixture\temp`, `TMP=C:\fixture\tmp`,
				"HOME=/fixture", "PATH=relative::/fixture/bin:./bin:/usr/bin:/bin", "PATH=/ignored",
				"HTTP_PROXY=http://fixture-proxy:fixture-pass@proxy.invalid:8080", "HTTPS_PROXY=https://proxy.invalid",
				"NO_PROXY=localhost", "NODE_EXTRA_CA_CERTS=/fixture/node-ca.pem",
				"http_proxy=http://lower.invalid", "ALL_PROXY=socks5://all.invalid", "all_proxy=socks5://lower.invalid",
				"https_proxy=https://lower.invalid", "no_proxy=localhost", "TMPDIR=/fixture/tmp",
				"SSL_CERT_FILE=/fixture/ca.pem", "SSL_CERT_DIR=/fixture/certs", "CURL_CA_BUNDLE=/fixture/curl-ca.pem",
				"LANG=C.UTF-8", "LC_ALL=C", "LC_CTYPE=C.UTF-8",
				"OPENAI_API_KEY=fixture-excluded-api", "DAEMON_TOKEN=fixture-excluded-token",
				"PASSWORD=fixture-excluded-password", "SECRET=fixture-excluded-secret",
				"NODE_OPTIONS=--require=/untrusted", "BASH_ENV=/untrusted", "ENV=/untrusted", "SHELLOPTS=xtrace",
				"WS_MCP_NAMESPACE=untrusted", "CLAUDE_CONFIG_DIR=/untrusted", "npm_config_registry=https://untrusted.invalid",
				"CODEX_NON_INTERACTIVE=0", "malformed",
			}
			r := installTestRunner(platform, nil)
			r.environ = func() []string { return slices.Clone(base) }
			c, secrets, err := r.plan("codex")
			if err != nil {
				t.Fatal(err)
			}
			want := []string{
				"HOME=/fixture", "HTTP_PROXY=http://fixture-proxy:fixture-pass@proxy.invalid:8080",
				"HTTPS_PROXY=https://proxy.invalid", "NO_PROXY=localhost", "NODE_EXTRA_CA_CERTS=/fixture/node-ca.pem",
				"CODEX_NON_INTERACTIVE=1",
			}
			if platform == "windows" {
				want = append(want, `SystemRoot=C:\Windows`, `TEMP=C:\fixture\temp`, `TMP=C:\fixture\tmp`,
					`PATH=C:\Windows\System32;C:\Windows;C:\Windows\System32\Wbem`)
			} else {
				want = append(want, `TEMP=C:\fixture\temp`, `TMP=C:\fixture\tmp`, "PATH=/fixture/bin:/usr/bin:/bin",
					"http_proxy=http://lower.invalid", "ALL_PROXY=socks5://all.invalid", "all_proxy=socks5://lower.invalid",
					"https_proxy=https://lower.invalid", "no_proxy=localhost", "TMPDIR=/fixture/tmp",
					"SSL_CERT_FILE=/fixture/ca.pem", "SSL_CERT_DIR=/fixture/certs", "CURL_CA_BUNDLE=/fixture/curl-ca.pem",
					"LANG=C.UTF-8", "LC_ALL=C", "LC_CTYPE=C.UTF-8")
			}
			slices.Sort(want)
			got := slices.Clone(c.Env)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("environment = %q; want %q", got, want)
			}
			for _, secret := range []string{"fixture-proxy", "fixture-pass", "fixture-excluded-api", "fixture-excluded-token", "fixture-excluded-password", "fixture-excluded-secret"} {
				if !slices.Contains(secrets, secret) {
					t.Errorf("redaction set omits %q", secret)
				}
			}
			// Exercise the wiring too: excluded parent secrets and proxy components
			// must be redacted even though only the latter reach the child.
			r.launch = func(_ context.Context, _ command, out io.Writer) (int, error) {
				_, err := io.WriteString(out, "fixture-proxy fixture-pass fixture-excluded-api fixture-excluded-token fixture-excluded-password fixture-excluded-secret\n")
				return 0, err
			}
			if reason := r.run(context.Background(), "codex", func(s string) {
				if strings.Contains(s, "fixture-") {
					t.Errorf("runner leaked parent environment value: %q", s)
				}
			}); reason != "" {
				t.Errorf("redaction run = %q", reason)
			}
		})
	}
	env, _ := unixInstallEnv(nil)
	if !slices.Equal(env, []string{"PATH=/usr/local/bin:/usr/bin:/bin"}) {
		t.Errorf("default Unix PATH = %q", env)
	}
}

func TestHarnessInstallOutcomes(t *testing.T) {
	cases := []struct {
		name, text, want string
		code             int
		err              error
	}{
		{"success", "installed\n", "", 0, nil},
		{"download-status", "opaque diagnostic", "network", 80, nil},
		{"generic", "vendor rejected platform", "install_failed", 1, nil},
		{"launch", "", "install_failed", -1, errors.New("fixture launch failed")},
		{"wait", "", "install_failed", 0, errors.New("fixture wait failed")},
		{"network", "curl: Could not resolve host", "network", 1, nil},
		{"tls", "SSL certificate problem", "network", 1, nil},
		{"prompt", "Continue? [y/N]", "prompt_required", 1, nil},
		{"tty", "stdin is not a TTY", "prompt_required", 1, nil},
		{"device", "cannot open /dev/tty", "prompt_required", 1, nil},
		{"prompt-priority", "Failed to download: confirmation required", "prompt_required", 80, nil},
		{"successful-diagnostic", "non-interactive installer\nfailed to download optional metadata", "", 0, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var chunks []string
			r := installTestRunner("linux", func(_ context.Context, _ command, out io.Writer) (int, error) {
				// Include byte-sized writes so markers must survive chunk boundaries.
				for _, b := range []byte(tc.text) {
					if _, err := out.Write([]byte{b}); err != nil {
						t.Fatal(err)
					}
				}
				return tc.code, tc.err
			})
			got := r.run(context.Background(), "claude", func(s string) { chunks = append(chunks, s) })
			if got != tc.want || strings.Join(chunks, "") != tc.text {
				t.Errorf("reason %q, output %q; want %q, %q", got, chunks, tc.want, tc.text)
			}
		})
	}
	t.Run("cancel-active", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := installTestRunner("linux", func(child context.Context, _ command, out io.Writer) (int, error) {
			_, _ = io.WriteString(out, "unfinished")
			cancel()
			wstestutil.WaitSignal(t, "child cancellation", child.Done())
			return 0, nil // Parent cancellation takes precedence even over exit zero.
		})
		var output string
		if got := r.run(ctx, "codex", func(s string) { output += s }); got != "cancelled" || output != "unfinished" {
			t.Errorf("cancellation = %q, output = %q", got, output)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		r := installTestRunner("linux", func(child context.Context, _ command, _ io.Writer) (int, error) {
			wstestutil.WaitSignal(t, "installer deadline", child.Done())
			if !errors.Is(child.Err(), context.DeadlineExceeded) {
				t.Errorf("child error = %v", child.Err())
			}
			return 0, nil
		})
		// An already-expired injected duration exercises the production deadline without a positive wait budget.
		r.timeout = -time.Nanosecond
		if got := r.run(context.Background(), "claude", nil); got != "timeout" {
			t.Errorf("timeout = %q", got)
		}
	})
}

func TestHarnessInstallOutputSanitizesEveryChunk(t *testing.T) {
	input := "progress\x1b[31m red\x1b[0m\n" +
		"\x1b]0;untrusted title\x07safe\x1b]8;;https://hidden.invalid\x1b\\link\x1b]8;;\x1b\\\n" +
		"proxy fixture-proxy fixture-pass fixture-secret\n" +
		"Authorization: Bearer fixture-bearer-token\n" +
		"api_key=fixture-assigned-key\n" +
		"-----BEGIN PRIVATE KEY-----\nfixture-private-body\n-----END PRIVATE KEY-----\n" +
		"utf8: 한글🙂\xff\xfe\ntrailing"
	for _, size := range []int{1, 2, 7, len(input)} {
		t.Run("chunk-"+strconv.Itoa(size), func(t *testing.T) {
			var chunks []string
			out := &installerOutput{secrets: []string{"fixture-proxy", "fixture-pass", "fixture-secret"}, emit: func(s string) {
				if !utf8.ValidString(s) || strings.ContainsRune(s, '\x1b') {
					t.Errorf("unsafe emitted chunk %q", s)
				}
				for _, secret := range []string{"fixture-proxy", "fixture-pass", "fixture-secret", "fixture-bearer-token", "fixture-assigned-key", "fixture-private-body", "PRIVATE KEY", "untrusted title", "hidden.invalid"} {
					if strings.Contains(s, secret) {
						t.Errorf("emitted secret/control payload %q", secret)
					}
				}
				chunks = append(chunks, s)
			}}
			for start := 0; start < len(input); start += size {
				p := []byte(input[start:min(start+size, len(input))])
				if n, err := out.Write(p); n != len(p) || err != nil {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			before := len(chunks)
			out.flush()
			if len(chunks) != before+1 || chunks[len(chunks)-1] != "trailing" {
				t.Errorf("flush did not emit final partial line: %q", chunks)
			}
			out.flush()
			if len(chunks) != before+1 {
				t.Error("flush emitted the same partial line twice")
			}
			text := strings.Join(chunks, "")
			for _, retained := range []string{"progress red\n", "safelink\n", "utf8: 한글🙂�", "trailing"} {
				if !strings.Contains(text, retained) {
					t.Errorf("sanitized output omits %q: %q", retained, text)
				}
			}
		})
	}
}

func TestHarnessInstallOutputIncrementalAndOversized(t *testing.T) {
	var chunks []string
	out := &installerOutput{emit: func(s string) { chunks = append(chunks, s) }}
	_, _ = io.WriteString(out, "first\npart")
	if !slices.Equal(chunks, []string{"first\n"}) {
		t.Fatalf("complete line not emitted incrementally: %q", chunks)
	}
	_, _ = io.WriteString(out, "ial\rnext\n")
	if !slices.Equal(chunks, []string{"first\n", "partial\n", "next\n"}) {
		t.Errorf("incremental lines = %q", chunks)
	}
	chunks = nil
	for i := 0; i < 100; i++ {
		_, _ = io.WriteString(out, strings.Repeat("fixture-oversized-secret", 1024))
		if len(out.pending) > installPendingLimit {
			t.Fatal("pending output is unbounded")
		}
	}
	if len(chunks) != 0 {
		t.Fatal("oversized partial line leaked before termination")
	}
	_, _ = io.WriteString(out, "\nsafe\n")
	if len(chunks) != 2 || strings.Contains(chunks[0], "fixture-oversized-secret") || chunks[1] != "safe\n" {
		t.Errorf("oversized line suppression/recovery = %q", chunks)
	}
	// The runner emits a stream; the dashboard, not this writer, owns the rolling tail.
	chunks = nil
	for i := 0; i < 20; i++ {
		_, _ = io.WriteString(out, strings.Repeat("🙂", 1024)+"\n")
	}
	if text := strings.Join(chunks, ""); len(text) <= 64<<10 || !utf8.ValidString(text) {
		t.Error("writer truncated the incremental stream or broke UTF-8")
	}
	// A missing consumer still permits classification and bounded output handling.
	nilOut := &installerOutput{}
	_, _ = io.WriteString(nilOut, "stdin is not a TTY\n")
	nilOut.flush()
	if !nilOut.prompt {
		t.Error("nil consumer disabled prompt detection")
	}
}
