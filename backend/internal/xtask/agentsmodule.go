// What AGENTS.md and the Codex mirrors are made of: a rule module with its tier, title and essence,
// and a subagent with its front matter.

package xtask

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

const (
	// extendedMarker marks a module of which AGENTS.md gets only the title, the path and the essence.
	extendedMarker = "<!-- tier: extended -->"
	// markerWindow is how many first lines the marker counts in, so a module may quote it below.
	markerWindow = 5
	// essencePrefix opens the one-line summary an extended module must have.
	essencePrefix = "> **Essence.**"

	frontOpen  = "---\n"
	frontClose = "\n---\n"

	// tomlQuotes would end the text of a mirror early.
	tomlQuotes = "'''"
)

// globbed names the files under root that match a pattern written with `/`.
func globbed(root, pattern string) ([]string, error) {
	names, err := fs.Glob(os.DirFS(root), pattern)
	if err != nil {
		return nil, fmt.Errorf("match %s: %w", pattern, err)
	}

	return names, nil
}

type ruleModule struct {
	path string
	text string
}

func (m ruleModule) isExtended() bool {
	first := strings.SplitN(m.text, "\n", markerWindow+1)

	return slices.ContainsFunc(first[:min(markerWindow, len(first))], func(line string) bool {
		return strings.TrimSpace(line) == extendedMarker
	})
}

// after is the rest of the first line that starts with the prefix.
func (m ruleModule) after(prefix string) (string, bool) {
	for line := range strings.SplitSeq(m.text, "\n") {
		if rest, found := strings.CutPrefix(line, prefix); found {
			return strings.TrimSpace(rest), true
		}
	}

	return "", false
}

func (m ruleModule) title() string {
	title, found := m.after("# ")
	if !found {
		return m.path
	}

	return title
}

func (m ruleModule) essence() (string, error) {
	essence, found := m.after(essencePrefix)
	if !found || essence == "" {
		return "", fmt.Errorf("%s is in the extended tier but has no `%s` line", m.path, essencePrefix)
	}

	return essence, nil
}

// subagent is a definition for Claude Code. Its `tools`, `model` and `effort` mean nothing to Codex,
// so the mirror leaves them out.
type subagent struct {
	name         string
	description  string
	instructions string
}

// parseSubagent reads a definition; source only names it in errors.
func parseSubagent(source, text string) (subagent, error) {
	rest, opened := strings.CutPrefix(text, frontOpen)
	front, body, closed := strings.Cut(rest, frontClose)
	if !opened || !closed {
		return subagent{}, fmt.Errorf("%s must start with front matter between `---` lines", source)
	}

	fields := map[string]string{}
	for line := range strings.SplitSeq(front, "\n") {
		if key, value, isField := strings.Cut(line, ":"); isField {
			fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	parsed := subagent{
		name:         fields["name"],
		description:  fields["description"],
		instructions: strings.TrimSpace(body),
	}
	if parsed.name == "" || parsed.description == "" || parsed.instructions == "" {
		return subagent{}, fmt.Errorf("%s needs `name`, `description` and a text", source)
	}
	if strings.Contains(parsed.instructions, tomlQuotes) {
		return subagent{}, fmt.Errorf("%s must not contain %s", source, tomlQuotes)
	}

	return parsed, nil
}

// mirror is the subagent as Codex reads it.
func (s subagent) mirror() string {
	return fmt.Sprintf("# GENERATED from .claude/agents/%s.md by `%s sync-agents`. Do not edit.\n"+
		"name = %s\ndescription = %s\ndeveloper_instructions = %s\n%s\n%s\n",
		s.name, invocationName, tomlString(s.name), tomlString(s.description),
		tomlQuotes, s.instructions, tomlQuotes)
}

func tomlString(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}
