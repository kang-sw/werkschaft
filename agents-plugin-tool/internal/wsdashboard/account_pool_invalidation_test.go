package wsdashboard

import "testing"

func TestAccountChangedInvalidatesPool(t *testing.T) {
	calls := 0
	d := &Daemon{accountChangedHook: func() { calls++ }}
	d.accountChanged()
	if calls != 1 {
		t.Fatalf("invalidation calls = %d", calls)
	}
}
