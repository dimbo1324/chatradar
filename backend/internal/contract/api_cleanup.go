// `GET /v1/cleanup`, `POST /v1/cleanup/prepare`, `POST /v1/cleanup/run` (Q72 item 6): the owner
// removes all of the system's data or chosen parts. Two steps on purpose: `prepare` says what
// would go and hands back a single-use token, `run` spends it. Reasons and consequences are
// fixed codes, never a path, a title or a message.

package contract

import (
	"slices"
	"strings"
)

// CleanupPhrase is what the owner types to remove every target. Compared through PhraseMatches.
const CleanupPhrase = "УДАЛИТЬ ВСЁ"

// CleanupTarget is a part of the data that can be removed.
type CleanupTarget string

// The targets.
const (
	CleanupDatabase CleanupTarget = "database"
	CleanupLogs     CleanupTarget = "logs"
	CleanupBackups  CleanupTarget = "backups"
	CleanupArchive  CleanupTarget = "archive"
	CleanupExports  CleanupTarget = "exports"
)

// CleanupTargets lists every target in its order.
func CleanupTargets() []CleanupTarget {
	return []CleanupTarget{CleanupDatabase, CleanupLogs, CleanupBackups, CleanupArchive, CleanupExports}
}

// ParseCleanupTarget reads a target's word; ok is false for any other.
func ParseCleanupTarget(text string) (target CleanupTarget, ok bool) {
	target = CleanupTarget(strings.TrimSpace(text))
	if !slices.Contains(CleanupTargets(), target) {
		return "", false
	}

	return target, true
}

// UnmarshalText refuses an unknown target.
func (t *CleanupTarget) UnmarshalText(text []byte) error {
	return decodeEnum(t, text, CleanupTargets()...)
}

// Effect is what removing the target does, as a fixed code.
func (t CleanupTarget) Effect() string {
	switch t {
	case CleanupDatabase:
		return "search_and_analytics_emptied"
	case CleanupLogs:
		return "log_archives_removed"
	case CleanupBackups:
		return "backups_removed"
	case CleanupArchive:
		return "collected_history_removed"
	case CleanupExports:
		return "exports_removed"
	default:
		return ""
	}
}

// The codes of CleanupPlan.Consequences; the clients turn each into a sentence.
const (
	ConsequenceDatabaseIsRebuiltFromArchive   = "database_is_rebuilt_from_archive"
	ConsequenceSearchEmptyUntilReindexed      = "search_empty_until_reindexed"
	ConsequenceEnrichmentIsRedone             = "enrichment_is_redone"
	ConsequenceDigestsAndConversationsLost    = "digests_and_conversations_lost"
	ConsequenceSearchLosesOldMessages         = "search_loses_old_messages"
	ConsequenceOldMessagesOnlyInDatabase      = "old_messages_only_in_database"
	ConsequenceCollectionRestartsFromTelegram = "collection_restarts_from_telegram"
	ConsequenceCollectorRestarts              = "collector_restarts"
	ConsequenceNoBackupLeft                   = "no_backup_left"
	ConsequenceNoWayBack                      = "no_way_back"
	ConsequenceOldLogsLost                    = "old_logs_lost"
	ConsequenceContainerLogsStay              = "container_logs_stay"
	ConsequenceExportsLost                    = "exports_lost"
)

// NormalisePhrase is upper case, one space between words, `Ё` as `Е`: what the owner types on a
// phone keyboard is accepted as long as the words are right.
func NormalisePhrase(text string) string {
	return strings.ReplaceAll(strings.ToUpper(strings.Join(strings.Fields(text), " ")), "Ё", "Е")
}

// PhraseMatches says whether the typed text is the cleanup phrase.
func PhraseMatches(typed string) bool {
	return NormalisePhrase(typed) == NormalisePhrase(CleanupPhrase)
}

// CleanupTargetView is one target as it stands.
type CleanupTargetView struct {
	Target CleanupTarget `json:"target"`
	Bytes  uint64        `json:"bytes"`
	// Items are messages for the database, chat folders for the archive, backup sets for
	// backups and log archives, files for exports.
	Items  uint64 `json:"items"`
	Effect string `json:"effect"`
	// Error is a fixed reason when the target could not be measured.
	Error *string `json:"error"`
}

// CleanupOverview answers `GET /v1/cleanup`.
type CleanupOverview struct {
	Targets []CleanupTargetView `json:"targets"`
	// Busy says a cleanup, a backup or a restore check is running now.
	Busy bool `json:"busy"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (o CleanupOverview) MarshalJSON() ([]byte, error) {
	type wire CleanupOverview
	o.Targets = list(o.Targets)

	return Marshal(wire(o))
}

// CleanupPrepareRequest names the targets.
type CleanupPrepareRequest struct {
	Targets []CleanupTarget `json:"targets"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r CleanupPrepareRequest) MarshalJSON() ([]byte, error) {
	type wire CleanupPrepareRequest
	r.Targets = list(r.Targets)

	return Marshal(wire(r))
}

// CleanupPlan is what `prepare` promises. The token is valid for ten minutes, once, for the
// caller that asked and exactly these targets.
type CleanupPlan struct {
	Token        string              `json:"token"`
	ExpiresAt    Timestamp           `json:"expires_at"`
	Remove       []CleanupTargetView `json:"remove"`
	Keep         []CleanupTargetView `json:"keep"`
	Consequences []string            `json:"consequences"`
	NeedsPhrase  bool                `json:"needs_phrase"`
	// Phrase is CleanupPhrase when NeedsPhrase.
	Phrase *string `json:"phrase"`
	// OfflineParts are storage parts that are not attached: what they hold stays, the plan
	// says so.
	OfflineParts []uint32 `json:"offline_parts" contract:"default"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (p CleanupPlan) MarshalJSON() ([]byte, error) {
	type wire CleanupPlan
	p.Remove, p.Keep = list(p.Remove), list(p.Keep)
	p.Consequences, p.OfflineParts = list(p.Consequences), list(p.OfflineParts)

	return Marshal(wire(p))
}

// CleanupRunRequest spends the token.
type CleanupRunRequest struct {
	Token  string  `json:"token"`
	Phrase *string `json:"phrase"`
}

// CleanupStepResult is what happened to one target.
type CleanupStepResult struct {
	Target CleanupTarget `json:"target"`
	// Outcome is `ok`, `failed` or `skipped`.
	Outcome string `json:"outcome"`
	Items   uint64 `json:"items"`
	Bytes   uint64 `json:"bytes"`
	// Reason is a fixed word when not `ok`: `io_error`, `database_error`, `bus_error`,
	// `collector_unavailable`, `collector_refused`, `collector_busy` or `timeout`.
	Reason *string `json:"reason"`
}

// CleanupResult is what a run did.
type CleanupResult struct {
	// Outcome is `ok`, `partial` (some step failed) or `failed` (every step did).
	Outcome string              `json:"outcome"`
	Steps   []CleanupStepResult `json:"steps"`
	TookS   float64             `json:"took_s"`
	// OfflineParts are storage parts that were not attached, so what they hold stayed.
	OfflineParts []uint32 `json:"offline_parts" contract:"default"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r CleanupResult) MarshalJSON() ([]byte, error) {
	type wire CleanupResult
	r.Steps, r.OfflineParts = list(r.Steps), list(r.OfflineParts)

	return Marshal(wire(r))
}
