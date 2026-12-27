package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Deterministic pre-send refusals. Each is joined to the original cause inside
// ephemeralStartError, so ErrEphemeralStartFailed and the error text stay as
// they were while the compaction fold can skip retries for them.
var (
	errEphemeralInvalidSchema  = errors.New(EphemeralErrInvalidSchema)
	errEphemeralUnknownHarness = errors.New(EphemeralErrUnknownHarness)
	errEphemeralHarnessPolicy  = errors.New("harness_policy")
)

// permanentStartCause tags err with kind without changing its text.
type permanentStartCause struct{ kind, err error }

func (e permanentStartCause) Error() string   { return e.err.Error() }
func (e permanentStartCause) Unwrap() []error { return []error{e.kind, e.err} }

// Execute runs req on the exact slot matching req.Acquire, lazily starting the
// backend process on demand, serializing same-key calls FIFO, applying the
// PureOneShot or BoundedRotation reset policy, and optionally validating the
// JSON reply against req.ResponseSchema.
func (p *EphemeralPool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	callID := p.callLog.begin(req)

	var schema map[string]any
	if len(bytes.TrimSpace(req.ResponseSchema)) > 0 {
		if err := json.Unmarshal(req.ResponseSchema, &schema); err != nil {
			outErr := fmt.Errorf("ephemeral pool: invalid response schema: %w", err)
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    EphemeralStatusFailed,
				errorCode: EphemeralErrInvalidSchema,
				errText:   outErr.Error(),
				hasError:  true,
			})
			return "", ephemeralStartError{permanentStartCause{errEphemeralInvalidSchema, outErr}}
		}
	}
	harness := strings.TrimSpace(req.Acquire.Harness)
	backend, err := p.backendFor(harness)
	if err != nil {
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: EphemeralErrUnknownHarness,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{permanentStartCause{errEphemeralUnknownHarness, err}}
	}
	if err := disabledHarnessError(p.config, harness); err != nil {
		p.InvalidateHarness(harness)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: EphemeralErrDisabledHarness,
			errText:   err.Error(),
			hasError:  true,
		})
		// A disabled harness and an unreadable policy snapshot both refuse.
		return "", ephemeralStartError{permanentStartCause{errEphemeralHarnessPolicy, err}}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	slot, err := p.acquireSlotRef(req.Acquire)
	if err != nil {
		code := EphemeralErrUnknownHarness
		if errors.Is(err, ErrEphemeralPoolClosed) {
			code = EphemeralErrPoolClosed
		} else {
			err = permanentStartCause{errEphemeralUnknownHarness, err}
		}
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}

	handedOff := false
	defer func() {
		if !handedOff {
			p.releaseSlotRef(slot)
			p.wg.Done()
		}
	}()

	readyCtx, cancelReady := p.deriveCallContext(ctx, p.startupBudgetFor(req.Acquire))
	defer cancelReady()

	if err := slot.gate.acquire(readyCtx); err != nil {
		err = fmt.Errorf("ephemeral pool: queue/startup: %w", err)
		st, code := classifyContextOutcome(readyCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}
	gateReleased := false
	defer func() {
		if !gateReleased && !handedOff {
			slot.gate.release()
		}
	}()

	// Gate handoff can win against cancellation, and the pool's AfterFunc
	// propagation is asynchronous. Check both sources before touching a process.
	err = ctx.Err()
	if err == nil {
		err = readyCtx.Err()
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if err == nil && (closed || p.ctx.Err() != nil) {
		err = context.Canceled
	}
	if err != nil {
		st, code := classifyContextOutcome(readyCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status: st, errorCode: code, errText: err.Error(), hasError: true,
		})
		return "", ephemeralStartError{err}
	}
	if err := disabledHarnessError(p.config, slot.key.harness); err != nil {
		p.retire(slot)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: EphemeralErrDisabledHarness,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{permanentStartCause{errEphemeralHarnessPolicy, err}}
	}

	if slot.proc != nil && p.slotStale(slot) {
		// The harness was invalidated while this slot was busy or queued; a
		// warm process from before the change must not serve a new call.
		p.retire(slot)
	}
	if slot.proc != nil && slot.shouldReset(req.Acquire) {
		p.callLog.setStatus(callID, EphemeralStatusResetting)
		if err := p.resetOrRestart(readyCtx, slot); err != nil {
			err = fmt.Errorf("ephemeral pool: queue/startup: %w", err)
			st, code := classifyContextOutcome(readyCtx, err)
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    st,
				errorCode: code,
				errText:   err.Error(),
				hasError:  true,
			})
			return "", ephemeralStartError{err}
		}
	}
	if slot.proc == nil {
		p.callLog.setStatus(callID, EphemeralStatusStarting)
		poolOwned := req.Acquire.startupTimeout > 0
		startedHandedOff, err := p.startSlot(readyCtx, slot, backend, p.startupBudgetFor(req.Acquire), poolOwned)
		if startedHandedOff {
			// A pool-owned (pre-router) start outlives this caller: the
			// background finisher now owns the gate, slot ref and wg ref.
			handedOff = true
			gateReleased = true
		}
		if err != nil {
			err = fmt.Errorf("ephemeral pool: startup: %w", err)
			st, code := EphemeralStatusFailed, EphemeralErrStartFailed
			if isContextError(err) {
				st, code = classifyContextOutcome(readyCtx, err)
			}
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    st,
				errorCode: code,
				errText:   err.Error(),
				hasError:  true,
			})
			return "", ephemeralStartError{err}
		}
	}
	if err := readyCtx.Err(); err != nil {
		// Context expired before Send: the warm process was not touched, so
		// keep it alive for the next caller instead of tearing it down.
		err = fmt.Errorf("ephemeral pool: queue/startup: %w", err)
		st, code := classifyContextOutcome(readyCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}

	cancelReady()
	callCtx, cancelTurn := p.deriveTurnContext(ctx, req)
	defer cancelTurn()
	p.callLog.setStatus(callID, EphemeralStatusRunning)
	reply, usage, modelUsage, timedOut, err := p.runTurn(callCtx, slot, req)
	if req.captureUsage != nil {
		req.captureUsage(cloneEphemeralUsage(usage))
	}
	if timedOut {
		// Record terminal state immediately when caller returns, before the
		// async cleanup goroutine runs.
		st, code := classifyContextOutcome(callCtx, err)
		p.finishTurn(callID, slot, modelUsage, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
			usage:     usage,
		})
		// Keep gate, slot ref and wg ownership until recovery completes. The
		// caller can fall back immediately; queued calls see only a reset or
		// fresh generation, never an interrupted conversation.
		handedOff = true
		gateReleased = true
		go func() {
			defer p.wg.Done()
			defer func() {
				slot.gate.release()
				p.releaseSlotRef(slot)
			}()
			p.reclaimTurn(slot)
		}()
		return "", err
	}
	if err != nil {
		p.retire(slot)
		st, code := EphemeralStatusFailed, EphemeralErrTurnFailed
		if isContextError(err) {
			st, code = classifyContextOutcome(callCtx, err)
		}
		p.finishTurn(callID, slot, modelUsage, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
			usage:     usage,
		})
		return "", err
	}
	slot.turns++
	if p.slotStale(slot) {
		p.retire(slot)
	}

	// Keep the original reply for the redacted audit record on rejection.
	accepted := reply
	code := EphemeralErrRejectedSummary
	if req.validateReply != nil {
		err = req.validateReply(reply)
	} else if schema != nil && !req.Acquire.summaryConsumer {
		accepted, err = validateResponseJSON(reply, schema)
		code = EphemeralErrSchemaViolation
		if errors.Is(err, ErrInvalidJSONResponse) {
			code = EphemeralErrInvalidJSON
		}
	}
	if err != nil {
		p.finishTurn(callID, slot, modelUsage, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: code,
			output:    reply,
			errText:   err.Error(),
			hasError:  true,
			usage:     usage,
			rejected:  true,
		})
		return "", err
	}
	// Only a verdict that this call's own validation accepted reaches the log.
	var verdict *wsdashboard.RouterVerdict
	if req.validateReply != nil && req.Attribution.Role == ephemeralRoleUserRouter {
		verdict = req.routerVerdict
	}
	p.finishTurn(callID, slot, modelUsage, ephemeralFinishSpec{
		status:        EphemeralStatusSucceeded,
		output:        accepted,
		usage:         usage,
		routerVerdict: verdict,
	})
	return accepted, nil
}

