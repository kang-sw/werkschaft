package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
)

// Attachment jobs are a Type 3 queue, restored once and read from RAM.
// Source is separate from the request so room_event can add its own delivery
// bookkeeping without ever being admitted as direct mesh mail.
type attachJobSource string

const (
	attachJobDevice   attachJobSource = "device"
	attachJobMesh     attachJobSource = "mesh"
	attachJobRoom     attachJobSource = "room"
	attachJobLifetime                 = 24 * time.Hour
)

const attachJobsSchema = `
CREATE TABLE IF NOT EXISTS remote_attach_jobs(
 job_id TEXT PRIMARY KEY, source TEXT NOT NULL, request_json TEXT NOT NULL,
 attempts INTEGER NOT NULL, next_at TEXT NOT NULL, created_at TEXT NOT NULL);
`

type attachJobRequest struct {
	Room             RoomEvent
	RoomHost         string
	RoomBinding      *meshBinding
	RoomText         map[string]string
	RoomResults      map[string][]string
	Device           MessageEnvelope
	ClientID, SlotID string
	Mesh             MeshInbound
	Attachments      []wsattach.Descriptor
	Results          []string
	Ready            bool
	Text             string
}

type attachJob struct {
	ID                string
	Source            attachJobSource
	Request           attachJobRequest
	Attempts          int
	NextAt, CreatedAt time.Time
}

func (s *Store) restoreAttachJobs() error {
	s.attachJobs = make(map[string]attachJob)
	s.attachWake = make(chan struct{}, 1)
	if _, err := s.conn.ExecContext(context.Background(), attachJobsSchema); err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(context.Background(), "SELECT job_id,source,request_json,attempts,next_at,created_at FROM remote_attach_jobs")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var j attachJob
		var raw, next, created string
		if err = rows.Scan(&j.ID, &j.Source, &raw, &j.Attempts, &next, &created); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &j.Request); err != nil {
			return err
		}
		j.NextAt, j.CreatedAt = parseStamp(next), parseStamp(created)
		s.attachJobs[j.ID] = j
	}
	return rows.Err()
}

func (s *Store) queueAttachJob(j attachJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if j.Source == attachJobRoom {
		if err := s.syncRoomBindingLocked(); err != nil {
			return err
		}
		binding := s.rooms.binding
		j.Request.RoomBinding = &binding
	}
	if _, ok := s.attachJobs[j.ID]; ok {
		return nil
	}
	// A replay after job deletion must not download again. Prepared admissions
	// also retain the immutable rewritten request and reconcile through Store.
	switch j.Source {
	case attachJobDevice:
		r := inboundMessage(j.Request.Device, j.Request.ClientID, false)
		key := deliveryKey(r)
		// Compare requests as well as IDs so pre-upgrade queue IDs still dedupe.
		for _, pending := range s.attachJobs {
			if pending.Source == attachJobDevice && deliveryKey(inboundMessage(pending.Request.Device, pending.Request.ClientID, false)) == key {
				return nil
			}
		}
		if _, retained := s.admissions[key]; retained {
			return nil
		}
	case attachJobRoom:
		if _, ok := s.rooms.events[j.ID]; ok {
			return nil
		}
	case attachJobMesh:
		if _, ok := s.mesh.admissions[meshDeliveryKey(j.Request.Mesh)]; ok {
			return nil
		}
	}
	j.CreatedAt = s.opts.Now()
	j.NextAt = j.CreatedAt
	if err := s.saveAttachJobLocked(j, true); err != nil {
		return err
	}
	signalBridge(s.attachWake)
	return nil
}

func (s *Store) saveAttachJobLocked(j attachJob, insert bool) error {
	raw, err := json.Marshal(j.Request)
	if err != nil {
		return err
	}
	err = s.write(func(tx *sql.Tx) error {
		if insert {
			_, err = tx.Exec("INSERT INTO remote_attach_jobs VALUES(?,?,?,?,?,?)", j.ID, j.Source, string(raw), j.Attempts, stamp(j.NextAt), stamp(j.CreatedAt))
		} else {
			_, err = tx.Exec("UPDATE remote_attach_jobs SET request_json=?,attempts=?,next_at=? WHERE job_id=?", string(raw), j.Attempts, stamp(j.NextAt), j.ID)
		}
		return err
	}, nil)
	if err == nil {
		s.attachJobs[j.ID] = j
	}
	return err
}

func (s *Store) saveAttachJob(j attachJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if j.Source == attachJobRoom {
		if err := s.syncRoomBindingLocked(); err != nil {
			return err
		}
		if !s.roomAttachmentBindingMatches(j.Request.RoomBinding) {
			return nil
		}
	}
	// Binding cleanup may have removed a worker's copy while it staged files.
	if _, exists := s.attachJobs[j.ID]; !exists {
		return nil
	}
	return s.saveAttachJobLocked(j, false)
}

func (s *Store) deleteAttachJob(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.deleteAttachJobLocked(id)
}

func (s *Store) deleteAttachJobLocked(id string) error {
	if _, ok := s.attachJobs[id]; !ok {
		return nil
	}
	err := s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM remote_attach_jobs WHERE job_id=?", id)
		return err
	}, nil)
	if err == nil {
		delete(s.attachJobs, id)
	}
	return err
}

func (s *Store) nextAttachJob() (attachJob, bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	jobs := make([]attachJob, 0, len(s.attachJobs))
	for _, j := range s.attachJobs {
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, k int) bool {
		if jobs[i].NextAt.Equal(jobs[k].NextAt) {
			return jobs[i].ID < jobs[k].ID
		}
		return jobs[i].NextAt.Before(jobs[k].NextAt)
	})
	if len(jobs) == 0 || s.closed {
		return attachJob{}, false, time.Hour
	}
	j := jobs[0]
	if j.NextAt.After(now) {
		return attachJob{}, false, j.NextAt.Sub(now)
	}
	// The worker owns a copy; only save publishes changes to the RAM mirror.
	j.Request.Results = append([]string(nil), j.Request.Results...)
	if j.Request.RoomText != nil {
		texts := map[string]string{}
		for session, text := range j.Request.RoomText {
			texts[session] = text
		}
		j.Request.RoomText = texts
		results := map[string][]string{}
		for session, values := range j.Request.RoomResults {
			results[session] = append([]string(nil), values...)
		}
		j.Request.RoomResults = results
	}
	return j, true, 0
}

func (s *Store) attachmentContext() AttachmentContext {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attachments
}

func (s *Store) retryAttachJob(j attachJob, initial, maximum time.Duration) error {
	j.Attempts++
	delay := initial
	for n := 1; n < j.Attempts && delay < maximum; n++ {
		delay = min(delay*2, maximum)
	}
	j.NextAt = s.opts.Now().Add(delay)
	if !j.Request.Ready && j.NextAt.After(j.CreatedAt.Add(attachJobLifetime)) {
		j.NextAt = j.CreatedAt.Add(attachJobLifetime)
	}
	return s.saveAttachJob(j)
}
