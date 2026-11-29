package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// TestConvSessionsMailboxHostedAndCompanionFilter pins the Item #3 contract:
// mailbox is emitted only for an active, hosted, listed session and round-trips
// through wsmailbox.ParseAddress; unlisted (companion) rows never carry it and
// are skipped entirely for a companion caller.
func TestConvSessionsMailboxHostedAndCompanionFilter(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	ws := filepath.Join(dir, "proj")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg := func(id string, mut func(*Registration)) {
		r := Registration{ReplyID: id, Project: ws, Harness: "claude", RegisteredAt: now.Add(-5 * time.Minute).Format(time.RFC3339), HeartbeatAt: now.Format(time.RFC3339)}
		mut(&r)
		writeTestReg(t, dir, r)
	}
	// Real derived reply-ids, so the mailbox value is a valid handle.
	var (
		hostedID    = wsmailbox.ReplyID("conv-mailbox-hosted")
		companionID = wsmailbox.ReplyID("conv-mailbox-companion")
		closedID    = wsmailbox.ReplyID("conv-mailbox-closed")
		externalID  = wsmailbox.ReplyID("conv-mailbox-external")
	)
	reg(hostedID, func(r *Registration) { r.Hosted = true })
	reg(companionID, func(r *Registration) { r.Hosted = true; r.Unlisted = true })
	reg(closedID, func(r *Registration) { r.Hosted = true; r.EndedAt = now.Add(-time.Minute).Format(time.RFC3339) })
	reg(externalID, func(r *Registration) {})

	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: "test", Sessions: fakeConvSessionSource{}, LockWait: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	defer d.Close()

	byID := func(res ConvSessionsResponse) map[string]ConvSessionItem {
		out := map[string]ConvSessionItem{}
		for _, it := range res.Sessions {
			out[it.SessionID] = it
		}
		return out
	}

	// The index fills on its first refresh; wait for all four rows.
	var lead ConvSessionsResponse
	deadline := time.Now().Add(5 * time.Second)
	for {
		lead, err = d.ConvSessions(ctx, ConvSessionsRequest{CallerWorkspace: ws})
		if err != nil {
			t.Fatalf("ConvSessions lead: %v", err)
		}
		if len(lead.Sessions) >= 4 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	rows := byID(lead)
	if got := rows[hostedID]; !got.Hosted || got.Mailbox != "id:"+hostedID {
		t.Fatalf("active hosted row = %+v, want hosted + mailbox", got)
	}
	addr, err := wsmailbox.ParseAddress(rows[hostedID].Mailbox)
	if err != nil || addr.Kind != wsmailbox.AddressReplyID || addr.ReplyID != hostedID {
		t.Fatalf("mailbox did not round-trip through ParseAddress: %+v err=%v", addr, err)
	}
	if got, ok := rows[companionID]; !ok || !got.Hosted || got.Mailbox != "" {
		t.Fatalf("unlisted row for a lead caller = %+v (present=%v), want hosted without mailbox", got, ok)
	}
	if got := rows[closedID]; !got.Hosted || got.Status != "closed" || got.Mailbox != "" {
		t.Fatalf("closed hosted row = %+v, want no mailbox", got)
	}
	if got := rows[externalID]; got.Hosted || got.Mailbox != "" {
		t.Fatalf("non-hosted row = %+v, want neither hosted nor mailbox", got)
	}

	companion, err := d.ConvSessions(ctx, ConvSessionsRequest{CallerWorkspace: ws, CallerCompanion: true})
	if err != nil {
		t.Fatalf("ConvSessions companion: %v", err)
	}
	crow := byID(companion)
	if _, ok := crow[companionID]; ok {
		t.Fatalf("companion caller saw the unlisted companion row")
	}
	if crow[hostedID].Mailbox != "id:"+hostedID {
		t.Fatalf("companion caller lost the hosted lead's mailbox: %+v", crow[hostedID])
	}

	raw, err := json.Marshal(rows[externalID])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "mailbox") || strings.Contains(string(raw), "hosted") {
		t.Fatalf("additive fields must be omitted when empty: %s", raw)
	}
}
