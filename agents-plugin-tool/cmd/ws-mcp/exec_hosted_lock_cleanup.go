package main

import (
	"encoding/json"
	"errors"
)

// errHostedExecNotReady fails durable proof commits closed while the lock
// projector is already published but the hosted exec pointer is not: the
// projector goes live (locks.Store) before hosted.Store in startup, and
// answering success in that window would acknowledge proof no durable row
// recorded. Before the projector is published the same absence is the
// ordinary not-started state and keeps its previous no-op answer.
var errHostedExecNotReady = errors.New("hosted exec is not ready yet")

func (l *hostedExecLink) hostedNotReady() bool {
	return l.hosted.Load() == nil && l.locks.Load() != nil
}

// RecordRemoteCleanup binds controller cleanup proof to the durable hosted row.
func (l *hostedExecLink) RecordRemoteCleanup(profile, lane, domain string, remote json.RawMessage) error {
	if h := l.hosted.Load(); h != nil {
		return h.RecordRemoteCleanup(profile, lane, domain, remote)
	}
	return nil
}

// RecordRemoteCleanupDurable is the wake route's durable variant: the hosted
// proof is Put (through the existing save revision gate) before the route may
// answer 204, even while the hosted row is still running.
func (l *hostedExecLink) RecordRemoteCleanupDurable(profile, lane, domain string, remote json.RawMessage) error {
	if h := l.hosted.Load(); h != nil {
		return h.RecordRemoteCleanupDurable(profile, lane, domain, remote)
	}
	if l.hostedNotReady() {
		return errHostedExecNotReady
	}
	return nil
}
