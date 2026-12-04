package wsdo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/dop251/goja"
)

func validateStateKey(key string) error {
	if len(key) < 1 || len(key) > StateMaxKeyBytes || !utf8.ValidString(key) {
		return errors.New("state key must contain 1..256 valid UTF-8 bytes")
	}
	for _, c := range []byte(key) {
		if c < 0x20 || c == 0x7f {
			return errors.New("state key contains a control character")
		}
	}
	return nil
}

func validStateOptionNumber(key string, n float64) bool {
	if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
		return false
	}
	if key == "maxRetries" {
		return n >= 1 && n <= StateMaxUpdateRetries
	}
	return n >= 0 && n <= 9007199254740991
}

func statePermission(bridge StateBridge, path string) string {
	if bridge == nil {
		return "state storage is unavailable for ws." + path
	}
	auth := bridge.Authority()
	allowed := false
	switch path {
	case "local.get", "local.keys":
		allowed = auth.LocalRead
	case "local.set", "local.del", "local.clear":
		allowed = auth.LocalWrite
	case "global.get", "global.getWithRev", "global.keys":
		allowed = auth.GlobalRead
	case "global.set", "global.del":
		allowed = auth.GlobalWrite
	case "global.update":
		allowed = auth.GlobalRead && auth.GlobalWrite
	}
	if !allowed {
		return "state authority does not permit ws." + path
	}
	return ""
}

func (b *hostBridge) bindState(root *goja.Object, namespaces map[string]*goja.Object) error {
	object := b.vm.Get("Object").ToObject(b.vm)
	b.objectProto = object.Get("prototype").ToObject(b.vm)
	b.arrayProto = b.vm.Get("Array").ToObject(b.vm).Get("prototype").ToObject(b.vm)
	b.ownSymbols, _ = goja.AssertFunction(object.Get("getOwnPropertySymbols"))
	b.hasOwn, _ = goja.AssertFunction(b.objectProto.Get("hasOwnProperty"))
	if b.stateBridge == nil {
		return nil
	}
	for scope, methods := range map[string][]string{
		"local":  {"get", "set", "del", "keys", "clear"},
		"global": {"get", "getWithRev", "set", "del", "update", "keys"},
	} {
		obj := b.vm.NewObject()
		for _, method := range methods {
			path := scope + "." + method
			fn := b.vm.ToValue(func(call goja.FunctionCall) goja.Value { return b.stateCall(path, call) })
			if err := obj.DefineDataProperty(method, fn, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
				return err
			}
		}
		if err := root.DefineDataProperty(scope, obj, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
			return err
		}
		namespaces[scope] = obj
	}
	return nil
}

// A call that started in main mode never borrows cleanup headroom after its
// getters or callback consume the last budget. Only a new host boundary may.
func (b *hostBridge) stateContext(startedCleanup *bool, includeCap bool) (context.Context, bool, error) {
	s := b.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boundaryErr != nil {
		err := s.boundaryErr
		s.boundaryErr = nil
		return nil, s.cleanup, err
	}
	if startedCleanup != nil && !*startedCleanup && s.cleanup {
		return nil, s.cleanup, s.unmaskable
	}
	if !s.cleanup {
		err := s.mainBudgetLocked(false)
		if err == nil && includeCap && s.mainStateOps >= s.l.MaxStateOps {
			err = fmt.Errorf("main state operation limit exceeded (%d)", s.l.MaxStateOps)
		}
		if err != nil {
			s.beginCleanupLocked(err)
			return nil, true, err
		}
	}
	if s.elapsedLocked() >= s.hardCeiling {
		return nil, s.cleanup, errors.New("script hard deadline exceeded")
	}
	if s.cleanup {
		if s.cleanupCtx.Err() != nil || s.elapsedLocked()-s.cleanupStart >= s.l.CleanupGrace {
			return nil, true, errors.New("cleanup grace deadline exceeded")
		}
		if includeCap && s.cleanupStateOps >= s.l.MaxCleanupStateOps {
			return nil, true, fmt.Errorf("cleanup state operation limit exceeded (%d)", s.l.MaxCleanupStateOps)
		}
		return s.cleanupCtx, true, nil
	}
	return s.mainCtx, false, nil
}

func primitiveStateString(v goja.Value) (string, bool) {
	if v == nil {
		return "", false
	}
	if _, obj := v.(*goja.Object); obj {
		return "", false
	}
	str, ok := v.Export().(string)
	return str, ok
}

