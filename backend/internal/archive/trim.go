// Trimming: whole oldest parts, one cut boundary part, the media of what was removed, and a line
// in the trim log. Parts are deleted before state.json is saved; a crash in between is safe,
// because recovery sees the missing parts and raises the floor itself.

package archive

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// FloorReasonDisk marks a floor raised to free the disk.
const FloorReasonDisk = "disk"

const secondsPerDay = 86_400

// allowedPercents are the sizes a trim may have.
var allowedPercents = []uint8{25, 50, 75}

// TrimPlan is the parts a trim removes whole, and the part it cuts after Skip records.
type TrimPlan struct {
	Target   uint64
	Whole    []string
	Boundary string // empty when no part is cut
	Skip     uint64
}

// PlanTrim is not ok when percent of the records is less than one record.
func PlanTrim(chunks map[string]ChunkInfo, percent uint8) (TrimPlan, bool) {
	var total uint64
	for _, chunk := range chunks {
		total += chunk.Records
	}
	plan := TrimPlan{Target: total * uint64(percent) / 100}
	if plan.Target == 0 {
		return TrimPlan{}, false
	}
	var removed uint64
	for _, key := range chunkKeys(chunks) {
		if removed+chunks[key].Records > plan.Target {
			plan.Skip = plan.Target - removed
			if plan.Skip > 0 {
				plan.Boundary = key
			}

			break
		}
		plan.Whole = append(plan.Whole, key)
		removed += chunks[key].Records
	}

	return plan, true
}

// TrimmedPart is a part that was deleted.
type TrimmedPart struct {
	ChatID  int64
	Part    string
	Records uint64
	FirstID int64
	LastID  int64
	Bytes   uint64
}

// TrimReport is what a trim did.
type TrimReport struct {
	DeletedParts   []TrimmedPart
	TrimmedRecords uint64
	FreedBytes     uint64
	PerChat        map[int64]uint64
	// MediaLeft are media files that could not be deleted; their messages are gone.
	MediaLeft []string
}

// ChatTrimPreview is what a trim would do to one chat; BytesFreed is approximate for the cut part.
type ChatTrimPreview struct {
	ChatID         int64
	Title          string
	RecordsTotal   uint64
	RecordsDeleted uint64
	PartsDeleted   int
	BytesFreed     uint64
	OldestAfter    *UTCSeconds
}

// TrimPreview is what a trim would do.
type TrimPreview struct {
	Percent uint8
	Chats   []ChatTrimPreview
}

// RecordsDeleted sums the chats.
func (p TrimPreview) RecordsDeleted() (total uint64) {
	for _, chat := range p.Chats {
		total += chat.RecordsDeleted
	}

	return total
}

// PartsDeleted sums the chats.
func (p TrimPreview) PartsDeleted() (total int) {
	for _, chat := range p.Chats {
		total += chat.PartsDeleted
	}

	return total
}

// BytesFreed sums the chats.
func (p TrimPreview) BytesFreed() (total uint64) {
	for _, chat := range p.Chats {
		total += chat.BytesFreed
	}

	return total
}

func checkPercent(percent uint8) error {
	if !slices.Contains(allowedPercents, percent) {
		return &InvalidPercentError{percent}
	}

	return nil
}

func monthOf(key string) string {
	month, _, _ := strings.Cut(key, "_")

	return month
}

func partPath(folder, key string) string { return filepath.Join(folder, key+PartExtension) }

// trimChats are every chat of the archive, disabled ones included. A chat whose state cannot be
// read now is left out.
func trimChats(root string) ([]ChatFolder, error) {
	scanned, err := ScanChatFolders(root)
	if err != nil {
		return nil, err
	}

	return scanned.OnePerChat().Chats, nil
}

// existingChunks are the listed parts that are real part files of this folder.
func existingChunks(folder string, state ChatState) map[string]ChunkInfo {
	chunks := map[string]ChunkInfo{}
	for key, info := range state.Chunks {
		if _, _, ok := ParsePartKey(key); ok && isFile(partPath(folder, key)) {
			chunks[key] = info
		}
	}

	return chunks
}

func messageIDs(path string) (map[int64]bool, error) {
	ids := map[int64]bool{}
	err := eachRecord(path, func(record Record) bool {
		if message, ok := record.(MessageRecord); ok {
			ids[message.MsgID] = true
		}

		return false
	})

	return ids, err
}

