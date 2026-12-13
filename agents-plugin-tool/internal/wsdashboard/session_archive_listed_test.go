package wsdashboard

import (
	"reflect"
	"sync"
	"testing"
)

func TestArchiveListedCaptureSnapshotAndConsumptionAreSynchronized(t *testing.T) {
	a := &sessionArchive{}
	a.captureListed([]string{"b", "a"})

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			a.captureListed([]string{"late", string(rune('a' + i))})
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 32; i++ {
			if got := a.snapshotListed(); !reflect.DeepEqual(got, []string{"a", "b"}) {
				t.Errorf("snapshot = %v, want [a b]", got)
				return
			}
		}
	}()
	close(start)
	wg.Wait()

	a.consumeListed()
	a.captureListed([]string{"after-consumption"})
	if got := a.snapshotListed(); got != nil {
		t.Fatalf("late capture resurrected listed names: %v", got)
	}
}
