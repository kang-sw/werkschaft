package wsdo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

const scriptName = "ws-do.js"

// Run validates the whole script before creating any host side effects, then
// executes it in a fresh VM. It joins its watchdog before returning. Invoke
// must honor its context: an interrupt cannot preempt arbitrary Go callbacks.
func Run(ctx context.Context, opts RunOptions) (result Result) {
	l := normalizeLimits(opts.Limits)
	start := l.Now()
	result.sanitize = opts.Sanitize
	defer func() {
		result.TotalMS = max(0, l.Now().Sub(start).Milliseconds())
		if result.Err != nil {
			if result.PrimaryErr == nil {
				result.PrimaryErr = result.Err
			}
			headerErr := result.Err
			if result.StaticRefused && len(result.StaticDiagnostics) > 0 {
				headerErr = fmt.Errorf("static validation failed (%d issue(s))", len(result.StaticDiagnostics))
			}
			if result.SplitBaseRefusal != "" {
				// A typed split-base refusal that escaped as the primary
				// failure surfaces verbatim: no error header, no line
				// diagnostic, no trace, and no whitespace normalization.
				result.Formatted = result.SplitBaseRefusal
			} else {
				result.Formatted = formatError(headerErr, result.SecondaryFinallyErr, result.StaticDiagnostics, result.Trace, result.TotalMS, l, opts.Sanitize)
			}
		} else {
			result.Formatted = formatSuccessSpill(result.Value, result.HasValue, result.Trace, result.TotalMS, l, retainTrace(result, opts.Trace), nil, opts.Sanitize)
		}
	}()
	total := 0
	var blobError string
	if len(opts.Blobs) > l.MaxBlobEntries {
		blobError = fmt.Sprintf("blob entry count exceeds %d limit", l.MaxBlobEntries)
	}
	for key, value := range opts.Blobs {
		if len(key) == 0 || len(key) > l.MaxBlobKeyBytes {
			blobError = fmt.Sprintf("blob key must be non-empty and at most %d bytes", l.MaxBlobKeyBytes)
		}
		if len(value) > l.MaxBlobBytes {
			blobError = fmt.Sprintf("blob value exceeds %d byte limit", l.MaxBlobBytes)
		}
		total += len(key) + len(value)
		if total > l.MaxBlobTotalBytes {
			blobError = fmt.Sprintf("blob total exceeds %d byte limit", l.MaxBlobTotalBytes)
			break
		}
	}
	if blobError != "" {
		result.StaticRefused = true
		result.StaticDiagnostics = []Diagnostic{{Line: 1, Message: blobError}}
		result.Err = validationError(result.StaticDiagnostics)
		return
	}
	paths := make(map[string]bool, len(opts.ToolPaths))
	for _, path := range opts.ToolPaths {
		paths[path] = true
	}
	// Recursive ws.do/ws.call sites never reach this check: Validate owns
	// that refusal. An unknown path short-circuits the caller's StaticCheck
	// so its policy layer cannot emit a second unknown-tool diagnostic.
	check := func(site ToolCallSite) []Diagnostic {
		if !paths[site.Path] {
			return []Diagnostic{{Message: "unknown tool: " + site.Path}}
		}
		if opts.StaticCheck != nil {
			return opts.StaticCheck(site)
		}
		return nil
	}
	script, diagnostics, err := Validate(opts.Code, check, l)
	if err == nil {
		for _, site := range script.Calls {
			if site.Path == "blob" && site.LiteralProps != nil {
				key := site.LiteralProps["key"].(string)
				if _, ok := opts.Blobs[key]; !ok {
					diagnostics = append(diagnostics, Diagnostic{Line: site.Line, Message: "blob not found: " + key})
				}
			}
			if isStatePath(site.Path) {
				if message := statePermission(opts.StateBridge, site.Path); message != "" {
					diagnostics = append(diagnostics, Diagnostic{Line: site.Line, Message: message})
				}
			}
		}
	}
	if err != nil || len(diagnostics) != 0 {
		result.StaticRefused, result.StaticDiagnostics = true, diagnostics
		if err == nil {
			err = validationError(diagnostics)
		}
		result.Err = err
		return
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(l.MaxCallStack)
	if err := harden(vm, l); err != nil {
		result.Err = fmt.Errorf("sandbox initialization: %w", err)
		return
	}
	s := newRunState(ctx, vm, l)
	if opts.confirmHeapGC != nil {
		s.heapConfirmGC = opts.confirmHeapGC
	} else if isRealHeapSampler(l.ReadHeapObjects) {
		s.heapConfirmGC = runtime.GC
	}
	defer s.close()
	bridge := &hostBridge{vm: vm, state: s, invoke: opts.Invoke, result: &result, stateBridge: opts.StateBridge, blobs: opts.Blobs}
	if err := bridge.bind(opts.ToolPaths); err != nil {
		result.Err = err
		return
	}
	// Compile the validated AST, rather than parsing again through RunScript:
	// Goja's default parser can read source-map URLs from the filesystem.
	executable, _, err := executionProgram(script)
	if err != nil {
		result.Err = mapRuntimeError(err)
		return
	}
	program, err := goja.CompileAST(executable, true)
	if err != nil {
		result.Err = mapRuntimeError(err)
		return
	}
	entry, err := vm.RunProgram(program)
	var value goja.Value
	if err == nil {
		fn, ok := goja.AssertFunction(entry)
		if !ok {
			result.Err = errors.New("sandbox wrapper is not callable")
			return
		}
		hook := vm.ToValue(bridge.completion)
		s.start()
		value, err = fn(goja.Undefined(), hook)
	}
	if err != nil {
		result.Err = mapRuntimeError(err)
	} else if p, ok := value.Export().(*goja.Promise); !ok {
		result.Err = errors.New("sandbox wrapper did not return a promise")
	} else {
		switch p.State() {
		case goja.PromiseStatePending:
			result.Err = errors.New("unsettled promise: ws/do has no async event loop or timers")
		case goja.PromiseStateRejected:
			result.Err = bridge.errorFor(p.Result())
			bridge.preservePrimary(p.Result())
			result.SplitBaseRefusal = bridge.splitTextFor(p.Result())
		case goja.PromiseStateFulfilled:
			if !goja.IsUndefined(p.Result()) {
				result.HasValue = true
				result.Value, result.Err = exportJSON(vm, p.Result())
			}
		}
	}
	s.mu.Lock()
	if !s.cleanup {
		budget := s.mainBudgetLocked(false)
		if s.completedPastSoft {
			budget = s.terminalBudgetLocked()
		}
		if budget != nil {
			s.beginCleanupLocked(budget)
		}
	}
	unmaskable := s.unmaskable
	s.mu.Unlock()
	if unmaskable != nil {
		if result.Err == nil {
			result.Err = unmaskable
		} else if !strings.Contains(result.Err.Error(), unmaskable.Error()) {
			result.Err = errors.Join(result.Err, unmaskable)
		}
	}
	return
}

// runState is shared only with the watchdog and optional approval callbacks.
// Goja itself is exclusively accessed on the execution goroutine except for
// Interrupt, which Goja explicitly makes safe for concurrent use.
type runState struct {
	mu                                                   sync.Mutex
	vm                                                   *goja.Runtime
	l                                                    Limits
	ctx, mainCtx, cleanupCtx                             context.Context
	mainCancel, cleanupCancel                            context.CancelFunc
	origin, pausedAt, cpuStart, heapSampleAt, lastHeapGC time.Time
	paused                                               time.Duration
	pauseDepth                                           int
	jsActive, cleanup                                    bool
	completedPastSoft                                    bool
	mainCalls, cleanupCalls                              int
	mainStateOps, cleanupStateOps                        int
	cleanupStart, hardCeiling                            time.Duration
	heapBaseline                                         uint64
	jsEpoch                                              uint64
	heapConfirmGC                                        func()
	unmaskable                                           error
	boundaryErr                                          error
	stop, joined                                         chan struct{}
}

func newRunState(ctx context.Context, vm *goja.Runtime, l Limits) *runState {
	mainCtx, cancel := context.WithCancel(ctx)
	return &runState{vm: vm, l: l, ctx: ctx, mainCtx: mainCtx, mainCancel: cancel,
		origin: l.Now(), hardCeiling: l.HardDeadline}
}

func (s *runState) elapsedLocked() time.Duration {
	now := s.l.Now()
	if s.pauseDepth > 0 {
		now = s.pausedAt
	}
	return max(0, now.Sub(s.origin)-s.paused)
}

func (s *runState) pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pauseDepth == 0 {
		s.pausedAt = s.l.Now()
	}
	s.pauseDepth++
}

