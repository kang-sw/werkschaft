package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestMeshDirectoryClockRefreshDoesNotSendEnvelopes(t *testing.T) {
	a, _ := newMeshEnginePair(t)
	frames := make(chan []meshFrame, 1)
	server := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		var got []meshFrame
		for {
			var raw string
			if websocket.Message.Receive(ws, &raw) != nil {
				break
			}
			var f meshFrame
			if err := json.Unmarshal([]byte(raw), &f); err != nil {
				break
			}
			got = append(got, f)
		}
		frames <- got
	}))
	defer server.Close()
	socket, err := websocket.Dial("ws"+strings.TrimPrefix(server.URL, "http"), "", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	// Run in the engine's event loop; capture its actual encrypted outbound frames.
	err = a.bridge.Mesh().call(context.Background(), func(context.Context) error {
		e := a.bridge.Mesh()
		if !e.flushed || e.ws == nil {
			return fmt.Errorf("mesh not flushed")
		}
		original := e.ws
		e.ws = socket
		defer func() { e.ws = original }()
		for i := 0; i < 100; i++ {
			a.clock.Add(int64(time.Second))
			a.directory.mu.Lock()
			for j := range a.directory.entries {
				a.directory.entries[j].UpdatedAt = a.now()
			}
			a.directory.mu.Unlock()
			a.bridge.NotifyDirectoryChanged()
			// This is also the refresh performed before processing incoming frames.
			if err := e.refresh(); err != nil {
				return err
			}
		}
		a.directory.label("session", "real semantic change")
		a.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		a.advance(defaultMeshDirectoryDebounceDelay)
		return e.refresh()
	})
	_ = socket.Close()
	got := <-frames // socket closure joins the capture handler after all writes
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Type != "send" {
		t.Fatalf("100 idle refreshes + one label change emitted %d frames: %+v", len(got), got)
	}
}
