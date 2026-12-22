// The system's reports on itself (Q73 items 1 and 11): typed, so the bot, `hdctl` and any other
// reader render them their own way. A finding is a fixed code with its numbers, never a
// sentence, and nothing in a report names a chat, a person or holds a message's text.
//
// `GET /v1/reports/morning` and `GET /v1/reports/weekly`, `?fresh=true` building one now.

package contract

// A scheduled report's alert (`evt.alert.info`): the code says which report is ready, the bot
// fetches it through the API.
const (
	AlertCodeReportMorning = "report_morning"
	AlertCodeReportWeekly  = "report_weekly"
	AlertCodeDiskLow       = "disk_low"
)

// Codes of the morning report's reasons.
const (
	ReasonServiceDown        = "service_down"
	ReasonDiskLow            = "disk_low"
	ReasonDiskCritical       = "disk_critical"
	ReasonBackupMissing      = "backup_missing"
	ReasonBackupOld          = "backup_old"
	ReasonBackupFailed       = "backup_failed"
	ReasonRestoreCheckFailed = "restore_check_failed"
	ReasonRestoreCheckOld    = "restore_check_old"
	ReasonJobsFailed         = "jobs_failed"
	ReasonProcessesFailing   = "processes_failing"
	ReasonQueueBacklog       = "queue_backlog"
	ReasonModelFailures      = "model_failures"
	ReasonCollectionStopped  = "collection_stopped"
	ReasonPartOffline        = "part_offline"
	ReasonSpendingWarn       = "spending_warn"
	ReasonSpendingLimit      = "spending_limit"
	ReasonModelsExhausted    = "models_exhausted"
)

// Codes of the weekly report's observations.
const (
	ObservationTooLittleHistory  = "too_little_history"
	ObservationProcessFailing    = "process_failing"
	ObservationProcessSlower     = "process_slower"
	ObservationProcessSlow       = "process_slow"
	ObservationFailureNew        = "failure_new"
	ObservationToolUnused        = "tool_unused"
	ObservationPresetUnused      = "preset_unused"
	ObservationCommandUnused     = "command_unused"
	ObservationFallbacksHigh     = "fallbacks_high"
	ObservationTokensUp          = "tokens_up"
	ObservationDiskFullSoon      = "disk_full_soon"
	ObservationDatabaseGrowing   = "database_growing"
	ObservationBackupsGrowing    = "backups_growing"
	ObservationMessagesDropped   = "messages_dropped"
	ObservationAnswersRatedWorse = "answers_rated_worse"
	ObservationLimitHitOften     = "limit_hit_often"
)

// ReportKind is which report.
type ReportKind string

// The kinds.
const (
	ReportMorning ReportKind = "morning"
	ReportWeekly  ReportKind = "weekly"
)

// ParseReportKind reads a kind's word; ok is false for any other.
func ParseReportKind(value string) (kind ReportKind, ok bool) {
	switch kind = ReportKind(value); kind {
	case ReportMorning, ReportWeekly:
		return kind, true
	default:
		return "", false
	}
}

// UnmarshalText refuses an unknown kind.
func (k *ReportKind) UnmarshalText(text []byte) error {
	return decodeEnum(k, text, ReportMorning, ReportWeekly)
}

// AlertCode is the code of the alert that says the report is ready.
func (k ReportKind) AlertCode() string {
	if k == ReportWeekly {
		return AlertCodeReportWeekly
	}

	return AlertCodeReportMorning
}

// Verdict is the overall verdict of the morning report.
type Verdict string

// The verdicts.
const (
	VerdictFine Verdict = "fine"
	VerdictLook Verdict = "look"
)

// UnmarshalText refuses an unknown verdict.
func (v *Verdict) UnmarshalText(text []byte) error {
	return decodeEnum(v, text, VerdictFine, VerdictLook)
}

// Finding is a fixed code with the numbers that make it concrete: Subject names the thing (a
// service, a volume, a process), Value is the figure (a percent, a count, a ratio).
type Finding struct {
	Code    string   `json:"code"`
	Subject *string  `json:"subject"`
	Value   *float64 `json:"value"`
}

