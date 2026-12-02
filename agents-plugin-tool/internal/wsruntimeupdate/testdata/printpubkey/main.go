// Command printpubkey prints wsruntimeupdate.DefaultPubkey so a test can prove
// that the release -ldflags -X symbol (DefaultPubkeyLDFlag) reaches it.
package main

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsruntimeupdate"
)

func main() { fmt.Print(wsruntimeupdate.DefaultPubkey) }
