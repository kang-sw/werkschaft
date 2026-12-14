package wsdashboard

import (
	"bufio"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Native Pi login drives `pi --mode rpc` with the embedded pi_login_bridge.mjs
// extension over plain stdio pipes (no PTY) and relays the bridge's WSLOGIN
// frames to browsers as SSE events. Secrets (prompt answers, tokens, API keys)
// are written to the child's stdin only and are never logged, stored in the
// event history or echoed back.

const (
	piNativeFramePrefix  = "WSLOGIN "
	piNativeMaxHistory   = 200
	piNativeMaxLine      = 1 << 20
	piNativeDoneGrace    = 3 * time.Second
	piNativeExitWait     = 3 * time.Second
	piNativeHeartbeat    = 15 * time.Second
	piNativeLogoutLimit  = 15 * time.Second
	piNativeMaxPromptLen = 600
	// piNativeDisconnectGrace outlives an EventSource auto-reconnect but frees an
	// abandoned tab's Pi child and callback port long before the 5-minute max.
	piNativeDisconnectGrace = 20 * time.Second
	// piNativeLastRetain bounds how long a finished attempt (and its terminal
	// event) can be replayed to a reconnecting stream.
	piNativeLastRetain = 2 * time.Minute
)

// piNativeEvent is one retained SSE event.
type piNativeEvent struct {
	Seq      int64
	Name     string
	Data     []byte
	PromptID string // set on "prompt" events so a resolved prompt can be dropped
}

type piNativePrompt struct {
	id      string // bridge prompt id
	reqID   string // RPC extension_ui_request id to answer
	kind    string
	options map[string]bool
}

type piNativeSpec struct {
	action, provider, method, dir string
}

type piNativeController struct {
	mu       sync.Mutex
	closed   bool
	starting bool
	active   *piNativeAttempt
	last     *piNativeAttempt

	// Test hooks (zero in production).
	command     func(binPath, bridgePath string) (string, []string, map[string]string)
	maxTimeout  time.Duration
	idleTimeout time.Duration
	heartbeat   time.Duration
	// disconnectGrace overrides how long an attempt survives with no SSE subscriber.
	disconnectGrace time.Duration
	// lastRetain overrides how long a finished attempt stays replayable via byID.
	lastRetain time.Duration
}

func (c *piNativeController) isRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.starting || c.active != nil
}

// busyForSlot reports whether a native login or logout holds the slot. A logout in
// its starting window has no attempt yet, so it conservatively blocks every slot.
func (c *piNativeController) busyForSlot(normSlot string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.starting {
		return true
	}
	return c.active != nil && wscred.NormalizeAccountSlotID(c.active.slotID) == normSlot
}

func (c *piNativeController) byID(id string) (att *piNativeAttempt, running bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case id == "":
		return nil, false
	case c.active != nil && c.active.id == id:
		return c.active, true
	case c.last != nil && c.last.id == id:
		return c.last, false
	}
	return nil, false
}

// stop cancels the active attempt; called on daemon close.
func (c *piNativeController) stop(d *Daemon) {
	c.mu.Lock()
	c.closed = true
	att := c.active
	c.mu.Unlock()
	if att != nil {
		d.finishPiNative(att, "cancelled", "daemon_closed", "")
	}
}

func (d *Daemon) piLoginOrNativeRunning() bool {
	return d.piLogin.isRunning() || d.piNative.isRunning()
}

type piNativeAttempt struct {
	id, slotID, label, provider, method, dir string
	existing                                 bool
	releaseTempDeny                          func()
	cmd                                      *exec.Cmd
	exited                                   chan struct{}

	wmu   sync.Mutex // serializes stdin writes
	stdin io.WriteCloser

	mu        sync.Mutex
	events    []piNativeEvent
	nextSeq   int64
	wake      chan struct{}
	prompt    *piNativePrompt
	finished  bool
	terminal  string // state of the final event ("done", "error", "cancelled")
	doneSeen  bool
	bridgeErr string // fixed code only; the bridge message is never kept
	providers []wscred.PiSlotProvider
	maxTimer  *time.Timer
	idleTimer *time.Timer
	idleDur   time.Duration

	subs       int         // open SSE subscribers
	graceTimer *time.Timer // cancels the attempt when no subscriber remains
}