// NameCount is a count under a name.
type NameCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// MorningReport is `GET /v1/reports/morning`.
type MorningReport struct {
	At           Timestamp       `json:"at"`
	Verdict      Verdict         `json:"verdict"`
	Reasons      []Finding       `json:"reasons"`
	Services     []ServiceHealth `json:"services"`
	Volumes      []VolumeFigure  `json:"volumes"`
	Backup       BackupFigure    `json:"backup"`
	RestoreCheck RestoreFigure   `json:"restore_check"`
	Failures     FailureFigure   `json:"failures"`
	// Queues are only the queues that hold something.
	Queues    []QueueDepth    `json:"queues"`
	Collected CollectedFigure `json:"collected"`
	// ModelsKnown is false when the model gateway's spend log could not be read.
	ModelsKnown bool       `json:"models_known"`
	Models      []UsageRow `json:"models"`
	// Spending is today's tokens against the limits; absent when the ledger could not be read.
	Spending *SpendingReport `json:"spending"`
	NextJobs []NextJob       `json:"next_jobs"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r MorningReport) MarshalJSON() ([]byte, error) {
	type wire MorningReport
	r.Reasons, r.Services, r.Volumes = list(r.Reasons), list(r.Services), list(r.Volumes)
	r.Queues, r.Models, r.NextJobs = list(r.Queues), list(r.Models), list(r.NextJobs)

	return Marshal(wire(r))
}

// VolumeFigure is one volume behind the data folders; Roles says which folders live on it.
type VolumeFigure struct {
	Volume      string   `json:"volume"`
	Roles       []string `json:"roles"`
	TotalBytes  uint64   `json:"total_bytes"`
	FreeBytes   uint64   `json:"free_bytes"`
	FreePercent float64  `json:"free_percent"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (f VolumeFigure) MarshalJSON() ([]byte, error) {
	type wire VolumeFigure
	f.Roles = list(f.Roles)

	return Marshal(wire(f))
}

// BackupFigure is the state of the backups.
type BackupFigure struct {
	LastAt    *Timestamp `json:"last_at"`
	LastBytes *uint64    `json:"last_bytes"`
	// LastResult is `ok` or `failed`, as the job recorded it; absent when it never ran.
	LastResult *string `json:"last_result"`
	Kept       int     `json:"kept"`
}

// RestoreFigure is the last restore check.
type RestoreFigure struct {
	LastAt *Timestamp `json:"last_at"`
	OK     *bool      `json:"ok"`
}

// FailureFigure counts what failed.
type FailureFigure struct {
	FailedJobs int64 `json:"failed_jobs"`
	// Alerts are those raised in the last 24 hours, by code.
	Alerts []NameCount `json:"alerts"`
	// Processes are those that ended `failed` in the last 24 hours, by name (from the daily
	// figures).
	Processes []NameCount `json:"processes"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (f FailureFigure) MarshalJSON() ([]byte, error) {
	type wire FailureFigure
	f.Alerts, f.Processes = list(f.Alerts), list(f.Processes)

	return Marshal(wire(f))
}

// CollectedFigure is what was collected.
type CollectedFigure struct {
	Messages int64 `json:"messages"`
	Chats    int64 `json:"chats"`
}

// NextJob is a job that is due.
type NextJob struct {
	Name string    `json:"name"`
	At   Timestamp `json:"at"`
}

// WeeklyReport is `GET /v1/reports/weekly`.
type WeeklyReport struct {
	At       Timestamp `json:"at"`
	WeekFrom Timestamp `json:"week_from"`
	WeekTo   Timestamp `json:"week_to"`
	// HistoryDays are the days of figures behind the comparison; fewer than a week and a half
	// makes it unreliable.
	HistoryDays   uint32         `json:"history_days"`
	EnoughHistory bool           `json:"enough_history"`
	Slowest       []ProcessSpeed `json:"slowest"`
	Slower        []ProcessSpeed `json:"slower"`
	Failures      []FailureStat  `json:"failures"`
	NewFailures   []FailureStat  `json:"new_failures"`
	Tools         UsageRanking   `json:"tools"`
	Commands      UsageRanking   `json:"commands"`
	Presets       UsageRanking   `json:"presets"`
	Models        []ModelWeek    `json:"models"`
	Ratings       RatingsWeek    `json:"ratings" contract:"default"`
	Spending      []SpendingWeek `json:"spending" contract:"default"`
	Growth        []GrowthLine   `json:"growth"`
	DiskForecasts []DiskForecast `json:"disk_forecasts"`
	Observations  []Finding      `json:"observations"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r WeeklyReport) MarshalJSON() ([]byte, error) {
	type wire WeeklyReport
	r.Slowest, r.Slower = list(r.Slowest), list(r.Slower)
	r.Failures, r.NewFailures = list(r.Failures), list(r.NewFailures)
	r.Models, r.Spending = list(r.Models), list(r.Spending)
	r.Growth, r.DiskForecasts = list(r.Growth), list(r.DiskForecasts)
	r.Observations = list(r.Observations)

	return Marshal(wire(r))
}

// ProcessSpeed holds durations estimated from fixed buckets: never lower than the truth by more
// than one bucket's width, and capped at the slowest run seen.
type ProcessSpeed struct {
	Process       string  `json:"process"`
	Label         string  `json:"label"`
	Runs          int64   `json:"runs"`
	P50MS         uint64  `json:"p50_ms"`
	P95MS         uint64  `json:"p95_ms"`
	PreviousP95MS *uint64 `json:"previous_p95_ms"`
	// Ratio is `p95_ms / previous_p95_ms`.
	Ratio *float64 `json:"ratio"`
}

// FailureStat is how often a process failed one way.
type FailureStat struct {
	Process string `json:"process"`
	// Error is the kind of the error as the figures keep it, or empty.
	Error   string  `json:"error"`
	Count   int64   `json:"count"`
	Runs    int64   `json:"runs"`
	Percent float64 `json:"percent"`
}

// UsageRanking says what was used and what was not.
type UsageRanking struct {
	Most []NameCount `json:"most"`
	// Never is known from a catalog and never seen in the figures (only where a catalog exists:
	// presets).
	Never []string `json:"never"`
	// Idle was seen in earlier weeks and is silent this week.
	Idle []string `json:"idle"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r UsageRanking) MarshalJSON() ([]byte, error) {
	type wire UsageRanking
	r.Most, r.Never, r.Idle = list(r.Most), list(r.Never), list(r.Idle)

	return Marshal(wire(r))
}

// ModelWeek is one alias over the week.
type ModelWeek struct {
	Alias  string `json:"alias"`
	Calls  int64  `json:"calls"`
	Failed int64  `json:"failed"`
	// Fallbacks are calls answered by a model other than the alias's usual one.
	Fallbacks int64  `json:"fallbacks"`
	TokensIn  int64  `json:"tokens_in"`
	TokensOut int64  `json:"tokens_out"`
	P50MS     uint64 `json:"p50_ms"`
	P95MS     uint64 `json:"p95_ms"`
	// PreviousTokens are tokens (in and out) per week, averaged over the previous four.
	PreviousTokens *int64 `json:"previous_tokens"`
}

// RatingsWeek is the owner's thumbs under the agent's answers (Q73 item 10), counted by the
// week they were given in, this week against the one before. A share is `up / (up + down)` in
// percent.
type RatingsWeek struct {
	Up                  int64    `json:"up"`
	Down                int64    `json:"down"`
	GoodPercent         *float64 `json:"good_percent"`
	PreviousUp          int64    `json:"previous_up"`
	PreviousDown        int64    `json:"previous_down"`
	PreviousGoodPercent *float64 `json:"previous_good_percent"`
	// Answers are those the agent gave this week, rated or not.
	Answers int64 `json:"answers"`
	// Groups are this week's ratings by the alias that wrote the answer and whether the cache
	// gave it.
	Groups []RatingGroup `json:"groups"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (w RatingsWeek) MarshalJSON() ([]byte, error) {
	type wire RatingsWeek
	w.Groups = list(w.Groups)

	return Marshal(wire(w))
}

// RatingGroup is the ratings of one alias.
type RatingGroup struct {
	// Alias is `none` for an answer no model wrote (a cached one, or one that had nothing to
	// read).
	Alias       string   `json:"alias"`
	Cached      bool     `json:"cached"`
	Up          int64    `json:"up"`
	Down        int64    `json:"down"`
	GoodPercent *float64 `json:"good_percent"`
}

// GrowthLine compares a figure with the past: `messages_per_week` counts messages dated in the
// week against the average of the previous four weeks; the others are sizes in bytes now
// against a week ago.
type GrowthLine struct {
	Subject       string   `json:"subject"`
	Current       int64    `json:"current"`
	Previous      *int64   `json:"previous"`
	ChangePercent *float64 `json:"change_percent"`
}

// DiskForecast says when a volume fills.
type DiskForecast struct {
	Volume    string `json:"volume"`
	FreeBytes uint64 `json:"free_bytes"`
	// LostPerDay is the bytes of free space lost per day at the rate of the last weeks;
	// negative when it grows.
	LostPerDay int64 `json:"lost_per_day"`
	// DaysLeft is the days until the volume is full at that rate; absent when free space is not
	// shrinking.
	DaysLeft *uint32 `json:"days_left"`
}
