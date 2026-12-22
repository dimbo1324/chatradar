// Keeps every AI assistant on one rule set.
//
// Edited by hand:
//
//	internal/ai/universal/*.md, internal/ai/project/*.md   the rule modules; CLAUDE.md imports them
//	.claude/agents/*.md                                    the subagents
//	.claude/skills/<name>/SKILL.md                         the skills
//
// Generated here, never edited by hand:
//
//	AGENTS.md                        the modules assembled for Codex, Gemini and others
//	.codex/agents/<name>.toml        the mirror of .claude/agents
//	.codex/skills/<name>/SKILL.md    the mirror of .claude/skills

package xtask

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
)

const (
	// agentsBudget keeps AGENTS.md under what Codex reads (32 KiB); the margin keeps rules from
	// being cut off silently.
	agentsBudget = 30 * 1024

	rulesFolder    = "internal/ai/"
	agentsDocument = "AGENTS.md"
	agentSources   = ".claude/agents"
	skillSources   = ".claude/skills"
	agentMirrors   = ".codex/agents"
	skillMirrors   = ".codex/skills"
	skillFile      = "SKILL.md"
	sectionBreak   = "\n\n---\n\n"

	agentsBanner = `<!--
GENERATED FILE - DO NOT EDIT.
Source: internal/ai/universal/*.md, internal/ai/project/*.md.
Edit a module, then run: ` + invocationName + ` sync-agents
-->

# HomeDeck Server - working notes for Codex, Gemini and other AI assistants

This file is assembled from the shared rule modules in ` + "`internal/ai/`" + `, so every assistant
follows identical rules. Later sections override earlier ones; an explicit owner instruction in the
current conversation overrides everything. Start every task with the orientation ritual in the
progress-tracking module.`

	extendedHeader = `# Modules loaded on demand

These rules bind exactly like the ones above; only their full text lives outside this file, to stay
within the instruction budget. Read the file itself when a task touches it: that is an obligation,
not a suggestion.`
)

// ruleGroups are the folders of the modules in reading order: a later one overrides an earlier one.
func ruleGroups() []string { return []string{"universal", "project"} }

func runSyncAgents(space *workspace, options []string) error {
	if slices.Contains(options, checkOption) {
		return checkAgents(space)
	}
	expected, stale, err := generatedFiles(space)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		if space.holds(name, expected[name]) {
			continue
		}
		if err := space.writeFile(name, []byte(expected[name])); err != nil {
			return err
		}
		space.log("generated " + name)
	}
	for _, name := range stale {
		if err := os.Remove(space.path(name)); err != nil {
			return fmt.Errorf("remove the stale %s: %w", name, err)
		}
		space.log("removed the stale " + name)
	}
	space.log("the assistants' rules are in sync")

	return nil
}

// checkAgents fails when a generated file differs from its source or has none.
func checkAgents(space *workspace) error {
	expected, stale, err := generatedFiles(space)
	if err != nil {
		return err
	}
	var drift []string
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		if !space.holds(name, expected[name]) {
			drift = append(drift, name)
		}
	}
	for _, name := range stale {
		drift = append(drift, name+" (stale)")
	}
	if len(drift) > 0 {
		return fmt.Errorf("generated files are out of date: %s; run `%s sync-agents`",
			strings.Join(drift, ", "), invocationName)
	}
	space.log("the assistants' rules are in sync")

	return nil
}

// holds reports whether the file is there with exactly this content.
func (w *workspace) holds(name, content string) bool {
	actual, err := os.ReadFile(w.path(name))

	return err == nil && string(actual) == content
}

// generatedFiles is what every generated file must hold, by path, and the generated files that no
// source asks for any more.
func generatedFiles(space *workspace) (map[string]string, []string, error) {
	document, err := assembleRules(space)
	if err != nil {
		return nil, nil, err
	}
	expected := map[string]string{agentsDocument: document}

	agents, err := space.list(agentSources, "*.md")
	if err != nil {
		return nil, nil, err
	}
	for _, source := range agents {
		text, err := space.read(source)
		if err != nil {
			return nil, nil, err
		}
		agent, err := parseSubagent(source, text)
		if err != nil {
			return nil, nil, err
		}
		expected[agentMirrors+"/"+agent.name+".toml"] = agent.mirror()
	}

	skills, err := space.list(skillSources, "*/"+skillFile)
	if err != nil {
		return nil, nil, err
	}
	for _, source := range skills {
		text, err := space.read(source)
		if err != nil {
			return nil, nil, err
		}
		expected[skillMirrors+strings.TrimPrefix(source, skillSources)] = text
	}

	stale, err := staleFiles(space, expected)

	return expected, stale, err
}

func staleFiles(space *workspace, expected map[string]string) ([]string, error) {
	agents, first := space.list(agentMirrors, "*.toml")
	skills, second := space.list(skillMirrors, "*/"+skillFile)
	existing := append(agents, skills...)

	return slices.DeleteFunc(existing, func(name string) bool {
		_, wanted := expected[name]

		return wanted
	}), errors.Join(first, second)
}

func assembleRules(space *workspace) (string, error) {
	sections := []string{agentsBanner}
	var onDemand []string
	for _, group := range ruleGroups() {
		names, err := space.list(rulesFolder+group, "*.md")
		if err != nil {
			return "", err
		}
		for _, name := range names {
			text, err := space.read(name)
			if err != nil {
				return "", err
			}
			module := ruleModule{path: name, text: text}
			if !module.isExtended() {
				sections = append(sections, fmt.Sprintf("<!-- module: %s -->\n\n%s",
					strings.TrimPrefix(name, rulesFolder), strings.TrimSpace(text)))

				continue
			}
			essence, err := module.essence()
			if err != nil {
				return "", err
			}
			onDemand = append(onDemand,
				fmt.Sprintf("## %s\n\nFile: `%s`\n\n%s", module.title(), name, essence))
		}
	}
	if len(onDemand) > 0 {
		sections = append(sections, extendedHeader+"\n\n"+strings.Join(onDemand, "\n\n"))
	}

	document := strings.Join(sections, sectionBreak) + "\n"
	if len(document) > agentsBudget {
		return "", fmt.Errorf("%s would be %d bytes, over the budget of %d; move a module to the "+
			"extended tier", agentsDocument, len(document), agentsBudget)
	}

	return document, nil
}

// list names the files of a folder of the repository that match the pattern, sorted; a folder that
// is not there holds none.
func (w *workspace) list(folder, pattern string) ([]string, error) {
	names, err := globbed(w.root, path.Join(folder, pattern))
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", folder, err)
	}

	return names, nil
}

// read is a text of the repository with LF line ends.
func (w *workspace) read(name string) (string, error) {
	text, err := os.ReadFile(w.path(name))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", name, err)
	}

	return strings.ReplaceAll(string(text), "\r\n", "\n"), nil
}
