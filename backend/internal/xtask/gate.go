// The quality gate: every check the repository promises, in a fixed order, with a summary at the
// end and a JSON report in out/reports/. All steps run even after a failure, so one run names every
// problem.

package xtask

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// gateReport is where the machine-readable result of the last run goes.
const gateReport = "out/reports/gate-latest.json"

// step is one named check.
type step struct {
	name string
	run  func() error
}

// outcome is what became of a step; the field names are those of the report.
type outcome struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	Seconds float64 `json:"seconds"`
	Error   string  `json:"error,omitempty"`
}

const (
	passed  = "PASS"
	failed  = "FAIL"
	skipped = "SKIP"
)

type gateResult struct {
	FinishedAt string    `json:"finished_at"`
	Quick      bool      `json:"quick"`
	Passed     bool      `json:"passed"`
	Steps      []outcome `json:"steps"`
}

func runGate(space *workspace, options []string) error {
	wanted := depthOf(options)

	return space.report(space.execute(gateSteps(space, wanted)), wanted)
}

func gateSteps(space *workspace, wanted depth) []step {
	steps := []step{
		{"agents in sync", func() error { return checkAgents(space) }},
		{"formatting", func() error { return formatAll(space, true) }},
		{"golangci-lint", func() error { return lintGo(space) }},
		{"python lint", func() error { return lintPython(space) }},
		{"compose files", func() error { return checkCompose(space) }},
	}
	if wanted.quick {
		return steps
	}

	return append(steps,
		step{"go tests", func() error { return testGo(space, wanted) }},
		step{"govulncheck and go-licenses", func() error { return runDeny(space, nil) }},
		step{"python tests", func() error { return testPython(space, wanted) }},
		step{"legacy rust", func() error { return legacyWhenTouched(space, wanted) }},
	)
}

func (w *workspace) execute(steps []step) []outcome {
	outcomes := make([]outcome, 0, len(steps))
	for _, current := range steps {
		w.log("\n=== " + current.name + " ===")

		started := time.Now()
		err := current.run()
		result := outcome{
			Name: current.name, Status: passed,
			Seconds: time.Since(started).Round(time.Second / 10).Seconds(),
		}
		switch {
		case errors.Is(err, errSkipped):
			result.Status = skipped
		case err != nil:
			result.Status, result.Error = failed, err.Error()
			w.warn(current.name + ": " + err.Error())
		}
		outcomes = append(outcomes, result)
	}

	return outcomes
}

// report prints the summary, writes the JSON report and fails when a step has failed.
func (w *workspace) report(outcomes []outcome, wanted depth) error {
	w.log("\n=== summary ===")
	for _, result := range outcomes {
		w.log(fmt.Sprintf("%s  %7.1fs  %s", result.Status, result.Seconds, result.Name))
	}
	broken := slices.ContainsFunc(outcomes, func(one outcome) bool { return one.Status == failed })

	encoded, err := json.MarshalIndent(gateResult{
		FinishedAt: time.Now().UTC().Format(time.RFC3339),
		Quick:      wanted.quick,
		Passed:     !broken,
		Steps:      outcomes,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the report of the gate: %w", err)
	}
	if err := w.writeFile(gateReport, append(encoded, '\n')); err != nil {
		return err
	}
	if broken {
		return errors.New("the quality gate failed")
	}

	return nil
}