func newPiNativeAttempt(id string) *piNativeAttempt {
	return &piNativeAttempt{id: id, wake: make(chan struct{}), exited: make(chan struct{})}
}

// emit appends an event and wakes SSE readers. Callers must not hold att.mu.
func (att *piNativeAttempt) emit(name string, payload any) {
	att.emitPrompt(name, "", payload)
}

func (att *piNativeAttempt) emitPrompt(name, promptID string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	att.mu.Lock()
	if att.terminal != "" {
		att.mu.Unlock() // nothing follows the terminal event
		return
	}
	switch name {
	case "done", "error", "cancelled":
		att.terminal = name // set with the event so a reader never sees one without the other
	}
	att.nextSeq++
	att.events = append(att.events, piNativeEvent{Seq: att.nextSeq, Name: name, Data: data, PromptID: promptID})
	if len(att.events) > piNativeMaxHistory {
		att.events = append([]piNativeEvent(nil), att.events[len(att.events)-piNativeMaxHistory:]...)
	}
	close(att.wake)
	att.wake = make(chan struct{})
	att.mu.Unlock()
}

// snapshotAfter returns retained events with Seq > after, the channel closed on
// the next event and whether the attempt reached its terminal event.
func (att *piNativeAttempt) snapshotAfter(after int64) ([]piNativeEvent, <-chan struct{}, bool) {
	att.mu.Lock()
	defer att.mu.Unlock()
	var out []piNativeEvent
	for _, e := range att.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out, att.wake, att.terminal != ""
}

func (att *piNativeAttempt) touch() {
	att.mu.Lock()
	if att.idleTimer != nil && att.idleDur > 0 && !att.finished {
		att.idleTimer.Reset(att.idleDur)
	}
	att.mu.Unlock()
}

func (att *piNativeAttempt) isFinished() bool {
	att.mu.Lock()
	defer att.mu.Unlock()
	return att.finished
}

// dropPromptLocked clears the pending prompt and its retained event.
func (att *piNativeAttempt) takePromptLocked() *piNativePrompt {
	p := att.prompt
	att.prompt = nil
	if p != nil {
		kept := att.events[:0:0]
		for _, e := range att.events {
			if e.PromptID != p.id {
				kept = append(kept, e)
			}
		}
		att.events = kept
	}
	return p
}

func (att *piNativeAttempt) writeFrame(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	att.wmu.Lock()
	defer att.wmu.Unlock()
	_, err = att.stdin.Write(append(raw, '\n'))
	return err
}

func (att *piNativeAttempt) closeStdin() {
	att.wmu.Lock()
	defer att.wmu.Unlock()
	if att.stdin != nil {
		_ = att.stdin.Close()
	}
}

// piNativeEnv builds the allowlisted child environment: OS essentials, proxy
// and TLS settings, the Pi agent dir and the WS_PI_LOGIN_* controls. Ambient
// provider keys (ANTHROPIC_API_KEY, AWS_*, ...) never reach the bridge.
func piNativeEnv(spec piNativeSpec) map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if piNativeEnvAllowed(strings.ToUpper(k)) {
			out[k] = v
		}
	}
	out["PI_CODING_AGENT_DIR"] = filepath.Clean(spec.dir)
	out["PI_SKIP_VERSION_CHECK"] = "1"
	out["PI_TELEMETRY"] = "0"
	out["WS_PI_LOGIN_ACTION"] = spec.action
	out["WS_PI_LOGIN_PROVIDER"] = spec.provider
	if spec.method != "" {
		out["WS_PI_LOGIN_METHOD"] = spec.method
	}
	return out
}

func piNativeEnvAllowed(upper string) bool {
	switch upper {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TEMP", "TMP", "LANG",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "NODE_EXTRA_CA_CERTS",
		"SYSTEMROOT", "COMSPEC", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE",
		"HOMEPATH", "PATHEXT", "WINDIR", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA",
		"SYSTEMDRIVE", "ALLUSERSPROFILE", "COMMONPROGRAMFILES", "COMMONPROGRAMFILES(X86)":
		return true
	}
	return strings.HasPrefix(upper, "LC_") || strings.HasPrefix(upper, "SSL_")
}

