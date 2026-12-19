package wsholdergo

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTenantConnectionCumulativeInputDeferredAndWritingBytes(t *testing.T) {
	f := newTenantTestFixture(t)
	id := f.launch(t, 1, ShardKey{Harness: "agy"})
	p := tenantConnectionPipe(t, f.s, nil)
	f.s.mu.Lock()
	err := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 1}, 128<<10)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	p.c.send(1, strings.Repeat("x", 256<<10), nil, nil)
	wstestutil.Wait(t, "first reply blocked in pipe write", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return p.c.writingBytes > 256<<10, fmt.Sprint(p.c.writingBytes)
	})

	// NUL needs six JSON bytes. The deferred snapshot must be charged before
	// the writer can encode it, alongside still-retained input and writing data.
	value := strings.Repeat("\x00", 32<<10)
	deferred := retainedFrameBytes(replyValue{2, value, nil})
	f.s.mu.Lock()
	writing := p.c.writingBytes
	input := (1 << 20) - (128 << 10) - writing - deferred
	err = tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 2}, input)
	if err == nil {
		p.c.enqueueReplyLocked(2, value, nil, nil)
	}
	member := p.c.tenantCalls[1].connection
	total := p.c.inputBytes + p.c.controlBytes + p.c.writingBytes
	if err != nil || input <= 0 || member.bytes != 1<<20 || total != 1<<20 || p.c.controlBytes != deferred {
		t.Errorf("input=%d tenant=%d total=%d deferred=%d control=%d err=%v", input, member.bytes, total, deferred, p.c.controlBytes, err)
	}
	overflow := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 3}, 1)
	p.c.requestDoneLocked(1)
	reused := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 3}, 128<<10)
	p.c.requestDoneLocked(3)
	p.c.replyDoneLocked(3)
	p.c.requestDoneLocked(2)
	f.s.mu.Unlock()
	code(t, overflow, "capacity")
	if reused != nil {
		t.Fatal(reused)
	}
	p.reply(t, 1, true)
	rep := p.reply(t, 2, true)
	if len(rep.Result) == 0 || deferred < len(rep.Result) {
		t.Fatalf("escaping undercharged: retained=%d encoded=%d", deferred, len(rep.Result))
	}
	tenantConnectionIdle(t, p.c)
}

func TestTenantConnectionFailedEncodeWriteAndDisconnectRelease(t *testing.T) {
	for _, mode := range []string{"encode", "deferred-encode", "write", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			f := newTenantTestFixture(t)
			id := f.launch(t, 1, ShardKey{Harness: "agy"})
			p := tenantConnectionPipe(t, f.s, nil)
			f.s.mu.Lock()
			err := tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 1}, 1234)
			if err == nil && mode == "deferred-encode" {
				p.c.enqueueReplyLocked(1, tenantOversizeReply{}, nil, nil)
			}
			p.c.requestDoneLocked(1)
			f.s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "encode":
				p.c.send(1, tenantOversizeReply{}, nil, nil)
			case "deferred-encode":
			case "write", "disconnect":
				p.c.send(1, strings.Repeat("w", 4096), nil, nil)
				wstestutil.Wait(t, "reply entered writer", func() (bool, string) {
					f.s.mu.Lock()
					defer f.s.mu.Unlock()
					return p.c.writingBytes != 0, fmt.Sprint(p.c.writingBytes)
				})
				if mode == "disconnect" {
					// Include queued deferred ownership behind the in-flight write.
					f.s.mu.Lock()
					err = tenantConnectionAdmit(p.c, request{Op: "status", ChildID: id, RequestID: 2}, 2345)
					if err == nil {
						p.c.enqueueReplyLocked(2, "queued", nil, nil)
					}
					p.c.requestDoneLocked(2)
					f.s.mu.Unlock()
					if err != nil {
						t.Fatal(err)
					}
				}
				p.wire.Close()
				wstestutil.WaitSignal(t, "failed writer joined", p.c.done)
			}
			if mode == "encode" || mode == "deferred-encode" {
				rep := p.reply(t, 1, false)
				if rep.Error == nil || !rep.Error.Uncertain || rep.Error.PreAdmission {
					t.Fatalf("failed encoding reply=%+v", rep)
				}
			}
			tenantConnectionIdle(t, p.c)
			f.s.mu.Lock()
			pending := tenantTestPendingLocked(f.s, id)
			f.s.mu.Unlock()
			if pending != 0 {
				t.Fatalf("failed delivery retained pending=%d", pending)
			}
			if mode == "encode" || mode == "deferred-encode" {
				p.write(t, request{Op: "status", ChildID: id, RequestID: 2})
				p.reply(t, 2, true)
			}
		})
	}
}

func tenantTestPendingLocked(s *Service, id string) int {
	owner := s.childServiceLocked(id)
	if owner.tenantConnections == nil {
		return 0
	}
	return owner.tenantConnections.pending
}

// A tiny retained value whose encoder exceeds the wire frame ceiling.
type tenantOversizeReply struct{}

func (tenantOversizeReply) MarshalJSON() ([]byte, error) {
	return json.Marshal(strings.Repeat("x", MaxFrameBytes))
}