func (b *hostBridge) stateOptions(v goja.Value, key string) (*int64, error) {
	if goja.IsUndefined(v) {
		return nil, nil
	}
	obj, ok := v.(*goja.Object)
	if !ok || obj.ClassName() != "Object" || (obj.Prototype() != nil && obj.Prototype() != b.objectProto) || isHostExport(obj) {
		return nil, errors.New("state options must be a plain object")
	}
	symbols, err := b.ownSymbols(goja.Undefined(), obj)
	if err != nil {
		return nil, err
	}
	if symbols.ToObject(b.vm).Get("length").ToInteger() > 0 {
		return nil, errors.New("unknown state option")
	}
	// Include non-enumerable own options too; prototype options are ignored.
	for _, k := range obj.GetOwnPropertyNames() {
		if k != key {
			return nil, errors.New("unknown state option")
		}
	}
	own, err := b.hasOwn(obj, b.vm.ToValue(key))
	if err != nil || !own.ToBoolean() {
		return nil, err
	}
	value := b.jsValue(func() goja.Value { return obj.Get(key) })
	if goja.IsUndefined(value) {
		return nil, nil
	}
	if _, object := value.(*goja.Object); object {
		return nil, errors.New("invalid state option: " + key)
	}
	var number float64
	switch n := value.Export().(type) {
	case int64:
		number = float64(n)
	case float64:
		number = n
	default:
		return nil, errors.New("invalid state option: " + key)
	}
	if !validStateOptionNumber(key, number) {
		return nil, errors.New("invalid state option: " + key)
	}
	n := int64(number)
	return &n, nil
}

func stateStorageError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrStateCASConflict) {
		return errors.New("cas_conflict: state revision did not match")
	}
	// Storage errors may contain payload text. Keep the host boundary value-free.
	return errors.New("state storage operation failed")
}

func (b *hostBridge) stateCall(path string, call goja.FunctionCall) (value goja.Value) {
	s := b.state
	s.enterHost()
	defer s.leaveHost()
	line, _ := userFrame(b.vm.CaptureCallStack(0, nil))
	if b.inStateUpdate > 0 {
		b.throw(errors.New("nested ws.* calls are forbidden inside ws.global.update"), line)
	}
	if message := statePermission(b.stateBridge, path); message != "" {
		b.throw(errors.New(message), line)
	}
	_, cleanup, err := b.stateContext(nil, true)
	if err != nil {
		b.throw(err, line)
	}
	index := len(b.result.Trace)
	start := s.l.Now()
	b.result.Trace = append(b.result.Trace, TraceEntry{Step: index + 1, Line: line, Tool: path, Finally: cleanup})
	summary, completed := "", false
	defer func() {
		entry := &b.result.Trace[index]
		entry.OK, entry.DurationMS = completed, max(0, s.l.Now().Sub(start).Milliseconds())
		entry.Summary = summary
		if !completed {
			entry.Summary += " state operation failed"
		}
	}()
	fail := func(err error) {
		if intr, ok := err.(*goja.InterruptedError); ok {
			panic(intr)
		}
		if overflow, ok := err.(*goja.StackOverflowError); ok {
			panic(overflow)
		}
		if exception, ok := err.(*goja.Exception); ok {
			panic(exception)
		}
		b.throw(err, line)
	}
	lo, hi, _ := stateArity(path)
	if len(call.Arguments) < lo || len(call.Arguments) > hi {
		fail(errors.New("invalid state argument count"))
	}
	scope, method, _ := strings.Cut(path, ".")
	key := ""
	if method == "keys" {
		if len(call.Arguments) > 0 && !goja.IsUndefined(call.Argument(0)) {
			var ok bool
			key, ok = primitiveStateString(call.Argument(0))
			if !ok {
				fail(errors.New("state prefix must be a string or undefined"))
			}
		}
		summary = fmt.Sprintf("prefix=%q", key)
	} else if method != "clear" {
		var ok bool
		key, ok = primitiveStateString(call.Argument(0))
		if !ok {
			fail(errors.New("state key must be a string"))
		}
		if err := validateStateKey(key); err != nil {
			fail(err)
		}
		summary = fmt.Sprintf("key=%q", key)
	}
	var expected *int64
	maxRetries := StateDefaultUpdateRetries
	var fn goja.Callable
	payload := ""
	if method == "update" {
		var ok bool
		fn, ok = goja.AssertFunction(call.Argument(1))
		if !ok {
			fail(errors.New("state update callback must be callable"))
		}
	}
	if scope == "global" && (method == "set" || method == "del" || method == "update") {
		optIndex, optKey := 2, "expectedRev"
		if method == "del" {
			optIndex = 1
		}
		if method == "update" {
			optKey = "maxRetries"
		}
		expected, err = b.stateOptions(call.Argument(optIndex), optKey)
		if err != nil {
			fail(err)
		}
		if method == "update" && expected != nil {
			maxRetries = int(*expected)
		}
	}
	if method == "set" {
		payload, err = b.encodeStateJSON(call.Argument(1))
		if err != nil {
			fail(err)
		}
	}
	ctx, _, err := b.stateContext(&cleanup, true)
	if err != nil {
		fail(err)
	}
	if message := statePermission(b.stateBridge, path); message != "" {
		fail(errors.New(message))
	}
	s.mu.Lock()
	if cleanup {
		s.cleanupStateOps++
	} else {
		s.mainStateOps++
	}
	s.mu.Unlock()
	value = goja.Undefined()
	switch method {
	case "get", "getWithRev":
		var data string
		var rev int64
		var found bool
		data, rev, found, err = b.stateBridge.Get(ctx, scope, key)
		if err == nil && found {
			value, err = decodeStateJSON(b.vm, data)
			if method == "getWithRev" && err == nil {
				value = jsonToGoja(b.vm, map[string]any{"value": value, "rev": rev})
			}
		}
		summary += fmt.Sprintf(" found=%t rev=%d", found, rev)
	case "set":
		var rev int64
		rev, err = b.stateBridge.Set(ctx, scope, key, payload, expected)
		summary += fmt.Sprintf(" rev=%d", rev)
		if scope == "global" {
			value = jsonToGoja(b.vm, map[string]any{"rev": rev})
		}
	case "del":
		var deleted bool
		deleted, err = b.stateBridge.Delete(ctx, scope, key, expected)
		value = b.vm.ToValue(deleted)
		summary += fmt.Sprintf(" deleted=%t", deleted)
	case "keys":
		var keys []string
		keys, err = b.stateBridge.Keys(ctx, scope, key)
		values := make([]any, len(keys))
		for i, key := range keys {
			values[i] = key
		}
		value = b.vm.NewArray(values...)
		summary += fmt.Sprintf(" count=%d", len(keys))
	case "clear":
		var count int64
		count, err = b.stateBridge.Clear(ctx, scope)
		value = b.vm.ToValue(count)
		summary = fmt.Sprintf("count=%d", count)
	case "update":
		value, summary, err = b.stateUpdate(key, fn, maxRetries, cleanup)
	}
	// Arm cleanup even when a bridge returns a cancellation/deadline error.
	// The next boundary in finally must receive the cleanup context immediately.
	_, _, budget := b.stateContext(&cleanup, false)
	if err != nil {
		if method == "update" {
			fail(err)
		}
		fail(stateStorageError(err))
	}
	if budget != nil {
		fail(budget)
	}
	completed = true
	return value
}

