package contract

import (
	"strconv"
	"time"
)

// The bus's names (spec §5.4). A subject named anywhere else in the code is a bug.

const day = 24 * time.Hour

// StreamSpec is a JetStream stream and what it keeps.
type StreamSpec struct {
	Name     string
	Subjects []string
	MaxAge   time.Duration
}

// RetentionDays is MaxAge in whole days.
func (s StreamSpec) RetentionDays() int { return int(s.MaxAge / day) }

// Streams lists every stream. StreamJobs keeps a week so that a job published while its worker
// was down still runs when the worker comes back.
func Streams() []StreamSpec {
	return []StreamSpec{
		{"MSG", []string{"msg.>"}, 14 * day},
		{"MEDIA", []string{"media.>"}, 30 * day},
		{"LINK", []string{"link.>"}, 30 * day},
		{"ENRICH", []string{"enrich.>"}, 7 * day},
		{"DIGEST", []string{"digest.>"}, 90 * day},
		{"ALERT", []string{"evt.alert.>"}, 7 * day},
		{"JOBS", []string{"job.>"}, 7 * day},
	}
}

const (
	// DuplicateWindow is how long JetStream drops a second publish with the same event id.
	DuplicateWindow = 120 * time.Second

	// LocksBucket is the KV bucket of short-lived locks.
	LocksBucket = "locks"
	// LockTTL is the age at which a lock that was not renewed is gone.
	LockTTL = 10 * time.Minute
	// GPULockKey is shared with the Python service vision.
	GPULockKey = "gpu"

	// MaxDeliver is how often a job is tried before it goes to failed_jobs.
	MaxDeliver = 5
	// AckWait is how long a handler may hold a message before JetStream offers it again.
	AckWait = 5 * time.Minute
)

// Backoff is the pauses between the deliveries of a failed job.
func Backoff() []time.Duration {
	return []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute}
}

// MsgIngestedSubject is the subject of a new message of a chat.
func MsgIngestedSubject(chatID int64) string { return "msg.ingested." + itoa(chatID) }

// MsgEditedSubject is the subject of an edited message of a chat.
func MsgEditedSubject(chatID int64) string { return "msg.edited." + itoa(chatID) }

// MsgDeletedSubject is the subject of deleted messages of a chat.
func MsgDeletedSubject(chatID int64) string { return "msg.deleted." + itoa(chatID) }

func itoa(value int64) string { return strconv.FormatInt(value, 10) }

// Subjects of the streams.
const (
	MsgIngestedAll = "msg.ingested.>"
	MsgEditedAll   = "msg.edited.>"
	MsgDeletedAll  = "msg.deleted.>"

	MediaVoice     = "media.voice"
	MediaVideoNote = "media.video_note"
	MediaAudio     = "media.audio"
	MediaPhoto     = "media.photo"
	MediaDocument  = "media.document"

	LinkFoundSubject = "link.found"

	EnrichTranscriptSubject = "enrich.done.transcript"
	EnrichOCRSubject        = "enrich.done.ocr"
	EnrichVisionSubject     = "enrich.done.vision"
	EnrichDocumentSubject   = "enrich.done.document"
	EnrichLinkSubject       = "enrich.done.link"
	EnrichEmbeddingSubject  = "enrich.done.embedding"
	EnrichRelevanceSubject  = "enrich.done.relevance"
	EnrichFailedSubject     = "enrich.done.failed"

	DigestDraftSubject     = "digest.draft"
	DigestApprovedSubject  = "digest.approved"
	DigestPublishedSubject = "digest.published"
	DigestRejectedSubject  = "digest.rejected"

	JobDigestBuild   = "job.digest.build"
	JobDigestRewrite = "job.digest.rewrite"
	JobReindex       = "job.reindex"
	JobReconcile     = "job.reconcile"
	JobRollups       = "job.rollups"
	JobHot           = "job.hot"
	JobTopics        = "job.topics"
	JobGolden        = "job.golden"
)

// Subjects of core NATS, without a stream.
const (
	// CollectorStatusSubject carries the collector's status, every 10 s and on every change.
	CollectorStatusSubject = "evt.collector.status"
	HeartbeatAll           = "evt.heartbeat.*"
	// RPCEmbed is request-reply to the enricher.
	RPCEmbed = "rpc.embed"
)

// AlertSubject is the subject of an alert.
func AlertSubject(level AlertLevel) string { return "evt.alert." + string(level) }

// CollectorCommandSubject is the request-reply subject of a command to the collector.
func CollectorCommandSubject(command string) string { return "ctl.collector." + command }

// HeartbeatSubject is where a service without Postgres reports its heartbeat.
func HeartbeatSubject(service string) string { return "evt.heartbeat." + service }

// Durable consumer names, one per service and purpose.
const (
	ConsumerEnricherMsg     = "enricher-msg"
	ConsumerEnricherEnrich  = "enricher-enrich"
	ConsumerEnricherJobs    = "enricher-jobs"
	ConsumerAnalyticsMsg    = "analytics-msg"
	ConsumerAnalyticsEnrich = "analytics-enrich"
	ConsumerAnalyticsJobs   = "analytics-jobs"
	ConsumerIndexerEnrich   = "indexer-enrich"
	ConsumerIndexerJobs     = "indexer-jobs"
	ConsumerTranscriber     = "transcriber"
	ConsumerVision          = "vision"
	ConsumerLinker          = "linker"
	ConsumerAgentJobs       = "agent-jobs"
	ConsumerBotDigest       = "bot-digest"
	ConsumerBotAlert        = "bot-alert"
)