func firstRemainingID(folder string, chunks map[string]ChunkInfo) (id int64, found bool, err error) {
	for _, key := range chunkKeys(chunks) {
		err = eachRecord(partPath(folder, key), func(record Record) bool {
			if message, ok := record.(MessageRecord); ok {
				id, found = message.MsgID, true
			}

			return found
		})
		if err != nil || found {
			return id, found, err
		}
	}

	return 0, false, nil
}

// trimDone is what one trim of one chat has done so far; saved even when it fails half-way.
type trimDone struct {
	deleted   []TrimmedPart
	removed   uint64
	freed     uint64
	cutPart   string
	mediaLeft []string
}

// Trimmer trims a locked archive.
type Trimmer struct {
	lock  *ArchiveLock
	clock Clock
}

// NewTrimmer trims the archive of the lock.
func NewTrimmer(lock *ArchiveLock, clock Clock) *Trimmer { return &Trimmer{lock, clock} }

// TrimPercent removes the oldest percent of the records of every chat, or of one.
func (t *Trimmer) TrimPercent(percent uint8, chatID *int64) (TrimReport, error) {
	report := TrimReport{PerChat: map[int64]uint64{}}
	if err := checkPercent(percent); err != nil {
		return report, err
	}
	selected, err := trimChats(t.lock.Root())
	if err != nil {
		return report, err
	}
	if chatID != nil {
		selected = slices.DeleteFunc(selected, func(c ChatFolder) bool { return c.State.ChatID != *chatID })
		if len(selected) == 0 {
			return report, &UnknownChatError{*chatID}
		}
	}
	for _, chat := range selected {
		if err := t.trimChat(chat, percent, &report); err != nil {
			return report, err
		}
	}

	return report, nil
}

func (t *Trimmer) trimChat(chat ChatFolder, percent uint8, report *TrimReport) error {
	chunks := existingChunks(chat.Folder, chat.State)
	plan, ok := PlanTrim(chunks, percent)
	if !ok {
		return nil
	}
	var done trimDone
	outcome := removePlanned(chat.Folder, chat.State.ChatID, chunks, plan, &done)
	if outcome == nil || len(done.deleted) > 0 || done.cutPart != "" {
		if err := t.saveManual(chat, chunks, percent, done, report); err != nil {
			return err
		}
	}

	return outcome
}

func (t *Trimmer) saveManual(
	chat ChatFolder, remaining map[string]ChunkInfo, percent uint8, done trimDone, report *TrimReport,
) error {
	parts := make([]string, 0, len(done.deleted))
	for _, part := range done.deleted {
		delete(remaining, part.Part)
		parts = append(parts, part.Part)
	}
	if done.cutPart != "" {
		info, err := ScanPart(partPath(chat.Folder, done.cutPart))
		if err != nil {
			return err
		}
		remaining[done.cutPart] = info
	}
	reason := "manual_trim_" + strconv.Itoa(int(percent))
	floor, found, err := firstRemainingID(chat.Folder, remaining)
	if err != nil {
		return err
	}
	if !found {
		floor = chat.State.LastID
	}
	if err := t.saveTrimmed(chat, remaining, floor, reason); err != nil {
		return err
	}
	if err := appendTrimLog(t.lock.Root(), TrimLogEntry{
		When: t.clock.Now(), Kind: "manual", ChatID: chat.State.ChatID, Percent: &percent,
		Parts: parts, Records: done.removed, Bytes: done.freed, Reason: reason,
	}); err != nil {
		return err
	}
	report.TrimmedRecords += done.removed
	report.FreedBytes += done.freed
	report.PerChat[chat.State.ChatID] = done.removed
	report.DeletedParts = append(report.DeletedParts, done.deleted...)
	report.MediaLeft = append(report.MediaLeft, done.mediaLeft...)

	return nil
}

func (t *Trimmer) saveTrimmed(chat ChatFolder, chunks map[string]ChunkInfo, floor int64, reason string) error {
	state := chat.State
	state.Chunks = chunks
	state.FloorID = max(state.FloorID, floor)
	state.FloorReason = &reason
	state.UpdatedAt = t.clock.Now()

	return SaveState(chat.Folder, state)
}