// Reset explicitly resets the warm slot matching spec if one is running.
// Returns nil when no slot exists yet or after resetting/closing the slot.
func (p *EphemeralPool) Reset(ctx context.Context, spec AcquireSpec) error {
	if ctx == nil {
		ctx = context.Background()
	}
	key := p.resolveSlotKey(spec)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrEphemeralPoolClosed
	}
	slot, ok := p.slots[key]
	if !ok {
		p.mu.Unlock()
		return nil
	}
	p.unindexIdleLocked(slot)
	slot.inUse++
	p.wg.Add(1)
	evicted := p.trimIdleLocked()
	p.mu.Unlock()
	if len(evicted) > 0 {
		p.closeEvicted(evicted)
	}

	defer func() {
		p.releaseSlotRef(slot)
		p.wg.Done()
	}()

	resetTimeout := time.Duration(0)
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		resetTimeout = p.defaultTimeout
	}
	callCtx, cancel := p.deriveCallContext(ctx, resetTimeout)
	defer cancel()
	if err := slot.gate.acquire(callCtx); err != nil {
		return err
	}
	defer slot.gate.release()

	if slot.proc == nil {
		return nil
	}
	if p.slotStale(slot) {
		p.retire(slot)
		return nil
	}
	return p.resetOrRestart(callCtx, slot)
}

