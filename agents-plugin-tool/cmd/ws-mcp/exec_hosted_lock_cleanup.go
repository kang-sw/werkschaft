package main

import "encoding/json"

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
	return nil
}
