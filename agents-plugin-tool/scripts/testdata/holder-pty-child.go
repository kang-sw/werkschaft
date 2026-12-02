// The measurement runner links the native size adapter from the existing
// platform fixture. Build this image once and reuse its bytes in both revisions.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

var holderPTYSize = func() (int, int, error) { return 0, 0, fmt.Errorf("native size adapter not linked") }

func main() {
	if len(os.Args) > 1 && os.Args[1] == "probe" {
		fmt.Println("PROBE")
		return
	}
	rows, cols, err := holderPTYSize()
	// Core pipe children deliberately have no console.
	fmt.Printf("READY\nPID[%d]\n", os.Getpid())
	if err == nil {
		fmt.Printf("SIZE[%d,%d]\n", rows, cols)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch line := scanner.Text(); line {
		case "size":
			r, c, e := holderPTYSize()
			if e != nil {
				fmt.Println("SIZE_UNAVAILABLE")
			} else {
				fmt.Printf("SIZE[%d,%d]\n", r, c)
			}
		case "exit":
			fmt.Println("FINAL")
			return
		case "LOGIN":
			raw, _ := json.Marshal(map[string]any{"openai": map[string]string{"type": "api_key", "key": "measurement-fixture"}})
			if err := os.WriteFile(filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "auth.json"), raw, 0600); err != nil {
				os.Exit(6)
			}
			fmt.Println("AUTH_WRITTEN")
		default:
			fmt.Printf("REPLY[%s]\n", line)
		}
	}
}
