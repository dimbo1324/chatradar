// Tests of the rule synchronisation: what the generated files hold, that drift is found and that
// a stale mirror is removed.

package xtask

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// discard is a transcript that keeps nothing.
type discard struct{ io.Writer }

func (discard) Close() error { return nil }

// newTestSpace is a workspace over an empty folder with the given files.
func newTestSpace(t *testing.T, files map[string]string) *workspace {
	t.Helper()

	space := &workspace{
		root: t.TempDir(), transcript: discard{io.Discard}, console: io.Discard, errorsTo: io.Discard,
	}
	for name, text := range files {
		if err := space.writeFile(name, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}

	return space
}

func rulesFixture() map[string]string {
	return map[string]string{
		"internal/ai/universal/01-first.md":  "# First\n\nAlways one.\n",
		"internal/ai/project/10-second.md":   "# Second\n\n<!-- tier: extended -->\n\n> **Essence.** In short.\n\nLong text.\n",
		".claude/agents/hd-one.md":           "---\nname: hd-one\ndescription: Says \"one\"\ntools: Read\n---\n\nDo one thing.\n",
		".claude/skills/ship/SKILL.md":       "---\nname: ship\n---\n\nSteps.\r\n",
		".codex/agents/hd-gone.toml":         "name = \"hd-gone\"\n",
		".codex/skills/gone/SKILL.md":        "old\n",
		"internal/ai/universal/ignored.text": "not a module\n",
	}
}

func TestSyncWritesTheDocumentAndTheMirrorsAndRemovesTheStaleOnes(t *testing.T) {
	t.Parallel()
	space := newTestSpace(t, rulesFixture())

	if err := checkAgents(space); err == nil {
		t.Fatal("drift is not found before the first run")
	}
	if err := runSyncAgents(space, nil); err != nil {
		t.Fatal(err)
	}
	if err := checkAgents(space); err != nil {
		t.Fatalf("drift right after the run: %v", err)
	}

	document, err := space.read(agentsDocument)
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{
		"<!-- module: universal/01-first.md -->", "Always one.", "## Second",
		"File: `internal/ai/project/10-second.md`", "In short.",
	} {
		if !strings.Contains(document, wanted) {
			t.Errorf("the document lacks %q", wanted)
		}
	}
	if strings.Contains(document, "Long text.") {
		t.Error("the text of an extended module is in the document")
	}

	mirror, err := space.read(".codex/agents/hd-one.toml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mirror, `description = "Says \"one\""`) || strings.Contains(mirror, "tools") {
		t.Errorf("unexpected mirror:\n%s", mirror)
	}
	skill, err := os.ReadFile(space.path(".codex/skills/ship/SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(skill), "\r") {
		t.Error("the mirror of a skill keeps CRLF")
	}
	for _, gone := range []string{".codex/agents/hd-gone.toml", ".codex/skills/gone/SKILL.md"} {
		if space.has(gone) {
			t.Errorf("%s is still there", gone)
		}
	}
}

func TestAHandEditOfAGeneratedFileIsDrift(t *testing.T) {
	t.Parallel()
	space := newTestSpace(t, rulesFixture())
	if err := runSyncAgents(space, nil); err != nil {
		t.Fatal(err)
	}
	if err := space.writeFile(".codex/agents/hd-one.toml", []byte("edited\n")); err != nil {
		t.Fatal(err)
	}

	err := checkAgents(space)
	if err == nil || !strings.Contains(err.Error(), "hd-one.toml") {
		t.Errorf("the drift is not named: %v", err)
	}
}

func TestRulesThatCannotBeAssembledAreRefused(t *testing.T) {
	t.Parallel()

	for name, files := range map[string]map[string]string{
		"no essence":       {"internal/ai/project/10-a.md": "# A\n<!-- tier: extended -->\n"},
		"over the budget":  {"internal/ai/project/10-a.md": "# A\n" + strings.Repeat("rule\n", agentsBudget/4)},
		"no front matter":  {".claude/agents/a.md": "Do it.\n"},
		"no description":   {".claude/agents/a.md": "---\nname: a\n---\nDo it.\n"},
		"quotes of a TOML": {".claude/agents/a.md": "---\nname: a\ndescription: b\n---\nDo '''it'''.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := runSyncAgents(newTestSpace(t, files), nil); err == nil {
				t.Error("accepted")
			}
		})
	}
}

// The rules of this repository themselves, beside the invented ones above.
func TestTheRepositoryIsInSync(t *testing.T) {
	t.Parallel()
	root, err := findRoot(mustGetwd(t))
	if err != nil {
		t.Fatal(err)
	}
	space := newTestSpace(t, nil)
	space.root = root

	if err := checkAgents(space); err != nil {
		t.Error(err)
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	return folder
}

func TestTheRootIsFoundFromBelowAndNotOutside(t *testing.T) {
	t.Parallel()
	space := newTestSpace(t, map[string]string{"go.mod": "module x\n", "a/b/c.txt": ""})

	found, err := findRoot(space.path("a/b"))
	if err != nil || found != space.root {
		t.Errorf("found %q, %v", found, err)
	}
	if _, err := findRoot(filepath.VolumeName(space.root) + string(filepath.Separator)); err == nil {
		t.Error("a root is found above the repository")
	}
}