func (s *runState) resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pauseDepth > 0 {
		s.pauseDepth--
		if s.pauseDepth == 0 {
			s.paused += s.l.Now().Sub(s.pausedAt)
		}
	}
}

func (s *runState) beginCleanupLocked(err error) {
	if s.unmaskable == nil {
		s.unmaskable = err
	}
	if s.cleanup {
		return
	}
	s.cleanup = true
	s.cleanupStart = s.elapsedLocked()
	s.hardCeiling = min(s.hardCeiling, s.cleanupStart+s.l.CleanupGrace)
	s.cleanupCtx, s.cleanupCancel = context.WithTimeout(context.WithoutCancel(s.ctx), s.l.CleanupGrace)
}

func (s *runState) mainBudgetLocked(includeCap bool) error {
	if err := s.terminalBudgetLocked(); err != nil {
		return err
	}
	if s.elapsedLocked() >= s.l.SoftDeadline {
		return errors.New("script soft deadline exceeded")
	}
	if includeCap && s.mainCalls >= s.l.MaxMainCalls {
		return fmt.Errorf("main tool call limit exceeded (%d); split work across multiple ws/do calls", s.l.MaxMainCalls)
	}
	return nil
}

// terminalBudgetLocked excludes the soft launch boundary: a completed successful
// call may return its value, but cancellation and the hard ceiling still apply.
func (s *runState) terminalBudgetLocked() error {
	if err := s.ctx.Err(); err != nil {
		return fmt.Errorf("script cancelled: %w", err)
	}
	if s.elapsedLocked() >= s.hardCeiling {
		return errors.New("script hard deadline exceeded")
	}
	return nil
}

func (s *runState) enterHost() { s.mu.Lock(); s.jsActive = false; s.mu.Unlock() }

func isRealHeapSampler(fn func() uint64) bool {
	return fn != nil && reflect.ValueOf(fn).Pointer() == reflect.ValueOf(readHeapObjects).Pointer()
}

