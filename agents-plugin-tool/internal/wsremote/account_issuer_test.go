package wsremote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func appendNonApproverHostCertificate(t *testing.T, f *accountPairFixture) string {
	t.Helper()
	a := f.store.accountState()
	key := accountPublic(a.ApproverPrivate)
	entries := f.manager.roster.Entries(0)
	var previous account.Entry
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Cert != nil && entries[i].Cert.Ed25519Pub == key && entries[i].Cert.Kind == "host" {
			previous = entries[i]
			break
		}
	}
	if previous.Cert == nil {
		t.Fatal("missing host certificate")
	}
	issuerID, err := account.RecordID(previous.Record)
	if err != nil {
		t.Fatal(err)
	}
	cert := *previous.Cert
	cert.Approver = false
	cert.Issuer = "cert:" + issuerID
	signed, err := account.Sign(a.ApproverPrivate, account.Record{Cert: &cert})
	if err != nil {
		t.Fatal(err)
	}
	client, err := f.manager.memberClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Cert(context.Background(), signed); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.manager)
	return issuerID
}

func TestAccountIssuersUseNewestValidApproverCertificate(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	approverID := appendNonApproverHostCertificate(t, f)

	client, extra, private := accountPairClient(t, 0x81)
	created := f.create(t)
	blob := f.redeem(t, created, client, &extra)
	if _, err := f.pairing.Approve(context.Background(), created.PairingCode, blob); err != nil {
		t.Fatal(err)
	}
	_, accountReply := f.reply(t, created, private, client)
	if accountReply == nil {
		t.Fatal("pairing reply omitted account certificate")
	}
	if accountReply.DeviceCert.Cert == nil || accountReply.DeviceCert.Cert.Issuer != "cert:"+approverID {
		t.Fatalf("pairing issuer = %v, want cert:%s", accountReply.DeviceCert.Cert, approverID)
	}

	issuerSigner := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x83}, ed25519.SeedSize))
	issuer, _ := slotDeviceCert(t, f, 0x82, true, "cert:"+approverID, f.store.accountState().ApproverPrivate)
	issuerID, err := account.RecordID(issuer.Record)
	if err != nil {
		t.Fatal(err)
	}
	child, _ := slotDeviceCert(t, f, 0x83, true, "cert:"+issuerID, issuerSigner)
	slotSync(t, f.manager)
	if err := f.manager.Revoke(context.Background(), issuer.Cert.Ed25519Pub, "compromised", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.Recertify(context.Background(), child.Cert.Ed25519Pub); err != nil {
		t.Fatal(err)
	}
	entries := f.manager.roster.Entries(0)
	latest := entries[len(entries)-1].Cert
	if latest == nil || latest.Issuer != "cert:"+approverID {
		t.Fatalf("recertify issuer = %v, want cert:%s", latest, approverID)
	}
}

func TestAccountIssuersRefuseWithoutValidApproverCertificate(t *testing.T) {
	f := newAccountPairFixture(t, nil)
	issuerSigner := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x93}, ed25519.SeedSize))
	issuer, _ := slotDeviceCert(t, f, 0x92, true, "", nil)
	issuerID, err := account.RecordID(issuer.Record)
	if err != nil {
		t.Fatal(err)
	}
	child, _ := slotDeviceCert(t, f, 0x94, false, "cert:"+issuerID, issuerSigner)
	slotSync(t, f.manager)
	if err := f.manager.Revoke(context.Background(), issuer.Cert.Ed25519Pub, "compromised", 1); err != nil {
		t.Fatal(err)
	}

	bStore := testBridgeStore(t)
	b := accountTestManager(t, bStore, nil)
	if err = b.Enroll(context.Background(), f.server.URL, "nonapprover"); err != nil {
		t.Fatal(err)
	}
	no := false
	accountTestApprove(t, f.manager, b, &no)
	slotSync(t, b)
	bRelay, err := NewRelayHTTPClient(f.server.URL, bStore.HostIdentity().HostID, bStore.ServeConfig().HostToken, f.server.Client())
	if err != nil {
		t.Fatal(err)
	}
	p := NewPairingManager(bStore, bRelay)
	p.account = b
	if _, err = p.Create(context.Background(), PairingCreateOptions{Scope: "account"}); err == nil {
		t.Fatal("account pairing without an approver was accepted")
	} else {
		var api *APIError
		if !errors.As(err, &api) || api.Code != "account_pairing_unavailable" {
			t.Fatalf("account pairing refusal = %v", err)
		}
	}
	status, err := b.Recertify(context.Background(), child.Cert.Ed25519Pub)
	if accountErrorCode(err) != "not_approver" || status.LastError != "not_approver" {
		t.Fatalf("recertify refusal = %v, status=%s", err, status.LastError)
	}
}
