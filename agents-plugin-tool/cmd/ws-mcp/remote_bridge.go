package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssecret"
)

// remoteBridge owns the bridge and its independent Type 2 recovery sidecar.
// Lifecycle calls are serialized; the daemon publishes its own atomic view.
type remoteBridge struct {
	mu     sync.Mutex
	bridge *wsremote.Bridge
	store  *wsremote.BridgeStore
	daemon *wsdashboard.Daemon
	log    io.Writer
}

func newRemoteBridge(log io.Writer) *remoteBridge {
	if log == nil {
		log = io.Discard
	}
	return &remoteBridge{log: log}
}

// openBridgeSecrets opens the keyring that lives beside credentials.json. An
// absent keyring is a valid handle (nothing is sealed yet); any other failure
// carries the operator recovery guidance.
func openBridgeSecrets() (*wssecret.Keyring, error) {
	path, err := wscred.DefaultPath("")
	if err != nil {
		return nil, err
	}
	k, err := wssecret.Open(filepath.Dir(path))
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		return nil, wssecret.RecoveryError("remote bridge store ("+wsremote.BridgeDBName+")", err)
	}
	return k, nil
}

// bridgeSecretsFailure reports whether err is a typed keyring failure, as
// opposed to an unrelated open failure that keeps the generic diagnostic.
func bridgeSecretsFailure(err error) bool {
	for _, kind := range []error{wssecret.ErrAbsent, wssecret.ErrKeyMismatch, wssecret.ErrAuthFailed,
		wssecret.ErrIdentityUnavailable, wssecret.ErrKeyringUnreadable, wssecret.ErrMintRefused} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

// reportBridgeOpenFailure publishes why the bridge did not open: a keyring
// failure the operator must repair, or a plain unavailability.
func reportBridgeOpenFailure(d *wsdashboard.Daemon, err error) {
	if bridgeSecretsFailure(err) {
		d.SetRemoteBridgeSecretsBlocked(true)
		return
	}
	d.SetRemoteBridgeUnavailable()
}

func (r *remoteBridge) open(dir string, d *wsdashboard.Daemon, mail *remoteMailbox) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bridge != nil {
		return nil
	}
	mb, err := mail.available()
	if err != nil {
		d.SetRemoteBridgeUnavailable()
		return err
	}
	d.SetRemoteBridgeSecretsBlocked(false)
	secrets, err := openBridgeSecrets()
	if err != nil {
		reportBridgeOpenFailure(d, err)
		return err
	}
	store, err := wsremote.OpenBridgeStore(filepath.Join(dir, wsremote.BridgeDBName), wsremote.BridgeStoreOptions{Secrets: secrets})
	if err != nil {
		reportBridgeOpenFailure(d, err)
		return err
	}
	bridge, err := wsremote.NewBridge(wsremote.BridgeOptions{
		Store: store, Mailbox: mb, Directory: d.RemoteSessionDirectory(mail.classify),
		MeshNotice:   mail.PostMeshNotice,
		SessionInbox: remoteSessionInbox(dir, d),
		CFDeploy:     wsremote.CFDeployOptions{WorkDir: filepath.Join(dir, "cf-remote-relay")},
		Logf:         func(format string, args ...any) { fmt.Fprintf(r.log, format+"\n", args...) },
	})
	if err != nil {
		d.SetRemoteBridgeUnavailable()
		return errors.Join(err, store.Close())
	}
	r.bridge, r.store, r.daemon = bridge, store, d
	d.SetRemoteBridge(bridge)
	return nil
}

func (r *remoteBridge) start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bridge == nil {
		return nil
	}
	return r.bridge.Start(ctx)
}

func (r *remoteBridge) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bridge == nil {
		return nil
	}
	r.daemon.SetRemoteBridge(nil)
	err := r.bridge.Close()
	err = errors.Join(err, r.store.Close())
	r.bridge, r.store, r.daemon = nil, nil, nil
	return err
}
