// One chat as a single JSON array, by default in `<root>/_exports/<chat folder>.json`. The result
// appears only when every part was read to its end; any error leaves the previous file alone.

package archive

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ExportReport says what was exported.
type ExportReport struct {
	Path    string
	Records uint64
	// Skipped counts lines that hold no record this version knows; they are not in the result.
	Skipped uint64
}

// DefaultExportPath is the export of a chat folder.
func DefaultExportPath(folder string) string {
	return filepath.Join(filepath.Dir(folder), ExportsDir, filepath.Base(folder)+".json")
}

// ExportJSON writes a chat to out, or to the default path when out is empty. Without
// includeNames, sender names and usernames are blank, for a file that is meant to be shared.
func ExportJSON(folder, out string, includeNames bool) (ExportReport, error) {
	pending, err := hasPendingRewrite(folder)
	if err != nil {
		return ExportReport{}, err
	}
	if pending {
		return ExportReport{}, &RewritePendingError{folder}
	}
	report := ExportReport{Path: out}
	if out == "" {
		report.Path = DefaultExportPath(folder)
	}
	if err := createDir(filepath.Dir(report.Path)); err != nil {
		return ExportReport{}, err
	}
	temporary := tempPath(report.Path)
	err = writeExport(folder, temporary, includeNames, &report)
	if err == nil {
		err = replaceFile(RealFS{}, temporary, report.Path)
	}
	if err != nil {
		_ = os.Remove(temporary)

		return ExportReport{}, err
	}

	return report, nil
}

func hasPendingRewrite(folder string) (bool, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return false, ioError("list", folder, err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), JournalSuffix) {
			return true, nil
		}
	}

	return false, nil
}

func writeExport(folder, temporary string, includeNames bool, report *ExportReport) (err error) {
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return ioError("write", temporary, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, ioError("write", temporary, closeErr))
		}
	}()
	out := bufio.NewWriter(file)
	// bufio keeps the first write error and returns it from Flush.
	_, _ = out.WriteString("[")
	if err := writeParts(out, folder, includeNames, report); err != nil {
		return err
	}
	end := "\n]\n"
	if report.Records == 0 {
		end = "]\n"
	}
	_, _ = out.WriteString(end)
	if err := errors.Join(out.Flush(), file.Sync()); err != nil {
		return ioError("write", temporary, err)
	}

	return nil
}

func writeParts(out *bufio.Writer, folder string, includeNames bool, report *ExportReport) error {
	parts, err := ListParts(folder)
	if err != nil {
		return err
	}
	for _, part := range parts {
		lines, err := ReadPartLines(part)
		if err != nil {
			return err
		}
		for _, line := range lines {
			data, ok := exported(line, includeNames)
			if !ok {
				report.Skipped++

				continue
			}
			separator := ",\n"
			if report.Records == 0 {
				separator = "\n"
			}
			_, _ = out.WriteString(separator)
			_, _ = out.Write(bytes.TrimRight(data, " \t\n\r\f"))
			report.Records++
		}
	}

	return nil
}

func exported(line PartLine, includeNames bool) ([]byte, bool) {
	if line.Record == nil {
		return nil, false
	}
	if includeNames {
		return line.Data, true
	}
	record := line.Record
	if message, ok := record.(MessageRecord); ok {
		message.SenderName, message.SenderUsername = nil, nil
		record = message
	}

	return LineBytes(record), true
}
