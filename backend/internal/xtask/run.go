// The command line of xtask: the table of commands, the usage text, the dispatch of the first
// word to its command and the exit code.

// Package xtask runs the routine jobs of the repository: the quality gate, the formatters, the
// synchronisation of the assistants' rules, the git hooks and the diagnostics of a machine. It uses
// the standard library only, so it builds before any dependency of the product is downloaded.
package xtask

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

const (
	exitSuccess = 0
	exitFailure = 1

	quickOption  = "--quick"
	dockerOption = "--docker"
	checkOption  = "--check"
	stagedOption = "--staged"

	// formatCommand is a command here and the word golangci-lint, dprint and cargo use for it too.
	formatCommand = "fmt"

	// invocationName is how a person starts this program; texts and generated files quote it.
	invocationName = "go run ./backend/cmd/xtask"
)

// depth is how much a run of the checks covers.
type depth struct {
	// quick leaves out the tests and what needs a build of everything.
	quick bool
	// docker adds the tests that start containers.
	docker bool
}

func depthOf(options []string) depth {
	return depth{
		quick:  slices.Contains(options, quickOption),
		docker: slices.Contains(options, dockerOption),
	}
}

// helpWords ask for the usage text.
var helpWords = []string{"help", "--help", "-h"}

// command is one word of the command line. An option the command does not name in options is
// refused, so a mistyped `--quik` never runs the wrong thing silently.
type command struct {
	name    string
	options []string
	// operand names the one free argument the command takes; empty when it takes none.
	operand string
	summary string
	run     func(space *workspace, options []string) error
}

func commands() []command {
	return []command{
		{
			name: "gate", options: []string{quickOption, dockerOption},
			summary: "The full quality gate, mandatory before a merge; --quick is what the pre-push hook runs",
			run:     runGate,
		},
		{
			name: formatCommand, options: []string{checkOption, stagedOption},
			summary: "Format every language in place; --check only looks, --staged is the pre-commit hook",
			run:     runFormat,
		},
		{name: "lint", summary: "golangci-lint, ruff and pyright", run: runLint},
		{
			name: "test", options: []string{dockerOption},
			summary: "The Go and Python tests; --docker adds those that need containers",
			run:     runTests,
		},
		{name: "deny", summary: "govulncheck and go-licenses", run: runDeny},
		{
			name: "python", options: []string{quickOption, dockerOption},
			summary: "Only the checks of the Python services",
			run:     runPython,
		},
		{
			name: "legacy", options: []string{quickOption, dockerOption},
			summary: "The checks of the Rust reference implementation in legacy/rust",
			run:     runLegacy,
		},
		{
			name: "sync-agents", options: []string{checkOption},
			summary: "Generate AGENTS.md and .codex/ from internal/ai/ and .claude/",
			run:     runSyncAgents,
		},
		{name: "install-hooks", summary: "Point git at .githooks/ (once per clone)", run: runInstallHooks},
		{
			name: "commit-msg", operand: "<message file>",
			summary: "Check the subject of a commit message (the commit-msg hook)",
			run:     runCommitMessage,
		},
		{name: "doctor", summary: "Read-only diagnostics of the tools on this machine", run: runDoctor},
	}
}

// Run runs one command and returns the exit code; arguments are the words after the program.
func Run(arguments []string) int {
	if len(arguments) == 0 || slices.Contains(helpWords, arguments[0]) {
		fmt.Print(usage())

		return exitSuccess
	}

	if err := dispatch(arguments[0], arguments[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "xtask: %v\n", err)

		return exitFailure
	}

	return exitSuccess
}

func dispatch(name string, options []string) error {
	known := commands()
	index := slices.IndexFunc(known, func(candidate command) bool { return candidate.name == name })
	if index < 0 {
		return fmt.Errorf("unknown command `%s`\n\n%s", name, usage())
	}
	chosen := known[index]
	if err := chosen.accepts(options); err != nil {
		return err
	}

	space, err := openWorkspace(name)
	if err != nil {
		return err
	}

	return errors.Join(chosen.run(space, options), space.close())
}

// accepts refuses what the command does not take.
func (c command) accepts(options []string) error {
	operands := 0
	for _, option := range options {
		if !strings.HasPrefix(option, "-") {
			operands++

			continue
		}
		if !slices.Contains(c.options, option) {
			return fmt.Errorf("`%s` has no option `%s`; it takes: %s", c.name, option, c.takes())
		}
	}
	if wanted := c.operands(); operands != wanted {
		return fmt.Errorf("`%s` takes %d argument(s), got %d; it takes: %s",
			c.name, wanted, operands, c.takes())
	}

	return nil
}

func (c command) operands() int {
	if c.operand == "" {
		return 0
	}

	return 1
}

func (c command) takes() string {
	words := make([]string, 0, len(c.options)+1)
	for _, option := range c.options {
		words = append(words, "["+option+"]")
	}
	if c.operand != "" {
		words = append(words, c.operand)
	}
	if len(words) == 0 {
		return "nothing"
	}

	return strings.Join(words, " ")
}

func usage() string {
	var text strings.Builder
	fmt.Fprintf(&text, "usage: %s <command> [options]\n\n", invocationName)
	for _, known := range commands() {
		heading := known.name
		if takes := known.takes(); takes != "nothing" {
			heading += " " + takes
		}
		fmt.Fprintf(&text, "  %s\n      %s\n", heading, known.summary)
	}

	return text.String()
}
