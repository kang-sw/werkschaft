package wsholdergo

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// io.Pipe has no deadline. Close it and join the decoder even when readiness
// never arrives, so fixture failures cannot consume the whole package timeout.
func decodeTestBootstrap(t *testing.T, reader io.ReadCloser, record *Record) error {
	t.Helper()
	done := make(chan struct{})
	var err error
	t.Cleanup(func() {
		reader.Close()
		wstestutil.WaitSignal(t, "bootstrap decoder joined", done)
	})
	go func() {
		err = json.NewDecoder(reader).Decode(record)
		close(done)
	}()
	wstestutil.WaitSignal(t, "bootstrap readiness decoded", done)
	return err
}
