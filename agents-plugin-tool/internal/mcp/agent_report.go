package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// PostChildMail is the daemon runner's Options.ChildMail: it enqueues one
// child runtime mail envelope to the recipient's reply-id queue, attaching
// hold in the same store transaction. Logging, wake, and parent debounce flush
// belong to the runner.
func PostChildMail(recipient string, env wsmailbox.Envelope, hold *wsagent.CollectionMailHold) error {
	if recipient == "" {
		return fmt.Errorf("post child mail: empty recipient")
	}
	return (wsmailbox.Paths{}).Store().Update("child-mail", func(tx *wsmailbox.Tx) error {
		return tx.Enqueue("", recipient, env, mailQueueHold(hold))
	})
}
