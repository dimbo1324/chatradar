// Package index copies the archive into Postgres and announces what is new. It is the only writer of messages, media
// and links. Everything it does may be repeated: a record that is already there changes nothing.
package index

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/archive"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/store"
)

const source = "indexer"

const batchLines = 500

// Indexer follows one archive.
type Indexer struct {
	db   *pgxpool.Pool
	root string
	log  *slog.Logger

	mu   sync.Mutex
	seen map[partID]archive.Chunk // What was read to the end: such a part is not even opened.
}

type partID struct {
	chatID int64
	part   string
}

// New returns an indexer of the archive in root.
func New(db *pgxpool.Pool, root string, log *slog.Logger) *Indexer {
	return &Indexer{db: db, root: root, log: log, seen: map[partID]archive.Chunk{}}
}

// Pass reads what the archive got since the last pass.
func (ix *Indexer) Pass(ctx context.Context) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	chats, err := archive.Chats(ix.root, func(dir string, err error) {
		ix.log.Warn("chat skipped", "dir_id", idOfDir(dir), "error", err)
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, chat := range chats {
		if err := ix.chat(ctx, chat); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// One broken chat does not stop the others.
			errs = append(errs, fmt.Errorf("chat %d: %w", chat.State.ChatID, err))
		}
	}
	return errors.Join(errs...)
}

// idOfDir keeps the name of a chat out of the log: a folder is called <slug>_<chat id>.
func idOfDir(dir string) string {
	for i := len(dir) - 1; i >= 0; i-- {
		if dir[i] == '_' {
			return dir[i+1:]
		}
	}
	return ""
}

func (ix *Indexer) chat(ctx context.Context, chat archive.Chat) error {
	info, err := ix.register(ctx, chat)
	if err != nil {
		return err
	}
	if info.removed {
		ix.forget(chat.State.ChatID)
		return nil
	}
	for _, part := range chat.Parts() {
		id, chunk := partID{chat.State.ChatID, part}, chat.State.Chunks[part]
		if last, ok := ix.seen[id]; ok && last == chunk {
			continue
		}
		complete, err := ix.part(ctx, info, part, chunk)
		if err != nil {
			return fmt.Errorf("part %s: %w", part, err)
		}
		if !complete {
			// A later part may speak of messages of this one, so it has to wait for the next pass too.
			ix.log.Debug("part is being rewritten", "chat_id", chat.State.ChatID, "part", part)
			return nil
		}
		ix.seen[id] = chunk
	}
	return nil
}

func (ix *Indexer) forget(chatID int64) {
	for id := range ix.seen {
		if id.chatID == chatID {
			delete(ix.seen, id)
		}
	}
}

// chatInfo is a chat of the archive with the owner's settings for it.
type chatInfo struct {
	archive.Chat
	langHint  string
	localOnly bool
	removed   bool
}

// register finds the owner's entry of an archived chat, or creates one for a chat nobody asked for.
func (ix *Indexer) register(ctx context.Context, chat archive.Chat) (chatInfo, error) {
	info := chatInfo{Chat: chat}
	username := ""
	if chat.State.Username != nil {
		username = *chat.State.Username
	}
	err := pgx.BeginFunc(ctx, ix.db, func(tx pgx.Tx) error {
		read := func() error {
			return tx.QueryRow(ctx, `SELECT lang_hint, local_only, removed FROM chats WHERE chat_id = $1`,
				chat.State.ChatID).Scan(&info.langHint, &info.localOnly, &info.removed)
		}
		err := read()
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE chats SET chat_id = $1, title = $2, username = $3
			WHERE chat_id IS NULL AND $3 <> '' AND lower(ref) = '@' || lower($3)`,
			chat.State.ChatID, clean(chat.State.Title), username)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// Private until the owner says otherwise.
			_, err = tx.Exec(ctx, `INSERT INTO chats (ref, chat_id, title, username, enabled, local_only, discovered)
				VALUES ($1, $2, $3, $4, false, true, true) ON CONFLICT DO NOTHING`,
				strconv.FormatInt(chat.State.ChatID, 10), chat.State.ChatID, clean(chat.State.Title), username)
			if err != nil {
				return err
			}
		}
		return read()
	})
	return info, err
}

// part reads the new lines of one part. It tells whether everything the state promises has been read.
func (ix *Indexer) part(ctx context.Context, chat chatInfo, part string, chunk archive.Chunk) (bool, error) {
	f, err := os.Open(chat.PartPath(ix.root, part))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // Between two steps of a rewrite. The next pass sees the result.
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	stat, err := f.Stat()
	if err != nil {
		return false, err
	}
	// Bytes the state does not count yet may be half a line.
	end := min(stat.Size(), chunk.Bytes)

	start, err := ix.position(ctx, f, chat.State.ChatID, part, end)
	if err != nil {
		return false, err
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return false, err
	}
	reader := bufio.NewReaderSize(io.LimitReader(f, end-start), 1<<16)
	for {
		records, size, err := ix.readBatch(reader, chat.State.ChatID, part)
		if err != nil {
			return false, err
		}
		if size == 0 {
			return end == chunk.Bytes, nil
		}
		start += size
		sum, err := tailSum(f, start)
		if err != nil {
			return false, err
		}
		if err := ix.save(ctx, chat, part, records, start, sum); err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
}

// position returns where to go on reading: the start of the file when the part was rewritten.
func (ix *Indexer) position(ctx context.Context, f *os.File, chatID int64, part string, end int64) (int64, error) {
	var (
		readTo int64
		sum    string
	)
	err := ix.db.QueryRow(ctx, `SELECT read_to, tail_sum FROM index_parts WHERE chat_id = $1 AND part = $2`,
		chatID, part).Scan(&readTo, &sum)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if readTo > end {
		return 0, nil
	}
	now, err := tailSum(f, readTo)
	if err != nil || now != sum {
		return 0, err
	}
	return readTo, nil
}

// tailSum is the checksum of the last bytes before a position. It reads beside the current position of the file.
func tailSum(f *os.File, end int64) (string, error) {
	const size = 1024
	start := max(0, end-size)
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, start, end-start)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// readBatch reads some whole lines and returns their size in bytes.
func (ix *Indexer) readBatch(r *bufio.Reader, chatID int64, part string) ([]archive.Record, int64, error) {
	var (
		records []archive.Record
		size    int64
	)
	for range batchLines {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // What is left has no end of line yet.
		}
		if err != nil {
			return nil, 0, err
		}
		size += int64(len(line))
		record, err := archive.Parse(line)
		if err != nil {
			if len(line) > 2 {
				ix.log.Warn("line skipped", "chat_id", chatID, "part", part, "error", err)
			}
			continue
		}
		records = append(records, record)
	}
	return records, size, nil
}

func (ix *Indexer) save(
	ctx context.Context, chat chatInfo, part string, records []archive.Record, readTo int64, sum string,
) error {
	files, err := ix.hashFiles(ctx, chat, records)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, ix.db, func(tx pgx.Tx) error {
		if err := apply(ctx, tx, chat, records, files); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO index_parts (chat_id, part, read_to, tail_sum) VALUES ($1, $2, $3, $4)
			ON CONFLICT (chat_id, part) DO UPDATE SET read_to = excluded.read_to, tail_sum = excluded.tail_sum`,
			chat.State.ChatID, part, readTo, sum)
		return err
	})
}

