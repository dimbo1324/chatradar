// The bodies of the control API for jobs, backups, media queues, usage, interests, logs,
// settings and the audit log.

package contract

import "encoding/json"

// JobView is one scheduled job.
type JobView struct {
	Name       string     `json:"name"`
	Cron       string     `json:"cron"`
	Timezone   string     `json:"timezone"`
	Enabled    bool       `json:"enabled"`
	Misfire    string     `json:"misfire"`
	LastRunAt  *Timestamp `json:"last_run_at"`
	NextRunAt  *Timestamp `json:"next_run_at"`
	LastResult *string    `json:"last_result"`
}

// ReindexRequest asks to read the archive again.
type ReindexRequest struct {
	Chat *string `json:"chat"`
	From *string `json:"from"`
}

// BackupVolumeView is one zip of a backup: it opens alone, whatever the others are.
type BackupVolumeView struct {
	Number uint32 `json:"number"`
	File   string `json:"file"`
	Bytes  uint64 `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// BackupResult answers `POST /v1/backup`: the database backup and, after it, the archive of the
// logs.
type BackupResult struct {
	// ID is the folder's name, `YYYY-MM-DDTHH-MM-SSZ` (UTC).
	ID      string             `json:"id"`
	Folder  string             `json:"folder"`
	Volumes []BackupVolumeView `json:"volumes"`
	Pieces  int                `json:"pieces"`
	Rows    uint64             `json:"rows"`
	// Bytes is the volumes' total.
	Bytes uint64  `json:"bytes"`
	TookS float64 `json:"took_s"`
	// Kept is the number of database backups left after retention.
	Kept int              `json:"kept"`
	Logs LogArchiveResult `json:"logs"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r BackupResult) MarshalJSON() ([]byte, error) {
	type wire BackupResult
	r.Volumes = list(r.Volumes)

	return Marshal(wire(r))
}

// LogArchiveResult is what the log archive did.
type LogArchiveResult struct {
	// Outcome is `ok`, `skipped` (nothing new, or no Docker proxy) or `failed`.
	Outcome string  `json:"outcome"`
	ID      *string `json:"id"`
	Folder  *string `json:"folder"`
	Volumes int     `json:"volumes"`
	Files   int     `json:"files"`
	Lines   uint64  `json:"lines"`
	Bytes   uint64  `json:"bytes"`
	Kept    int     `json:"kept"`
	// Reason says why it was skipped or failed.
	Reason *string `json:"reason"`
}

// BackupSummary is one backup folder, read from its `manifest.json`.
type BackupSummary struct {
	ID            string    `json:"id"`
	StartedAt     Timestamp `json:"started_at"`
	FinishedAt    Timestamp `json:"finished_at"`
	Volumes       int       `json:"volumes"`
	Bytes         uint64    `json:"bytes"`
	ServerVersion string    `json:"server_version"`
}

// BackupList answers `GET /v1/backups`, the newest first.
type BackupList struct {
	Postgres []BackupSummary `json:"postgres"`
	Logs     []BackupSummary `json:"logs"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (l BackupList) MarshalJSON() ([]byte, error) {
	type wire BackupList
	l.Postgres, l.Logs = list(l.Postgres), list(l.Logs)

	return Marshal(wire(l))
}

// BackupCheckRequest is `POST /v1/backup/check`: no id checks the newest database backup.
type BackupCheckRequest struct {
	ID *string `json:"id"`
}

// BackupCheckResult is the outcome of restoring a backup into a throwaway database.
type BackupCheckResult struct {
	ID      string  `json:"id"`
	OK      bool    `json:"ok"`
	Volumes int     `json:"volumes"`
	Pieces  int     `json:"pieces"`
	Tables  int     `json:"tables"`
	Rows    uint64  `json:"rows"`
	TookS   float64 `json:"took_s"`
	// Failures says what is wrong, one line each (a volume, a piece, a table), never a row.
	Failures []string `json:"failures"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r BackupCheckResult) MarshalJSON() ([]byte, error) {
	type wire BackupCheckResult
	r.Failures = list(r.Failures)

	return Marshal(wire(r))
}

