// -----------
// entry point
// -----------
// `go run ./backend/cmd/xtask <command>` starts here and hands over to the package xtask.

// Command xtask is the task runner and quality gate of the repository.
package main

import (
	"os"

	"homedeck-server/backend/internal/xtask"
)

func main() {
	os.Exit(xtask.Run(os.Args[1:]))
}
