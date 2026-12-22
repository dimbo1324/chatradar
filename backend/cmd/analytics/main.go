// -----------
// entry point
// -----------

// Command analytics counts, groups and scores the archived messages.
package main

import (
	"os"

	"homedeck-server/backend/internal/analytics"
	"homedeck-server/backend/internal/platform"
)

func main() {
	if platform.Run(analytics.Service, analytics.Run) != nil {
		os.Exit(1)
	}
}
