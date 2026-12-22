// Package settings holds what the owner changes while the server runs.
package settings

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/store"
)

// Modes of publishing digests.
const (
	Manual = "manual" // Only after the owner's button.
	Auto   = "auto"   // By itself, some hours after the draft, unless the owner rejects it.
)

// Settings are all the settings together.
type Settings struct {
	DigestTarget string   `json:"digest_target"`
	DigestMode   string   `json:"digest_mode"`
	DigestTopN   int      `json:"digest_top_n"`
	DigestTags   []string `json:"digest_tags"`
}

const row = "main"

// Load returns the settings; what was never set has its default.
func Load(ctx context.Context, db store.DB) (Settings, error) {
	s := Settings{DigestMode: Manual, DigestTopN: 7, DigestTags: []string{}}
	var data []byte
	err := db.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, row).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

// Patch changes only the fields that are set.
type Patch struct {
	DigestTarget *string   `json:"digest_target"`
	DigestMode   *string   `json:"digest_mode"`
	DigestTopN   *int      `json:"digest_top_n"`
	DigestTags   *[]string `json:"digest_tags"`
	Confirm      bool      `json:"confirm"`
}

// Apply returns the settings with the changes, or what is wrong with them.
func (p Patch) Apply(s Settings) (Settings, error) {
	if p.DigestTarget != nil {
		s.DigestTarget = *p.DigestTarget
	}
	if p.DigestMode != nil {
		if *p.DigestMode != Manual && *p.DigestMode != Auto {
			return s, errors.New("digest_mode: manual или auto")
		}
		s.DigestMode = *p.DigestMode
	}
	if p.DigestTopN != nil {
		if *p.DigestTopN < 1 || *p.DigestTopN > 20 {
			return s, errors.New("digest_top_n: от 1 до 20")
		}
		s.DigestTopN = *p.DigestTopN
	}
	if p.DigestTags != nil {
		s.DigestTags = append([]string{}, *p.DigestTags...)
	}
	return s, nil
}

// Save stores the settings.
func Save(ctx context.Context, db store.DB, s Settings) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, row, string(data))
	return err
}