func (s *runState) leaveHost() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cpuStart, s.heapSampleAt = time.Now(), time.Now()
	s.heapBaseline = s.l.ReadHeapObjects()
	s.jsEpoch++
	s.jsActive = true
}

func (s *runState) start() {
	s.stop, s.joined = make(chan struct{}), make(chan struct{})
	s.origin = s.l.Now()
	s.leaveHost()
	go s.watch()
}

func (s *runState) close() {
	if s.stop != nil {
		close(s.stop)
		<-s.joined
	}
	s.mainCancel()
	if s.cleanupCancel != nil {
		s.cleanupCancel()
	}
}

func (s *runState) watch() {
	defer close(s.joined)
	interval := max(time.Microsecond, min(s.l.HeapSamplePeriod, s.l.CPUSliceLimit/4, 25*time.Millisecond))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	cancelled := s.ctx.Done()
	gcCooldown := s.l.HeapSamplePeriod * 5
	for {
		select {
		case <-s.stop:
			return
		case <-cancelled:
			s.mu.Lock()
			if !s.cleanup {
				s.boundaryErr = fmt.Errorf("script cancelled: %w", s.ctx.Err())
				s.beginCleanupLocked(s.boundaryErr)
			}
			s.mu.Unlock()
			cancelled = nil
		case <-ticker.C:
			s.mu.Lock()
			reason, needGC, epoch := s.sampleWatchdogLocked(time.Now(), false, gcCooldown)
			if needGC {
				gc := s.heapConfirmGC
				s.mu.Unlock()
				// Confirm pre-GC spikes outside s.mu so host boundary calls and
				// approval pauses do not block during runtime.GC.
				gc()
				select {
				case <-s.stop:
					return
				default:
				}
				s.mu.Lock()
				now := time.Now()
				s.lastHeapGC = now
				postGC := s.jsActive && s.jsEpoch == epoch
				reason, _, _ = s.sampleWatchdogLocked(now, postGC, gcCooldown)
			}
			if reason != "" {
				s.vm.Interrupt(reason)
				s.mainCancel()
				if s.cleanupCancel != nil {
					s.cleanupCancel()
				}
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
		}
	}
}

func (s *runState) sampleWatchdogLocked(now time.Time, postGC bool, gcCooldown time.Duration) (string, bool, uint64) {
	if !s.cleanup && s.elapsedLocked() >= s.l.SoftDeadline {
		// Cancel cooperating calls, but let the bridge distinguish a failed
		// call from a successful result that must remain available to JS.
		s.mainCancel()
	}
	var deadlineReason string
	if s.elapsedLocked() >= s.hardCeiling {
		deadlineReason = "script hard deadline exceeded"
	}
	if s.cleanup && s.cleanupCtx.Err() != nil {
		deadlineReason = "script cleanup grace deadline exceeded"
	}
	if !s.jsActive {
		return deadlineReason, false, s.jsEpoch
	}
	var cpuReason string
	if now.Sub(s.cpuStart) >= s.l.CPUSliceLimit {
		cpuReason = fmt.Sprintf("pure-JS CPU slice limit exceeded (%s)", s.l.CPUSliceLimit)
	}
	if postGC || now.Sub(s.heapSampleAt) >= s.l.HeapSamplePeriod {
		heap := s.l.ReadHeapObjects()
		s.heapSampleAt = now
		if heap < s.heapBaseline {
			// Lowering a stale pre-GC baseline to the true live floor avoids hiding
			// real leaks without weakening sawtooth tolerance.
			s.heapBaseline = heap
		} else if heap-s.heapBaseline > s.l.HeapGrowthLimit {
			if s.heapConfirmGC == nil || postGC {
				return "script memory growth limit exceeded", false, s.jsEpoch
			}
			if cpuReason == "" && deadlineReason == "" && (s.lastHeapGC.IsZero() || now.Sub(s.lastHeapGC) >= gcCooldown) {
				return "", true, s.jsEpoch
			}
		}
	}
	if cpuReason != "" {
		return cpuReason, false, s.jsEpoch
	}
	return deadlineReason, false, s.jsEpoch
}

type hostFailure struct {
	err   error
	value goja.Value
	// split is the exact typed split-base refusal text when this failure
	// carries one (see CallResult.SplitBaseRefusal); empty otherwise.
	split string
}

type hostBridge struct {
	blobs                   map[string]string
	stateBridge             StateBridge
	inStateUpdate           int
	objectProto, arrayProto *goja.Object
	wsObject                *goja.Object
	ownSymbols, hasOwn      goja.Callable
	vm                      *goja.Runtime
	state                   *runState
	invoke                  InvokeFunc
	result                  *Result
	failures                []hostFailure
	pending                 map[*goja.Object]completionError
	masked                  []completionError
}

type completionError struct {
	value              goja.Value
	primary, secondary error
	// split mirrors the primary failure's typed split-base refusal text.
	split string
}

func (b *hostBridge) bind(paths []string) error {
	root := b.vm.NewObject()
	getter := b.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		key, ok := call.Argument(0).Export().(string)
		if !ok {
			panic(jsError(b.vm, "Error", "blob not found: key must be a string"))
		}
		value, found := b.blobs[key]
		if !found {
			panic(jsError(b.vm, "Error", "blob not found: "+key))
		}
		return b.vm.ToValue(value)
	})
	if err := root.DefineDataProperty("blob", getter, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
		return err
	}
	b.wsObject = root
	namespaces := map[string]*goja.Object{"": root}
	// Shallower paths bind first, so a tool that is also a namespace (curl and
	// curl.list) exists as a function before its children attach, whatever
	// order the caller listed them in.
	paths = slices.Clone(paths)
	slices.SortStableFunc(paths, func(x, y string) int { return strings.Count(x, ".") - strings.Count(y, ".") })
	tools := map[string]*goja.Object{}
	for _, path := range paths {
		parts := strings.Split(path, ".")
		if parts[0] == StateScopeLocal || parts[0] == StateScopeGlobal {
			return fmt.Errorf("conflicting reserved state tool path: %s", path)
		}
		parent := root
		for i, part := range parts {
			if part == "" || part == "__proto__" || part == "constructor" || part == "prototype" {
				return fmt.Errorf("invalid tool path: %s", path)
			}
			prefix := strings.Join(parts[:i+1], ".")
			if i == len(parts)-1 {
				if b.occupied(parent, part) {
					return fmt.Errorf("conflicting tool path: %s", path)
				}
				fn := b.vm.ToValue(func(call goja.FunctionCall) goja.Value { return b.call(path, call) }).ToObject(b.vm)
				tools[path] = fn
				if err := parent.DefineDataProperty(part, fn, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
					return err
				}
			} else {
				next := namespaces[prefix]
				if next == nil && tools[prefix] != nil {
					// The callable becomes a namespace and is frozen with the rest.
					next = tools[prefix]
					namespaces[prefix] = next
				}
				if next == nil {
					if b.occupied(parent, part) {
						return fmt.Errorf("conflicting tool path: %s", path)
					}
					next = b.vm.NewObject()
					namespaces[prefix] = next
					if err := parent.DefineDataProperty(part, next, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
						return err
					}
				}
				parent = next
			}
		}
	}
	if err := b.bindState(root, namespaces); err != nil {
		return err
	}
	freeze, _ := goja.AssertFunction(b.vm.Get("Object").ToObject(b.vm).Get("freeze"))
	for _, obj := range namespaces {
		if _, err := freeze(goja.Undefined(), obj); err != nil {
			return err
		}
	}
	return b.vm.GlobalObject().DefineDataProperty("ws", root, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE)
}

