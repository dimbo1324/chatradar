// The error types of the archive, told apart with errors.As.

package archive

import (
	"fmt"
)

// IOError is a failed operation on a file or a folder.
type IOError struct {
	Action string
	Path   string
	Err    error
}

func (e *IOError) Error() string { return fmt.Sprintf("cannot %s %s: %v", e.Action, e.Path, e.Err) }

// Unwrap gives the cause.
func (e *IOError) Unwrap() error { return e.Err }

func ioError(action, path string, err error) error { return &IOError{action, path, err} }

// StateUnreadableError says state.json exists but cannot be read now (a lock, permissions, an I/O
// error). Unlike a missing or broken file it must not be rebuilt over: retry later.
type StateUnreadableError struct {
	Folder string
	Err    error
}

func (e *StateUnreadableError) Error() string {
	return fmt.Sprintf("state.json of %s cannot be read now: %v", e.Folder, e.Err)
}

// Unwrap gives the cause.
func (e *StateUnreadableError) Unwrap() error { return e.Err }

// PartMissingError says a part that state.json counts was deleted by hand; recovery has to take
// note of it before anything is appended.
type PartMissingError struct{ Folder, Part string }

func (e *PartMissingError) Error() string {
	return fmt.Sprintf("%s is listed in state.json but missing from %s", e.Part, e.Folder)
}

// TooManyPartsError says a month would need more parts than a name can number.
type TooManyPartsError struct{ Month string }

func (e *TooManyPartsError) Error() string {
	return fmt.Sprintf("%s needs more than %d parts", e.Month, MaxPartNumber)
}

// NoChatIDError says a folder cannot be recovered: nothing names its chat.
type NoChatIDError struct{ Folder string }

func (e *NoChatIDError) Error() string {
	return fmt.Sprintf("cannot recover %s: no record names the chat and no chat id was given", e.Folder)
}

// StateGoneError says the state of a chat is not there.
type StateGoneError struct{ ChatID int64 }

func (e *StateGoneError) Error() string {
	return fmt.Sprintf("the state of chat %d is gone", e.ChatID)
}

// LockedError says another process writes to the archive.
type LockedError struct{ Root string }

func (e *LockedError) Error() string {
	return fmt.Sprintf("the archive %s is in use by another process", e.Root)
}

// InvalidRootError says why a folder cannot be the archive.
type InvalidRootError struct{ Reason string }

func (e *InvalidRootError) Error() string { return e.Reason }

// SettingsUnreadableError says telegram.json exists but is not what this version can read or
// rewrite. It is never replaced: another part of homedeck keeps its own settings in it.
type SettingsUnreadableError struct{ Path, Reason string }

func (e *SettingsUnreadableError) Error() string {
	return fmt.Sprintf("%s cannot be used: %s", e.Path, e.Reason)
}

// InvalidPercentError refuses a trim of an unusual size.
type InvalidPercentError struct{ Percent uint8 }

func (e *InvalidPercentError) Error() string {
	return fmt.Sprintf("a trim removes 25, 50 or 75 percent, not %d", e.Percent)
}

// UnknownChatError says there is no such chat to trim.
type UnknownChatError struct{ ChatID int64 }

func (e *UnknownChatError) Error() string { return fmt.Sprintf("no chat %d to trim", e.ChatID) }

// RewritePendingError says a rewrite of a month was interrupted; until recovery finishes it, the
// parts may lack records.
type RewritePendingError struct{ Folder string }

func (e *RewritePendingError) Error() string {
	return e.Folder + " has an unfinished rewrite of a month; repair it first"
}
