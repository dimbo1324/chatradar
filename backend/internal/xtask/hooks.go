// The git hooks: their installation and the check of a commit message, `type(scope)!: subject`
// (Conventional Commits).

package xtask

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// hooksFolder holds the tracked hooks of the repository.
	hooksFolder = ".githooks"

	// maxSubjectLength is counted in characters. The history this repository continues has long
	// subjects that say what and why, so the limit only stops a whole paragraph.
	maxSubjectLength = 120
)

func commitTypes() []string {
	return []string{
		"feat", "fix", "refactor", "perf", "test", "docs", "build", "ci", "chore", "security", "revert",
	}
}

// emptySubjects say nothing about a change.
func emptySubjects() []string {
	return []string{"fix", "update", "wip", "changes", "final", "misc", "123"}
}

func runInstallHooks(space *workspace, _ []string) error {
	if !space.has(".git") {
		return errors.New("there is no git repository here yet; run `git init` first")
	}
	err := space.run(invocation{
		program: git, arguments: []string{"config", "core.hooksPath", hooksFolder},
	})
	if err != nil {
		return err
	}
	space.log("installed: pre-commit (format), commit-msg (message), pre-push (quick gate)")

	return nil
}

func runCommitMessage(_ *workspace, options []string) error {
	message, err := os.ReadFile(options[0])
	if err != nil {
		return fmt.Errorf("read the commit message: %w", err)
	}

	return checkCommitMessage(string(message))
}

// subjectOf is the first line that is neither blank nor a comment of git.
func subjectOf(message string) string {
	for line := range strings.SplitSeq(message, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return trimmed
		}
	}

	return ""
}

func checkCommitMessage(message string) error {
	subject := subjectOf(message)
	if subject == "" {
		return errors.New("the commit message is empty")
	}
	// Git writes these itself.
	if strings.HasPrefix(subject, "Merge ") || strings.HasPrefix(subject, `Revert "`) {
		return nil
	}

	header, description, split := strings.Cut(subject, ": ")
	if !split {
		return fmt.Errorf("the subject must look like `type(scope): what and why`, got `%s`", subject)
	}
	scoped := strings.TrimSuffix(header, "!")
	kind, scope, hasScope := strings.Cut(scoped, "(")
	if !slices.Contains(commitTypes(), kind) {
		return fmt.Errorf("unknown commit type `%s`; allowed: %s",
			kind, strings.Join(commitTypes(), ", "))
	}
	if hasScope && (len(scope) < len("x)") || !strings.HasSuffix(scope, ")")) {
		return errors.New("the scope must be named and closed: `type(scope): subject`")
	}
	description = strings.TrimSpace(description)
	if description == "" || slices.Contains(emptySubjects(), strings.ToLower(description)) {
		return fmt.Errorf("`%s` says nothing; describe what changed and why", subject)
	}
	if utf8.RuneCountInString(subject) > maxSubjectLength {
		return fmt.Errorf("the subject is longer than %d characters", maxSubjectLength)
	}

	return nil
}
