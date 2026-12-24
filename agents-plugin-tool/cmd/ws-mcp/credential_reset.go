package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// keyringResetNow stamps the quarantined names; tests pin it.
var keyringResetNow = time.Now

// keyringResetReport is `credential reset-keyring`'s JSON output.
type keyringResetReport struct {
	Confirmed bool                           `json:"confirmed"`
	Moves     []wsdashboard.KeyringResetMove `json:"moves"`
}

// credentialResetKeyring runs `credential reset-keyring [--confirm]`: the
// offline recovery for sealed stores no keyring here can open. It runs only
// outside a daemon and never forwards (the daemon holds the bridge database
// exclusively); without --confirm it lists the moves and changes nothing.
func (c *hostedCLI) credentialResetKeyring(args []string) int {
	const name = "credential reset-keyring"
	const usage = "usage: ws-mcp credential reset-keyring [--confirm] [--format json]"
	fs := c.flags(name)
	confirm := fs.Bool("confirm", false, "move the files aside (without it, only list them)")
	format := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return c.failed(name, errors.New(usage))
	}
	if c.host != nil {
		return c.failed(name, errors.New("the dashboard daemon is running; stop the daemon first, then run the ws-mcp binary directly"))
	}
	dir, err := wsdashboard.Dir(c.getenv(wsstate.EnvCacheHome))
	if err != nil {
		return c.failed(name, err)
	}
	credPath, err := c.credentialPath()
	if err != nil {
		return c.failed(name, err)
	}
	moves, err := wsdashboard.ResetKeyringOffline(dir, credPath, *confirm, keyringResetNow())
	if moves == nil {
		moves = []wsdashboard.KeyringResetMove{}
	}
	var text strings.Builder
	switch {
	case len(moves) == 0:
		text.WriteString("No keyring or sealed store files to move.\n")
	case *confirm:
		fmt.Fprintf(&text, "Moved %d files aside:\n", len(moves))
	default:
		fmt.Fprintf(&text, "Would move %d files aside:\n", len(moves))
	}
	for _, move := range moves {
		fmt.Fprintf(&text, "  %s -> %s\n", move.From, move.To)
	}
	switch {
	case len(moves) == 0:
	case *confirm:
		text.WriteString("Nothing was deleted. The next daemon start creates a new keyring; sign in and re-pair again.\n")
	default:
		text.WriteString("Nothing was moved. Stop the daemon, then run `ws-mcp credential reset-keyring --confirm`.\n")
	}
	return c.output(name, *format, keyringResetReport{Confirmed: *confirm, Moves: moves}, text.String(), err)
}
