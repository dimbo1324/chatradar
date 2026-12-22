// Reading month parts. Every reader opens, reads and closes; a part is streamed line by line, so
// memory does not grow with its size.

package archive

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
)

const tailWindow = 64 * 1024

// PartLine is one non-empty line of a part: its bytes with the newline, and the record, or nil
// when the line does not parse (a cut line, or a kind from a newer version). A rewrite carries
// Data, never a re-serialised record.
type PartLine struct {
	Data   []byte
	Record Record
}

// strip is Python's `bytes.strip()`.
func strip(line []byte) []byte { return bytes.Trim(line, " \t\n\r\v\f") }

// PartReader reads the records of one part. A line that does not parse is skipped and counted.
type PartReader struct {
	file     *os.File
	reader   *bufio.Reader
	path     string
	skipped  int
	consumed uint64
}

// OpenPart opens a part; the caller closes it.
func OpenPart(path string) (*PartReader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, ioError("open", path, err)
	}

	return &PartReader{file: file, reader: bufio.NewReader(file), path: path}, nil
}

// Close releases the file.
func (p *PartReader) Close() error { return p.file.Close() }

// Skipped is how many lines held no record.
func (p *PartReader) Skipped() int { return p.skipped }

// BytesRead counts what was read so far, including lines that were skipped.
func (p *PartReader) BytesRead() uint64 { return p.consumed }

// nextLine is the next non-empty line, stripped; io.EOF at the end.
func (p *PartReader) nextLine() ([]byte, error) {
	for {
		raw, err := p.reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, ioError("read", p.path, err)
		}
		if len(raw) == 0 {
			return nil, io.EOF
		}
		p.consumed += uint64(len(raw))
		if line := strip(raw); len(line) > 0 {
			return line, nil
		}
	}
}

// Next is the next record; io.EOF at the end.
func (p *PartReader) Next() (Record, error) {
	for {
		line, err := p.nextLine()
		if err != nil {
			return nil, err
		}
		if record, ok := DecodeLine(line); ok {
			return record, nil
		}
		p.skipped++
	}
}

// eachRecord calls visit for the records of a part until it says stop.
func eachRecord(path string, visit func(Record) (stop bool)) error {
	part, err := OpenPart(path)
	if err != nil {
		return err
	}
	defer func() { _ = part.Close() }()
	for {
		record, err := part.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if visit(record) {
			return nil
		}
	}
}