// occupied reports whether name already resolves on obj, own or inherited.
// Function objects inherit accessors that throw on read; those count as taken.
func (b *hostBridge) occupied(obj *goja.Object, name string) bool {
	var old goja.Value
	if exception := b.vm.Try(func() { old = obj.Get(name) }); exception != nil {
		return true
	}
	return old != nil && !goja.IsUndefined(old)
}

func userFrame(stack []goja.StackFrame) (int, int) {
	for _, frame := range stack {
		if frame.SrcName() == scriptName {
			pos := frame.Position()
			return max(1, pos.Line-1), pos.Column
		}
	}
	return 1, 1
}

func (b *hostBridge) throw(err error, line int) {
	// The JS exception carries the exact catchable message; for an
	// ArgumentError that is Message (schema-bearing), never Problem. The
	// wrapped Go error retained in failures still reports only Problem, so
	// uncaught/cleanup formatting stays schema-free in its primary lines
	// while FormatError recovers the schema from the wrapped ArgumentError.
	message := err.Error()
	var argErr *ArgumentError
	if errors.As(err, &argErr) && argErr.Message != "" {
		message = argErr.Message
	}
	v := jsError(b.vm, "Error", message)
	b.failures = append(b.failures, hostFailure{err: fmt.Errorf("L%d: %w", line, err), value: v})
	panic(v)
}

// throwSplit is throw for a typed split-base refusal: the JS Error message
// stays the exact refusal text (catchable verbatim in script), and the
// failure records the refusal so an uncaught escape can surface it
// verbatim at the Run boundary.
func (b *hostBridge) throwSplit(err error, line int, split string) {
	v := jsError(b.vm, "Error", err.Error())
	b.failures = append(b.failures, hostFailure{err: fmt.Errorf("L%d: %w", line, err), value: v, split: split})
	panic(v)
}

// splitTextFor returns the typed split-base refusal text recorded for a
// JS error value (masked primary first, then host failures), or "" when
// the value carries none. Identity is by JS value, never by message text.
func (b *hostBridge) splitTextFor(value goja.Value) string {
	for i := len(b.masked) - 1; i >= 0; i-- {
		if b.masked[i].value.SameAs(value) {
			return b.masked[i].split
		}
	}
	for i := len(b.failures) - 1; i >= 0; i-- {
		if b.failures[i].value.SameAs(value) {
			return b.failures[i].split
		}
	}
	return ""
}