func (p *EphemeralPool) deriveTurnContext(ctx context.Context, req EphemeralRequest) (context.Context, context.CancelFunc) {
	timeout := req.Timeout
	if req.ResponseStartTimeout > 0 || req.InferenceTimeout > 0 {
		timeout = 0
	} else if timeout <= 0 {
		timeout = p.defaultTimeout
	}
	return p.deriveCallContext(ctx, timeout)
}

func (p *EphemeralPool) deriveCallContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	merged, cancelMerged := context.WithCancel(ctx)
	stop := context.AfterFunc(p.ctx, cancelMerged)
	if timeout > 0 {
		tCtx, cancelTimeout := context.WithTimeout(merged, timeout)
		return tCtx, func() {
			cancelTimeout()
			stop()
			cancelMerged()
		}
	}
	return merged, func() {
		stop()
		cancelMerged()
	}
}

func (s *ephemeralSlot) shouldReset(spec AcquireSpec) bool {
	switch spec.Mode {
	case PureOneShot:
		return s.turns > 0
	case BoundedRotation:
		maxTurns := spec.MaxTurns
		if maxTurns <= 0 {
			maxTurns = DefaultEphemeralMaxTurns
		}
		if s.turns >= maxTurns {
			return true
		}
		maxTokens := spec.MaxTokens
		if maxTokens > 0 && s.tokens >= maxTokens {
			return true
		}
		return false
	default:
		return s.turns > 0
	}
}

func (p *EphemeralPool) resetOrRestart(ctx context.Context, slot *ephemeralSlot) error {
	controls := slot.controls
	done := make(chan error, 1)
	go func() { done <- controls.resetConversation(ctx) }()
	select {
	case err := <-done:
		if err == nil {
			slot.didReset(p.maxStateSessions)
			return nil
		}
	case <-ctx.Done():
		slot.pendingControl = done
	}
	// Unsupported or failed resets force a clean start on this key.
	p.retire(slot)
	return ctx.Err()
}