// MediaQueues answers `GET /v1/media/queues` (spec `/media`).
type MediaQueues struct {
	Queues []QueueDepth `json:"queues"`
	// ByStatus counts `message_media` by media type and status.
	ByStatus      []MediaStatusCount `json:"by_status"`
	LinksByStatus []MediaStatusCount `json:"links_by_status"`
	RecentErrors  []RecentError      `json:"recent_errors"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (q MediaQueues) MarshalJSON() ([]byte, error) {
	type wire MediaQueues
	q.Queues, q.ByStatus = list(q.Queues), list(q.ByStatus)
	q.LinksByStatus, q.RecentErrors = list(q.LinksByStatus), list(q.RecentErrors)

	return Marshal(wire(q))
}

// MediaStatusCount counts the files or links of one kind and status.
type MediaStatusCount struct {
	Kind string `json:"kind"`
	// Status is `pending`, `deferred`, `done`, `failed` or `skipped`; a link also has its own.
	Status string `json:"status"`
	Count  int64  `json:"count"`
	// Reason says why files wait, for `deferred` only: `night_window`, or the reason stored
	// with them.
	Reason *string `json:"reason"`
}

// RecentError is one recent failure of an enrichment stage.
type RecentError struct {
	At    Timestamp `json:"at"`
	Stage string    `json:"stage"`
	Key   string    `json:"key"`
	Error string    `json:"error"`
}

// UsageReport answers `GET /v1/usage?period=day|week` (spec `/usage`), from LiteLLM's spend log.
type UsageReport struct {
	From Timestamp  `json:"from"`
	To   Timestamp  `json:"to"`
	Rows []UsageRow `json:"rows"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r UsageReport) MarshalJSON() ([]byte, error) {
	type wire UsageReport
	r.Rows = list(r.Rows)

	return Marshal(wire(r))
}

// UsageRow is the use of one model group.
type UsageRow struct {
	Provider         string `json:"provider"`
	ModelGroup       string `json:"model_group"`
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Failures         int64  `json:"failures"`
}

// InterestsView is the owner's topics of interest.
type InterestsView struct {
	Threshold float32             `json:"threshold"`
	Topics    []InterestTopicView `json:"topics"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v InterestsView) MarshalJSON() ([]byte, error) {
	type wire InterestsView
	v.Topics = list(v.Topics)

	return Marshal(wire(v))
}

// InterestTopicView is one topic.
type InterestTopicView struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Positive    []string `json:"positive"`
	Negative    []string `json:"negative"`
	// LearnedPositive and LearnedNegative count the examples added from feedback buttons,
	// beside the ones in `interests.toml`.
	LearnedPositive int `json:"learned_positive"`
	LearnedNegative int `json:"learned_negative"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v InterestTopicView) MarshalJSON() ([]byte, error) {
	type wire InterestTopicView
	v.Positive, v.Negative = list(v.Positive), list(v.Negative)

	return Marshal(wire(v))
}

// AddInterestExample is `POST /v1/interests/examples`.
type AddInterestExample struct {
	Topic string `json:"topic"`
	Text  string `json:"text"`
	// Polarity is `positive` or `negative`.
	Polarity string `json:"polarity"`
}

// LogLines is the tail of a service's log.
type LogLines struct {
	Service string   `json:"service"`
	Lines   []string `json:"lines"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (l LogLines) MarshalJSON() ([]byte, error) {
	type wire LogLines
	l.Lines = list(l.Lines)

	return Marshal(wire(l))
}

// SettingsPatch is the body of `PATCH /v1/settings` (only what the bot may change); an absent
// member stays.
type SettingsPatch struct {
	DigestMode            *DigestMode `json:"digest_mode"`
	AutoPublishAfterHours *uint32     `json:"auto_publish_after_hours"`
	DefaultTarget         *string     `json:"default_target"`
	RelevanceThreshold    *float32    `json:"relevance_threshold"`
	// Confirm is needed to switch to automatic publication.
	Confirm bool `json:"confirm" contract:"default"`
}

// SettingsView is the settings in force.
type SettingsView struct {
	Timezone              string     `json:"timezone"`
	DigestMode            DigestMode `json:"digest_mode"`
	AutoPublishAfterHours uint32     `json:"auto_publish_after_hours"`
	DefaultTarget         string     `json:"default_target"`
	RelevanceThreshold    float32    `json:"relevance_threshold"`
	Schedules             []JobView  `json:"schedules"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v SettingsView) MarshalJSON() ([]byte, error) {
	type wire SettingsView
	v.Schedules = list(v.Schedules)

	return Marshal(wire(v))
}

// AuditRecord is `POST /v1/audit`: what the bot reports itself, e.g. a stranger it ignored.
type AuditRecord struct {
	Action string          `json:"action"`
	Params json.RawMessage `json:"params" contract:"default"`
	Result string          `json:"result"`
}
