// The HTTP contracts of the control API and the agent: the bodies `hdctl` sends and reads, and
// that the Python bot mirrors (contracts/http/). This file holds what every endpoint shares and
// the status and secrets reports.
//
// Every request carries `Authorization: Bearer <internal_token>` and `X-Actor` (`tg:<id>`,
// `cli`, `mcp`, `system`), which is what the audit log records. Dangerous actions additionally
// require `"confirm": true` in their body; the bot only sends it after the owner pressed a
// confirmation button within 60 s (spec §6.12).

package contract

import (
	"fmt"
	"slices"
)

// Headers of every request.
const (
	HeaderActor   = "x-actor"
	HeaderChannel = "x-channel"
)

// decodeEnum accepts only a member of a closed set, as the Rust enums did.
func decodeEnum[T ~string](target *T, text []byte, members ...T) error {
	value := T(text)
	if !slices.Contains(members, value) {
		return fmt.Errorf("unknown value of %T", value)
	}
	*target = value

	return nil
}

// APIError is the body of every error response.
type APIError struct {
	// Code is `unauthorized`, `forbidden`, `not_found`, `bad_request`, `conflict`,
	// `confirmation_required`, `collector_unavailable`, `upstream`, `insufficient_storage` or
	// `internal`.
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Confirm is the body of an action that needs only the owner's confirmation.
type Confirm struct {
	Confirm bool `json:"confirm" contract:"default"`
}

// Accepted says that a request was taken.
type Accepted struct {
	Accepted bool    `json:"accepted"`
	Detail   *string `json:"detail"`
	// JobID is the job's event id, for work that runs elsewhere.
	JobID *string `json:"job_id"`
}

// StatusReport answers `GET /v1/status` (spec §6.12 `/status`).
type StatusReport struct {
	At Timestamp `json:"at"`
	// Version is the server's version; empty from a server that does not say.
	Version   string           `json:"version" contract:"default"`
	UptimeS   int64            `json:"uptime_s"`
	Services  []ServiceHealth  `json:"services"`
	Collector *CollectorStatus `json:"collector"`
	// CollectorSeenAt is when the collector's status was last heard.
	CollectorSeenAt *Timestamp   `json:"collector_seen_at"`
	Queues          []QueueDepth `json:"queues"`
	Disk            *DiskUsage   `json:"disk"`
	GPU             GPUState     `json:"gpu"`
	// LastWake is the last wake-up, if the machine was down since the control API last ran.
	LastWake      *WakeSummary `json:"last_wake"`
	FailedJobs24h int64        `json:"failed_jobs_24h"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r StatusReport) MarshalJSON() ([]byte, error) {
	type wire StatusReport
	r.Services, r.Queues = list(r.Services), list(r.Queues)

	return Marshal(wire(r))
}

// SecretView is one secret's state from the daily check (`GET /v1/secrets`). Only the name and a
// verdict (`valid`, `rejected`, `not_set` or `unknown`); never the secret itself.
type SecretView struct {
	Name    string `json:"name"`
	Verdict string `json:"verdict"`
	// Since is when the verdict last changed.
	Since *string `json:"since"`
	// ExpiresOn is the expiry date the owner wrote in `[secrets.expires]`.
	ExpiresOn *string `json:"expires_on"`
	DaysLeft  *int64  `json:"days_left"`
}

// SecretsReport answers `GET /v1/secrets`.
type SecretsReport struct {
	CheckedAt *Timestamp   `json:"checked_at"`
	Secrets   []SecretView `json:"secrets"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r SecretsReport) MarshalJSON() ([]byte, error) {
	type wire SecretsReport
	r.Secrets = list(r.Secrets)

	return Marshal(wire(r))
}

// BotTokenReport is the bot's own check of its token (`POST /v1/secrets/bot-token`): `valid`,
// `rejected` or `unknown`.
type BotTokenReport struct {
	Verdict string `json:"verdict"`
}

// ServiceHealth is the state of one service.
type ServiceHealth struct {
	Service       string     `json:"service"`
	LastHeartbeat *Timestamp `json:"last_heartbeat"`
	// State is `up`, `late` (no heartbeat for 60 s), `down` (180 s) or `unknown`.
	State string `json:"state"`
}

// QueueDepth is what waits for one consumer of a stream.
type QueueDepth struct {
	Stream      string `json:"stream"`
	Consumer    string `json:"consumer"`
	Pending     uint64 `json:"pending"`
	AckPending  uint64 `json:"ack_pending"`
	Redelivered uint64 `json:"redelivered"`
}

// DiskUsage is the space of a drive.
type DiskUsage struct {
	Path       string `json:"path"`
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
}

// GPUState is who uses the GPU and when the night window is.
type GPUState struct {
	// Holder is who holds the GPU lock right now, if anyone.
	Holder        *string `json:"holder"`
	NightWindow   string  `json:"night_window"`
	InNightWindow bool    `json:"in_night_window"`
}

// WakeSummary is the wake-up summary (spec F-SCH-3), also sent to the bot as an alert.
type WakeSummary struct {
	At              Timestamp   `json:"at"`
	DownSince       Timestamp   `json:"down_since"`
	DowntimeS       int64       `json:"downtime_s"`
	ChatsCatchingUp int         `json:"chats_catching_up"`
	MissedJobs      []MissedJob `json:"missed_jobs"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (s WakeSummary) MarshalJSON() ([]byte, error) {
	type wire WakeSummary
	s.MissedJobs = list(s.MissedJobs)

	return Marshal(wire(s))
}

// MissedJob is a scheduled job the machine slept through.
type MissedJob struct {
	Name       string `json:"name"`
	MissedRuns uint32 `json:"missed_runs"`
	// Misfire is `run_once`, `skip` or `run_all`.
	Misfire string `json:"misfire"`
	// Action is what was done about it: `ran`, `skipped` or `too_old`.
	Action string `json:"action"`
}
