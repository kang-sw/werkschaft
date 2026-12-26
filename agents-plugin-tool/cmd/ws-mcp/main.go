package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wssplash"
)

var version = "0.57.0-dev"
var sourceCommit = "dev"

func main() {
	// Test-built normal binaries install the synthetic empty cutover
	// backend here (linker-injected only; production default is empty)
	// so neither a starter nor its detached successor can ever
	// enumerate or signal host processes under test.
	installCutoverBackendStubForTest()
	// A relay-launched dashboard hands over its starter attestation
	// before anything else: the relay waits for the ack, and the
	// identity line below may let the starter release its publisher
	// lock. This also strips the private relay descriptor marker before
	// flag parsing (no-op outside macOS).
	if len(os.Args) > 1 && os.Args[1] == "dashboard" {
		os.Args = append(os.Args[:2:2], wsdashboard.AcceptDashboardRelay(os.Args[2:])...)
	}
	// daemon-recover owns stdout for exactly one JSON line: still
	// verify the executable identity when the caller presents one,
	// but never spend the identity handshake line on stdout.
	if len(os.Args) > 1 && os.Args[1] == "daemon-recover" {
		if err := wsexecidentity.VerifyEnvironment(io.Discard); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(daemonRecoverMain(os.Args[2:], os.Stdout))
	}
	if err := wsexecidentity.VerifyEnvironment(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Only process entry points own lifecycle, signals and process exit. All
	// one-shot product commands share the same core as daemon-hosted CLI.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "lock-remote-prune":
			os.Exit(lockRemotePruneMain(os.Args[2:]))
		case "lock-remote-telemetry":
			os.Exit(lockRemoteTelemetryMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "lock-remote-worker":
			os.Exit(lockRemoteWorkerMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "lock-remote-payload":
			os.Exit(lockRemotePayloadMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "lock-bridge":
			os.Exit(lockBridgeMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "lock":
			os.Exit(lockMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "lock-supervisor":
			argv := os.Args[2:]
			if len(argv) > 0 && argv[0] == "--" {
				argv = argv[1:]
			}
			os.Exit(wslock.SupervisorMain(argv, os.Stdin, os.Stdout, os.Stderr))
		case "holder":
			os.Exit(holderMain(os.Args[2:], os.Stderr))
		case wssplash.SubcommandName:
			os.Exit(wssplash.Main(os.Stdin))
		case "dashboard":
			dropInheritedGoTmp(os.Stderr)
			dashboardCommand(os.Args[2:])
			return
		case "daemon-start":
			daemonStart(os.Args[2:])
			return
		case wsproctree.DashboardRelayCommand:
			// The private launchd relay exists only on macOS; elsewhere the
			// name stays an ordinary hosted CLI argument.
			if runtime.GOOS == "darwin" {
				if wsdashboard.DashboardRelayMain(os.Args[2:]) != nil {
					os.Exit(1)
				}
				os.Exit(0)
			}
		case "mailbox":
			if len(os.Args) > 2 && os.Args[2] == "wait" {
				mailboxWait(os.Args[3:])
				return
			}
		case "runtime":
			if len(os.Args) > 2 && os.Args[2] == "fetch" {
				os.Exit(runtimeFetchMain(os.Args[3:]))
			}
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		fatal("cwd", err)
	}
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok {
			env[key] = value
		}
	}
	command := hostedCLI{
		hello: wsdashboard.ProxyHello{Argv: os.Args[1:], Cwd: cwd, Env: env, OwnerPID: os.Getpid()},
		ctx:   context.Background(), stdout: os.Stdout, stderr: os.Stderr, env: os.Environ(),
		stdin: os.Stdin,
	}
	os.Exit(command.run())
}

type runtimeCapabilitiesPayload struct {
	Version      string   `json:"version"`
	SourceCommit string   `json:"source_commit"`
	MCPProtocol  string   `json:"mcp_protocol"`
	Tools        []string `json:"tools"`
	Commands     []string `json:"commands"`
}

func runtimeCapabilityCommandNames() []string {
	commands := []string{
		"config.list", "config.tune", "git.commit", "git.diff", "git.log", "git.merge-base", "git.status",
		"path.generate", "runtime.capabilities", "runtime.info", "smoke", "tickets.close", "tickets.create-empty",
		"tickets.find", "tickets.list", "tickets.move", "tickets.status", "tickets.verify",
	}
	sort.Strings(commands)
	return commands
}

const toolsMappingRule = `mapping: wsflow/x.y(a: b) -> wsflow-cli call x.y '{"a":"b"}'`

type mcpLineResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *mcpLineError   `json:"error"`
}
type mcpLineError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func printJSONOrFatal(prefix string, value any, err error) {
	if err != nil {
		fatal(prefix, err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		fatal(prefix, err)
	}
	fmt.Println(string(encoded))
}

// Ticket mutation errors must retain the notice that the file already changed.
func withPartialMutationNotice(err error, notice string) error {
	if err == nil || notice == "" {
		return err
	}
	return fmt.Errorf("%w\npartial-mutation: %s A retry will not find an unchanged file.", err, notice)
}

func outputJSON(format string) bool { return strings.EqualFold(strings.TrimSpace(format), "json") }

type multiFlag []string

func (m *multiFlag) String() string         { return strings.Join(*m, ",") }
func (m *multiFlag) Set(value string) error { *m = append(*m, value); return nil }

func fatal(prefix string, err error) {
	fmt.Fprintf(os.Stderr, "ws-mcp %s: %v\n", prefix, err)
	os.Exit(1)
}

func defaultRoot(root string) string { return defaultRootFrom(root, os.Getenv) }
func defaultRootFrom(root string, getenv func(string) string) string {
	if root != "" && root != "." {
		return root
	}
	if env := getenv("WS_MCP_PROJECT_ROOT"); env != "" {
		return env
	}
	return root
}
