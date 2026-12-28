package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	placeMostReads  = 16       // frames of saved places being sent at a time
	placeChunkBytes = 64 << 10 // sent under one write deadline
)

var (
	errPlaceMissing  = &placeError{status: http.StatusNotFound, text: "the place search is not available"}
	errPlaceMethod   = &placeError{status: http.StatusMethodNotAllowed, text: "method not allowed"}
	errPlaceForeign  = &placeError{status: http.StatusForbidden, text: "same-origin request required"}
	errPlaceTooLarge = &placeError{status: http.StatusRequestEntityTooLarge, text: "the request is too large"}
	errPlaceReads    = &placeError{status: http.StatusServiceUnavailable, text: "too many places are being read"}
)

// placeReads lets shutdown wait for everyone who reads a saved place, because
// the HTTP drain gives up on slow readers and the disk cache must not close
// under them. The zero value is ready.
type placeReads struct {
	mu     sync.Mutex
	closed bool
	count  int
	stop   context.Context // ends when close begins
	cancel context.CancelFunc
	done   sync.WaitGroup
}

func (g *placeReads) enter() (stop context.Context, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.closed:
		return nil, errPlaceClosed
	case g.count >= placeMostReads:
		return nil, errPlaceReads
	case g.stop == nil:
		g.stop, g.cancel = context.WithCancel(context.Background())
	}
	g.count++
	g.done.Add(1)
	return g.stop, nil
}

func (g *placeReads) leave() {
	g.mu.Lock()
	g.count--
	g.mu.Unlock()
	g.done.Done()
}

func (g *placeReads) close() {
	g.mu.Lock()
	g.closed = true
	if g.cancel != nil {
		g.cancel()
	}
	g.mu.Unlock()
	g.done.Wait()
}

// openSceneryPlaces needs the daemon lock, since it cleans up the cache. A
// daemon without the cache runs on, and its place routes answer 404.
func (d *Daemon) openSceneryPlaces(version string) {
	if d.dir == "" {
		return
	}
	disk, err := openPlaceDisk(d.dir, placeTable.Limits)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: open the place cache: %v\n", err)
		return
	}
	d.sceneryPlaces = newPlaceManager(disk, newPlaceFetch(version), placeTable.Limits)
}

// closeSceneryPlaces ends all work on places and closes the cache. Later
// requests get 503, and later calls do nothing.
func (d *Daemon) closeSceneryPlaces() {
	d.sceneryPlaceReads.close()
	if d.sceneryPlaces != nil {
		d.sceneryPlaces.shutdown()
	}
}

// The outer access guard has checked the login or the LAN token. Saved places
// can be read wherever the dashboard can. A search needs a page of this
// daemon's own origin on this machine, because it causes outside requests.
func (d *Daemon) registerSceneryPlaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc(sceneryPlaceRoute, d.handleSceneryPlaces)
	mux.HandleFunc(sceneryPlaceRoute+"/{id}", d.handleSceneryPlaceFrame)
}

func (d *Daemon) handleSceneryPlaces(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		d.handleSceneryPlaceCommand(w, r)
		return
	}
	if err := d.checkPlaceRead(w, r, "GET, HEAD, POST"); err != nil {
		writePlaceError(w, r, err)
		return
	}
	writePlaceJSON(w, r, http.StatusOK, map[string][]placeEntry{"entries": d.sceneryPlaces.disk.catalog()})
}

func (d *Daemon) checkPlaceRead(w http.ResponseWriter, r *http.Request, allow string) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", allow)
		return errPlaceMethod
	}
	return d.checkPlaceRequest(r)
}

func (d *Daemon) checkPlaceRequest(r *http.Request) error {
	if d.sceneryPlaces == nil {
		return errPlaceMissing
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return errPlaceInput
	}
	return nil
}

func (d *Daemon) handleSceneryPlaceFrame(w http.ResponseWriter, r *http.Request) {
	if err := d.checkPlaceRead(w, r, "GET, HEAD"); err != nil {
		writePlaceError(w, r, err)
		return
	}
	stop, err := d.sceneryPlaceReads.enter()
	if err != nil {
		writePlaceError(w, r, err)
		return
	}
	defer d.sceneryPlaceReads.leave()
	frame, size, err := d.sceneryPlaces.disk.open(r.PathValue("id"))
	if err != nil {
		writePlaceError(w, r, err)
		return
	}
	defer frame.Close()
	sendPlaceFrame(stop, w, r, frame, size)
}

