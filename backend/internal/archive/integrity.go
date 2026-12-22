// Compares the parts, state.json and the media of every chat, and repairs what recovery can.

package archive

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Severity orders issues, the worst first.
type Severity int

// The severities.
const (
	SeverityError Severity = iota
	SeverityWarning
	SeverityInfo
)

// String is the word of the severity.
func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	case SeverityInfo:
		return "info"
	}

	return ""
}

// CheckIssue is something the check found.
type CheckIssue struct {
	ChatID   *int64
	Folder   string
	Severity Severity
	Message  string
}

const repairedPrefix = "repaired: "

// IsRepaired says the damage was found and put right; the rest of Message says what it was.
func (i CheckIssue) IsRepaired() bool {
	return i.Severity == SeverityInfo && strings.HasPrefix(i.Message, repairedPrefix)
}

// CheckArchive reads only. Safe beside a writer, although a chat being written to may show a
// difference that is gone a moment later.
func CheckArchive(root string) ([]CheckIssue, error) { return runCheck(root, nil) }

// RepairArchive checks, repairs what recovery can, and checks the repaired chats again.
func RepairArchive(lock *ArchiveLock, now UTCSeconds) ([]CheckIssue, error) {
	return runCheck(lock.Root(), &now)
}

func runCheck(root string, repairAt *UTCSeconds) ([]CheckIssue, error) {
	folders, err := ListChatFolders(root)
	if err != nil {
		return nil, err
	}
	var issues []CheckIssue
	for _, folder := range folders {
		issues = append(issues, checkFolder(folder, repairAt)...)
	}
	slices.SortStableFunc(issues, func(a, b CheckIssue) int {
		return cmp.Or(strings.Compare(a.Folder, b.Folder), cmp.Compare(a.Severity, b.Severity))
	})

	return issues, nil
}

type analysis struct {
	folder  string
	chatID  *int64
	issues  []CheckIssue
	fixable map[string]bool
}

func (a *analysis) add(severity Severity, fixable bool, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	a.issues = append(a.issues, CheckIssue{a.chatID, a.folder, severity, message})
	if fixable {
		a.fixable[message] = true
	}
}

// fileNames are the plain files of a folder, in name order.
func fileNames(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, ioError("list", folder, err)
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}

	return names, nil
}

func checkFolder(folder string, repairAt *UTCSeconds) []CheckIssue {
	first := analyse(folder)
	if repairAt == nil || len(first.fixable) == 0 {
		return first.issues
	}
	fallback := first.chatID
	if fallback == nil {
		if at := strings.LastIndexByte(first.folder, '_'); at >= 0 {
			if id, err := strconv.ParseInt(first.folder[at+1:], 10, 64); err == nil {
				fallback = &id
			}
		}
	}
	err := removeTemporaries(folder)
	if err == nil {
		_, err = RecoverChat(folder, *repairAt, Fallback{ChatID: fallback})
	}
	if err != nil {
		first.add(SeverityError, false, "repair failed: %v", err)

		return first.issues
	}
	after := analyse(folder)
	var issues []CheckIssue
	for _, issue := range first.issues {
		still := slices.ContainsFunc(after.issues, func(i CheckIssue) bool { return i.Message == issue.Message })
		if first.fixable[issue.Message] && !still {
			issues = append(issues, CheckIssue{after.chatID, after.folder, SeverityInfo, repairedPrefix + issue.Message})
		}
	}

	return append(issues, after.issues...)
}

// removeTemporaries: recovery needs a state or a chat id; a folder with nothing but leftovers has
// neither.
func removeTemporaries(folder string) error {
	names, err := fileNames(folder)
	if err != nil {
		return err
	}
	for _, name := range names {
		if isTemporary(name) {
			if err := UnlinkFile(filepath.Join(folder, name), true); err != nil {
				return err
			}
		}
	}

	return nil
}

func analyse(folder string) *analysis {
	found := &analysis{folder: filepath.Base(folder), fixable: map[string]bool{}}
	if err := analyseInto(folder, found); err != nil {
		found.add(SeverityError, false, "%v; try again", err)
	}

	return found
}

func analyseInto(folder string, found *analysis) error {
	names, err := fileNames(folder)
	if err != nil {
		return err
	}
	parts, err := ListParts(folder)
	if err != nil {
		return err
	}
	hasState := slices.Contains(names, StateFile)
	if !hasState && len(parts) == 0 {
		found.add(SeverityWarning, false, "not a chat folder; left alone")

		return nil
	}
	state, unreadable := LoadState(folder)
	if state != nil {
		id := state.ChatID
		found.chatID = &id
	}
	for _, name := range names {
		_, _, isPart := ParsePartName(name)
		if strings.HasSuffix(name, PartExtension) && !strings.HasPrefix(name, ".") && !isPart {
			found.add(SeverityWarning, false, "%s: name does not match YYYY-MM_NNN.jsonl", name)
		}
	}
	maxID, err := checkParts(folder, parts, found)
	if err != nil {
		return err
	}
	if unreadable != nil {
		found.add(SeverityError, false, "%v; try again", unreadable)

		return nil
	}
	checkLeftovers(names, found)
	if state != nil {
		return compareState(parts, *state, maxID, found)
	}
	kind := "missing"
	if hasState {
		kind = "unparsable"
	}
	found.add(SeverityError, true, "%s is %s", StateFile, kind)

	return nil
}

