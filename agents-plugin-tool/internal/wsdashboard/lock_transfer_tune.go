package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// LockTransferTunePath is the loopback machine route for adaptive transfer state.
const LockTransferTunePath = "/locks/transfer-tune"

// ErrLockTransferTuneUnsupported allows subprocesses to fall back on older daemons.
var ErrLockTransferTuneUnsupported = errors.New("lock transfer tuning unsupported")

type LockTransferSample struct {
	wslockremote.TransferStats
	Compressed bool `json:"compressed"`
}

type LockTransferTuneBody struct {
	Profile   string              `json:"profile"`
	Direction string              `json:"direction"`
	Sample    *LockTransferSample `json:"sample,omitempty"`
}

// The lock controller is a per-call subprocess. Retain its cross-call EWMA here,
// in bounded daemon RAM, without any config or filesystem access on this path.
type lockTransferTuneState struct {
	once       sync.Once
	controller *wslockremote.AdaptiveController
}

func (s *lockTransferTuneState) get() *wslockremote.AdaptiveController {
	s.once.Do(func() { s.controller = wslockremote.NewAdaptiveController(nil, 64) })
	return s.controller
}

// SendLockTransferTune queries a direction's tier after an optional observation.
func SendLockTransferTune(ctx context.Context, client *http.Client, ep Endpoint, body LockTransferTuneBody) (int, error) {
	if ep.Port <= 0 {
		return 0, fmt.Errorf("endpoint has no port")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL(ep, LockTransferTunePath), bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, ErrLockTransferTuneUnsupported
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("lock transfer tuning: status %d", resp.StatusCode)
	}
	var answer struct {
		Tier *int `json:"tier"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 4097))
	if err := decoder.Decode(&answer); err != nil {
		return 0, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return 0, fmt.Errorf("lock transfer tuning: extra response data")
	}
	if answer.Tier == nil || *answer.Tier < int(wslockremote.TierOff) || *answer.Tier > int(wslockremote.TierBetter) {
		return 0, fmt.Errorf("lock transfer tuning: invalid tier")
	}
	return *answer.Tier, nil
}

func (d *Daemon) handleLockTransferTune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
		return
	}
	if !d.endpointBearer(r) {
		lockError(w, http.StatusUnauthorized, "unauthorized", "")
		return
	}
	if !localViewer(r) || r.Header.Get("Origin") != "" {
		lockError(w, http.StatusForbidden, "forbidden", "loopback machine caller required")
		return
	}
	var body LockTransferTuneBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		lockError(w, http.StatusBadRequest, "bad_json", "")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		lockError(w, http.StatusBadRequest, "bad_json", "")
		return
	}
	if body.Direction != wslockremote.DirectionUpload && body.Direction != wslockremote.DirectionDownload {
		lockError(w, http.StatusBadRequest, "bad_direction", "")
		return
	}
	configured := false
	if profiles := d.lockProfiles.Load(); profiles != nil {
		for _, profile := range *profiles {
			if profile == body.Profile {
				configured = true
				break
			}
		}
	}
	if !configured {
		lockError(w, http.StatusNotFound, "unknown_profile", "")
		return
	}
	controller := d.lockTransferTune.get()
	tier := wslockremote.TierFastest
	if body.Sample != nil {
		tier = controller.Observe(body.Profile, body.Direction, body.Sample.TransferStats, body.Sample.Compressed)
	} else {
		tier = controller.Tier(body.Profile, body.Direction)
	}
	writeJSON(w, http.StatusOK, struct {
		Tier int `json:"tier"`
	}{int(tier)})
}
