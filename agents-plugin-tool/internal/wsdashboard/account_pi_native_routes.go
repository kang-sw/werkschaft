package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kang-sw/devenv/internal/wscred"
)

const piNativeRespondMax = 8 << 10

// handleAccountPiNative serves the native Pi login routes. The caller
// (handleAccountPi) already enforced localViewer, same-origin and no-store.
func (d *Daemon) handleAccountPiNative(w http.ResponseWriter, r *http.Request, action string) {
	switch action {
	case "pi/providers":
		d.handleAccountPiProviders(w)
	case "pi/native-login/start":
		d.handleAccountPiNativeStart(w, r)
	case "pi/native-login/events":
		d.handleAccountPiNativeEvents(w, r)
	case "pi/native-login/respond":
		d.handleAccountPiNativeRespond(w, r)
	case "pi/native-login/cancel":
		d.handleAccountPiNativeCancel(w, r)
	case "pi/native-login/logout":
		d.handleAccountPiNativeLogout(w, r)
	}
}

func (d *Daemon) handleAccountPiProviders(w http.ResponseWriter) {
	// Opening the picker is user-initiated (not a poll): re-read each slot once so
	// credentials changed outside the dashboard show up.
	piSlotProviders.invalidateAll()
	slots := map[string][]wscred.PiSlotProvider{}
	for _, v := range d.piSlotsWithProviders() {
		list := v.PiProviders
		if list == nil {
			list = []wscred.PiSlotProvider{}
		}
		slots[v.ID] = list
	}
	writeJSON(w, http.StatusOK, struct {
		Version   string                             `json:"version"`
		Providers []piProviderInfo                   `json:"providers"`
		Slots     map[string][]wscred.PiSlotProvider `json:"slots"`
	}{piCatalog.Version, piCatalog.Providers, slots})
}

// piNativeSlot resolves (and for existing slots prepares) the credential dir.
func (d *Daemon) piNativeExistingSlot(slotID string) (dir, label string, status int, code string) {
	slotID = wscred.NormalizeAccountSlotID(slotID)
	dir, ok := d.piSlotDir(slotID)
	if !ok {
		if slotID == wscred.DefaultAccountSlotID {
			return "", "", http.StatusInternalServerError, "slot_dir_failed"
		}
		return "", "", http.StatusNotFound, "account_slot_not_found"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", http.StatusInternalServerError, "slot_dir_failed"
	}
	label = wscred.DefaultAccountSlotID
	if slotID != wscred.DefaultAccountSlotID {
		slot, _ := d.accountSlots.ResolveSlot(piRPCHarnessName, slotID)
		if label = slot.Label; label == "" {
			label = slot.ID
		}
	} else {
		_ = wscred.RestrictPrivateDir(dir)
	}
	return dir, label, 0, ""
}