func (b *hostBridge) call(path string, call goja.FunctionCall) goja.Value {
	s := b.state
	s.enterHost()
	defer s.leaveHost()
	stack := b.vm.CaptureCallStack(0, nil)
	line, _ := userFrame(stack)
	if b.inStateUpdate > 0 {
		b.throw(errors.New("nested ws.* calls are forbidden inside ws.global.update"), line)
	}
	s.mu.Lock()
	if s.boundaryErr != nil {
		err := s.boundaryErr
		s.boundaryErr = nil
		s.mu.Unlock()
		b.throw(err, line)
	}
	if !s.cleanup {
		if err := s.mainBudgetLocked(true); err != nil {
			s.beginCleanupLocked(err)
			s.mu.Unlock()
			b.throw(err, line)
		}
	}
	if s.cleanup {
		var err error
		if s.cleanupCalls >= s.l.MaxCleanupCalls {
			err = fmt.Errorf("cleanup tool call limit exceeded (%d); split work across multiple ws/do calls", s.l.MaxCleanupCalls)
		}
		if s.cleanupCtx.Err() != nil || s.elapsedLocked()-s.cleanupStart >= s.l.CleanupGrace {
			err = errors.New("cleanup grace deadline exceeded")
		}
		if err != nil {
			s.mu.Unlock()
			b.throw(err, line)
		}
	}
	cleanup := s.cleanup
	invokeCtx := s.mainCtx
	if cleanup {
		invokeCtx = s.cleanupCtx
	}
	s.mu.Unlock()
	args := map[string]any{}
	if len(call.Arguments) > 1 {
		panic(b.vm.NewTypeError("ws tools accept zero arguments or one object"))
	}
	if len(call.Arguments) == 1 && !goja.IsUndefined(call.Argument(0)) {
		obj, ok := call.Argument(0).(*goja.Object)
		if !ok || obj.ClassName() == "Array" || obj.ClassName() == "Function" {
			panic(b.vm.NewTypeError("ws tool argument must be an object"))
		}
		// Getters and toJSON run user bytecode inside serialization, so their
		// execution must remain subject to CPU and heap-growth limits.
		s.leaveHost()
		value, err := stringify(b.vm, obj)
		s.enterHost()
		if err != nil {
			panic(err)
		}
		if goja.IsUndefined(value) {
			panic(b.vm.NewTypeError("ws tool argument must serialize to an object"))
		}
		data := value.String()
		if len(data) > s.l.MaxInnerArgBytes {
			panic(jsError(b.vm, "RangeError", "inner tool argument exceeds byte limit"))
		}
		if err := json.Unmarshal([]byte(data), &args); err != nil || args == nil {
			panic(b.vm.NewTypeError("ws tool argument must serialize to an object"))
		}
	}
	s.mu.Lock()
	// A toJSON/getter may itself have called another tool or crossed a wall
	// boundary. Recheck immediately before dispatch, without donating a main
	// call already in progress to the cleanup budget.
	if !cleanup {
		budget := s.mainBudgetLocked(true)
		if s.cleanup && budget == nil {
			budget = s.unmaskable
		}
		if budget != nil {
			s.beginCleanupLocked(budget)
			s.boundaryErr = nil
			s.mu.Unlock()
			b.throw(budget, line)
		}
	}
	if cleanup {
		if s.cleanupCalls >= s.l.MaxCleanupCalls || s.cleanupCtx.Err() != nil || s.elapsedLocked()-s.cleanupStart >= s.l.CleanupGrace {
			s.mu.Unlock()
			b.throw(errors.New("cleanup budget exhausted"), line)
		}
		s.cleanupCalls++
	} else {
		s.mainCalls++
	}
	remainingBudget := max(0, s.l.SoftDeadline-s.elapsedLocked())
	if cleanup {
		remainingBudget = max(0, s.l.CleanupGrace-(s.elapsedLocked()-s.cleanupStart))
	}
	s.mu.Unlock()
	step := len(b.result.Trace) + 1
	start := s.l.Now()
	var res CallResult
	if b.invoke == nil {
		res.Err = errors.New("tool dispatcher unavailable")
	} else {
		res = b.invoke(invokeCtx, CallRequest{Path: path, Args: args, Line: line, Step: step, Finally: cleanup, HasBudget: true, RemainingBudget: remainingBudget, PauseTimer: s.pause, ResumeTimer: s.resume})
	}
	duration := max(0, s.l.Now().Sub(start).Milliseconds())
	entry := TraceEntry{Step: step, Line: line, Tool: path, OK: res.Err == nil, Finally: cleanup, HasWarning: res.HasWarning, DurationMS: duration, Summary: res.Summary}
	if res.Err != nil && entry.Summary == "" {
		entry.Summary = res.Err.Error()
	}
	b.result.Trace = append(b.result.Trace, entry)
	s.mu.Lock()
	var budget error
	if !cleanup {
		if res.Err != nil {
			budget = s.mainBudgetLocked(true)
		} else {
			budget = s.terminalBudgetLocked()
			if budget == nil && s.elapsedLocked() >= s.l.SoftDeadline {
				s.completedPastSoft = true
			}
		}
		if budget != nil {
			s.beginCleanupLocked(budget)
			s.boundaryErr = nil
		}
	}
	s.mu.Unlock()
	if res.Err != nil {
		if res.SplitBaseRefusal != "" {
			b.throwSplit(res.Err, line, res.SplitBaseRefusal)
		}
		b.throw(res.Err, line)
	}
	if budget != nil {
		b.throw(budget, line)
	}
	return toNativeJSValue(b.vm, res.Value)
}

// completion is a private lexical callback inserted only after validation.
// Tokens identify dynamic try activations, so recursion and repeated iterations
// cannot confuse an old recovered error with a currently unwinding completion.
func (b *hostBridge) completion(call goja.FunctionCall) goja.Value {
	token, ok := call.Argument(0).(*goja.Object)
	if !ok {
		panic(b.vm.NewTypeError("invalid completion token"))
	}
	if b.pending == nil {
		b.pending = make(map[*goja.Object]completionError)
	}
	switch call.Argument(1).ToInteger() {
	case 0:
		value := call.Argument(2)
		b.pending[token] = completionError{value: value, primary: b.errorFor(value), split: b.splitTextFor(value)}
	case 1, 3:
		delete(b.pending, token)
	case 2:
		value := call.Argument(2)
		if pending, ok := b.pending[token]; ok && !pending.value.SameAs(value) {
			b.masked = append(b.masked, completionError{value: value, primary: pending.primary, secondary: b.errorFor(value), split: pending.split})
		}
	}
	return goja.Undefined()
}

