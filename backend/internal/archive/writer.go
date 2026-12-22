// Writing month parts. No file stays open between calls, and state.json is saved only after the
// data it describes is written and synced.

package archive

import (
	"bytes"
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ChunkWriter writes the parts of one chat folder.
type ChunkWriter struct {
	folder        string
	maxChunkBytes uint64
	clock         Clock
	disk          FS
}

// NewChunkWriter writes to the disk.
func NewChunkWriter(folder string, maxChunkBytes uint64, clock Clock) *ChunkWriter {
	return NewChunkWriterFS(folder, maxChunkBytes, clock, RealFS{})
}

// NewChunkWriterFS writes through the given FS.
func NewChunkWriterFS(folder string, maxChunkBytes uint64, clock Clock, disk FS) *ChunkWriter {
	return &ChunkWriter{folder, maxChunkBytes, clock, disk}
}

// Folder is where the writer writes.
func (w *ChunkWriter) Folder() string { return w.folder }

// UpdateState stamps UpdatedAt with the clock and saves.
func (w *ChunkWriter) UpdateState(state ChatState) (ChatState, error) {
	state.UpdatedAt = w.clock.Now()

	return state, saveState(w.disk, w.folder, state)
}

type appendTarget struct {
	path    string
	key     string
	base    ChunkInfo
	records []Record
}

func cloneChunks(chunks map[string]ChunkInfo) map[string]ChunkInfo {
	cloned := map[string]ChunkInfo{}
	maps.Copy(cloned, chunks)

	return cloned
}

func newestOf(newest *UTCSeconds, records []Record) *UTCSeconds {
	for _, record := range records {
		if message, ok := record.(MessageRecord); ok {
			newest = later(newest, &message.Date)
		}
	}

	return newest
}

// Append is the live append. Every target part is checked before the first byte is written, so a
// refusal changes nothing; state.json is saved after the data is synced and closed.
func (w *ChunkWriter) Append(state ChatState, records []Record) (ChatState, error) {
	if len(records) == 0 {
		return state, nil
	}
	targets, err := w.appendTargets(state, records)
	if err != nil {
		return state, err
	}
	if err := createDir(w.folder); err != nil {
		return state, err
	}
	next := state
	next.Chunks = cloneChunks(state.Chunks)
	for _, target := range targets {
		info, err := w.appendTo(target)
		if err != nil {
			return state, err
		}
		next.Chunks[target.key] = info
		for _, record := range target.records {
			if message, ok := record.(MessageRecord); ok {
				next.LastID = max(next.LastID, message.MsgID)
			}
		}
	}
	next.NewestDate = newestOf(state.NewestDate, records)

	return w.UpdateState(next)
}

func (w *ChunkWriter) appendTo(target appendTarget) (ChunkInfo, error) {
	var data []byte
	for _, record := range target.records {
		data = append(data, LineBytes(record)...)
	}
	if err := appendLine(w.disk, target.path, data); err != nil {
		return ChunkInfo{}, err
	}
	info, err := os.Stat(target.path)
	if err != nil {
		return ChunkInfo{}, ioError("inspect", target.path, err)
	}
	total := startAccounting(target.base)
	for _, record := range target.records {
		total.add(record)
	}

	return total.chunk(uint64(info.Size())), nil
}

// appendTargets groups the records by month, each month's in id order.
func (w *ChunkWriter) appendTargets(state ChatState, records []Record) ([]appendTarget, error) {
	ordered := slices.Clone(records)
	slices.SortStableFunc(ordered, func(a, b Record) int {
		return cmp.Or(
			strings.Compare(a.EventDate().MonthKey(), b.EventDate().MonthKey()),
			cmp.Compare(a.SortID(), b.SortID()),
		)
	})
	var targets []appendTarget
	for start := 0; start < len(ordered); {
		month := ordered[start].EventDate().MonthKey()
		end := start + 1
		for end < len(ordered) && ordered[end].EventDate().MonthKey() == month {
			end++
		}
		target, err := w.appendTarget(month, state)
		if err != nil {
			return nil, err
		}
		target.records = ordered[start:end]
		targets = append(targets, target)
		start = end
	}

	return targets, nil
}

func (w *ChunkWriter) appendTarget(month string, state ChatState) (appendTarget, error) {
	path, err := w.nextAppendPath(month)
	if err != nil {
		return appendTarget{}, err
	}
	key := strings.TrimSuffix(filepath.Base(path), PartExtension)
	present := exists(path)
	base, listed := state.Chunks[key]
	switch {
	case listed && !present:
		return appendTarget{}, &PartMissingError{w.folder, key}
	case !listed && present:
		if base, err = ScanPart(path); err != nil {
			return appendTarget{}, err
		}
	}

	return appendTarget{path: path, key: key, base: base}, nil
}

func (w *ChunkWriter) nextAppendPath(month string) (string, error) {
	parts, err := monthParts(w.folder, month)
	if err != nil {
		return "", err
	}
	if len(parts) == 0 {
		return filepath.Join(w.folder, PartFileName(month, 1)), nil
	}
	last := parts[len(parts)-1]
	info, err := os.Stat(last)
	if err != nil {
		return "", ioError("inspect", last, err)
	}
	if uint64(info.Size()) < w.maxChunkBytes {
		return last, nil
	}
	_, number, _ := ParsePartName(filepath.Base(last))
	if number >= MaxPartNumber {
		return "", &TooManyPartsError{month}
	}

	return filepath.Join(w.folder, PartFileName(month, number+1)), nil
}

// freshLines are the lines of the messages not in known, by id; the first occurrence wins.
func freshLines(messages []MessageRecord, known map[int64]bool) []PartLine {
	byID := map[int64]MessageRecord{}
	for _, message := range slices.Backward(messages) {
		if !known[message.MsgID] {
			byID[message.MsgID] = message
		}
	}
	lines := make([]PartLine, 0, len(byID))
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		record := byID[id]
		lines = append(lines, PartLine{Data: LineBytes(record), Record: record})
	}

	return lines
}

