package main

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

var _ wsremote.AttachPeerHooks = (*remoteMailbox)(nil)

func (m *remoteMailbox) SendReplyAttachments(req wsremote.AttachSendRequest) (wsremote.AttachSendResult, error) {
	store, err := m.available()
	if err != nil {
		return wsremote.AttachSendResult{}, err
	}
	return store.SendReplyAttachments(req)
}

func remoteSessionInbox(dir string, d *wsdashboard.Daemon) func(string) (string, bool) {
	return func(id string) (string, bool) {
		if !wsmailbox.IsValidReplyID(id) || d == nil || d.Index() == nil {
			return "", false
		}
		if _, ok := d.Index().Session(id); !ok {
			return "", false
		}
		return wsinbox.Dir(wsdashboard.SessionDir(dir, id)), true
	}
}