func (b *hostBridge) errorFor(value goja.Value) error {
	for i := len(b.masked) - 1; i >= 0; i-- {
		if b.masked[i].value.SameAs(value) {
			return b.masked[i].primary
		}
	}
	for i := len(b.failures) - 1; i >= 0; i-- {
		if b.failures[i].value.SameAs(value) {
			return b.failures[i].err
		}
	}
	err := rejectedError(b.vm, value)
	if _, object := value.(*goja.Object); !object {
		line, _ := userFrame(b.vm.CaptureCallStack(0, nil))
		err = fmt.Errorf("L%d: %w", line, err)
	}
	return err
}

func (b *hostBridge) preservePrimary(rejected goja.Value) {
	for i := len(b.masked) - 1; i >= 0; i-- {
		if b.masked[i].value.SameAs(rejected) {
			failure := b.masked[i]
			b.result.PrimaryErr, b.result.SecondaryFinallyErr, b.result.Err = failure.primary, failure.secondary, failure.primary
			return
		}
	}
}

func jsError(vm *goja.Runtime, name, message string) *goja.Object {
	v, err := vm.New(vm.Get(name), vm.ToValue(message))
	if err != nil {
		panic(err)
	}
	return v
}

func stringify(vm *goja.Runtime, value goja.Value) (goja.Value, error) {
	fn, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	return fn(goja.Undefined(), value)
}

func exportJSON(vm *goja.Runtime, value goja.Value) (any, error) {
	encoded, err := stringify(vm, value)
	if err != nil {
		return nil, mapRuntimeError(err)
	}
	if goja.IsUndefined(encoded) {
		return nil, errors.New("return value is not JSON-compatible")
	}
	var result any
	err = json.Unmarshal([]byte(encoded.String()), &result)
	return result, err
}

var runtimePosition = regexp.MustCompile(`ws-do\.js:(\d+)(?::\d+)?`)

func mappedStack(text string) string {
	return runtimePosition.ReplaceAllStringFunc(text, func(pos string) string {
		m := runtimePosition.FindStringSubmatch(pos)
		n, _ := strconv.Atoi(m[1])
		return fmt.Sprintf("L%d", max(1, n-1))
	})
}

func mapRuntimeError(err error) error {
	var overflow *goja.StackOverflowError
	if errors.As(err, &overflow) {
		return fmt.Errorf("maximum JavaScript call stack size exceeded: %s", mappedStack(err.Error()))
	}
	return errors.New(mappedStack(err.Error()))
}

func rejectedError(vm *goja.Runtime, value goja.Value) (retErr error) {
	if value == nil || goja.IsUndefined(value) {
		return errors.New("undefined")
	}
	if goja.IsNull(value) {
		return errors.New("null")
	}
	const fallback = "script rejected with an unreadable error"
	defer func() {
		if r := recover(); r != nil {
			if intr, ok := r.(*goja.InterruptedError); ok {
				retErr = mapRuntimeError(intr)
				return
			}
			retErr = errors.New(fallback)
		}
	}()
	message := fallback
	exception := vm.Try(func() {
		if obj, ok := value.(*goja.Object); ok {
			if stack := obj.Get("stack"); stack != nil && !goja.IsUndefined(stack) {
				message = stack.String()
				return
			}
		}
		message = value.String()
	})
	if exception != nil {
		return errors.New(fallback)
	}
	return errors.New(mappedStack(message))
}

// harden installs guards before freezing intrinsics. The closure keeps native
// constructors, the built-in split, and the Go UTF-8 byte counter and native
// split helpers private; no user-accessible property retains an unguarded Array
// or helper reference.
func harden(vm *goja.Runtime, l Limits) error {
	l = normalizeLimits(l)
	maxArrayLen := max(0, l.MaxArrayLen)
	maxStringBytes := max(0, l.MaxStringBytes)
	utf8Bytes := func(call goja.FunctionCall) goja.Value {
		arg := call.Argument(0)
		gs, ok := arg.(goja.String)
		if !ok {
			gs = arg.ToString().(goja.String)
		}
		n, within := utf8ByteCount(gs, maxStringBytes)
		if !within {
			return vm.ToValue(-1)
		}
		return vm.ToValue(n)
	}
	emptyStr := vm.ToValue("")
	// nativeSplit is called only by the split wrapper in hardeningScript, as
	// (receiver, separator, limit) with a non-empty primitive string separator
	// and an undefined or primitive number limit.
	nativeSplit := func(call goja.FunctionCall) goja.Value {
		s, sok := call.Argument(0).(goja.String)
		sep, sepok := call.Argument(1).(goja.String)
		if !sok || !sepok || sep.Length() == 0 {
			panic(vm.NewTypeError("invalid native split arguments"))
		}
		limit := uint32(math.MaxUint32)
		if v := call.Argument(2); !goja.IsUndefined(v) {
			limit = ecToUint32(v.ToFloat())
		}
		if limit == 0 {
			return vm.NewArray()
		}
		return vm.NewArray(splitGojaString(s, sep, limit, emptyStr)...)
	}
	fnVal, err := vm.RunScript("ws-hardening.js", hardeningScript)
	if err != nil {
		return err
	}
	fn, ok := goja.AssertFunction(fnVal)
	if !ok {
		return errors.New("hardening initializer is not callable")
	}
	_, err = fn(vm.GlobalObject(), vm.ToValue(maxArrayLen), vm.ToValue(maxStringBytes), vm.ToValue(utf8Bytes), vm.ToValue(nativeSplit))
	return err
}