// spawnPiBridge starts the Pi login bridge for spec with piped stdio. The
// child's stderr goes to the null device: it is never logged or relayed.
func (d *Daemon) spawnPiBridge(spec piNativeSpec) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
	binPath := d.piRuntime.Status().BinaryPath
	bridge, err := d.piRuntime.LoginBridgePath()
	if err != nil {
		return nil, nil, nil, err
	}
	exe := binPath
	args := []string{"--mode", "rpc", "--no-session", "-ne", "-ns", "-np", "--no-themes", "-na", "-nc", "-e", bridge}
	env := piNativeEnv(spec)
	if hook := d.piNative.command; hook != nil {
		var extra map[string]string
		exe, args, extra = hook(binPath, bridge)
		for k, v := range extra {
			env[k] = v
		}
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = spec.dir
	cmd.Env = make([]string, 0, len(env))
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	configureSlotLoginCmd(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	return cmd, stdin, stdout, nil
}

// readPiNativeFrames scans RPC stdout lines and calls fn with each decoded
// WSLOGIN payload (and the RPC request id for blocking prompts). Unrelated RPC
// lines are ignored. It returns nil when stdout closes, or the scanner error
// (for example an oversized line) without draining the rest.
func readPiNativeFrames(stdout io.Reader, fn func(frame map[string]json.RawMessage, reqID string)) error {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), piNativeMaxLine)
	for sc.Scan() {
		var line struct {
			Type    string `json:"type"`
			ID      string `json:"id"`
			Method  string `json:"method"`
			Message string `json:"message"`
			Title   string `json:"title"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Type != "extension_ui_request" {
			continue
		}
		var payload string
		switch {
		case line.Method == "notify" && strings.HasPrefix(line.Message, piNativeFramePrefix):
			payload = line.Message[len(piNativeFramePrefix):]
		case line.Method == "input" && strings.HasPrefix(line.Title, piNativeFramePrefix):
			payload = line.Title[len(piNativeFramePrefix):]
		default:
			continue
		}
		var frame map[string]json.RawMessage
		if json.Unmarshal([]byte(payload), &frame) != nil {
			continue
		}
		fn(frame, line.ID)
	}
	if err := sc.Err(); err != nil {
		return err // fail fast: the caller kills the child instead of draining a hostile stream
	}
	_, _ = io.Copy(io.Discard, stdout)
	return nil
}

func frameString(frame map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(frame[key], &s)
	return s
}

// cleanPiText bounds s and replaces control characters (newlines kept).
func cleanPiText(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max])
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// sanitizePiURL accepts only absolute http(s) URLs without control characters
// or whitespace; it returns the trimmed original so OAuth query encoding is
// preserved byte for byte.
func sanitizePiURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 {
		return "", false
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return "", false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		return "", false
	}
	return raw, true
}

type piNativeLink struct {
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
}

// handlePiNativeEvent maps a bridge "event" frame to a sanitized SSE event.
// It returns a non-empty code when the event is unusable and fatal.
func (att *piNativeAttempt) handlePiNativeEvent(raw json.RawMessage) (fatal string) {
	var ev struct {
		Type                    string `json:"type"`
		URL                     string `json:"url"`
		Instructions            string `json:"instructions"`
		Message                 string `json:"message"`
		UserCode                string `json:"userCode"`
		VerificationURI         string `json:"verificationUri"`
		VerificationURIComplete string `json:"verificationUriComplete"`
		IntervalSeconds         int    `json:"intervalSeconds"`
		ExpiresInSeconds        int    `json:"expiresInSeconds"`
		Links                   []struct {
			Label string `json:"label"`
			URL   string `json:"url"`
		} `json:"links"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return ""
	}
	switch ev.Type {
	case "auth_url":
		u, ok := sanitizePiURL(ev.URL)
		if !ok {
			return "unsafe_url"
		}
		att.emit("auth_url", map[string]any{"url": u, "instructions": cleanPiText(ev.Instructions, 1000)})
	case "device_code":
		u, ok := sanitizePiURL(ev.VerificationURI)
		if !ok || ev.UserCode == "" {
			return "unsafe_url"
		}
		out := map[string]any{
			"userCode":        cleanPiText(ev.UserCode, 64),
			"verificationUri": u,
		}
		if c, ok := sanitizePiURL(ev.VerificationURIComplete); ok {
			out["verificationUriComplete"] = c
		}
		if ev.IntervalSeconds > 0 {
			out["intervalSeconds"] = ev.IntervalSeconds
		}
		if ev.ExpiresInSeconds > 0 {
			out["expiresInSeconds"] = ev.ExpiresInSeconds
		}
		att.emit("device_code", out)
	case "info":
		links := []piNativeLink{}
		for _, l := range ev.Links {
			if u, ok := sanitizePiURL(l.URL); ok && len(links) < 8 {
				links = append(links, piNativeLink{Label: cleanPiText(l.Label, 120), URL: u})
			}
		}
		att.emit("info", map[string]any{"message": cleanPiText(ev.Message, 1000), "links": links})
	case "progress":
		att.emit("progress", map[string]any{"message": cleanPiText(ev.Message, 300)})
	}
	return ""
}