func (s *ephemeralSlot) didReset(maxStateSessions int) {
	s.turns = 0
	s.tokens = 0
	s.resets++
	// Drain any buffered post-reset session id events without blocking so
	// isolated state-dir pruning preserves the newly opened session id.
	s.drainPendingEvents()
	if s.statePruner != nil && s.stateDir != "" && maxStateSessions > 0 && s.resets%maxStateSessions == 0 {
		s.statePruner.pruneEphemeralStateDir(s.stateDir, s.sessionID, maxStateSessions)
	}
}

// reclaimTurn owns slot.gate until the process is reset or retired.
func (p *EphemeralPool) reclaimTurn(slot *ephemeralSlot) {
	if slot.pendingSend != nil {
		// Cancellation can win the select with a completed Send. Only a
		// successful delivery allows Interrupt to expect a TurnEnd.
		select {
		case err := <-slot.pendingSend:
			slot.pendingSend = nil
			if err != nil {
				p.retire(slot)
				return
			}
		default:
			p.retire(slot)
			return
		}
	}
	ctx, cancel := context.WithTimeout(p.ctx, p.recoveryTimeout)
	defer cancel()
	proc, controls := slot.proc, slot.controls
	done := make(chan error, 1)
	go func() {
		if err := proc.Interrupt(); err != nil {
			done <- err
			return
		}
		// Reset is a between-turn operation (Claude's /clear in particular).
		// Consume the interrupted turn's boundary before resetting, so a late
		// TurnEnd cannot be mistaken for the reset or the next inference.
		for {
			select {
			case ev, ok := <-proc.Events():
				if !ok || ev.Fatal != nil || ev.ModelFailure != "" {
					done <- io.ErrClosedPipe
					return
				}
				if ev.TurnEnd {
					done <- controls.resetConversation(ctx)
					return
				}
			case <-ctx.Done():
				done <- ctx.Err()
				return
			}
		}
	}()
	select {
	case err := <-done:
		if err == nil && ctx.Err() == nil && !p.slotStale(slot) && slot.drainPendingEvents() == nil {
			slot.didReset(p.maxStateSessions)
			return
		}
	case <-ctx.Done():
		// Interrupt has no context parameter. Close must run concurrently
		// with the control, and cleanup must join both before deleting state.
		slot.pendingControl = done
	}
	p.retire(slot)
}

func (s *ephemeralSlot) drainPendingEvents() error {
	if s.proc == nil {
		return nil
	}
	events := s.proc.Events()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return io.ErrClosedPipe
			}
			if ev.Fatal != nil {
				return ev.Fatal
			}
			if ev.ModelFailure != "" {
				return errors.New(ev.ModelFailure)
			}
			if ev.SessionID != "" {
				s.sessionID = ev.SessionID
			}
		default:
			return nil
		}
	}
}

// SweepIdle evicts and closes all idle slots whose IdleTTL has elapsed and
// trims any excess idle slots beyond MaxIdleWarmSlots.
func (p *EphemeralPool) SweepIdle() int {
	now := p.now()
	var evicted []*ephemeralSlot
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0
	}
	for slot := p.idleIndex.head; slot != nil; {
		next := slot.idleNext
		if now.Sub(slot.lastUsed) >= slot.idleTTL {
			p.unindexIdleLocked(slot)
			delete(p.slots, slot.key)
			evicted = append(evicted, slot)
		}
		slot = next
	}
	if len(evicted) > 0 {
		p.wg.Add(len(evicted))
	}
	evicted = append(evicted, p.trimIdleLocked()...)
	p.mu.Unlock()

	waitEphemeralCleanup(p.closeEvicted(evicted), len(evicted), p.recoveryTimeout)
	return len(evicted)
}

