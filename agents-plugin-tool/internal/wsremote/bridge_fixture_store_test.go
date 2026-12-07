package wsremote

import "testing"

// replaceStore transfers the fixture to another store before the bridge starts.
func (f *bridgeTestFixture) replaceStore(t *testing.T, store *BridgeStore) {
	t.Helper()
	if f.store != store {
		if err := f.store.Close(); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	// The fixture cleanup closes the bridge before its current f.store.
	f.store = store
	f.opts.Store = store
}