// file is a downloaded medium.
type file struct {
	path   string // relative to the archive
	sha256 string
	size   int64
}

// hashFiles reads the media the records speak of, before the transaction begins. The key is the message id.
// A file that is indexed already is left out: a month is rewritten many times while old history is being loaded.
func (ix *Indexer) hashFiles(ctx context.Context, chat chatInfo, records []archive.Record) (map[int64]file, error) {
	named := map[int64]string{}
	for _, r := range records {
		name := r.File
		if r.Kind == archive.KindMessage && r.Media != nil && r.Media.File != nil {
			name = *r.Media.File
		}
		if name == "" {
			continue
		}
		path, ok := chat.MediaPath(name)
		if !ok {
			ix.log.Warn("file outside the chat", "chat_id", r.ChatID, "msg_id", r.MsgID)
			continue
		}
		named[r.MsgID] = path
	}
	files := map[int64]file{}
	if len(named) == 0 {
		return files, nil
	}

	rows, err := ix.db.Query(ctx, `SELECT msg_id, path FROM message_media
		WHERE chat_id = $1 AND msg_id = ANY($2) AND sha256 <> ''`, chat.State.ChatID, slices.Collect(maps.Keys(named)))
	if err != nil {
		return nil, err
	}
	var (
		id   int64
		path string
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &path}, func() error {
		if named[id] == path {
			delete(named, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for id, path := range named {
		f, err := hashFile(ix.root, path)
		if err != nil {
			ix.log.Warn("file not read", "chat_id", chat.State.ChatID, "msg_id", id, "missing", os.IsNotExist(err))
			continue
		}
		files[id] = f
	}
	return files, nil
}

func hashFile(root, path string) (file, error) {
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return file{}, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return file{}, err
	}
	return file{path: path, sha256: hex.EncodeToString(h.Sum(nil)), size: size}, nil
}

// Rebuild forgets a chat, or every chat when chatID is nil. The next pass reads it from the archive again.
func (ix *Indexer) Rebuild(ctx context.Context, chatID *int64) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	var ids []int64
	if chatID != nil {
		ids = []int64{*chatID}
	} else {
		rows, err := ix.db.Query(ctx, `SELECT DISTINCT chat_id FROM index_parts`)
		if err != nil {
			return err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
			return err
		}
	}
	for _, id := range ids {
		err := pgx.BeginFunc(ctx, ix.db, func(tx pgx.Tx) error { return store.PurgeChat(ctx, tx, id) })
		if err != nil {
			return err
		}
		ix.forget(id)
		ix.log.Info("chat will be read again", "chat_id", id)
	}
	return nil
}

// HandleJob is the consumer of job.index.rebuild.
func (ix *Indexer) HandleJob(ctx context.Context, e event.Envelope) error {
	job, err := event.Decode[event.IndexRebuild](e)
	if err != nil {
		return err
	}
	return ix.Rebuild(ctx, job.ChatID)
}