func utf8ByteCount(s goja.String, maxBytes int) (int, bool) {
	n := s.Length()
	if n > maxBytes {
		return 0, false
	}
	total := 0
	for i := 0; i < n; i++ {
		c := s.CharAt(i)
		switch {
		case c < 0x80:
			total++
		case c < 0x800:
			total += 2
		case c >= 0xd800 && c <= 0xdbff && i+1 < n:
			if c2 := s.CharAt(i + 1); c2 >= 0xdc00 && c2 <= 0xdfff {
				total += 4
				i++
			} else {
				total += 3
			}
		default:
			total += 3
		}
		if total > maxBytes {
			return 0, false
		}
	}
	return total, true
}

// ecToUint32 is the ECMAScript ToUint32 conversion of a Number.
func ecToUint32(f float64) uint32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	m := math.Mod(math.Trunc(f), 4294967296.0)
	if m < 0 {
		m += 4294967296.0
	}
	return uint32(m)
}

// splitGojaString splits s on the non-empty separator sep into at most limit
// (non-zero) pieces, matching UTF-16 code units. It never converts s or sep to
// a Go string, which would cost several times their size for non-ASCII text and
// replace lone surrogates.
func splitGojaString(s, sep goja.String, limit uint32, emptyStr goja.Value) []any {
	sLen, sepLen := s.Length(), sep.Length()
	if sLen < sepLen {
		return []any{s}
	}
	var parts []any
	start := 0
	// emit appends s[start:end] and reports whether limit is reached.
	emit := func(end int) bool {
		if start == end {
			parts = append(parts, emptyStr)
		} else {
			parts = append(parts, s.Substring(start, end))
		}
		return uint64(len(parts)) == uint64(limit)
	}
	if sepLen == 1 {
		c0 := sep.CharAt(0)
		for i := 0; i < sLen; i++ {
			if s.CharAt(i) != c0 {
				continue
			}
			if emit(i) {
				return parts
			}
			start = i + 1
		}
	} else {
		// Knuth-Morris-Pratt keeps the worst case at O(sLen + sepLen).
		var patBuf [16]uint16
		var lpsBuf [16]int
		pat, lps := patBuf[:], lpsBuf[:]
		if sepLen > len(patBuf) {
			pat, lps = make([]uint16, sepLen), make([]int, sepLen)
		}
		pat, lps = pat[:sepLen], lps[:sepLen]
		for i := range pat {
			pat[i] = sep.CharAt(i)
		}
		for i, k := 1, 0; i < sepLen; i++ {
			for k > 0 && pat[i] != pat[k] {
				k = lps[k-1]
			}
			if pat[i] == pat[k] {
				k++
			}
			lps[i] = k
		}
		for i, j := 0, 0; i < sLen; i++ {
			if j == 0 && i > sLen-sepLen {
				break
			}
			c := s.CharAt(i)
			for j > 0 && c != pat[j] {
				j = lps[j-1]
			}
			if c == pat[j] {
				j++
			}
			if j < sepLen {
				continue
			}
			if emit(i + 1 - sepLen) {
				return parts
			}
			start, j = i+1, 0
		}
	}
	if parts == nil {
		return []any{s}
	}
	emit(sLen)
	return parts
}

