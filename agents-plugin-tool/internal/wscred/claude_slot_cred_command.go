package wscred

import (
	"encoding/hex"
	"errors"
	"fmt"
)

const claudeKeychainStdinLimit = 3800

var errClaudeKeychainPayloadTooLarge = errors.New("claude keychain payload exceeds secure stdin limit")

// buildClaudeKeychainWriteCommand builds the security interactive command so
// credential bytes only travel through stdin, never through process arguments.
func buildClaudeKeychainWriteCommand(account, service string, payload []byte) (args []string, stdin []byte, err error) {
	hexPayload := hex.EncodeToString(payload)
	line := fmt.Sprintf("add-generic-password -U -a %q -s %q -X %q\n", account, service, hexPayload)
	if len(line) > claudeKeychainStdinLimit {
		return nil, nil, errClaudeKeychainPayloadTooLarge
	}
	return []string{"-i"}, []byte(line), nil
}