// Close cancels calls and gives all processes a shared shutdown budget.
// Outstanding owners retain the scratch lease until the last cleanup finishes.
func (p *EphemeralPool) Close() error {
	deadline := time.Now().Add(p.shutdownTimeout)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	var idle []*ephemeralSlot
	for _, slot := range p.slots {
		if slot.inUse == 0 {
			idle = append(idle, slot)
		}
	}
	p.clearIdleLocked()
	// Active slots close independently on their last releaseSlotRef.
	p.slots = nil
	p.wg.Add(len(idle))
	p.mu.Unlock()

	p.cancel()
	if p.stopSweep != nil {
		close(p.stopSweep)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.closeEvicted(idle)
		if p.sweepDone != nil {
			<-p.sweepDone
		}
		p.wg.Wait()
		p.mu.Lock()
		p.scratchCwd = ""
		p.mu.Unlock()
		p.cleanupScratchNamespace()
	}()
	waitEphemeralCleanup(done, 1, time.Until(deadline))
	return nil
}

// decodeSingleJSON accepts exactly one complete JSON value.
func decodeSingleJSON(s string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var value, trailing any
	if dec.Decode(&value) != nil {
		return nil, false
	}
	return value, dec.Decode(&trailing) == io.EOF
}

// extractJSONReply prefers direct JSON, then a unique valid fenced block,
// then a unique balanced object or array in surrounding prose.
func extractJSONReply(reply string) (string, error) {
	s := strings.TrimSpace(reply)
	if _, ok := decodeSingleJSON(s); ok {
		return s, nil
	}
	var found string
	count := 0
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		n := len(line) - len(strings.TrimLeft(line, "`"))
		if n < 3 || strings.Contains(line[n:], "`") {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			close := strings.TrimSpace(lines[j])
			if len(close) < n || strings.Trim(close, "`") != "" {
				continue
			}
			body := strings.TrimSpace(strings.Join(lines[i+1:j], "\n"))
			if _, ok := decodeSingleJSON(body); ok {
				found = body
				count++
				if count > 1 {
					return "", ErrInvalidJSONResponse
				}
			}
			i = j
			break
		}
	}
	if count == 1 {
		return found, nil
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			if end, ok := findQuotedLiteralEnd(s, i); ok {
				i = end
				continue
			}
		}
		if s[i] != '{' && s[i] != '[' {
			continue
		}
		end, ok := findBalancedJSONSpan(s, i)
		if !ok {
			return "", ErrInvalidJSONResponse
		}
		candidate := s[i : end+1]
		if _, ok := decodeSingleJSON(candidate); ok {
			found = candidate
			count++
			if count > 1 {
				return "", ErrInvalidJSONResponse
			}
		}
		i = end
	}
	if count == 1 {
		return found, nil
	}
	return "", ErrInvalidJSONResponse
}

// findBalancedJSONSpan scans one top-level balanced {...} or [...] span
// starting at start while respecting JSON string literals and escapes.
func findBalancedJSONSpan(s string, start int) (int, bool) {
	var stack []byte
	quoted, escaped := false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) == 0 || stack[len(stack)-1] != c {
				return 0, false
			}
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return i, true
		}
	}
	return 0, false
}

// findQuotedLiteralEnd returns the inclusive closing quote index of a
// single-line quoted literal starting at start, unless an unmatched prose
// quote would swallow the start of a valid balanced JSON span extending past
// that closing quote.
func findQuotedLiteralEnd(s string, start int) (int, bool) {
	escaped := false
	end := -1
	for j := start + 1; j < len(s); j++ {
		c := s[j]
		if c == '\n' || c == '\r' {
			return 0, false
		}
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			end = j
			break
		}
	}
	if end < 0 {
		return 0, false
	}
	for k := start + 1; k < end; k++ {
		if s[k] != '{' && s[k] != '[' {
			continue
		}
		if spanEnd, ok := findBalancedJSONSpan(s, k); ok && spanEnd > end {
			if _, valid := decodeSingleJSON(s[k : spanEnd+1]); valid {
				return 0, false
			}
		}
	}
	return end, true
}

