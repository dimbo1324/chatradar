// The owner's specification must stay what the owner wrote: this test notices any change of it.
package xtask

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// specSHA256 is the hash of docs/SPEC.md as it came from homedeck. Only a new version from the owner changes
// it, together with a row in docs/spec-changes.md.
const specSHA256 = "9a73a9a19e4572af558e9c9c909855ca3fe2742733353cf43dc00e4dd533c2bb"

func TestTheSpecificationIsUntouched(t *testing.T) {
	t.Parallel()

	root, err := findRoot(mustGetwd(t))
	if err != nil {
		t.Fatal(err)
	}

	text, err := os.ReadFile(filepath.Join(root, "docs", "SPEC.md"))
	if err != nil {
		t.Fatalf("the specification is missing: %v", err)
	}

	sum := sha256.Sum256(text)
	if got := hex.EncodeToString(sum[:]); got != specSHA256 {
		t.Fatalf("docs/SPEC.md changed (%s): deviations belong in docs/spec-changes.md", got)
	}
}
