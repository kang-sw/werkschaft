package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardReplyPairingWarningsAndCommittedCarrier(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	wb := effectsWhiteboardFixture(f)
	plain := wb.update(t, `<wb:topic name="a"><wb:reply>plain answer</wb:reply></wb:topic>`)
	if strings.Contains(plain, "warning:") {
		t.Fatalf("panel-less reply warned: %s", plain)
	}
	text := wb.update(t, `<wb:topic name="a"><wb:reply panel="missing">pending answer</wb:reply><wb:panel title="lint"><wb:raw><ws:view><v:unknown/></ws:view></wb:raw></wb:panel></wb:topic>`)
	if !strings.Contains(text, "warning: reply ") || !strings.Contains(text, `panel selector "missing" unresolved`) || !strings.Contains(text, "ws:view") {
		t.Fatalf("pairing/view warnings missing from MCP response: %s", text)
	}
	records := effectsRecords(t, f, f.replyA)
	if len(records) != 2 {
		t.Fatalf("carrier count: %d", len(records))
	}
	effects, ok := wslive.DecodeWhiteboardEffects(records[1].RingEntry)
	if !ok {
		t.Fatalf("unreadable carrier: %s", records[1].Text)
	}
	found := false
	for _, e := range effects {
		if e.Role == wswhiteboard.EntryRoleReply {
			found = true
			if e.ForPanel != "missing" || e.ForEntry != "" {
				t.Fatalf("dangling carrier: %+v", e)
			}
		} else if e.ForPanel != "" || e.ForEntry != "" {
			t.Fatalf("non-reply pairing leaked: %+v", e)
		}
	}
	if !found {
		t.Fatal("reply not committed")
	}
	wb.update(t, `<wb:topic name="a"><wb:reply panel="detail">paired answer</wb:reply><wb:panel name="detail" title="detail">payload</wb:panel></wb:topic>`)
	records = effectsRecords(t, f, f.replyA)
	effects, ok = wslive.DecodeWhiteboardEffects(records[2].RingEntry)
	if !ok {
		t.Fatal("resolved pairing carrier rejected")
	}
	found = false
	for _, e := range effects {
		if e.Role == wswhiteboard.EntryRoleReply {
			found = true
			if e.ForPanel != "p2" || e.ForEntry == "" {
				t.Fatalf("resolved carrier: %+v", e)
			}
		}
	}
	if !found {
		t.Fatal("resolved reply not committed")
	}
}

func TestWhiteboardReplyPairingCarrierScrubsAuthoredSelector(t *testing.T) {
	t.Parallel()
	f := newParallelLiveFixture(t, true)
	wb := effectsWhiteboardFixture(f)
	wb.update(t, `<wb:topic name="a"><wb:reply panel="`+f.keyA+`">answer</wb:reply></wb:topic>`)
	records := effectsRecords(t, f, f.replyA)
	if len(records) != 1 || strings.Contains(records[0].Text, f.keyA) {
		t.Fatalf("authored selector leaked session key: %+v", records)
	}
	effects, ok := wslive.DecodeWhiteboardEffects(records[0].RingEntry)
	if !ok {
		t.Fatal("scrubbed carrier rejected")
	}
	found := false
	for _, e := range effects {
		if e.Role == wswhiteboard.EntryRoleReply {
			found = true
			if e.ForPanel != wslive.ScrubSessionKeys(f.keyA, f.keyA) {
				t.Fatalf("selector not scrubbed: %+v", e)
			}
		}
	}
	if !found {
		t.Fatal("missing reply effect")
	}
	board, err := f.server.sessions.readWhiteboard(f.keyA)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, doc := range board.Whiteboard.Topics {
		for _, e := range doc.Entries {
			if e.IsReply() {
				found = true
				if e.ForPanel != f.keyA {
					t.Fatal("scrubbed authoritative selector")
				}
			}
		}
	}
	if !found {
		t.Fatal("missing authoritative reply")
	}
}

func TestWhiteboardReplyPairingQuickCard(t *testing.T) {
	t.Parallel()

	if !strings.Contains(whiteboardXMLQuickCard, `<wb:reply about?="..." panel?="name|pN">`) {
		t.Fatal("reply attribute quick-card stale")
	}
}
