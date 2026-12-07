package main

import "encoding/json"

// RecordRemoteCleanup binds controller cleanup proof to the durable hosted row.
func (l *hostedExecLink) RecordRemoteCleanup(profile, lane, domain string, remote json.RawMessage) error {
	if h := l.hosted.Load(); h != nil {
		return h.RecordRemoteCleanup(profile, lane, domain, remote)
	}
	return nil
}