// ReadPartLines gives every non-empty line with its original bytes (stripped, plus one newline).
func ReadPartLines(path string) ([]PartLine, error) {
	part, err := OpenPart(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = part.Close() }()
	var found []PartLine
	for {
		line, err := part.nextLine()
		if errors.Is(err, io.EOF) {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		record, _ := DecodeLine(line)
		found = append(found, PartLine{Data: append(slices.Clip(line), '\n'), Record: record})
	}
}

// ReadAppended gives the records of the complete lines from byte start on, and the offset after
// the last complete line. A line still being written is left for the next call.
func ReadAppended(path string, start int64) ([]Record, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, start, ioError("open", path, err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return nil, start, ioError("read", path, err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, start, ioError("read", path, err)
	}
	end := bytes.LastIndexByte(data, '\n') + 1
	var records []Record
	for _, raw := range bytes.Split(data[:end], []byte("\n")) {
		if record, ok := DecodeLine(strip(raw)); ok {
			records = append(records, record)
		}
	}

	return records, start + int64(end), nil
}

// CountLines counts the non-empty lines of a part.
func CountLines(path string) (int, error) {
	part, err := OpenPart(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = part.Close() }()
	count := 0
	for {
		_, err := part.nextLine()
		if errors.Is(err, io.EOF) {
			return count, nil
		}
		if err != nil {
			return 0, err
		}
		count++
	}
}

// accounting collects the figures of a part; the ids are those of messages only.
type accounting struct {
	info  ChunkInfo
	found bool
}

func startAccounting(base ChunkInfo) accounting { return accounting{base, base.FirstID != 0} }

func (a *accounting) add(record Record) {
	a.info.Records++
	message, ok := record.(MessageRecord)
	if !ok {
		return
	}
	if !a.found {
		a.info.FirstID, a.info.LastID, a.found = message.MsgID, message.MsgID, true

		return
	}
	a.info.FirstID = min(a.info.FirstID, message.MsgID)
	a.info.LastID = max(a.info.LastID, message.MsgID)
}

func (a *accounting) chunk(size uint64) ChunkInfo {
	info := a.info
	info.Bytes = size
	if !a.found {
		info.FirstID, info.LastID = 0, 0
	}

	return info
}

// ScanPart accounts for a whole part by reading it. Bytes is what was read, so it matches the
// records even when the part grows meanwhile.
func ScanPart(path string) (ChunkInfo, error) {
	part, err := OpenPart(path)
	if err != nil {
		return ChunkInfo{}, err
	}
	defer func() { _ = part.Close() }()
	total := startAccounting(ChunkInfo{})
	for {
		record, err := part.Next()
		if errors.Is(err, io.EOF) {
			return total.chunk(part.BytesRead()), nil
		}
		if err != nil {
			return ChunkInfo{}, err
		}
		total.add(record)
	}
}

func monthParts(folder, month string) ([]string, error) {
	parts, err := ListParts(folder)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(parts, func(path string) bool { return partMonth(path) != month }), nil
}

// FindMessage looks a message up in the parts of the month its date falls in; nil when the chat
// or the message is not on disk.
func FindMessage(root string, chatID, msgID int64, date UTCSeconds) (*MessageRecord, error) {
	folder, found, err := FindChatFolder(root, chatID)
	if err != nil || !found {
		return nil, err
	}
	parts, err := monthParts(folder, date.MonthKey())
	if err != nil {
		return nil, err
	}
	var wanted *MessageRecord
	for _, path := range parts {
		err := eachRecord(path, func(record Record) bool {
			if message, ok := record.(MessageRecord); ok && message.MsgID == msgID {
				wanted = &message
			}

			return wanted != nil
		})
		if err != nil || wanted != nil {
			return wanted, err
		}
	}

	return nil, nil
}

// FirstMessage is the first message of the first part that has one. With skipUnreadable, a part
// that cannot be opened or read is passed over.
func FirstMessage(paths []string, skipUnreadable bool) (*MessageRecord, error) {
	for _, path := range paths {
		var first *MessageRecord
		err := eachRecord(path, func(record Record) bool {
			if message, ok := record.(MessageRecord); ok {
				first = &message
			}

			return first != nil
		})
		if err != nil && !skipUnreadable {
			return nil, err
		}
		if first != nil {
			return first, nil
		}
	}

	return nil, nil
}

// readWindow reads the file from start to size.
func readWindow(file *os.File, start, size int64) ([]byte, error) {
	data, err := io.ReadAll(io.NewSectionReader(file, start, size-start))
	if err != nil {
		return nil, ioError("read", file.Name(), err)
	}

	return data, nil
}

// newestInPart finds the date of the last message line by reading only the end of the part.
func newestInPart(path string) (*UTCSeconds, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, ioError("open", path, err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, ioError("inspect", path, err)
	}
	size := info.Size()
	for window := int64(tailWindow); size > 0; window *= 2 {
		start := max(size-window, 0)
		data, err := readWindow(file, start, size)
		if err != nil {
			return nil, err
		}
		lines := bytes.Split(data, []byte("\n"))
		if start > 0 {
			lines = lines[1:]
		}
		for _, raw := range slices.Backward(lines) {
			if record, ok := DecodeLine(strip(raw)); ok {
				if message, isMessage := record.(MessageRecord); isMessage {
					return &message.Date, nil
				}
			}
		}
		if start == 0 {
			break
		}
	}

	return nil, nil
}

// NewestMessageDate is the date of the newest stored message: the last message of the last part
// that has one. A part that cannot be read is passed over.
func NewestMessageDate(paths []string) *UTCSeconds {
	for _, path := range slices.Backward(paths) {
		if date, err := newestInPart(path); err == nil && date != nil {
			return date
		}
	}

	return nil
}