// handlePiNativePrompt registers a blocking prompt from the bridge.
func (att *piNativeAttempt) handlePiNativePrompt(frame map[string]json.RawMessage, reqID string) {
	id := frameString(frame, "prompt_id")
	kind := frameString(frame, "kind")
	if id == "" || reqID == "" {
		return
	}
	switch kind {
	case "select", "secret", "text", "manual_code":
	default:
		kind = "text"
	}
	type option struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		Description string `json:"description,omitempty"`
	}
	var rawOpts []option
	_ = json.Unmarshal(frame["options"], &rawOpts)
	opts := make([]option, 0, len(rawOpts))
	ids := map[string]bool{}
	for _, o := range rawOpts {
		if o.ID == "" || len(opts) >= 32 {
			continue
		}
		o.ID = cleanPiText(o.ID, 200)
		ids[o.ID] = true
		opts = append(opts, option{ID: o.ID, Label: cleanPiText(o.Label, 200), Description: cleanPiText(o.Description, 400)})
	}
	if kind == "select" && len(opts) == 0 {
		return
	}
	out := map[string]any{
		"prompt_id": id,
		"kind":      kind,
		"message":   cleanPiText(frameString(frame, "message"), piNativeMaxPromptLen),
	}
	if ph := frameString(frame, "placeholder"); ph != "" {
		out["placeholder"] = cleanPiText(ph, 200)
	}
	if kind == "select" {
		out["options"] = opts
	}
	att.mu.Lock()
	att.takePromptLocked()
	att.prompt = &piNativePrompt{id: id, reqID: reqID, kind: kind, options: ids}
	att.mu.Unlock()
	att.emitPrompt("prompt", id, out)
}

// onFrame dispatches one bridge frame. It returns a fatal error code if the
// attempt must be failed.
func (d *Daemon) onPiNativeFrame(att *piNativeAttempt, frame map[string]json.RawMessage, reqID string) {
	att.touch()
	switch frameString(frame, "type") {
	case "event":
		if code := att.handlePiNativeEvent(frame["event"]); code != "" {
			go d.finishPiNative(att, "error", code, "The provider sent an unusable sign-in link.")
		}
	case "prompt":
		att.handlePiNativePrompt(frame, reqID)
	case "prompt_cancel":
		id := frameString(frame, "prompt_id")
		att.mu.Lock()
		match := att.prompt != nil && att.prompt.id == id
		if match {
			att.takePromptLocked()
		}
		att.mu.Unlock()
		if match {
			att.emit("prompt_cancel", map[string]string{"prompt_id": id})
		}
	case "done":
		var providers []wscred.PiSlotProvider
		var listed []struct {
			ProviderID string `json:"providerId"`
			Type       string `json:"type"`
		}
		_ = json.Unmarshal(frame["providers"], &listed)
		for _, p := range listed {
			if p.ProviderID != "" && (p.Type == "api_key" || p.Type == "oauth") {
				providers = append(providers, wscred.PiSlotProvider{ID: p.ProviderID, Type: p.Type})
			}
		}
		att.mu.Lock()
		first := !att.doneSeen
		att.doneSeen, att.providers = true, providers
		att.mu.Unlock()
		if first {
			// Pi exits right after done; kill a lingering child.
			time.AfterFunc(piNativeDoneGrace, att.killTree)
		}
	case "error":
		// Only the fixed code is kept: the bridge message may echo provider internals.
		att.mu.Lock()
		att.bridgeErr = frameString(frame, "code")
		att.mu.Unlock()
	}
}