func validateResponseJSON(reply string, schema map[string]any) (string, error) {
	cleaned, err := extractJSONReply(reply)
	if err != nil {
		return "", err
	}
	value, ok := decodeSingleJSON(cleaned)
	if !ok {
		return "", ErrInvalidJSONResponse
	}
	if err := validateSchemaValue(value, schema, "$"); err != nil {
		return "", fmt.Errorf("%w: %v", ErrSchemaViolation, err)
	}
	return cleaned, nil
}

func validateSchemaValue(value any, schema map[string]any, path string) error {
	if schema == nil {
		return nil
	}
	if typ, ok := schema["type"]; ok {
		if err := validateSchemaType(value, typ, path); err != nil {
			return err
		}
	}
	if rawEnum, ok := schema["enum"].([]any); ok {
		matched := false
		for _, candidate := range rawEnum {
			if jsonValuesEqual(value, candidate) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: value %v is not in enum", path, value)
		}
	}
	if constVal, ok := schema["const"]; ok {
		if !jsonValuesEqual(value, constVal) {
			return fmt.Errorf("%s: value %v does not match const %v", path, value, constVal)
		}
	}
	switch v := value.(type) {
	case map[string]any:
		if reqs, ok := schema["required"].([]any); ok {
			for _, r := range reqs {
				name, _ := r.(string)
				if name != "" {
					if _, exists := v[name]; !exists {
						return fmt.Errorf("%s: missing required property %q", path, name)
					}
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, propVal := range v {
			if propSchema, exists := props[k]; exists {
				if sm, ok := propSchema.(map[string]any); ok {
					if err := validateSchemaValue(propVal, sm, path+"."+k); err != nil {
						return err
					}
				}
				continue
			}
			if addl, hasAddl := schema["additionalProperties"]; hasAddl {
				switch a := addl.(type) {
				case bool:
					if !a {
						return fmt.Errorf("%s: unexpected property %q", path, k)
					}
				case map[string]any:
					if err := validateSchemaValue(propVal, a, path+"."+k); err != nil {
						return err
					}
				}
			}
		}
	case []any:
		if minItems, ok := schemaNumber(schema["minItems"]); ok && float64(len(v)) < minItems {
			return fmt.Errorf("%s: array length %d < minItems %v", path, len(v), minItems)
		}
		if maxItems, ok := schemaNumber(schema["maxItems"]); ok && float64(len(v)) > maxItems {
			return fmt.Errorf("%s: array length %d > maxItems %v", path, len(v), maxItems)
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				if err := validateSchemaValue(item, itemSchema, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case string:
		if minLen, ok := schemaNumber(schema["minLength"]); ok && float64(len([]rune(v))) < minLen {
			return fmt.Errorf("%s: string length < minLength %v", path, minLen)
		}
		if maxLen, ok := schemaNumber(schema["maxLength"]); ok && float64(len([]rune(v))) > maxLen {
			return fmt.Errorf("%s: string length > maxLength %v", path, maxLen)
		}
	case json.Number:
		if n, err := v.Float64(); err == nil {
			if minVal, ok := schemaNumber(schema["minimum"]); ok && n < minVal {
				return fmt.Errorf("%s: value %v < minimum %v", path, n, minVal)
			}
			if maxVal, ok := schemaNumber(schema["maximum"]); ok && n > maxVal {
				return fmt.Errorf("%s: value %v > maximum %v", path, n, maxVal)
			}
		}
	}
	return nil
}

func validateSchemaType(value any, rawType any, path string) error {
	var allowed []string
	switch t := rawType.(type) {
	case string:
		allowed = []string{t}
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				allowed = append(allowed, s)
			}
		}
	default:
		return nil
	}
	for _, kind := range allowed {
		if matchesSchemaType(value, kind) {
			return nil
		}
	}
	return fmt.Errorf("%s: expected type %v", path, allowed)
}

func matchesSchemaType(value any, kind string) bool {
	switch kind {
	case "null":
		return value == nil
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		num, ok := value.(json.Number)
		if !ok {
			return false
		}
		f, err := num.Float64()
		return err == nil && math.Trunc(f) == f
	}
	return false
}

func schemaNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func jsonValuesEqual(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}
