package wsconfig

// ScalarWriteHook observes a successful scalar file write after its file lock
// is released. Hooks invalidate memory caches; they must not write config.
type ScalarWriteHook func()

// scalarWriteHooks is immutable after package initialization, like setChecks.
var scalarWriteHooks = map[string][]ScalarWriteHook{}

// RegisterScalarWriteHook attaches a cache invalidation to every scalar writer,
// including resets and same-value writes. Register only at package init time.
func RegisterScalarWriteHook(keys []string, hook ScalarWriteHook) {
	for _, key := range keys {
		scalarWriteHooks[key] = append(scalarWriteHooks[key], hook)
	}
}

func scalarWritten(key string, err error) {
	if err != nil {
		return
	}
	for _, hook := range scalarWriteHooks[key] {
		hook()
	}
}