// Keep the guard active through serialization: getters in a returned value
// are part of the pure transformation and must not introduce retry side effects.
func (b *hostBridge) stateTransform(fn goja.Callable, current goja.Value) (next goja.Value, data string, err error) {
	b.inStateUpdate++
	defer func() { b.inStateUpdate-- }()
	func() {
		b.state.leaveHost()
		defer b.state.enterHost()
		next, err = fn(goja.Undefined(), current)
	}()
	if err != nil || goja.IsUndefined(next) {
		return
	}
	data, err = b.encodeStateJSON(next)
	return
}

func (b *hostBridge) stateUpdate(key string, fn goja.Callable, maxRetries int, cleanup bool) (goja.Value, string, error) {
	summary := fmt.Sprintf("key=%q", key)
	for attempt := 1; attempt <= maxRetries; attempt++ {
		attemptSummary := fmt.Sprintf("%s attempts=%d", summary, attempt)
		ctx, _, err := b.stateContext(&cleanup, false)
		if err != nil {
			return nil, attemptSummary, err
		}
		if message := statePermission(b.stateBridge, "global.update"); message != "" {
			return nil, attemptSummary, errors.New(message)
		}
		data, rev, found, err := b.stateBridge.Get(ctx, "global", key)
		if err != nil {
			return nil, attemptSummary, stateStorageError(err)
		}
		current := goja.Undefined()
		if found {
			current, err = decodeStateJSON(b.vm, data)
			if err != nil {
				return nil, attemptSummary, err
			}
		}
		next, payload, err := b.stateTransform(fn, current)
		if err != nil {
			return nil, attemptSummary, err
		}
		ctx, _, err = b.stateContext(&cleanup, false)
		if err != nil {
			return nil, attemptSummary, err
		}
		if message := statePermission(b.stateBridge, "global.update"); message != "" {
			return nil, attemptSummary, errors.New(message)
		}
		if goja.IsUndefined(next) {
			if found {
				_, err = b.stateBridge.Delete(ctx, "global", key, &rev)
				if errors.Is(err, ErrStateCASConflict) {
					continue
				}
				if err != nil {
					return nil, attemptSummary, stateStorageError(err)
				}
			}
			return jsonToGoja(b.vm, map[string]any{"deleted": found, "rev": 0}), fmt.Sprintf("%s deleted=%t attempts=%d", summary, found, attempt), nil
		}
		expected := int64(0)
		if found {
			expected = rev
		}
		newRev, err := b.stateBridge.Set(ctx, "global", key, payload, &expected)
		if errors.Is(err, ErrStateCASConflict) {
			continue
		}
		if err != nil {
			return nil, attemptSummary, stateStorageError(err)
		}
		decoded, err := decodeStateJSON(b.vm, payload)
		if err != nil {
			return nil, attemptSummary, err
		}
		return jsonToGoja(b.vm, map[string]any{"value": decoded, "rev": newRev}), fmt.Sprintf("%s rev=%d attempts=%d", summary, newRev, attempt), nil
	}
	return nil, fmt.Sprintf("%s attempts=%d", summary, maxRetries), errors.New("cas_conflict: state update retries exhausted")
}