func (d *Daemon) handleAccountPiNativeStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SlotID   string `json:"slot_id"`
		Label    string `json:"label"`
		Provider string `json:"provider"`
		Method   string `json:"method"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	provider := strings.TrimSpace(body.Provider)
	info := piCatalogByID[provider]
	if !piLoginProviderRe.MatchString(provider) || info == nil {
		accountError(w, http.StatusBadRequest, "invalid_provider")
		return
	}
	if !info.supports(body.Method) {
		accountError(w, http.StatusBadRequest, "invalid_method")
		return
	}
	label := strings.TrimSpace(body.Label)
	if utf8.RuneCountInString(label) > 80 {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if d.piRuntime == nil || !d.piRuntime.Status().Installed {
		accountError(w, http.StatusConflict, "runtime_not_installed")
		return
	}
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	if d.piRuntimeState.isBusy() {
		accountError(w, http.StatusConflict, "runtime_busy")
		return
	}

	existing := strings.TrimSpace(body.SlotID) != ""
	var slotID, dir string
	if existing {
		slotID = wscred.NormalizeAccountSlotID(body.SlotID)
		var status int
		var code string
		if dir, label, status, code = d.piNativeExistingSlot(slotID); code != "" {
			accountError(w, status, code)
			return
		}
	} else {
		slotID = deriveSlotID(piRPCHarnessName, "", label)
		if !wscred.ValidAccountSlotID(slotID) || slotID == wscred.DefaultAccountSlotID {
			accountError(w, http.StatusBadRequest, "invalid_slot_id")
			return
		}
		if label == "" {
			label = slotID
		}
		if _, exists := d.accountSlots.ResolveSlot(piRPCHarnessName, slotID); exists {
			accountError(w, http.StatusConflict, "slot_exists")
			return
		}
	}

	c := &d.piNative
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		accountError(w, http.StatusServiceUnavailable, "runtime_unavailable")
		return
	}
	if c.starting || c.active != nil || d.piLogin.isRunning() {
		c.mu.Unlock()
		accountError(w, http.StatusConflict, "login_in_progress")
		return
	}
	c.starting = true
	c.mu.Unlock()
	published := false
	var releaseDeny func()
	var staging string
	defer func() {
		if published {
			return
		}
		c.mu.Lock()
		c.starting = false
		c.mu.Unlock()
		if releaseDeny != nil {
			releaseDeny()
		}
		if staging != "" {
			_ = os.RemoveAll(staging)
		}
	}()

	// Runtime install/uninstall set their flag then check isRunning(); re-checking after our
	// own flag is set closes the window in which both could pass (the defer releases starting).
	if d.piRuntimeState.isBusy() {
		accountError(w, http.StatusConflict, "runtime_busy")
		return
	}

	if !existing {
		var err error
		if dir, err = wscred.CreateManagedSlotDirUnder(d.dir, piRPCHarnessName, slotID); err != nil {
			accountError(w, http.StatusInternalServerError, "slot_dir_failed")
			return
		}
		staging = dir
		releaseDeny = wscred.RegisterTempSlotDir(dir)
	}

	att := newPiNativeAttempt(uuid.NewString())
	att.slotID, att.label, att.provider, att.method = slotID, label, provider, body.Method
	att.dir, att.existing, att.releaseTempDeny = filepath.Clean(dir), existing, releaseDeny
	cmd, stdin, stdout, err := d.spawnPiBridge(piNativeSpec{action: "login", provider: provider, method: body.Method, dir: att.dir})
	if err != nil {
		accountError(w, http.StatusInternalServerError, "login_start_failed")
		return
	}
	att.cmd, att.stdin = cmd, stdin
	att.emit("hello", map[string]any{
		"attempt": att.id, "provider": provider, "method": body.Method,
		"slot_id": slotID, "label": label, "existing": existing,
	})

	c.mu.Lock()
	c.starting = false
	if c.closed {
		c.mu.Unlock()
		published = false
		att.closeStdin()
		killSlotLoginProcessTree(cmd)
		_ = cmd.Wait()
		accountError(w, http.StatusServiceUnavailable, "runtime_unavailable")
		return
	}
	c.active = att
	published = true // finishPiNative owns the staging dir and temp deny from here
	c.mu.Unlock()
	d.armPiNativeTimers(att)
	d.armPiNativeGrace(att) // cancelled if the browser never opens (or abandons) the stream
	go d.runPiNativeAttempt(att, stdout)
	d.accountChanged()
	writeJSON(w, http.StatusOK, map[string]any{
		"attempt": att.id, "slot_id": slotID, "label": label, "existing": existing,
		"provider": provider, "method": body.Method,
		"events_path": "/api/account/pi/native-login/events?attempt=" + att.id,
	})
}

func (d *Daemon) handleAccountPiNativeEvents(w http.ResponseWriter, r *http.Request) {
	att, _ := d.piNative.byID(strings.TrimSpace(r.URL.Query().Get("attempt")))
	if att == nil {
		accountError(w, http.StatusNotFound, "login_not_found")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		accountError(w, http.StatusInternalServerError, "streaming_unsupported")
		return
	}
	var after int64
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			after = n
		}
	}
	att.subscribe()
	defer d.unsubscribePiNative(att)
	sink := newSSESink(w, r, flusher)
	beat := d.piNative.heartbeat
	if beat <= 0 {
		beat = piNativeHeartbeat
	}
	ticker := time.NewTicker(beat)
	defer ticker.Stop()
	for {
		events, wake, terminal := att.snapshotAfter(after)
		for _, e := range events {
			sink.arm()
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Seq, e.Name, e.Data); err != nil {
				return
			}
			after = e.Seq
		}
		if len(events) > 0 && sink.flush() != nil {
			return
		}
		if terminal {
			return // the terminal event is the last one appended and was just sent
		}
		select {
		case <-wake:
		case <-ticker.C:
			if sink.keepAlive() != nil {
				return
			}
		case <-sink.gone():
			return
		case <-d.stop:
			return
		}
	}
}

// validPiNativeValue rejects control characters (including CR/LF and NUL) and
// invalid UTF-8; every native prompt is single-line.
func validPiNativeValue(v string) bool {
	if len(v) > piNativeRespondMax || !utf8.ValidString(v) {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func (d *Daemon) handleAccountPiNativeRespond(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Attempt  string  `json:"attempt"`
		PromptID string  `json:"prompt_id"`
		Value    *string `json:"value"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	if body.Value == nil || !validPiNativeValue(*body.Value) {
		accountError(w, http.StatusBadRequest, "invalid_value")
		return
	}
	att, running := d.piNative.byID(strings.TrimSpace(body.Attempt))
	if att == nil {
		accountError(w, http.StatusNotFound, "login_not_found")
		return
	}
	if !running || att.isFinished() {
		accountError(w, http.StatusConflict, "login_not_active")
		return
	}
	value := *body.Value
	att.mu.Lock()
	p := att.prompt
	switch {
	case p == nil || p.id != body.PromptID:
		att.mu.Unlock()
		accountError(w, http.StatusConflict, "prompt_not_active")
		return
	case p.kind == "select" && !p.options[value]:
		att.mu.Unlock()
		accountError(w, http.StatusBadRequest, "invalid_value")
		return
	case p.kind == "secret" && value == "":
		att.mu.Unlock()
		accountError(w, http.StatusBadRequest, "invalid_value")
		return
	}
	att.takePromptLocked()
	att.mu.Unlock()
	att.touch()
	// The answer goes to the child's stdin only; it is never logged or kept.
	if err := att.writeFrame(map[string]any{"type": "extension_ui_response", "id": p.reqID, "value": value}); err != nil {
		accountError(w, http.StatusConflict, "login_not_active")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *Daemon) handleAccountPiNativeCancel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Attempt string `json:"attempt"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	att, running := d.piNative.byID(strings.TrimSpace(body.Attempt))
	if att == nil {
		accountError(w, http.StatusNotFound, "login_not_found")
		return
	}
	if running {
		d.finishPiNative(att, "cancelled", "user", "")
	}
	att.mu.Lock()
	state := att.terminal
	att.mu.Unlock()
	if state == "" {
		state = "cancelled"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "attempt": att.id, "state": state})
}

func (d *Daemon) handleAccountPiNativeLogout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SlotID   string `json:"slot_id"`
		Provider string `json:"provider"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	provider := strings.TrimSpace(body.Provider)
	if !piLoginProviderRe.MatchString(provider) {
		accountError(w, http.StatusBadRequest, "invalid_provider")
		return
	}
	if d.piRuntime == nil || !d.piRuntime.Status().Installed {
		accountError(w, http.StatusConflict, "runtime_not_installed")
		return
	}
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	slotID := wscred.NormalizeAccountSlotID(body.SlotID)
	dir, ok := d.piSlotDir(slotID)
	if !ok {
		accountError(w, http.StatusNotFound, "account_slot_not_found")
		return
	}
	if d.piRuntimeState.isBusy() {
		accountError(w, http.StatusConflict, "runtime_busy")
		return
	}
	c := &d.piNative
	c.mu.Lock()
	if c.closed || c.starting || c.active != nil || d.piLogin.isRunning() {
		c.mu.Unlock()
		accountError(w, http.StatusConflict, "login_in_progress")
		return
	}
	c.starting = true // excludes a concurrent login for the duration of the one-shot
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.starting = false
		c.mu.Unlock()
	}()
	if d.piRuntimeState.isBusy() { // see handleAccountPiNativeStart
		accountError(w, http.StatusConflict, "runtime_busy")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), piNativeLogoutLimit)
	defer cancel()
	err := d.runPiNativeLogout(ctx, provider, filepath.Clean(dir))
	piSlotProviders.invalidate(dir) // the credential store may have changed even on failure
	if err != nil {
		code := "logout_failed"
		if ctx.Err() != nil {
			code = "logout_timeout"
		}
		accountError(w, http.StatusBadGateway, code)
		return
	}
	d.accountChanged()
	providers := piSlotProviders.get(dir)
	if providers == nil {
		providers = []wscred.PiSlotProvider{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "slot_id": slotID, "providers": providers})
}

// runPiNativeLogout runs the one-shot bridge logout and requires its done frame.
func (d *Daemon) runPiNativeLogout(ctx context.Context, provider, dir string) error {
	cmd, stdin, stdout, err := d.spawnPiBridge(piNativeSpec{action: "logout", provider: provider, dir: dir})
	if err != nil {
		return err
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = stdin.Close()
			killSlotLoginProcessTree(cmd)
		case <-finished:
		}
	}()
	var done bool
	var bridgeErr string
	scanErr := readPiNativeFrames(stdout, func(frame map[string]json.RawMessage, _ string) {
		switch frameString(frame, "type") {
		case "done":
			done = true
		case "error":
			bridgeErr = frameString(frame, "code")
		}
	})
	if scanErr != nil {
		killSlotLoginProcessTree(cmd) // fail fast on a hostile or oversized stream
	}
	close(finished)
	_ = stdin.Close()
	_ = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanErr != nil || !done || bridgeErr != "" {
		return fmt.Errorf("pi logout did not complete")
	}
	return nil
}