const hardeningScript = `(function(Amax,Smax,utf8Bytes,nativeSplit){
'use strict';
const G=this, A=Array, O=Object, F=Function, SP=String.prototype, AP=A.prototype, origJoin=AP.join, origSplit=SP.split;
const define=O.defineProperty, freeze=O.freeze, getProto=O.getPrototypeOf;
function deny(){throw new TypeError('dynamic code construction is forbidden');}
function range(){throw new RangeError('sandbox allocation limit exceeded');}
function integer(v){let n=Number(v);return Number.isNaN(n)||n===0?0:Math.trunc(n);}
function length(v){return Math.min(Math.max(integer(v),0),9007199254740991);}
function arrayLength(v){let n=length(v);if(n>Amax)range();return n;}
function bytes(s){const n=utf8Bytes(s);if(n<0)range();return n;}
function str(v){if(v===null||v===undefined)throw new TypeError('null string receiver');return String(v);}
function install(obj,key,fn){define(obj,key,{value:fn,writable:false,configurable:false});}
// Goja currently has no generator syntax. Probe trusted literals so engines
// that add those intrinsics also lose their constructor escape hatches.
const fps=[F.prototype,getProto(async function(){})];
for(const source of ['(function*(){})','(async function*(){})']){
 try{const fn=(0,eval)(source);fps.push(getProto(fn));if(fn.prototype)fps.push(getProto(fn.prototype));}catch(e){}
}
for(const p of fps){if(p&&O.prototype.hasOwnProperty.call(p,'constructor'))install(p,'constructor',deny);}
function GuardedArray(...args){
 if(args.length===1&&typeof args[0]==='number') {if(args[0]>Amax)range();}
 else if(args.length>Amax)range();
 return A(...args);
}
GuardedArray.prototype=AP;
install(AP,'constructor',GuardedArray);
install(GuardedArray,'isArray',A.isArray);
install(GuardedArray,'of',function(...items){if(items.length>Amax)range();return GuardedArray(...items);});
install(GuardedArray,'from',function(source,map,thisArg){
 if(source===null||source===undefined)throw new TypeError('null array source');
 if(map!==undefined&&typeof map!=='function')throw new TypeError('invalid mapper');
 const obj=O(source), method=obj[Symbol.iterator], out=[];
 if(method!==undefined&&method!==null){
  if(typeof method!=='function')throw new TypeError('invalid iterator');
  const it=method.call(obj);let i=0;
  try{while(true){const step=it.next();if(O(step)!==step)throw new TypeError('invalid iterator result');if(step.done)break;if(i>=Amax)range();out[i]=map===undefined?step.value:map.call(thisArg,step.value,i);i++;}}
  catch(e){try{if(it.return)it.return();}catch(ignore){}throw e;}
 }else{const n=arrayLength(obj.length);for(let i=0;i<n;i++)out[i]=map===undefined?obj[i]:map.call(thisArg,obj[i],i);}
 return out;
});
install(AP,'fill',function(value,start,end){
 if(this===null||this===undefined)throw new TypeError('null array receiver');
 const obj=O(this), n=arrayLength(obj.length);
 function pos(v){let p=integer(v);return p<0?Math.max(n+p,0):Math.min(p,n);}
 let i=start===undefined?0:pos(start), stop=end===undefined?n:pos(end);
 for(;i<stop;i++)obj[i]=value;return obj;
});
install(AP,'concat',function(...args){
 if(this===null||this===undefined)throw new TypeError('null array receiver');
 const out=[];let n=0;
 for(const v of [O(this),...args]){
  const object=v!==null&&(typeof v==='object'||typeof v==='function');
  const spread=object?v[Symbol.isConcatSpreadable]:false;
  if(spread===undefined?A.isArray(v):Boolean(spread)){
   const size=arrayLength(v.length);if(size>Amax-n)range();
   for(let i=0;i<size;i++){if(i in v)out[n+i]=v[i];}n+=size;
  }else{if(n>=Amax)range();out[n++]=v;}
 }
 out.length=n;return out;
});
install(AP,'join',function(separator){
 if(this===null||this===undefined)throw new TypeError('null array receiver');
 const obj=O(this), n=arrayLength(obj.length), sep=separator===undefined?',':String(separator);
 let used=bytes(sep)*Math.max(0,n-1);if(used>Smax)range();
 if(n===0)return '';
 if(n===1){const v=obj[0],s=v===null||v===undefined?'':String(v);bytes(s);return s;}
 const parts=[];for(let i=0;i<n;i++){const v=obj[i],s=v===null||v===undefined?'':String(v);used+=bytes(s);if(used>Smax)range();parts[i]=s;}
 return origJoin.call(parts,sep);
});
install(SP,'repeat',function(count){const s=str(this),n=integer(count);if(n<0||!Number.isFinite(n))range();if(!s.length||!n)return '';if(bytes(s)*n>Smax)range();let out='',part=s,k=n;while(k>0){if(k-2*Math.floor(k/2))out+=part;k=Math.floor(k/2);if(k)part+=part;}return out;});
function pad(left){return function(target,padding){
 const s=str(this),n=length(target),p=padding===undefined?' ':String(padding),own=bytes(s);
 if(n<=s.length||p==='')return s;if(n>Smax)range();
 const need=n-s.length,copies=Math.floor(need/p.length),tail=p.slice(0,need-copies*p.length);
 if(own+(copies?bytes(p)*copies:0)+bytes(tail)>Smax)range();
 const fill=p.repeat(copies)+tail;return left?fill+s:s+fill;
};}
install(SP,'padStart',pad(true));install(SP,'padEnd',pad(false));
// Only the plain string-separator case is native; the built-in keeps RegExp,
// Symbol.split, coercion and empty-separator behavior.
install(SP,'split',{split(separator,limit){
 if(typeof this==='string'&&typeof separator==='string'&&separator.length>0&&(limit===undefined||typeof limit==='number'))return nativeSplit(this,separator,limit);
 return origSplit.apply(this,arguments);
}}.split);
define(G,'Array',{value:GuardedArray,writable:false,configurable:false});
for(const p of [O.prototype,AP,SP,Number.prototype,Boolean.prototype,F.prototype,Promise.prototype,RegExp.prototype,Date.prototype,Map.prototype,Set.prototype,Error.prototype,TypeError.prototype,RangeError.prototype,SyntaxError.prototype,...fps])if(p)freeze(p);
freeze(Math);freeze(JSON);freeze(GuardedArray);
// Retain stable host-facing intrinsics while allowing ordinary local bindings.
for(const key of ['Object','String','Number','Boolean','Promise','RegExp','Date','Map','Set','Error','TypeError','RangeError','SyntaxError','Math','JSON','Symbol'])define(G,key,{value:G[key],writable:false,configurable:false});
for(const key of ['eval','Function','Proxy','Reflect','globalThis','window','self','global','process','require','module','exports'])delete G[key];
});`