// DeleteOldestPart is for a full disk: it deletes the oldest part among all chats that ended more
// than protectRecentDays ago. For good, since the recycle bin would free nothing. Nil when there
// is none.
func (t *Trimmer) DeleteOldestPart(protectRecentDays uint32) (*TrimmedPart, error) {
	cutoff := t.clock.Now() - UTCSeconds(protectRecentDays)*secondsPerDay
	chat, key, err := t.oldestPart(cutoff)
	if err != nil || chat == nil {
		return nil, err
	}
	chunks := existingChunks(chat.Folder, chat.State)
	info, ok := chunks[key]
	if !ok {
		return nil, nil
	}
	delete(chunks, key)
	part, _, err := dropPart(chat.Folder, chat.State.ChatID, key, info)
	if err != nil {
		return nil, err
	}
	floor := info.LastID
	for _, remaining := range chunkKeys(chunks) {
		if first := chunks[remaining].FirstID; first != 0 {
			floor = first

			break
		}
	}
	if err := t.saveTrimmed(*chat, chunks, floor, FloorReasonDisk); err != nil {
		return nil, err
	}
	err = appendTrimLog(t.lock.Root(), TrimLogEntry{
		When: t.clock.Now(), Kind: "disk", ChatID: chat.State.ChatID, Parts: []string{key},
		Records: info.Records, Bytes: part.Bytes, Reason: FloorReasonDisk,
	})
	if err != nil {
		return nil, err
	}

	return &part, nil
}

func (t *Trimmer) oldestPart(cutoff UTCSeconds) (*ChatFolder, string, error) {
	chats, err := trimChats(t.lock.Root())
	if err != nil {
		return nil, "", err
	}
	var (
		oldest     *ChatFolder
		oldestKey  string
		oldestDate UTCSeconds
	)
	for _, chat := range chats {
		keys := chunkKeys(existingChunks(chat.Folder, chat.State))
		if len(keys) == 0 {
			continue
		}
		date, ok, err := oldEnough(partPath(chat.Folder, keys[0]), keys[0], cutoff)
		if err != nil {
			return nil, "", err
		}
		if ok && (oldest == nil || date < oldestDate) {
			oldest, oldestKey, oldestDate = &chat, keys[0], date
		}
	}

	return oldest, oldestKey, nil
}

func removePlanned(folder string, chatID int64, chunks map[string]ChunkInfo, plan TrimPlan, done *trimDone) error {
	for _, key := range plan.Whole {
		part, mediaLeft, err := dropPart(folder, chatID, key, chunks[key])
		if err != nil {
			return err
		}
		done.removed += part.Records
		done.freed += part.Bytes
		done.deleted = append(done.deleted, part)
		done.mediaLeft = append(done.mediaLeft, mediaLeft...)
	}
	if plan.Boundary == "" {
		return nil
	}
	freed, ids, err := cutBoundary(partPath(folder, plan.Boundary), plan.Skip)
	if err != nil {
		return err
	}
	done.cutPart = plan.Boundary
	done.removed += plan.Skip
	done.freed += freed
	left, err := DeleteMedia(folder, monthOf(plan.Boundary), ids)
	done.mediaLeft = append(done.mediaLeft, left...)

	return err
}

// dropPart deletes one whole part and the media of its messages. The part is decoded only when its
// month has a media folder.
func dropPart(folder string, chatID int64, key string, info ChunkInfo) (TrimmedPart, []string, error) {
	path := partPath(folder, key)
	meta, err := os.Stat(path)
	if err != nil {
		return TrimmedPart{}, nil, ioError("inspect", path, err)
	}
	month := monthOf(key)
	ids := map[int64]bool{}
	if isDir(MediaMonthDir(folder, month)) {
		if ids, err = messageIDs(path); err != nil {
			return TrimmedPart{}, nil, err
		}
	}
	if err := UnlinkFile(path, false); err != nil {
		return TrimmedPart{}, nil, err
	}
	part := TrimmedPart{chatID, key, info.Records, info.FirstID, info.LastID, uint64(meta.Size())}
	// The part is gone already, so a media folder that cannot be listed must not hide that.
	mediaLeft, err := DeleteMedia(folder, month, ids)
	if err != nil {
		mediaLeft = []string{MediaMonthDir(folder, month)}
	}

	return part, mediaLeft, nil
}

