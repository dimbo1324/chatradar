package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStringPrefersVariableThenFileThenDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var env Env

	if got := env.String("TEST_TOKEN", "default"); got != "default" {
		t.Errorf("nothing set: got %q", got)
	}
	t.Setenv("CHATRADAR_TEST_TOKEN_FILE", path)
	if got := env.String("TEST_TOKEN", "default"); got != "from-file" {
		t.Errorf("file set: got %q", got)
	}
	t.Setenv("CHATRADAR_TEST_TOKEN", "direct")
	if got := env.String("TEST_TOKEN", "default"); got != "direct" {
		t.Errorf("both set: got %q", got)
	}
	if err := env.Err(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRequiredReportsEveryMissingVariable(t *testing.T) {
	var env Env
	env.Required("TEST_ONE")
	env.Required("TEST_TWO")
	if len(env.errs) != 2 {
		t.Fatalf("want 2 errors, got %v", env.Err())
	}
}
