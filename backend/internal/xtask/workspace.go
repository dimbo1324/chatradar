// The repository and the transcript of one run: where the root is, what is printed, and the copy of
// every line in out/logs/xtask/<command>-<UTC stamp>.log.

package xtask

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// rootMarker is the file that only the root of the repository holds.
	rootMarker = "go.mod"
	// transcripts is the folder of the transcripts; git ignores out/.
	transcripts = "out/logs/xtask"

	// fileStampLayout is a moment in UTC as part of a file name.
	fileStampLayout = "20060102T150405Z"

	// Logs and reports are read by people and containers, so they keep the usual modes.
	folderMode = 0o755
	fileMode   = 0o644
)

// workspace is the repository plus the transcript of the current run. Its methods are safe for
// concurrent use.
type workspace struct {
	root string

	// lines keeps a line whole when the two streams of a program are echoed at once.
	lines      sync.Mutex
	transcript io.WriteCloser
	console    io.Writer
	errorsTo   io.Writer
}

// openWorkspace finds the repository above the working directory and starts the transcript.
func openWorkspace(name string) (*workspace, error) {
	start, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("find the working directory: %w", err)
	}
	root, err := findRoot(start)
	if err != nil {
		return nil, err
	}

	path := filepath.Join(root, filepath.FromSlash(transcripts),
		name+"-"+time.Now().UTC().Format(fileStampLayout)+".log")
	if err := os.MkdirAll(filepath.Dir(path), folderMode); err != nil {
		return nil, fmt.Errorf("create the folder of transcripts: %w", err)
	}
	transcript, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create the transcript: %w", err)
	}

	return &workspace{root: root, transcript: transcript, console: os.Stdout, errorsTo: os.Stderr}, nil
}

func findRoot(start string) (string, error) {
	for folder := start; ; {
		info, err := os.Stat(filepath.Join(folder, rootMarker))
		if err == nil && info.Mode().IsRegular() {
			return folder, nil
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return "", fmt.Errorf("no %s in %s or above it: run xtask inside the repository",
				rootMarker, start)
		}
		folder = parent
	}
}

// path is a path of the repository, given with `/`.
func (w *workspace) path(relative string) string {
	return filepath.Join(w.root, filepath.FromSlash(relative))
}

// has reports whether the repository holds this path.
func (w *workspace) has(relative string) bool {
	_, err := os.Stat(w.path(relative))

	return err == nil
}

func (w *workspace) log(line string) {
	w.write(w.console, line)
}

func (w *workspace) warn(line string) {
	w.write(w.errorsTo, "warning: "+line)
}

// write sends a line to a console stream and to the transcript. A line that cannot be written must
// not end the run, so both errors are dropped.
func (w *workspace) write(stream io.Writer, line string) {
	w.lines.Lock()
	defer w.lines.Unlock()

	_, _ = fmt.Fprintln(stream, line)
	_, _ = fmt.Fprintln(w.transcript, line)
}

func (w *workspace) close() error {
	if err := w.transcript.Close(); err != nil {
		return fmt.Errorf("close the transcript: %w", err)
	}

	return nil
}

// withoutTool is what becomes of a check whose program is not installed: a warning on a developer's
// machine, an error in CI, where a silent skip would let a problem through.
func (w *workspace) withoutTool(program, consequence string) error {
	if isCI() {
		return fmt.Errorf("`%s` is required in CI but is not installed", program)
	}
	w.warn(fmt.Sprintf("`%s` is not installed: %s (see `%s doctor`)",
		program, consequence, invocationName))

	return errSkipped
}

// errSkipped marks a step that did not run on this machine; the gate shows it as SKIP, never as
// PASS.
var errSkipped = errors.New("skipped")

// isCI reports whether the run happens in CI: the variable CI is set, to anything.
func isCI() bool {
	_, set := os.LookupEnv("CI")

	return set
}

// writeFile writes content to a path of the repository, creating its folder first.
func (w *workspace) writeFile(relative string, content []byte) error {
	path := w.path(relative)
	if err := os.MkdirAll(filepath.Dir(path), folderMode); err != nil {
		return fmt.Errorf("create the folder of %s: %w", relative, err)
	}
	if err := os.WriteFile(path, content, fileMode); err != nil {
		return fmt.Errorf("write %s: %w", relative, err)
	}

	return nil
}