func checkLeftovers(names []string, found *analysis) {
	for _, name := range names {
		hidden := strings.HasPrefix(name, ".")
		switch {
		case isTemporary(name):
			found.add(SeverityInfo, true, "%s: leftover temporary file", name)
		case hidden && strings.HasSuffix(name, JournalSuffix):
			found.add(SeverityError, true, "%s: a rewrite of the month was interrupted", name)
		case hidden && strings.HasSuffix(name, PartExtension+StagedSuffix):
			found.add(SeverityWarning, true, "%s: a prepared part that was never used", name)
		}
	}
}

// partsCheck is what is counted over all parts of a chat.
type partsCheck struct {
	seen, saved              map[int64]bool
	duplicates, missingMedia int
	maxID                    int64
	previousMonth            string
	previousLast             int64
}

// checkParts goes through the parts and returns the highest message id.
func checkParts(folder string, parts []string, found *analysis) (int64, error) {
	total := partsCheck{seen: map[int64]bool{}, saved: map[int64]bool{}}
	for _, path := range parts {
		lines, err := ReadPartLines(path)
		if err != nil {
			return 0, err
		}
		checkPart(folder, filepath.Base(path), lines, &total, found)
	}
	if total.duplicates > 0 {
		found.add(SeverityWarning, false, "%d duplicate message record(s)", total.duplicates)
	}
	if total.missingMedia > 0 {
		found.add(SeverityWarning, false, "%d saved media file(s) are missing", total.missingMedia)
	}
	orphans, err := orphanMedia(folder, total.saved)
	if err != nil {
		return 0, err
	}
	if orphans > 0 {
		found.add(SeverityInfo, false, "%d media file(s) no record names", orphans)
	}

	return total.maxID, nil
}

func checkPart(folder, name string, lines []PartLine, total *partsCheck, found *analysis) {
	var firstID, lastID int64
	unordered, bad := 0, 0
	for _, line := range lines {
		if line.Record == nil {
			bad++

			continue
		}
		if found.chatID == nil {
			id := line.Record.Chat()
			found.chatID = &id
		}
		switch record := line.Record.(type) {
		case MediaSavedRecord:
			if !isMediaFile(folder, record.File) {
				total.missingMedia++
			}
			total.saved[record.MsgID] = true
		case MessageRecord:
			if firstID == 0 {
				firstID = record.MsgID
			}
			if record.MsgID < lastID {
				unordered++
			}
			lastID = max(lastID, record.MsgID)
			if total.seen[record.MsgID] {
				total.duplicates++
			}
			total.seen[record.MsgID] = true
		case EditRecord, DeleteRecord:
		}
	}
	total.maxID = max(total.maxID, lastID)
	if bad > 0 {
		onlyLast := bad == 1 && lines[len(lines)-1].Record == nil
		note := " (more than the last line; fix by hand)"
		if onlyLast {
			note = ""
		}
		found.add(SeverityError, onlyLast, "%s: %d unparsable line(s)%s", name, bad, note)
	}
	if unordered > 0 {
		found.add(SeverityWarning, false, "%s: %d message(s) out of id order", name, unordered)
	}
	if month, _, ok := ParsePartName(name); ok && firstID != 0 {
		if total.previousMonth == month && firstID < total.previousLast {
			found.add(SeverityWarning, false, "%s: first id %d is below the previous part's last id", name, firstID)
		}
		total.previousMonth, total.previousLast = month, lastID
	}
}

// isMediaFile: a path from a record may be hostile, so only one that stays inside the chat folder
// counts.
func isMediaFile(folder, file string) bool {
	return filepath.IsLocal(file) && !slices.Contains(strings.Split(filepath.ToSlash(file), "/"), "..") &&
		isFile(filepath.Join(folder, file))
}

func orphanMedia(folder string, saved map[int64]bool) (int, error) {
	months, err := os.ReadDir(filepath.Join(folder, MediaDir))
	if err != nil {
		return 0, nil //nolint:nilerr // no media folder that can be read means no orphans
	}
	orphans := 0
	for _, month := range months {
		if !IsMonthKey(month.Name()) {
			continue
		}
		files, err := ListMedia(folder, month.Name())
		if err != nil {
			return 0, err
		}
		for _, path := range files {
			if id, ok := MediaMsgID(filepath.Base(path)); !ok || !saved[id] {
				orphans++
			}
		}
	}

	return orphans, nil
}

func compareState(parts []string, state ChatState, maxID int64, found *analysis) error {
	onDisk := map[string]string{}
	for _, path := range parts {
		onDisk[strings.TrimSuffix(filepath.Base(path), PartExtension)] = path
	}
	for _, key := range chunkKeys(state.Chunks) {
		if _, ok := onDisk[key]; !ok {
			found.add(SeverityError, true, "%s: listed in state.json but the file is missing", key)
		}
	}
	for _, path := range parts {
		key := strings.TrimSuffix(filepath.Base(path), PartExtension)
		recorded, ok := state.Chunks[key]
		if !ok {
			found.add(SeverityError, true, "%s: file is not listed in state.json", key)

			continue
		}
		actual, err := ScanPart(path)
		if err != nil {
			return err
		}
		if recorded.Records != actual.Records {
			found.add(SeverityError, true, "%s: state.json has %d records, the file has %d", key, recorded.Records, actual.Records)
		}
		if recorded.Bytes != actual.Bytes {
			found.add(SeverityError, true, "%s: state.json has %d bytes, the file has %d", key, recorded.Bytes, actual.Bytes)
		}
	}
	if state.LastID < maxID {
		found.add(SeverityError, true, "last_id %d is below the highest id %d in the files", state.LastID, maxID)
	}

	return nil
}
