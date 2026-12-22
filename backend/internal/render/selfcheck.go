// The identity of the invented chat `hdctl check` writes to prove the system works after an
// update. It is a constant of the server on purpose: the control API purges exactly this chat
// and takes no id from anyone, so the purge cannot be pointed at a real one.
//
// No real chat can have this id. Telegram's ids are at most 52 bits wide, which makes the lowest
// marked id of a channel about -4.5e15; this one is below it. The folder name is
// `<slug>_<chat_id>` like every chat folder of the archive.

package render

import "fmt"

const (
	// SelfcheckChatID is below every id Telegram can give a user, a group, a supergroup or a
	// channel.
	SelfcheckChatID int64 = -9_000_000_000_000_001
	// SelfcheckTitle is the chat's title.
	SelfcheckTitle = "HomeDeck selfcheck"
	// SelfcheckSlug is the archive's slug of the title.
	SelfcheckSlug = "homedeck_selfcheck"
	// SelfcheckMessages is the most messages the chat ever holds; the purge and the check both
	// stay inside it.
	SelfcheckMessages int64 = 8
)

// SelfcheckFolderName is the chat's folder in the archive.
func SelfcheckFolderName() string { return fmt.Sprintf("%s_%d", SelfcheckSlug, SelfcheckChatID) }

// IsReservedChat says whether the id is the invented chat's.
func IsReservedChat(chatID int64) bool { return chatID == SelfcheckChatID }
