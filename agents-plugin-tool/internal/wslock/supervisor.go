package wslock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

const startChannelEnv = "WSLOCK_START_CHANNEL"
const supervisorAbortExit = 125
const maxStartPayload = 16 << 10

// StartGatePayload is a private controller-to-supervisor handoff.
type StartGatePayload struct {
	Env  map[string]string `json:"env,omitempty"`
	Nice *int              `json:"nice,omitempty"`
}

// StartGate owns a dedicated pipe for the supervisor start signal. It never
// consumes the payload's stdin. Abort must be called on a failed launch.
type StartGate struct {
	mu     sync.Mutex
	child  *os.File
	parent *os.File
}

// NewStartGate attaches a private start pipe before StartDomain. A nil command
// environment inherits the current environment before adding the channel.
func NewStartGate(cmd *exec.Cmd) (*StartGate, error) {
	if cmd == nil || cmd.Process != nil {
		return nil, errors.New("wslock: start gate requires an unstarted command")
	}
	child, parent, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	channel, err := attachStartChannel(cmd, child)
	if err != nil {
		_ = child.Close()
		_ = parent.Close()
		return nil, err
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(withoutStartChannel(env), startChannelEnv+"="+channel)
	return &StartGate{child: child, parent: parent}, nil
}

// Started closes the parent's copy of the child's read end after StartDomain.
func (g *StartGate) Started() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.closeChild()
}
func (g *StartGate) closeChild() error {
	if g.child == nil {
		return nil
	}
	err := g.child.Close()
	g.child = nil
	return err
}

// Open sends permission to start, then closes the pipe. It is safe to repeat.
func (g *StartGate) Open() error { return g.OpenWithPayload(StartGatePayload{}) }

func (g *StartGate) OpenWithEnv(extra map[string]string) error {
	return g.OpenWithPayload(StartGatePayload{Env: extra})
}

func (g *StartGate) OpenWithPayload(payload StartGatePayload) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.parent == nil {
		return os.ErrClosed
	}
	data := []byte{'G'}
	if len(payload.Env) != 0 || payload.Nice != nil {
		extra, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if len(extra) > maxStartPayload {
			return errors.New("wslock: start payload exceeds 16 KiB")
		}
		data = append(data, extra...)
	}
	_, err := g.parent.Write(data)
	err = errors.Join(err, g.parent.Close())
	g.parent = nil
	return err
}

// Abort closes both parent copies without permission; the supervisor sees EOF.
// It also closes resources when domain startup failed.
func (g *StartGate) Abort() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	err := g.closeChild()
	if g.parent != nil {
		err = errors.Join(err, g.parent.Close())
		g.parent = nil
	}
	return err
}

func withoutStartChannel(env []string) []string {
	result := make([]string, 0, len(env))
	for _, variable := range env {
		key, _, _ := strings.Cut(variable, "=")
		if !strings.EqualFold(key, startChannelEnv) {
			result = append(result, variable)
		}
	}
	return result
}

// SupervisorMain waits for its private start channel, then executes the payload
// inside the supervisor's existing session or Job with the supplied stdio.
// EOF or an invalid channel exits with code 125 without starting the payload.
// The private channel variable is removed before spawning the payload.
func SupervisorMain(payload []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if err := InitializeSupervisor(); err != nil {
		fmt.Fprintln(stderr, err)
		return 126
	}
	raw := os.Getenv(startChannelEnv)
	channel, err := strconv.ParseUint(raw, 10, strconv.IntSize)
	// fd 0/1/2 belong to stdio on Unix; Windows pipe handles are also >2.
	if err != nil || channel <= 2 {
		fmt.Fprintln(stderr, "wslock: missing or invalid supervisor start channel")
		return supervisorAbortExit
	}
	gate := os.NewFile(uintptr(channel), "wslock-start-channel")
	if gate == nil {
		return supervisorAbortExit
	}
	handoff, err := readStartPayload(gate)
	_ = gate.Close()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return supervisorAbortExit
	}
	if len(payload) == 0 {
		return 127
	}
	path, err := exec.LookPath(payload[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 127
	}
	cmd := exec.Command(path, payload[1:]...)
	cmd.Env = mergeGateEnv(withoutStartChannel(os.Environ()), handoff.Env)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	// Deliberately no Setsid/Setpgid or Job breakaway: the payload must stay
	// contained in the supervisor's domain.
	if err = startPayloadWithNice(cmd, handoff.Nice); err == nil {
		err = cmd.Wait()
	}
	if err == nil {
		return 0
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return payloadExitCode(exited.ProcessState)
	}
	fmt.Fprintln(stderr, err)
	return 126
}
