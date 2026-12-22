// Edits of chats.toml that keep comments, layout and line endings. The new text is validated
// before the file is replaced, so a failed edit leaves the old file as it was.

package archive

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func saveLibrary(path, text string, expected Library) error {
	parsed, err := ParseLibrary(text)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(parsed.Entries, expected.Entries, sameEntry) {
		return libraryError("%s could not be edited safely and was left as it is", path)
	}
	if err := createDir(filepath.Dir(path)); err != nil {
		return libraryError("%v", err)
	}
	if err := AtomicWrite(path, []byte(text)); err != nil {
		return libraryError("%v", err)
	}

	return nil
}

func openLibrary(path string) (string, Library, error) {
	text, err := readLibraryText(path)
	if err != nil {
		return "", Library{}, err
	}
	library, err := ParseLibrary(text)

	return text, library, err
}

func requiredName(name string) (string, error) {
	if trimmed := trimSpace(name); trimmed != "" {
		return trimmed, nil
	}

	return "", libraryError("the name must not be empty")
}

// AddLibraryEntry appends a chat to chats.toml.
func AddLibraryEntry(path, reference string, name *string) error {
	reference = trimSpace(reference)
	if reference == "" {
		return libraryError("the reference must not be empty")
	}
	if name != nil {
		trimmed, err := requiredName(*name)
		if err != nil {
			return err
		}
		name = &trimmed
	}
	text, library, err := openLibrary(path)
	if err != nil {
		return err
	}
	identity := IdentityOf(reference)
	if slices.ContainsFunc(library.Entries, func(e ChatEntry) bool { return IdentityOf(e.Reference) == identity }) {
		return libraryError("'%s' is already in the library", DisplayRef(reference, false))
	}
	library.Entries = append(library.Entries, ChatEntry{Reference: reference, Name: name, Enabled: true})

	return saveLibrary(path, appendEntry(text, reference, name), library)
}

func appendEntry(text, reference string, name *string) string {
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += newline
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text != "" && trimSpace(lines[len(lines)-1]) != "" {
		text += newline
	}
	text += "[[chat]]" + newline + "ref = " + tomlString(reference) + newline
	if name != nil {
		text += "name = " + tomlString(*name) + newline
	}

	return text
}

// SetLibraryEnabled switches a chat on or off.
func SetLibraryEnabled(path, nameOrRef string, enabled bool) error {
	return editEntry(path, nameOrRef, "enabled", strconv.FormatBool(enabled), func(entry *ChatEntry) {
		entry.Enabled = enabled
	})
}

// RenameLibraryEntry gives a chat another name.
func RenameLibraryEntry(path, nameOrRef, name string) error {
	name, err := requiredName(name)
	if err != nil {
		return err
	}

	return editEntry(path, nameOrRef, "name", tomlString(name), func(entry *ChatEntry) {
		entry.Name = &name
	})
}

// block is the statements of one [[chat]] table: header is its index, end the index after its
// last key.
type block struct{ header, end int }

func chatBlock(statements []tomlStatement, index int) (block, bool) {
	count := 0
	for i, statement := range statements {
		if statement.kind != statementHeader || !statement.array || statement.key != "chat" {
			continue
		}
		if count != index {
			count++

			continue
		}
		end := i + 1
		for j := i + 1; j < len(statements) && statements[j].kind != statementHeader; j++ {
			if statements[j].kind == statementKey {
				end = j + 1
			}
		}

		return block{i, end}, true
	}

	return block{}, false
}

// editable is the file with LF ends, the entry that was asked for and its statements.
type editable struct {
	text, normal string
	library      Library
	index        int
	statements   []tomlStatement
	block        block
}

func openEntry(path, nameOrRef string) (editable, error) {
	text, library, err := openLibrary(path)
	if err != nil {
		return editable{}, err
	}
	shown := DisplayRef(nameOrRef, false)
	index, found := library.position(nameOrRef)
	if !found {
		return editable{}, libraryError("no library entry matches '%s'", shown)
	}
	normal := strings.ReplaceAll(text, "\r\n", "\n")
	if normal != "" && !strings.HasSuffix(normal, "\n") {
		normal += "\n"
	}
	statements := scanTOML(normal)
	span, ok := chatBlock(statements, index)
	if !ok {
		return editable{}, libraryError("cannot locate the [[chat]] block of '%s'", shown)
	}

	return editable{text, normal, library, index, statements, span}, nil
}

func (e editable) save(path, edited string) error {
	if strings.Contains(e.text, "\r\n") {
		edited = strings.ReplaceAll(edited, "\n", "\r\n")
	}

	return saveLibrary(path, edited, e.library)
}

// RemoveLibraryEntry drops one [[chat]] block with the comments above it. Messages already on
// disk are not touched: this only stops the collector from watching the chat again.
func RemoveLibraryEntry(path, nameOrRef string) error {
	open, err := openEntry(path, nameOrRef)
	if err != nil {
		return err
	}
	open.library.Entries = slices.Delete(open.library.Entries, open.index, open.index+1)
	start := 0
	for _, statement := range open.statements[:open.block.header] {
		if statement.kind != statementTrivia {
			start = statement.end
		}
	}
	end := open.statements[open.block.end-1].end

	return open.save(path, open.normal[:start]+open.normal[end:])
}

// editEntry replaces the value of a key, keeping the comment after it, or adds the key after the
// last one of the block.
func editEntry(path, nameOrRef, key, value string, apply func(*ChatEntry)) error {
	open, err := openEntry(path, nameOrRef)
	if err != nil {
		return err
	}
	apply(&open.library.Entries[open.index])
	for _, statement := range open.statements[open.block.header+1 : open.block.end] {
		if statement.kind == statementKey && statement.key == key {
			return open.save(path, open.normal[:statement.valueStart]+value+open.normal[statement.valueEnd:])
		}
	}
	at := open.statements[open.block.end-1].end

	return open.save(path, open.normal[:at]+key+" = "+value+"\n"+open.normal[at:])
}