// runPiNativeAttempt reads child output until it exits and finalizes.
func (d *Daemon) runPiNativeAttempt(att *piNativeAttempt, stdout io.Reader) {
	scanErr := readPiNativeFrames(stdout, func(frame map[string]json.RawMessage, reqID string) {
		d.onPiNativeFrame(att, frame, reqID)
	})
	if scanErr != nil {
		// Oversized or unreadable bridge output: fail fast (finishPiNative kills the child).
		go d.finishPiNative(att, "error", "login_failed", piNativeErrorMessage("login_failed"))
	}
	_ = att.cmd.Wait()
	close(att.exited)

	att.mu.Lock()
	done, bcode := att.doneSeen, att.bridgeErr
	att.mu.Unlock()
	switch {
	case scanErr != nil:
		d.finishPiNative(att, "error", "login_failed", piNativeErrorMessage("login_failed"))
	case done && bcode == "":
		d.finishPiNative(att, "success", "", "")
	case bcode == "cancelled":
		d.finishPiNative(att, "cancelled", "cancelled", "")
	case bcode != "":
		code := piNativeErrorCode(bcode)
		d.finishPiNative(att, "error", code, piNativeErrorMessage(code))
	default:
		// A clean exit without a done frame is still a failure.
		d.finishPiNative(att, "error", "login_exited", "Sign-in ended before completing.")
	}
}

func piNativeErrorCode(code string) string {
	switch code {
	case "bad_action", "bad_provider", "bad_method", "unknown_provider", "login_failed":
		return code
	}
	return "login_failed"
}

// piNativeErrorMessage maps a safe error code to a fixed message; raw bridge text is never relayed.
func piNativeErrorMessage(code string) string {
	switch code {
	case "bad_action", "bad_provider", "bad_method", "unknown_provider":
		return "The provider or sign-in method is not supported."
	}
	return "Sign-in failed."
}

// hasExited reports (without blocking) whether the child was already reaped.
func (att *piNativeAttempt) hasExited() bool {
	select {
	case <-att.exited:
		return true
	default:
		return false
	}
}

// killTree kills the child's process tree unless it already exited, so a normal
// exit never spawns taskkill or signals a recycled PID.
func (att *piNativeAttempt) killTree() {
	if att.cmd == nil || att.hasExited() {
		return
	}
	killSlotLoginProcessTree(att.cmd)
}

