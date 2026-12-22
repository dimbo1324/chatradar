package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"homedeck-server/backend/internal/platform"
)

// The small repositories: audit, deduplication, failed jobs, heartbeats, month partitions and
// settings.

const (
	redactedParam  = "<redacted>"
	maxReasonChars = 2000
)

var secretParams = []string{"code", "password", "phone", "token", "api_hash", "hash"}

// Audit records an owner's action; secrets among its parameters are redacted.
func (s *Store) Audit(ctx context.Context, actor, channel, action string, params any, result string) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	var tree any
	if err := json.Unmarshal(encoded, &tree); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	_, err = s.exec(ctx,
		"INSERT INTO audit_log (actor, channel, action, params, result) VALUES ($1, $2, $3, $4, $5)",
		actor, channel, action, redactParams(tree), result)

	return err
}

func redactParams(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, member := range typed {
			if isSecretParam(key) {
				typed[key] = redactedParam
			} else {
				typed[key] = redactParams(member)
			}
		}
	case []any:
		for index, member := range typed {
			typed[index] = redactParams(member)
		}
	}

	return value
}

func isSecretParam(key string) bool {
	lowered := strings.ToLower(key)
	for _, secret := range secretParams {
		if strings.Contains(lowered, secret) {
			return true
		}
	}

	return false
}

// FirstTime says the consumer had not seen the event, and marks it seen.
func (s *Store) FirstTime(ctx context.Context, consumer, eventID string) (bool, error) {
	inserted, err := s.exec(ctx,
		"INSERT INTO event_dedup (consumer, event_id) VALUES ($1, $2) ON CONFLICT DO NOTHING",
		consumer, eventID)

	return inserted == 1, err
}

// Forget unmarks an event whose handling failed.
func (s *Store) Forget(ctx context.Context, consumer, eventID string) error {
	_, err := s.exec(ctx, "DELETE FROM event_dedup WHERE consumer = $1 AND event_id = $2", consumer, eventID)

	return err
}

// PruneDedup drops marks older than the streams keep events.
func (s *Store) PruneDedup(ctx context.Context) (int64, error) {
	return s.exec(ctx, "DELETE FROM event_dedup WHERE at < now() - interval '90 days'")
}

// InsertFailedJob writes a job that failed for good.
func (s *Store) InsertFailedJob(
	ctx context.Context, stream, subject string, payload []byte, reason string, attempts int,
) error {
	// A payload that is not JSON is stored as NULL.
	var document *string
	if json.Valid(payload) {
		text := string(payload)
		document = &text
	}
	if runes := []rune(reason); len(runes) > maxReasonChars {
		reason = string(runes[:maxReasonChars])
	}
	_, err := s.exec(ctx,
		"INSERT INTO failed_jobs (stream, subject, payload, error, attempts) VALUES ($1, $2, $3, $4, $5)",
		stream, subject, document, reason, int32(min(attempts, math.MaxInt32)))

	return err
}

// RecordFailedJob makes the store a bus.FailedJobSink.
func (s *Store) RecordFailedJob(
	ctx context.Context, stream, subject string, payload []byte, reason string, attempts int,
) {
	if err := s.InsertFailedJob(ctx, stream, subject, payload, reason, attempts); err != nil {
		platform.Error(ctx, "db", "could not record a failed job",
			platform.F("subject", subject), platform.F("error", err))
	}
}

// FailedJobsSince counts the failures of the last hours.
func (s *Store) FailedJobsSince(ctx context.Context, hours int32) (count int64, err error) {
	err = s.pool.QueryRow(ctx,
		"SELECT count(*) FROM failed_jobs WHERE at > now() - make_interval(hours => $1)", hours).Scan(&count)

	return count, err
}

// Beat is the last sign of life of a service.
type Beat struct {
	Service string
	At      time.Time
	Version *string
}

// RecordHeartbeat keeps the latest beat.
func (s *Store) RecordHeartbeat(ctx context.Context, service string, at time.Time, version string) error {
	_, err := s.exec(ctx, `INSERT INTO heartbeat (service, at, version) VALUES ($1, $2, $3)
		ON CONFLICT (service) DO UPDATE SET at = GREATEST(heartbeat.at, EXCLUDED.at), version = EXCLUDED.version`,
		service, at.UTC(), version)

	return err
}

// Beat makes the store a heartbeat sink.
func (s *Store) Beat(ctx context.Context, service string) error {
	return s.RecordHeartbeat(ctx, service, time.Now(), platform.Version)
}

// Heartbeats are the beats of all services.
func (s *Store) Heartbeats(ctx context.Context) ([]Beat, error) {
	rows, err := s.pool.Query(ctx, "SELECT service, at, version FROM heartbeat ORDER BY service")
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, pgx.RowToStructByPos[Beat])
}

// LatestHeartbeat is nil when no service ever beat.
func (s *Store) LatestHeartbeat(ctx context.Context) (at *time.Time, err error) {
	err = s.pool.QueryRow(ctx, "SELECT max(at) FROM heartbeat").Scan(&at)

	return at, err
}

// PartitionCache makes sure the month of a message has its partition, asking once per month.
type PartitionCache struct {
	store *Store
	mutex sync.Mutex
	known map[string]bool
}

// Partitions makes a cache.
func (s *Store) Partitions() *PartitionCache {
	return &PartitionCache{store: s, known: map[string]bool{}}
}

// Ensure creates the partition of the instant's month if needed.
func (c *PartitionCache) Ensure(ctx context.Context, at time.Time) error {
	month := at.UTC().Format("2006-01")
	c.mutex.Lock()
	known := c.known[month]
	c.mutex.Unlock()
	if known {
		return nil
	}
	if _, err := c.store.EnsurePartition(ctx, at); err != nil {
		return err
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.known[month] = true

	return nil
}

// EnsurePartition returns the partition's name.
func (s *Store) EnsurePartition(ctx context.Context, at time.Time) (name string, err error) {
	err = s.pool.QueryRow(ctx, "SELECT hd_ensure_month_partition($1)", at.UTC()).Scan(&name)

	return name, err
}

// Keys of the settings table.
const (
	SettingDigestMode          = "digest.mode"
	SettingDigestAutoHours     = "digest.auto_publish_after_hours"
	SettingDigestDefaultTarget = "digest.default_target"
	SettingRelevanceThreshold  = "relevance.threshold"
	SettingHotWeightsFitted    = "hot.weights.fitted"
	SettingControlAPIStartedAt = "control_api.started_at"
	SettingSpendingWatchState  = "spending.watch.state"
	SettingLogArchiveUntil     = "backup.log_archive_until"
)

// Setting reads a value into target; ok is false when it is absent or of another shape.
func (s *Store) Setting(ctx context.Context, key string, target any) (ok bool, err error) {
	var value []byte
	err = s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", key).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("database: %w", err)
	}

	return json.Unmarshal(value, target) == nil, nil
}

// SetSetting writes a value.
func (s *Store) SetSetting(ctx context.Context, key string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("setting %s: %w", key, err)
	}
	_, err = s.exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, string(encoded))

	return err
}

// DeleteSetting removes a value.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.exec(ctx, "DELETE FROM settings WHERE key = $1", key)

	return err
}
