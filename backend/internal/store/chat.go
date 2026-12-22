package store

import (
	"context"
	"fmt"
)

// PurgeChat removes everything the index holds about a chat. The archive, the texts of files and the pages behind
// links stay: they are not bound to one chat and are expensive to make again.
func PurgeChat(ctx context.Context, db DB, chatID int64) error {
	for _, table := range []string{
		"messages", "message_media", "message_links", "index_parts", "embeddings", "relevance", "message_topics",
		"duplicates", "threads", "thread_members", "term_daily", "analytics_dirty",
	} {
		if _, err := db.Exec(ctx, `DELETE FROM `+table+` WHERE chat_id = $1`, chatID); err != nil {
			return fmt.Errorf("purge %s: %w", table, err)
		}
	}
	// Copies in other chats must not point to a message that is gone.
	if _, err := db.Exec(ctx, `DELETE FROM duplicates WHERE first_chat_id = $1`, chatID); err != nil {
		return fmt.Errorf("purge duplicates: %w", err)
	}
	return nil
}