// WriteMonth is the backfill: it replaces all parts of month in one crash-safe step.
func (w *ChunkWriter) WriteMonth(state ChatState, month string, messages []MessageRecord) (ChatState, error) {
	lines := freshLines(messages, nil)
	if len(lines) == 0 {
		return state, nil
	}
	groups, err := w.groupLines(month, lines)
	if err != nil {
		return state, err
	}
	if err := replayMonth(w.disk, w.folder, month); err != nil {
		return state, err
	}

	return w.writeGroups(state, month, groups)
}

// sortedLines sorts by message order, a message before other kinds of the same id; a line that
// does not parse keeps its place after the line that preceded it.
func sortedLines(lines []PartLine) []PartLine {
	type keyed struct {
		id    int64
		other int
		line  PartLine
	}
	var id int64
	other := 0
	items := make([]keyed, 0, len(lines))
	for _, line := range lines {
		if line.Record != nil {
			id, other = line.Record.SortID(), 1
			if _, ok := line.Record.(MessageRecord); ok {
				other = 0
			}
		}
		items = append(items, keyed{id, other, line})
	}
	slices.SortStableFunc(items, func(a, b keyed) int {
		return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.other, b.other))
	})
	sorted := make([]PartLine, 0, len(items))
	for _, item := range items {
		sorted = append(sorted, item.line)
	}

	return sorted
}

// MergeMonth adds messages to a month that may already hold parts, keeping every existing line
// byte for byte; known ids are not replaced. It holds one month in memory.
func (w *ChunkWriter) MergeMonth(state ChatState, month string, messages []MessageRecord) (ChatState, error) {
	if err := replayMonth(w.disk, w.folder, month); err != nil {
		return state, err
	}
	parts, err := monthParts(w.folder, month)
	if err != nil {
		return state, err
	}
	var existing []PartLine
	for _, path := range parts {
		lines, err := ReadPartLines(path)
		if err != nil {
			return state, err
		}
		existing = append(existing, lines...)
	}
	if len(existing) == 0 {
		return w.WriteMonth(state, month, messages)
	}
	known := map[int64]bool{}
	for _, line := range existing {
		if message, ok := line.Record.(MessageRecord); ok {
			known[message.MsgID] = true
		}
	}
	fresh := freshLines(messages, known)
	if len(fresh) == 0 {
		return state, nil
	}
	groups, err := w.groupLines(month, sortedLines(append(existing, fresh...)))
	if err != nil {
		return state, err
	}

	return w.writeGroups(state, month, groups)
}

// groupLines cuts the lines into parts. A part closes when its size reached the limit or passed
// it, so the line that overflowed stays in it.
func (w *ChunkWriter) groupLines(month string, lines []PartLine) ([][]PartLine, error) {
	var groups [][]PartLine
	begin := 0
	var size uint64
	for i, line := range lines {
		size += uint64(len(line.Data))
		if size >= w.maxChunkBytes {
			groups = append(groups, lines[begin:i+1])
			begin, size = i+1, 0
		}
	}
	if begin < len(lines) {
		groups = append(groups, lines[begin:])
	}
	if len(groups) > MaxPartNumber {
		return nil, &TooManyPartsError{month}
	}

	return groups, nil
}

func (w *ChunkWriter) writeGroups(state ChatState, month string, groups [][]PartLine) (ChatState, error) {
	if err := createDir(w.folder); err != nil {
		return state, err
	}
	payloads := make([][]byte, 0, len(groups))
	for _, group := range groups {
		var payload bytes.Buffer
		for _, line := range group {
			payload.Write(line.Data)
		}
		payloads = append(payloads, payload.Bytes())
	}
	if err := commitMonth(w.disk, w.folder, month, payloads); err != nil {
		return state, err
	}
	next := state
	next.Chunks = cloneChunks(state.Chunks)
	maps.DeleteFunc(next.Chunks, func(key string, _ ChunkInfo) bool { return strings.HasPrefix(key, month+"_") })
	for i, group := range groups {
		total := startAccounting(ChunkInfo{})
		for _, line := range group {
			if line.Record != nil {
				total.add(line.Record)
				next.NewestDate = newestOf(next.NewestDate, []Record{line.Record})
			}
		}
		next.Chunks[PartKey(month, i+1)] = total.chunk(uint64(len(payloads[i])))
	}

	return w.UpdateState(next)
}
