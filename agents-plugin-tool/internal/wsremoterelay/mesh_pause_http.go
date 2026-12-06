package wsremoterelay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func meshPauseFrame(p account.SignedMeshPause) map[string]any {
	typ := "mesh_resumed"
	if p.Record.Paused {
		typ = "mesh_paused"
	}
	return map[string]any{"type": typ, "pause": p}
}

func (s *Server) loadMeshState() error {
	if s.meshStore == nil {
		return nil // Custom v1 stores need not implement the additive capability.
	}
	p, err := s.meshStore.MeshPause()
	if err != nil {
		return err
	}
	if p != nil && (!s.account.claimed() || p.Record.AccountID != s.account.roster.AccountID()) {
		return fmt.Errorf("mesh pause without matching account")
	}
	s.meshPause = p
	// The last recovered envelope can live no longer than one TTL from startup.
	s.meshExpiry = s.now().Add(QueueTTL)
	if s.account.claimed() {
		d := DirectoryChange{}
		for _, sub := range s.account.roster.Subjects() {
			// A revoked key may have relinquished its host ID to a new active
			// key. Its historical subject must not purge the new owner's queue.
			current, ok := s.account.roster.HostByID(sub.SubjectID)
			if sub.Kind == "host" && ok && !current.Active {
				d.RevokeHosts = append(d.RevokeHosts, sub.SubjectID)
			}
		}
		if len(d.RevokeHosts) > 0 {
			return s.store.CommitDirectory(d)
		}
	}
	return nil
}

// meshPauseHTTP runs under Server.mu. POST's bearer is intentionally ignored.
func (s *Server) meshPauseHTTP(w http.ResponseWriter, r *http.Request, body []byte, readErr error) {
	if r.Method == http.MethodGet {
		if readErr != nil {
			httpError(w, 400, "invalid_body")
			return
		}
		if s.accountHost(r) == "" {
			if _, code := s.deviceRequest(r, body); code != "" {
				accountFailure(w, code)
				return
			}
		}
		writeJSON(w, 200, map[string]any{"pause": s.meshPause})
		return
	}
	if !s.account.claimed() {
		accountFailure(w, "unclaimed")
		return
	}
	var p account.SignedMeshPause
	if readErr != nil || json.Unmarshal(body, &p) != nil {
		accountFailure(w, "invalid_record")
		return
	}
	if err := s.account.roster.ValidateMeshPause(p); err != nil {
		code := accountErrorCode(err)
		if code == "not_approver" {
			httpError(w, 403, code)
		} else {
			accountFailure(w, code)
		}
		return
	}
	id, _ := account.MeshPauseID(p.Record)
	status := 201
	if current := s.meshPause; current != nil {
		oldID, _ := account.MeshPauseID(current.Record)
		if id == oldID {
			status = 200
		} else if p.Record.PauseSeq <= current.Record.PauseSeq {
			httpError(w, 409, "stale_pause")
			return
		}
	}
	if status == 201 {
		if s.meshStore == nil || s.meshStore.CommitMeshPause(p) != nil {
			accountFailure(w, "store_error")
			return
		}
		s.meshPause = &p
		frame := meshPauseFrame(p)
		for _, peer := range s.meshHosts {
			s.emit(peer, frame)
		}
	}
	writeJSON(w, status, map[string]any{"record_id": id, "pause_seq": p.Record.PauseSeq, "paused": p.Record.Paused})
}

func (s *Server) closeMeshHosts(hosts []string) {
	for _, host := range hosts {
		if p := s.meshHosts[host]; p != nil {
			delete(s.meshHosts, host)
			p.shutdown(4001)
		}
		for key := range s.buckets {
			parts := strings.Split(key, "/")
			if len(parts) == 3 && parts[0] == "mesh" && (parts[1] == host || parts[2] == host) {
				delete(s.buckets, key)
			}
		}
	}
}

func (s *Server) sweepMesh(now time.Time) {
	if s.meshStore != nil && s.meshStore.PruneMesh(now) == nil && !now.Before(s.meshExpiry) {
		s.meshExpiry = time.Time{}
	}
	for key, bucket := range s.buckets {
		if strings.HasPrefix(key, "mesh/") && now.Sub(bucket.at) >= 20*time.Second {
			delete(s.buckets, key) // Fully refilled; eviction grants no extra tokens.
		}
	}
}
