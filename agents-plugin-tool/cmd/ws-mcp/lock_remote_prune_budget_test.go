package main

import (
	"testing"
	"time"
)

func TestPruneStagingTTLReducesBudgetBeforeLRU(t *testing.T) {
	o := pruneFixture(t)
	o.MaxBytes = 10
	work := pruneDir(t, o, "Projects/p/key__lane", time.Hour, 1)
	stage := pruneDir(t, o, "Projects/p/key__lane/.ws-staging/old", 25*time.Hour, 100)
	// Creating .ws-staging refreshed its parent: it remains TTL-young.
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, stage, false)
	pruneExists(t, work, true)
}

func TestPruneStagingInsideYoungEphemeral(t *testing.T) {
	o := pruneFixture(t)
	work := pruneDir(t, o, "Projects/p/.ws-ephemeral/key__lane__123", time.Hour, 1)
	stage := pruneDir(t, o, "Projects/p/.ws-ephemeral/key__lane__123/.ws-staging/old", 25*time.Hour, 100)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, stage, false)
	pruneExists(t, work, true)
}
