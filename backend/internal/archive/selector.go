// Which chat a person means by `--chat`: a numeric id, `@username`, a t.me link, a folder name, a
// title, or a name or reference from the library. The search's `chat:` filter matches through
// KnownChat.AnswersTo as well, so the two agree on what a name means.

package archive

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// KnownChat is a chat as the archive knows it, enough to match a name against.
type KnownChat struct {
	ChatID   int64
	Folder   string
	Title    string
	Username *string
}

// FolderSlug is the library name the folder was made from: the folder's name without `_<id>`.
func (c KnownChat) FolderSlug() (string, bool) {
	return strings.CutSuffix(c.Folder, "_"+strconv.FormatInt(c.ChatID, 10))
}

// AnswersTo says selector names this chat by id, title, folder, folder slug or username.
func (c KnownChat) AnswersTo(selector string) bool {
	parsed := ParseRef(selector)
	if number, ok := parsed.Number(); ok && number == c.ChatID {
		return true
	}
	folded := Fold(selector)
	slug, hasSlug := c.FolderSlug()
	if Fold(c.Title) == folded || Fold(c.Folder) == folded || (hasSlug && Fold(slug) == folded) {
		return true
	}
	wanted, public := parsed.Username()
	if !public {
		wanted = Casefold(strings.TrimLeft(trimSpace(selector), "@"))
	}

	return c.Username != nil && Casefold(*c.Username) == wanted
}

// namedBy says the library entry names this chat: by id, by username, by the folder its name
// produced, or by an exact title.
func (c KnownChat) namedBy(entry ChatEntry) bool {
	parsed := ParseRef(entry.Reference)
	switch parsed.Kind() {
	case RefNumeric:
		number, ok := parsed.Number()

		return ok && number == c.ChatID
	case RefPublic:
		wanted, _ := parsed.Username()

		return c.Username != nil && Casefold(*c.Username) == wanted
	case RefInvite, RefTitle:
	}
	if entry.Name != nil {
		slug := Slugify(*entry.Name)
		if slug != slugFallback && c.Folder == ChatFolderName(slug, c.ChatID) {
			return true
		}
	}

	return parsed.Kind() == RefTitle && Fold(c.Title) == Fold(parsed.Value())
}

// Why a selector names no single chat.
var (
	ErrEmptySelector = errors.New("the chat selector is empty")
	ErrNoMatch       = errors.New("no known chat matches")
	ErrAmbiguous     = errors.New("several chats match; use the numeric chat id")
)

// UnreadableError says folders cannot be read, so a name cannot be resolved.
type UnreadableError struct{ Folders []string }

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("%d chat folder(s) cannot be read right now (%s); retry, or use the numeric chat id",
		len(e.Folders), strings.Join(e.Folders, ", "))
}

// ArchiveChats are the chats of an archive, and the folders whose state cannot be read.
type ArchiveChats struct {
	Known      []KnownChat
	Unreadable []string
}

// ScanArchive reads the chats of a root.
func ScanArchive(root string) (ArchiveChats, error) {
	var chats ArchiveChats
	scanned, err := ScanChatFolders(root)
	if err != nil {
		return chats, err
	}
	for _, chat := range scanned.Chats {
		chats.Known = append(chats.Known, KnownChat{
			ChatID: chat.State.ChatID, Folder: filepath.Base(chat.Folder),
			Title: chat.State.Title, Username: chat.State.Username,
		})
	}
	for _, folder := range scanned.Unreadable {
		chats.Unreadable = append(chats.Unreadable, filepath.Base(folder))
	}

	return chats, nil
}

// plainNumber is `-?\d+` in ASCII digits.
func plainNumber(text string) (int64, bool) {
	if !allDigits(strings.TrimPrefix(text, "-")) {
		return 0, false
	}
	number, err := strconv.ParseInt(text, 10, 64)

	return number, err == nil
}

// SelectChat is the one chat selector names among chats, consulting the library entry it may be.
// The library may be nil.
func SelectChat(chats ArchiveChats, library *Library, selector string) (int64, error) {
	needle := trimSpace(selector)
	if needle == "" {
		return 0, ErrEmptySelector
	}
	if number, ok := plainNumber(needle); ok {
		return number, nil
	}
	var hits []int64
	for _, chat := range chats.Known {
		if chat.AnswersTo(needle) {
			hits = append(hits, chat.ChatID)
		}
	}
	if library != nil {
		if entry, found := library.Find(needle); found {
			hits = addNamed(hits, chats.Known, entry)
		}
	}
	if len(chats.Unreadable) > 0 {
		return 0, &UnreadableError{chats.Unreadable}
	}
	slices.Sort(hits)
	hits = slices.Compact(hits)
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return 0, fmt.Errorf("%q: %w", needle, ErrNoMatch)
	default:
		return 0, fmt.Errorf("%q: %w", needle, ErrAmbiguous)
	}
}

func addNamed(hits []int64, known []KnownChat, entry ChatEntry) []int64 {
	for _, chat := range known {
		if chat.namedBy(entry) {
			hits = append(hits, chat.ChatID)
		}
	}
	if len(hits) == 0 {
		if number, ok := ParseRef(entry.Reference).Number(); ok {
			hits = append(hits, number)
		}
	}

	return hits
}
