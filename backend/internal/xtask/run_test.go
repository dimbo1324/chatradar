// Tests of the command line, the commit message rule, the gate's summary and the choice of files.

package xtask

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestOptionsACommandDoesNotKnowAreRefused(t *testing.T) {
	t.Parallel()

	known := map[string]command{}
	for _, one := range commands() {
		known[one.name] = one
	}
	for _, accepted := range []struct {
		name    string
		options []string
	}{
		{"gate", nil},
		{"gate", []string{"--quick"}},
		{"fmt", []string{"--check"}},
		{"commit-msg", []string{"file"}},
	} {
		if err := known[accepted.name].accepts(accepted.options); err != nil {
			t.Errorf("%s %v: %v", accepted.name, accepted.options, err)
		}
	}
	for _, refused := range []struct {
		name    string
		options []string
	}{
		{"gate", []string{"--quik"}},
		{"doctor", []string{"--quick"}},
		{"commit-msg", nil},
		{"gate", []string{"extra"}},
	} {
		if known[refused.name].accepts(refused.options) == nil {
			t.Errorf("%s %v is accepted", refused.name, refused.options)
		}
	}
}

func TestTheUsageNamesEveryCommandOnce(t *testing.T) {
	t.Parallel()

	text := usage()
	for _, one := range commands() {
		if strings.Count(text, "\n  "+one.name) != 1 {
			t.Errorf("%s is not named exactly once", one.name)
		}
	}
}

func TestCommitSubjectsThatSayWhatAndWhyAreAccepted(t *testing.T) {
	t.Parallel()

	for _, message := range []string{
		"feat(indexer): read a rewritten part again",
		"fix!: refuse a replayed event",
		"docs: what was built and what was not [skip ci]\n\nBody.",
		"# a comment of git\n\nchore: move the toolchain to go1.27.5",
		"Merge branch 'feat/x'",
	} {
		if err := checkCommitMessage(message); err != nil {
			t.Errorf("%q: %v", message, err)
		}
	}
}

func TestVagueOrMalformedCommitSubjectsAreRefused(t *testing.T) {
	t.Parallel()

	for _, message := range []string{
		"", "# only a comment", "update", "feat: wip", "feature: add x", "feat(core: add x",
		"feat(): add x", "feat: ", "fix: " + strings.Repeat("a", maxSubjectLength),
	} {
		if checkCommitMessage(message) == nil {
			t.Errorf("%q is accepted", message)
		}
	}
}

func TestTheGateRunsEveryStepAndReportsEachOutcome(t *testing.T) {
	t.Parallel()
	space := newTestSpace(t, nil)
	calls := 0
	outcomes := space.execute([]step{
		{"good", func() error { calls++; return nil }},
		{"bad", func() error { calls++; return errors.New("broken") }},
		{"absent", func() error { calls++; return errSkipped }},
	})

	if calls != len(outcomes) {
		t.Errorf("%d of %d steps ran", calls, len(outcomes))
	}
	statuses := make([]string, 0, len(outcomes))
	for _, one := range outcomes {
		statuses = append(statuses, one.Status)
	}
	if !slices.Equal(statuses, []string{passed, failed, skipped}) {
		t.Errorf("statuses %v", statuses)
	}
	if space.report(outcomes, depth{quick: true}) == nil {
		t.Error("a failed step does not fail the gate")
	}
	if err := space.report(outcomes[:1], depth{quick: true}); err != nil {
		t.Error(err)
	}

	encoded, err := os.ReadFile(space.path(gateReport))
	if err != nil {
		t.Fatal(err)
	}
	var result gateResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Passed || !result.Quick || len(result.Steps) != 1 {
		t.Errorf("unexpected report: %+v", result)
	}
}

func TestTheQuickGateIsTheStartOfTheFullOne(t *testing.T) {
	t.Parallel()
	space := newTestSpace(t, nil)
	quick, full := gateSteps(space, depth{quick: true}), gateSteps(space, depth{})

	if len(quick) >= len(full) {
		t.Fatalf("the quick gate has %d steps, the full one %d", len(quick), len(full))
	}
	for index, one := range quick {
		if one.name != full[index].name {
			t.Errorf("step %d is %q and %q", index, one.name, full[index].name)
		}
	}
}

func TestAChangeOfWhatTheRustCodeReadsTouchesIt(t *testing.T) {
	t.Parallel()

	for name, wanted := range map[string]bool{
		"db/migrations/0011_next.sql": true, "contracts/storage/keys.json": true,
		"legacy/rust/Cargo.toml": true, "deploy/compose.yaml": true, "CHANGELOG.md": true,
		"backend/internal/xtask/run.go": false, "docs/SPEC.md": false, "python/README.md": false,
	} {
		if touchesLegacy([]string{"README.md", name}) != wanted {
			t.Errorf("%s: want %t", name, wanted)
		}
	}
	if touchesLegacy(nil) {
		t.Error("no change touches it")
	}
}

func TestStagedFilesGoToTheirFormatter(t *testing.T) {
	t.Parallel()

	var files stagedFiles
	for _, name := range []string{
		"backend/cmd/xtask/main.go", "python/bot/a.py", "README.md", "deploy/docker/go.Dockerfile",
		"legacy/rust/Cargo.toml", "db/migrations/0001.sql", "deploy/smoke/script.py",
	} {
		files.sort(name)
	}
	if !slices.Equal(files.golang, []string{"backend/cmd/xtask/main.go"}) ||
		!slices.Equal(files.python, []string{"python/bot/a.py"}) ||
		!slices.Equal(files.config, []string{"README.md", "deploy/docker/go.Dockerfile"}) {
		t.Errorf("unexpected lists: %+v", files)
	}
}

func TestAPrintedCommandNamesAFewFilesAndCountsTheRest(t *testing.T) {
	t.Parallel()

	call := invocation{program: git, arguments: []string{"add", "--"}, files: []string{"a", "b"}}
	if printed := call.String(); printed != "git add -- a b" {
		t.Errorf("%q", printed)
	}
	call.files = []string{"a", "b", "c", "d", "e"}
	if printed := call.String(); printed != "git add -- a b c and 2 more" {
		t.Errorf("%q", printed)
	}
}

func TestTheOutputOfAProgramIsCapturedAndItsFailureNamed(t *testing.T) {
	t.Parallel()
	space := newTestSpace(t, nil)

	output, err := space.capture(invocation{program: "go", arguments: []string{"version"}})
	if err != nil || !strings.HasPrefix(output, "go version ") {
		t.Errorf("%q, %v", output, err)
	}
	failing := invocation{program: "go", arguments: []string{"no-such-command"}}
	if _, err := space.capture(failing); err == nil || !strings.Contains(err.Error(), "no-such-command") {
		t.Errorf("the failure is not named: %v", err)
	}
	if space.run(failing) == nil {
		t.Error("a failed run is a success")
	}
	if space.run(invocation{program: "no-such-program-here"}) == nil {
		t.Error("a program that is not there is a success")
	}
}
