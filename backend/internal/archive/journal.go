// Replacing every part of one month as a single crash-safe step.
//
// Each part is atomic on its own, but a month of several parts is not: a crash between two
// replaces would lose the records that moved from one part into the next. So the new parts are
// first staged as `.<part>.new`, then a journal `.<month>.commit.json` is written atomically, and
// only then are the staged files moved into place and the surplus parts deleted. Recovery
// finishes a journalled commit and drops staged files without a journal.

package archive

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func stagedPath(folder, month string, number int) string {
	return filepath.Join(folder, stagedFileName(PartFileName(month, number)))
}

func journalPath(folder, month string) string { return filepath.Join(folder, journalFileName(month)) }

func partMonth(path string) string {
	month, _, _ := ParsePartName(filepath.Base(path))

	return month
}

// commitMonth makes payloads the parts 001..N of month and deletes any higher part numbers.
func commitMonth(disk FS, folder, month string, payloads [][]byte) error {
	first := filepath.Join(folder, PartFileName(month, 1))
	existing, err := monthParts(folder, month)
	if err != nil {
		return err
	}
	onlyFirst := true
	for _, path := range existing {
		onlyFirst = onlyFirst && path == first
	}
	if len(payloads) == 1 && onlyFirst {
		return atomicWrite(disk, first, payloads[0])
	}
	if len(payloads) > MaxPartNumber {
		return &TooManyPartsError{month}
	}
	staged, err := stage(disk, folder, month, payloads)
	if err != nil {
		abandon(disk, journalPath(folder, month), staged)

		return err
	}

	return finishCommit(disk, folder, month, len(payloads))
}

// stage returns what it wrote, also when it fails.
func stage(disk FS, folder, month string, payloads [][]byte) ([]string, error) {
	var staged []string
	for i, payload := range payloads {
		path := stagedPath(folder, month, i+1)
		if err := atomicWrite(disk, path, payload); err != nil {
			return staged, err
		}
		staged = append(staged, path)
	}
	journal := fmt.Sprintf(`{"month": "%s", "parts": %d}`, month, len(payloads))

	return staged, atomicWrite(disk, journalPath(folder, month), []byte(journal))
}

// abandon drops a commit that failed before it finished. If a journal made it to disk and cannot
// be removed, the staged files stay for recovery.
func abandon(disk FS, journal string, staged []string) {
	if unlinkFile(disk, journal, true) != nil {
		return
	}
	for _, path := range staged {
		// A file that cannot be removed now is left for the next recovery.
		_ = unlinkFile(disk, path, true)
	}
}

// finishCommit moves every staged part into place, drops parts above count, then the journal.
// Safe to run again after a crash at any point.
func finishCommit(disk FS, folder, month string, count int) error {
	for number := 1; number <= count; number++ {
		staged := stagedPath(folder, month, number)
		if exists(staged) {
			if err := replaceFile(disk, staged, filepath.Join(folder, PartFileName(month, number))); err != nil {
				return err
			}
		}
	}
	parts, err := monthParts(folder, month)
	if err != nil {
		return err
	}
	for _, path := range parts {
		if _, number, ok := ParsePartName(filepath.Base(path)); ok && number > count {
			if err := unlinkFile(disk, path, true); err != nil {
				return err
			}
		}
	}

	return unlinkFile(disk, journalPath(folder, month), true)
}

// readJournal gives ok false for a broken journal. A journal that cannot be read right now is an
// error instead: dropping it would drop the staged parts that hold the only copy of records.
func readJournal(path string) (month string, count int, ok bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, false, ioError("read", path, err)
	}
	object, parsed := parseObject(data)
	if !parsed {
		return "", 0, false, nil
	}
	month, monthOK := lenientString(object["month"])
	number, countOK := lenientInt(object["parts"])
	if !monthOK || !countOK || !IsMonthKey(month) || number < 1 || number > MaxPartNumber {
		return "", 0, false, nil
	}

	return month, int(number), true, nil
}

// replayMonth finishes an interrupted commit of month, if there is one.
func replayMonth(disk FS, folder, month string) error {
	path := journalPath(folder, month)
	if !exists(path) {
		return nil
	}
	month, count, ok, err := readJournal(path)
	if err != nil || !ok {
		return err
	}

	return finishCommit(disk, folder, month, count)
}

// hiddenNames are the files `.…<suffix>` of a folder.
func hiddenNames(folder, suffix string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ioError("list", folder, err)
	}
	var found []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && len(name) > len(suffix) && strings.HasPrefix(name, ".") && strings.HasSuffix(name, suffix) {
			found = append(found, filepath.Join(folder, name))
		}
	}

	return found, nil
}

// replayCommits finishes every journalled commit in the folder and deletes staged parts that never
// got a journal; it returns the months that were completed.
func replayCommits(disk FS, folder string) (map[string]bool, error) {
	finished := map[string]bool{}
	journals, err := hiddenNames(folder, JournalSuffix)
	if err != nil {
		return nil, err
	}
	for _, journal := range journals {
		month, count, ok, err := readJournal(journal)
		switch {
		case err != nil:
			return nil, err
		case !ok:
			err = unlinkFile(disk, journal, true)
		default:
			err = finishCommit(disk, folder, month, count)
			finished[month] = true
		}
		if err != nil {
			return nil, err
		}
	}
	leftovers, err := hiddenNames(folder, PartExtension+StagedSuffix)
	if err != nil {
		return nil, err
	}
	for _, leftover := range leftovers {
		// A leftover that is locked right now is dropped by the next recovery.
		_ = unlinkFile(disk, leftover, true)
	}

	return finished, nil
}