// finishPiNative moves att to a terminal state exactly once: it stops the child,
// registers or discards the slot and emits the terminal SSE event. kind is
// "success", "error" or "cancelled".
func (d *Daemon) finishPiNative(att *piNativeAttempt, kind, code, msg string) {
	att.mu.Lock()
	if att.finished {
		att.mu.Unlock()
		return
	}
	att.finished = true
	if att.maxTimer != nil {
		att.maxTimer.Stop()
	}
	if att.idleTimer != nil {
		att.idleTimer.Stop()
	}
	if att.graceTimer != nil {
		att.graceTimer.Stop()
	}
	pending := att.prompt
	att.mu.Unlock()

	if pending != nil && kind == "cancelled" {
		_ = att.writeFrame(map[string]any{"type": "extension_ui_response", "id": pending.reqID, "cancelled": true})
	}
	att.closeStdin()
	att.killTree()
	select {
	case <-att.exited:
	case <-time.After(piNativeExitWait):
	}

	// Pi may have rewritten auth.json: drop the memoized list so the next read is fresh.
	piSlotProviders.invalidate(att.dir)
	var providers []wscred.PiSlotProvider
	if kind == "success" {
		providers = piSlotProviders.get(att.dir)
		if !att.existing {
			switch {
			case !d.checkPiSlotAuthReady(att.dir):
				kind, code, msg = "error", "auth_not_ready", "Pi did not store any credential."
			default:
				if _, err := d.accountSlots.AddSlot(wscred.AccountSlot{
					ID: att.slotID, Harness: piRPCHarnessName, Label: att.label,
					ConfigDir: filepath.Clean(att.dir), Managed: true,
				}); err != nil {
					kind, code, msg = "error", "slot_register_failed", "The account could not be registered."
				}
			}
		}
		if kind == "success" && len(providers) == 0 {
			att.mu.Lock()
			providers = att.providers
			att.mu.Unlock()
		}
	}
	if att.releaseTempDeny != nil {
		att.releaseTempDeny()
	}
	if kind != "success" && !att.existing && att.dir != "" {
		if withinDir(att.dir, filepath.Join(filepath.Clean(d.dir), "slots", piRPCHarnessName)) {
			_ = os.RemoveAll(att.dir)
		}
	}

	c := &d.piNative
	c.mu.Lock()
	if c.active == att {
		c.active = nil
	}
	c.last = att
	retain := c.lastRetain
	c.mu.Unlock()
	if retain <= 0 {
		retain = piNativeLastRetain
	}
	// A finished attempt keeps its retained events (auth URLs, user codes) only for a
	// short replay window; afterwards it is unreachable and its history is dropped.
	time.AfterFunc(retain, func() {
		c.mu.Lock()
		if c.last == att {
			c.last = nil
		}
		c.mu.Unlock()
		att.mu.Lock()
		att.events, att.prompt = nil, nil
		att.mu.Unlock()
	})

	var name string
	var payload map[string]any
	switch kind {
	case "success":
		name = "done"
		if providers == nil {
			providers = []wscred.PiSlotProvider{}
		}
		payload = map[string]any{"slot_id": att.slotID, "label": att.label, "providers": providers}
	case "cancelled":
		name, payload = "cancelled", map[string]any{"reason": code}
	default:
		name, payload = "error", map[string]any{"code": code, "message": msg}
	}
	if kind == "success" {
		d.notifyAccountSignedIn(piRPCHarnessName, att.slotID)
	}
	att.emit(name, payload)
	if kind == "success" {
		d.notifyPiRuntimeChanged()
	}
	d.accountChanged()
}

func (d *Daemon) piNativeGraceDur() time.Duration {
	if g := d.piNative.disconnectGrace; g > 0 {
		return g
	}
	return piNativeDisconnectGrace
}

// armPiNativeGrace cancels the attempt after the grace period unless a
// subscriber is (or becomes) connected. It is a no-op while one is connected.
func (d *Daemon) armPiNativeGrace(att *piNativeAttempt) {
	att.mu.Lock()
	defer att.mu.Unlock()
	if att.finished || att.subs > 0 {
		return
	}
	if att.graceTimer != nil {
		att.graceTimer.Stop()
	}
	att.graceTimer = time.AfterFunc(d.piNativeGraceDur(), func() {
		d.finishPiNative(att, "cancelled", "disconnected", "")
	})
}

// subscribe registers an SSE reader and disarms the disconnect-grace timer.
func (att *piNativeAttempt) subscribe() {
	att.mu.Lock()
	att.subs++
	if att.graceTimer != nil {
		att.graceTimer.Stop()
	}
	att.mu.Unlock()
}

// unsubscribePiNative drops an SSE reader; the last one leaving starts the grace timer.
func (d *Daemon) unsubscribePiNative(att *piNativeAttempt) {
	att.mu.Lock()
	att.subs--
	last := att.subs <= 0
	att.mu.Unlock()
	if last {
		d.armPiNativeGrace(att)
	}
}

func (d *Daemon) armPiNativeTimers(att *piNativeAttempt) {
	maxDur, idleDur := d.piNative.maxTimeout, d.piNative.idleTimeout
	if maxDur <= 0 {
		maxDur = defaultPiLoginTimeout
	}
	if idleDur <= 0 {
		idleDur = defaultPiLoginIdleTimeout
	}
	att.mu.Lock()
	att.idleDur = idleDur
	att.maxTimer = time.AfterFunc(maxDur, func() { d.finishPiNative(att, "error", "timed_out", "Sign-in took too long.") })
	att.idleTimer = time.AfterFunc(idleDur, func() { d.finishPiNative(att, "error", "idle_timeout", "Sign-in was idle for too long.") })
	att.mu.Unlock()
}
