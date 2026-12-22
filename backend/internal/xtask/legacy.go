// The Rust reference implementation in legacy/rust. It is frozen, but until a service is ported its
// image is built from it, and its tests read the shared contracts, migrations and deployment files.
// So the gate checks it whenever a change touches one of those, and `xtask legacy` at any time.

package xtask

import (
	"errors"
	"slices"
	"strings"
)

const (
	cargo        = "cargo"
	git          = "git"
	legacyFolder = "legacy/rust/server"

	mainBranch       = "main"
	remoteMainBranch = "origin/" + mainBranch
)

// legacyInputs are the paths whose change can break the Rust code or its tests.
func legacyInputs() []string {
	return []string{"legacy/rust/", "contracts/", "db/migrations/", "deploy/", "CHANGELOG.md"}
}

func runLegacy(space *workspace, options []string) error {
	return withoutSkip(checkLegacy(space, depthOf(options)))
}

func legacyCall(arguments ...string) invocation {
	return invocation{program: cargo, folder: legacyFolder, arguments: arguments}
}

func checkLegacy(space *workspace, wanted depth) error {
	if !isInstalled(cargo) {
		return space.withoutTool(cargo, "the Rust reference implementation is not checked")
	}
	calls := []invocation{
		legacyCall(formatCommand, "--all", "--check"),
		legacyCall("clippy", "--workspace", "--all-targets", "--locked", "--", "-D", "warnings"),
	}
	if !wanted.quick {
		tests := legacyCall("test", "--workspace", "--locked", "--no-fail-fast")
		if wanted.docker {
			tests.arguments = append(tests.arguments, "--", "--include-ignored")
		}
		calls = append(calls, tests)
	}

	return space.runAll(append(calls, legacyCall("deny", "--config", "../deny.toml", "check")))
}

// legacyWhenTouched is the step of the gate: skipped, with the reason, when nothing the Rust code
// depends on has changed since the main branch. The CI has a job of its own for it, because a cold
// build takes longer than everything else together.
func legacyWhenTouched(space *workspace, wanted depth) error {
	if !space.has(legacyFolder) {
		space.log("SKIP: legacy/rust is gone, every service is in Go")

		return errSkipped
	}
	if isCI() {
		space.log("SKIP: the job `legacy` of .github/workflows/ci.yml checks it")

		return errSkipped
	}
	base, found := mainCommit(space)
	if !found {
		space.warn("there is no branch " + mainBranch + " to compare with, so what changed is " +
			"unknown; run `" + invocationName + " legacy` by hand")

		return errSkipped
	}
	changed, err := changedSince(space, base)
	if err != nil {
		return err
	}
	if !touchesLegacy(changed) {
		space.log("SKIP: no change under " + strings.Join(legacyInputs(), ", "))

		return errSkipped
	}

	return checkLegacy(space, wanted)
}

func touchesLegacy(changed []string) bool {
	return slices.ContainsFunc(changed, func(name string) bool {
		return slices.ContainsFunc(legacyInputs(), func(input string) bool {
			return strings.HasPrefix(name, input)
		})
	})
}

// mainCommit is where this branch left main. There is none in a folder without git and before the
// first commit.
func mainCommit(space *workspace) (string, bool) {
	for _, branch := range []string{mainBranch, remoteMainBranch} {
		base, err := space.capture(invocation{
			program: git, arguments: []string{"merge-base", "HEAD", branch},
		})
		if err == nil {
			return strings.TrimSpace(base), true
		}
	}

	return "", false
}

// changedSince names every file that differs from the commit: committed, uncommitted and untracked.
func changedSince(space *workspace, base string) ([]string, error) {
	differing, first := gitPaths(space, "diff", "--name-only", "-z", base)
	untracked, second := gitPaths(space, "ls-files", "--others", "--exclude-standard", "-z")

	return append(differing, untracked...), errors.Join(first, second)
}

// gitPaths runs a git command that prints paths ended with a zero byte.
func gitPaths(space *workspace, arguments ...string) ([]string, error) {
	output, err := space.capture(invocation{program: git, arguments: arguments})
	if err != nil {
		return nil, err
	}
	names := strings.Split(output, "\x00")

	return slices.DeleteFunc(names, func(name string) bool { return name == "" }), nil
}