// cutBoundary drops the first skip records; the kept lines are copied byte for byte.
func cutBoundary(path string, skip uint64) (uint64, map[int64]bool, error) {
	lines, err := ReadPartLines(path)
	if err != nil {
		return 0, nil, err
	}
	meta, err := os.Stat(path)
	if err != nil {
		return 0, nil, ioError("inspect", path, err)
	}
	ids := map[int64]bool{}
	var seen uint64
	next := 0
	for ; seen < skip && next < len(lines); next++ {
		if record := lines[next].Record; record != nil {
			seen++
			if message, ok := record.(MessageRecord); ok {
				ids[message.MsgID] = true
			}
		}
	}
	var payload bytes.Buffer
	for _, line := range lines[next:] {
		payload.Write(line.Data)
	}
	if err := AtomicWrite(path, payload.Bytes()); err != nil {
		return 0, nil, err
	}

	return uint64(max(meta.Size()-int64(payload.Len()), 0)), ids, nil
}

// oldEnough gives the date of the part's first message when all of the part is older than cutoff.
// A month that ended before the cutoff is read only up to its first message.
func oldEnough(path, key string, cutoff UTCSeconds) (UTCSeconds, bool, error) {
	month := monthOf(key)
	start, ok := MonthStart(month)
	if !ok {
		return 0, false, nil
	}
	monthIsOld := false
	if next, ok := NextMonthKey(month); ok {
		end, parsed := MonthStart(next)
		monthIsOld = parsed && end <= cutoff
	}
	var first *UTCSeconds
	last := start
	err := eachRecord(path, func(record Record) bool {
		last = max(last, record.EventDate())
		if message, ok := record.(MessageRecord); ok && first == nil {
			first = &message.Date

			return monthIsOld
		}

		return false
	})
	if err != nil || last >= cutoff {
		return 0, false, err
	}
	if first == nil {
		return start, true, nil
	}

	return *first, true, nil
}

// PreviewTrim says what TrimPercent would remove. It reads without the lock, so it is an estimate
// while a collector writes.
func PreviewTrim(root string, percent uint8, chatID *int64) (TrimPreview, error) {
	preview := TrimPreview{Percent: percent}
	if err := checkPercent(percent); err != nil {
		return preview, err
	}
	chats, err := trimChats(root)
	if err != nil {
		return preview, err
	}
	for _, chat := range chats {
		if chatID != nil && *chatID != chat.State.ChatID {
			continue
		}
		one, err := previewChat(chat, percent)
		if err != nil {
			return preview, err
		}
		preview.Chats = append(preview.Chats, one)
	}

	return preview, nil
}

func previewChat(chat ChatFolder, percent uint8) (ChatTrimPreview, error) {
	chunks := existingChunks(chat.Folder, chat.State)
	preview := ChatTrimPreview{ChatID: chat.State.ChatID, Title: chat.State.Title}
	for _, chunk := range chunks {
		preview.RecordsTotal += chunk.Records
	}
	plan, ok := PlanTrim(chunks, percent)
	if !ok {
		return preview, nil
	}
	size := func(key string) uint64 {
		meta, err := os.Stat(partPath(chat.Folder, key))
		if err != nil {
			return chunks[key].Bytes
		}

		return uint64(meta.Size())
	}
	preview.RecordsDeleted = plan.Target
	preview.PartsDeleted = len(plan.Whole)
	for _, key := range plan.Whole {
		preview.BytesFreed += size(key)
	}
	if plan.Boundary != "" {
		preview.BytesFreed += size(plan.Boundary) * plan.Skip / max(chunks[plan.Boundary].Records, 1)
	}
	oldest, err := firstDateAfter(chat.Folder, chunkKeys(chunks)[len(plan.Whole):], plan.Skip)
	preview.OldestAfter = oldest

	return preview, err
}

// firstDateAfter is the date of the first message after skip records of the parts.
func firstDateAfter(folder string, keys []string, skip uint64) (*UTCSeconds, error) {
	for _, key := range keys {
		var date *UTCSeconds
		err := eachRecord(partPath(folder, key), func(record Record) bool {
			if skip > 0 {
				skip--
			} else if message, ok := record.(MessageRecord); ok {
				date = &message.Date
			}

			return date != nil
		})
		if err != nil || date != nil {
			return date, err
		}
	}

	return nil, nil
}
