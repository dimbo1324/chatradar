// -----------
// entry point
// -----------

// Command transcriber turns recordings into text.
package main

import (
	"os"

	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/transcriber"
)

func main() {
	if platform.Run(transcriber.Service, transcriber.Run) != nil {
		os.Exit(1)
	}
}
