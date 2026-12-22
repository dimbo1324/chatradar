// Running other programs: with the output echoed to the console and the transcript, or captured.

package xtask

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
)

// filesPrinted is how many files a printed command names.
const filesPrinted = 3

// invocation is a program, its arguments, the folder of the repository it runs in and the variables
// it gets on top of those of this process.
type invocation struct {
	program   string
	arguments []string
	// files follow the arguments; a printed command names a few of them and counts the rest.
	files       []string
	folder      string
	environment []string
}

func (i invocation) String() string {
	line := strings.Join(slices.Concat([]string{i.program}, i.arguments), " ")
	if len(i.files) > 0 {
		line += " " + strings.Join(i.files[:min(len(i.files), filesPrinted)], " ")
	}
	if more := len(i.files) - filesPrinted; more > 0 {
		line += fmt.Sprintf(" and %d more", more)
	}
	if i.folder != "" {
		line = "(" + i.folder + ") " + line
	}

	return line
}

func (w *workspace) prepare(call invocation) *exec.Cmd {
	//nolint:gosec // the programs and their arguments come from the code of the commands
	prepared := exec.CommandContext(context.Background(), call.program, slices.Concat(call.arguments, call.files)...)
	prepared.Dir = w.path(call.folder)
	prepared.Env = append(prepared.Environ(), call.environment...)

	return prepared
}

// run starts the program, echoes what it prints and fails when it does not succeed. It sets no
// deadline: a build takes as long as it takes.
func (w *workspace) run(call invocation) error {
	w.log("$ " + call.String())

	started := w.prepare(call)
	started.Stdin = os.Stdin
	stdout, err := started.StdoutPipe()
	if err != nil {
		return fmt.Errorf("pipe the output of `%s`: %w", call.program, err)
	}
	stderr, err := started.StderrPipe()
	if err != nil {
		return fmt.Errorf("pipe the errors of `%s`: %w", call.program, err)
	}
	if err := started.Start(); err != nil {
		return fmt.Errorf("start `%s`: %w", call.program, err)
	}

	var pumps sync.WaitGroup
	pumps.Go(func() { w.echo(stdout, w.console) })
	pumps.Go(func() { w.echo(stderr, w.errorsTo) })
	// Every read must end before Wait, which closes the pipes.
	pumps.Wait()

	if err := started.Wait(); err != nil {
		return fmt.Errorf("`%s`: %w", call, err)
	}

	return nil
}

// echo copies a stream line by line; a line of any length arrives whole.
func (w *workspace) echo(from io.Reader, stream io.Writer) {
	lines := bufio.NewReader(from)
	for {
		line, err := lines.ReadString('\n')
		if line != "" {
			w.write(stream, strings.ToValidUTF8(strings.TrimRight(line, "\r\n"), "\uFFFD"))
		}
		if err != nil {
			return
		}
	}
}

// capture runs a program and returns what it prints without echoing it.
func (w *workspace) capture(call invocation) (string, error) {
	var complaints bytes.Buffer
	prepared := w.prepare(call)
	prepared.Stderr = &complaints

	output, err := prepared.Output()
	if _, failed := errors.AsType[*exec.ExitError](err); failed {
		return "", fmt.Errorf("`%s`: %w: %s", call, err, strings.TrimSpace(complaints.String()))
	}
	if err != nil {
		return "", fmt.Errorf("start `%s`: %w", call.program, err)
	}

	return string(output), nil
}

// isInstalled reports whether the program is on PATH.
func isInstalled(program string) bool {
	_, err := exec.LookPath(program)

	return err == nil
}

// runAll runs every invocation, also after one has failed, and joins the failures: one run names
// every problem.
func (w *workspace) runAll(calls []invocation) error {
	var failures []error
	for _, call := range calls {
		failures = append(failures, w.run(call))
	}

	return errors.Join(failures...)
}