func (d *Daemon) handleSceneryPlaceCommand(w http.ResponseWriter, r *http.Request) {
	cmd, err := d.readPlaceCommand(w, r)
	if err != nil {
		writePlaceError(w, r, err)
		return
	}
	reply, err := d.sceneryPlaces.execute(r.Context(), cmd)
	if err != nil {
		writePlaceError(w, r, err)
		return
	}
	if cmd.Op != "batch" || cmd.SketchDone {
		writePlaceJSON(w, r, http.StatusOK, reply)
		return
	}
	header := placeHeader{Version: placeTable.Version}
	for _, payload := range reply.Batch {
		header.Records = append(header.Records, payload.Record)
	}
	prefix, err := encodePlaceHeader(header)
	if err != nil {
		writePlaceError(w, r, err)
		return
	}
	size, parts := int64(len(prefix)), []io.Reader{bytes.NewReader(prefix)}
	for _, payload := range reply.Batch {
		size += int64(len(payload.Bytes))
		parts = append(parts, bytes.NewReader(payload.Bytes))
	}
	sendPlaceFrame(r.Context(), w, r, io.MultiReader(parts...), size)
}

// readPlaceCommand refuses a request before anything is read, opened or sent
// for it.
func (d *Daemon) readPlaceCommand(w http.ResponseWriter, r *http.Request) (placeCommand, error) {
	local, own := TrustedWrite(r)
	if !local {
		return placeCommand{}, errPlaceMissing
	}
	if !own {
		return placeCommand{}, errPlaceForeign
	}
	if err := d.checkPlaceRequest(r); err != nil {
		return placeCommand{}, err
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(d.sceneryPlaces.limits.BodyBytes)))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return placeCommand{}, errPlaceTooLarge
	case err != nil:
		return placeCommand{}, errPlaceInput
	}
	return parsePlaceCommand(body)
}

func startPlaceReply(w http.ResponseWriter, status int, contentType string, size int64) {
	header := w.Header()
	header.Set("Cache-Control", "private, no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Type", contentType)
	header.Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(status)
}

func writePlaceJSON(w http.ResponseWriter, r *http.Request, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writePlaceError(w, r, err)
		return
	}
	startPlaceReply(w, status, "application/json", int64(len(data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// writePlaceError shows only the safe text of an error.
func writePlaceError(w http.ResponseWriter, r *http.Request, err error) {
	failure := placeFailure(err)
	writePlaceJSON(w, r, failure.status, map[string]string{"error": failure.Error()})
}

// sendPlaceFrame sends a frame piece by piece. A reader that takes nothing for
// wsWriteTimeout loses its connection, and so does every reader once stop ends.
func sendPlaceFrame(stop context.Context, w http.ResponseWriter, r *http.Request, frame io.Reader, size int64) {
	startPlaceReply(w, http.StatusOK, "application/octet-stream", size)
	if r.Method == http.MethodHead {
		return
	}
	conn := http.NewResponseController(w) // a test recorder has no deadlines
	cut := make(chan struct{})
	release := context.AfterFunc(stop, func() {
		defer close(cut)
		_ = conn.SetWriteDeadline(time.Unix(1, 0))
	})
	defer func() {
		if !release() {
			<-cut // it must not touch the connection after this request
		}
	}()
	buffer := make([]byte, min(size, placeChunkBytes))
	for size > 0 {
		_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		// Checked after the deadline is set, so it cannot undo that of cut.
		if stop.Err() != nil {
			return
		}
		n, err := frame.Read(buffer)
		if n > 0 {
			if _, err := w.Write(buffer[:n]); err != nil {
				return
			}
			size -= int64(n)
		}
		if err != nil && size > 0 {
			return // too short for its length, so the connection closes
		}
	}
	if conn.Flush() == nil && stop.Err() == nil {
		_ = conn.SetWriteDeadline(time.Time{})
	}
}
