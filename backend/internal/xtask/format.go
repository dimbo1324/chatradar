// One entry to the formatters: golangci-lint fmt for Go, ruff for Python, dprint for Markdown, TOML,
// YAML, JSON and Dockerfiles. The Rust reference implementation is frozen and is only checked, by
// `xtask legacy`.

package xtask

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
)

const (
	configFormatter = "dprint"

	// filesPerCall keeps a command line under the 32,767 characters Windows allows.
	filesPerCall = 200
)

func runFormat(space *workspace, options []string) error {
	if slices.Contains(options, stagedOption) {
		return formatStaged(space)
	}

	return withoutSkip(formatAll(space, slices.Contains(options, checkOption)))
}

// formatAll runs every formatter, also after one has failed; with check nothing is written.
//
//nolint:revive // the option --check
func formatAll(space *workspace, check bool) error {
	golang := invocation{program: linter, arguments: []string{formatCommand}}
	python := pythonCall("run", "ruff", "format")
	config := invocation{program: configFormatter, arguments: []string{formatCommand}}
	if check {
		// With a difference to show, each tool exits with a failure.
		golang.arguments = append(golang.arguments, "--diff")
		python.arguments = append(python.arguments, "--check")
		config.arguments = []string{"check"}
	}

	return errors.Join(
		space.run(golang),
		withoutSkip(space.runInstalled(python, "the Python files are not formatted")),
		withoutSkip(space.runInstalled(config, "Markdown, TOML, YAML and JSON are not formatted")),
	)
}

// runInstalled runs a program that a developer's machine may lack.
func (w *workspace) runInstalled(call invocation, consequence string) error {
	if !isInstalled(call.program) {
		return w.withoutTool(call.program, consequence)
	}

	return w.run(call)
}

// stagedFiles are the staged files by their formatter, relative to the root.
type stagedFiles struct {
	golang []string
	python []string
	config []string
	// partial are files with both staged and unstaged changes.
	partial []string
}

// formatStaged formats only fully staged files and stages them again. A partially staged file is
// skipped and named: formatting and adding it would silently commit its unstaged half.
func formatStaged(space *workspace) error {
	staged, err := findStaged(space)
	if err != nil {
		return err
	}
	for _, name := range staged.partial {
		space.warn("partially staged, left unformatted (run `" + invocationName + " fmt`): " + name)
	}

	return errors.Join(
		restage(space, staged.golang, invocation{program: linter, arguments: []string{formatCommand}}),
		restage(space, staged.python, invocation{
			program: uv, arguments: []string{"run", "--project", pythonFolder, "ruff", "format"},
		}),
		restage(space, staged.config, invocation{
			program: configFormatter, arguments: []string{formatCommand, "--allow-no-files"},
		}),
	)
}

// restage formats the files with the given program and stages the result.
func restage(space *workspace, files []string, formatter invocation) error {
	if len(files) == 0 {
		return nil
	}
	for batch := range slices.Chunk(files, filesPerCall) {
		format := formatter
		format.files = batch
		err := space.runInstalled(format, "its staged files stay as they are")
		if errors.Is(err, errSkipped) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := space.run(invocation{program: git, arguments: []string{"add", "--"}, files: batch}); err != nil {
			return err
		}
	}

	return nil
}

func findStaged(space *workspace) (stagedFiles, error) {
	staged, err := gitPaths(space, "diff", "--cached", "--name-only", "--diff-filter=ACMR", "-z")
	if err != nil {
		return stagedFiles{}, fmt.Errorf("list the staged files: %w", err)
	}
	unstaged, err := gitPaths(space, "diff", "--name-only", "-z")
	if err != nil {
		return stagedFiles{}, fmt.Errorf("list the unstaged files: %w", err)
	}

	var files stagedFiles
	for _, name := range staged {
		info, err := os.Stat(space.path(name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if slices.Contains(unstaged, name) {
			files.partial = append(files.partial, name)

			continue
		}
		files.sort(name)
	}

	return files, nil
}

// sort puts a file on its formatter's list. What is frozen or generated is on none.
func (s *stagedFiles) sort(name string) {
	if strings.HasPrefix(name, "legacy/") {
		return
	}
	switch base := path.Base(name); {
	case path.Ext(name) == ".go":
		s.golang = append(s.golang, name)
	case path.Ext(name) == ".py" && strings.HasPrefix(name, pythonFolder+"/"):
		// The settings of ruff are those of python/; a script elsewhere is on no formatter's list.
		s.python = append(s.python, name)
	case strings.HasSuffix(base, "Dockerfile"),
		slices.Contains([]string{".md", ".toml", ".json", ".jsonc", ".yaml", ".yml"}, path.Ext(name)):
		// dprint leaves out what dprint.json excludes, also when a file is named.
		s.config = append(s.config, name)
	}
}
