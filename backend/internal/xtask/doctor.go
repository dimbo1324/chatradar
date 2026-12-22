// A read-only report of the tools on this machine; it never installs or changes anything.

package xtask

import (
	"fmt"
	"strings"
)

const versionFlag = "--version"

// tool is a program the repository uses and how to ask for its version.
type tool struct {
	program   string
	arguments []string
	required  bool
	purpose   string
}

func tools() []tool {
	version := []string{versionFlag}

	return []tool{
		{git, version, true, "history and hooks"},
		{"go", []string{"version"}, true, "the product and this runner"},
		// The race detector is built with cgo, which on Windows needs gcc.
		{"gcc", version, true, "go test -race"},
		{linter, version, true, "lint and format of Go"},
		{testRunner, version, true, "the Go tests and their JUnit report"},
		{vulnerabilityFinder, []string{"-version"}, true, "known vulnerabilities"},
		// It has no version to print.
		{licenceChecker, []string{"help"}, true, "licences of the dependencies"},
		{configFormatter, version, true, "format of Markdown, TOML, YAML and JSON"},
		{uv, version, true, "the Python services"},
		{docker, []string{"compose", "version"}, true, "the stack and the tests with containers"},
		{cargo, version, false, "the Rust reference implementation, until it is ported"},
		{"cargo-deny", version, false, "the same"},
	}
}

func runDoctor(space *workspace, _ []string) error {
	var missing []string
	for _, wanted := range tools() {
		answer, err := space.capture(invocation{program: wanted.program, arguments: wanted.arguments})
		firstLine, _, _ := strings.Cut(strings.TrimSpace(answer), "\n")
		switch {
		case err == nil:
			space.log(fmt.Sprintf("OK        %-14s %s", wanted.program, strings.TrimSpace(firstLine)))
		case wanted.required:
			space.log(fmt.Sprintf("MISSING   %-14s needed for %s", wanted.program, wanted.purpose))
			missing = append(missing, wanted.program)
		default:
			space.log(fmt.Sprintf("optional  %-14s not installed; for %s", wanted.program, wanted.purpose))
		}
	}

	if !hooksInstalled(space) {
		space.log("MISSING   git hooks      run `" + invocationName + " install-hooks`")
		missing = append(missing, "git hooks")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing: %s", strings.Join(missing, ", "))
	}

	return nil
}

func hooksInstalled(space *workspace) bool {
	// Git fails when the value is not set, which reads the same as an empty one.
	value, err := space.capture(invocation{
		program: git, arguments: []string{"config", "--get", "core.hooksPath"},
	})

	return err == nil && strings.TrimSpace(value) == hooksFolder
}
